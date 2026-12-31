package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

// Give the test programs the real-agent policy while keeping every call local.
type reviewAgent struct {
	*testAgent
	name string
}

func (r reviewAgent) Name() string   { return r.name }
func (r reviewAgent) TestOnly() bool { return false }

// Reviewers inspect the whole repository, and only the latest fixes in the last round.
// Only their fixes are squashed, leaving the three task commits intact.
func TestBuildReviewCheckpoints(t *testing.T) {
	b := newBench(t)
	var previous, design string
	var rounds []string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "review" && h.Task == 2 {
			head := runGit(t, turn.WorkDir, "rev-parse", "HEAD")
			if h.Iteration == 2 && !strings.Contains(turn.Prompt, "git diff "+previous+" "+head) {
				t.Error("task follow-up lost its incremental range")
			}
			previous = head
		}
		if !h.BuildReview {
			return run(ctx, turn)
		}
		if design == "" {
			design = runGit(t, turn.WorkDir, "rev-parse", "HEAD~3")
		}
		if h.Kind == "implement" {
			if len(h.Findings) != 1 {
				t.Errorf("build implementer got %v", h.Findings)
			}
			if err := os.WriteFile(filepath.Join(turn.WorkDir, h.Stage+".txt"), []byte("fixed"), 0600); err != nil {
				return nil, err
			}
			return run(ctx, turn)
		}
		head := runGit(t, turn.WorkDir, "rev-parse", "HEAD")
		if !strings.Contains(turn.Prompt, "git diff "+design+" "+head) || !strings.Contains(turn.Prompt, "Audit the entire repository") {
			t.Errorf("incomplete %s review range for %s", h.Stage, head)
		}
		rounds = append(rounds, fmt.Sprintf("%s %d", h.Stage, h.Iteration))
		if h.Iteration == 1 {
			kind := "defect"
			if h.Stage == "cleanup" {
				kind = "cleanup"
			}
			data := fmt.Sprintf(`{"summary":"Check the integration","findings":[{"kind":"%s","title":"across tasks","body":"evidence"}]}`, kind)
			return &agent.Result{}, os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(data), 0600)
		}
		if !strings.Contains(turn.Prompt, "across tasks") {
			t.Error("missing previous finding")
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "Holistic review")
	b.completed(s, done, done, done)
	if strings.Join(rounds, ",") != "correctness 1,correctness 2,cleanup 1,cleanup 2" {
		t.Fatal(rounds)
	}
	r := s.ReviewAfter(3)
	if s.Project.DesignCommit != design || r.BaseSHA != s.Tasks[2].CommitSHA || r.CommitSHA != s.Build().EndSHA || r.CommitSHA != s.Project.Work.Current().Candidate || r.CommitSHA != b.git(id, "rev-parse", "HEAD") {
		t.Fatalf("wrong review boundaries %+v", r)
	}
	if got := b.git(id, "diff", "--name-only", r.BaseSHA, r.CommitSHA); got != "cleanup.txt\ncorrectness.txt" {
		t.Fatal(got)
	}
	b.expectCommitSubjects(id, "main", "Address review findings for build 1\n"+allCommits)
}

func reviewBench(t *testing.T) (*bench, map[string]*testAgent) {
	b := newBench(t)
	programs := map[string]*testAgent{}
	all := []agent.Agent{reviewAgent{b.agent, simulated.Name}}
	for _, name := range []string{"claude", "codex", "agy"} {
		programs[name] = &testAgent{Agent: simulated.New(0)}
		all = append(all, reviewAgent{programs[name], name})
		b.engine.gates[name] = newGate(1)
	}
	registry, err := agent.NewRegistry(nil, all...)
	if err != nil {
		t.Fatal(err)
	}
	registry.Refresh(t.Context())
	b.engine.Agents = registry
	b.agents = project.Agents{Planner: "claude", Implementer: "claude", Reviewer: "codex"}
	return b, programs
}

func TestParallelBuildReviews(t *testing.T) {
	b, programs := reviewBench(t)
	var mu sync.Mutex
	dirs := map[string]map[string]bool{}
	ready := map[string]chan struct{}{"correctness": make(chan struct{}), "cleanup": make(chan struct{})}
	for name, program := range programs {
		program.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
			if !h.BuildReview {
				want := "claude"
				if h.Kind == "review" || h.Kind == "evaluate" {
					want = "codex"
				}
				if name != want || h.Kind == "review" && h.Stage != "correctness" {
					t.Errorf("unexpected turn outside the build review: %s %+v", name, h)
				}
				return run(ctx, turn)
			}
			if data, err := os.ReadFile(filepath.Join(turn.WorkDir, "legacy.go")); err != nil || string(data) != "package legacy\n" {
				t.Errorf("%s %s round %d cannot inspect unchanged code: %v", name, h.Stage, h.Iteration, err)
			}
			if turn.Effort != "high" {
				t.Errorf("%s %s effort %s", name, h.Kind, turn.Effort)
			}
			if h.Kind == "implement" {
				if name != "claude" || len(h.Findings) != 3 {
					t.Errorf("wrong implementer or lost findings: %s %+v", name, h)
				}
				if strings.Count(turn.Prompt, "legacy.go") != len(routing.RealBuildReviewers()) {
					t.Error("lost findings on unchanged code during consolidation")
				}
				for _, source := range routing.RealBuildReviewers() {
					if !strings.Contains(turn.Prompt, "["+source+"]") || !strings.Contains(turn.Prompt, "Verdict of "+source) {
						t.Errorf("lost %s evidence", source)
					}
				}
				if !strings.Contains(turn.Prompt, "For a duplicate, say which other finding shares its fix") || strings.HasPrefix(turn.SessionID, "review-") {
					t.Error("missing independent consolidation")
				}
				return run(ctx, turn)
			}
			if turn.SessionID != "" {
				t.Error("reviewer resumed a conversation")
			}
			findings := "[]"
			if h.Iteration == 1 {
				mu.Lock()
				if dirs[h.Stage] == nil {
					dirs[h.Stage] = map[string]bool{}
				}
				dirs[h.Stage][turn.WorkDir] = true
				if len(dirs[h.Stage]) == 3 {
					close(ready[h.Stage])
				}
				mu.Unlock()
				select {
				case <-ready[h.Stage]:
				case <-time.After(10 * time.Second):
					return nil, errors.New("reviewers did not overlap in separate checkouts")
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if err := os.WriteFile(filepath.Join(turn.WorkDir, "review-only"), []byte(name), 0600); err != nil {
					return nil, err
				}
				kind := "defect"
				if h.Stage == "cleanup" {
					kind = "cleanup"
				}
				findings = fmt.Sprintf(`[{"title":"Same title","body":"%s evidence","kind":"%s","file":"legacy.go"}]`, name, kind)
			} else if !strings.Contains(turn.Prompt, "disputed") {
				t.Error("lost implementer dispute")
			}
			cost := 0.25
			data := fmt.Sprintf(`{"summary":"Verdict of %s","findings":%s}`, name, findings)
			return &agent.Result{SessionID: "review-" + name, CostUSD: &cost, CostSource: agent.CostCalculated}, os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(data), 0600)
		}
	}
	// A pre-existing module is absent from every build diff. All three
	// reviewers must see it and the implementer must receive findings against it.
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "legacy.go"), []byte("package legacy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	makeRepo(t, source)
	id, s := b.build(project.Draft{Source: project.SourceGit, Delivery: project.DeliveryLocalBranch, RepoURL: source, BaseBranch: "trunk"}, "Three reviewers")
	b.completed(s, done, done, done)
	r := s.ReviewAfter(3)
	b.expectNowhere(id, "review-only")
	records, err := b.store.Records(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, turn := range records.Runs {
		if turn.Kind != project.RunReview {
			continue
		}
		if turn.TaskID != r.ID {
			if turn.Agent != "codex" {
				t.Errorf("task reviewer %s", turn.Agent)
			}
			continue
		}
		if turn.CostUSD == nil || *turn.CostUSD != 0.25 || turn.Status != project.RunSucceeded {
			t.Errorf("lost reviewer turn: %+v", turn)
		}
		counts[turn.Agent]++
	}
	for _, name := range routing.RealBuildReviewers() {
		if counts[name] != 4 {
			t.Errorf("review counts %v", counts)
		}
	}
	iterations := records.TaskIterations(r.ID)
	if len(iterations) != 4 {
		t.Fatal(iterations)
	}
	for _, it := range iterations {
		if len(it.Reviewers) != 3 {
			t.Error("missing reviewer history")
		}
		if it.Iteration == 1 && len(it.Findings) != 3 {
			t.Error("missing finding")
		}
		if it.Iteration == 1 && (it.Implementer == nil || it.Implementer.Agent != "claude") {
			t.Error("missing implementer turn")
		}
	}
}

func TestParallelReviewPause(t *testing.T) {
	b, programs := reviewBench(t)
	started := make(chan struct{}, 3)
	for _, program := range programs {
		program.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
			if !h.BuildReview {
				return run(ctx, turn)
			}
			started <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	id := b.approved(scratch, "Pause three reviews [sim:one-task]")
	for range 3 {
		select {
		case <-started:
		case <-time.After(3 * time.Minute):
			t.Fatal("missing reviewer")
		}
	}
	b.command(id, project.Pause{})
	s := b.expect(id, project.PhaseImplementation, project.StatePaused)
	n := 0
	for _, r := range b.runs(id) {
		if r.TaskID == s.ReviewAfter(1).ID {
			if r.Status != project.RunInterrupted {
				t.Fatal(r)
			}
			n++
		}
	}
	if n != 3 {
		t.Errorf("interrupted %d reviewers", n)
	}
}

// A pause also keeps the work of a reviewer that waits for its limit while the
// others are still running.
func TestPauseKeepsSuspendedReview(t *testing.T) {
	b, programs := reviewBench(t)
	b.engine.LimitCooldown = time.Millisecond
	var resumed atomic.Bool
	for name, program := range programs {
		var first atomic.Bool
		program.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
			if !h.BuildReview || h.Kind != "review" || h.Stage != "correctness" {
				return run(ctx, turn)
			}
			file := filepath.Join(turn.WorkDir, "partial.txt")
			if first.CompareAndSwap(false, true) {
				if name != "agy" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				if err := os.WriteFile(file, nil, 0600); err != nil {
					return nil, err
				}
				return &agent.Result{SessionID: "reviewer"}, &agent.LimitError{Agent: name}
			}
			if name == "agy" {
				resumed.Store(true)
				if _, err := os.Stat(file); err != nil || turn.SessionID != "reviewer" || !strings.HasSuffix(turn.Prompt, "Continue.") {
					t.Errorf("did not continue the review in session %q: %v", turn.SessionID, err)
				}
			}
			return run(ctx, turn)
		}
	}
	id := b.approved(scratch, "Pause a suspended review [sim:one-task]")
	b.eventually("one limited and two running reviewers", func() bool {
		limited, running := 0, 0
		for _, r := range b.runs(id) {
			switch r.Status {
			case project.RunLimited:
				limited++
			case project.RunRunning:
				running++
			}
		}
		return limited == 1 && running == 2
	})
	b.command(id, project.Pause{})
	b.settle(id)
	b.command(id, project.Resume{})
	b.completed(b.settle(id), done)
	if !resumed.Load() {
		t.Error("the limited reviewer did not run again")
	}
}

// The project can fail while a reviewer waits for its limit.
func TestCancelRemovesSuspendedReview(t *testing.T) {
	t.Run("at once", func(t *testing.T) { testCancelRemovesSuspendedReview(t, false) })
	t.Run("at the next start", func(t *testing.T) { testCancelRemovesSuspendedReview(t, true) })
}

func testCancelRemovesSuspendedReview(t *testing.T, stopped bool) {
	b, programs := reviewBench(t)
	programs["agy"].hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if !h.BuildReview {
			return run(ctx, turn)
		}
		// Even a protected folder must go.
		if err := errors.Join(os.MkdirAll(filepath.Join(turn.WorkDir, "cache/x"), 0700), os.Chmod(filepath.Join(turn.WorkDir, "cache"), 0500)); err != nil {
			return nil, err
		}
		return &agent.Result{SessionID: "reviewer"}, &agent.LimitError{Agent: "agy"}
	}
	programs["codex"].hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.BuildReview && h.Kind == "review" {
			return nil, errUnavailable
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "Fail beside a limit [sim:one-task]")
	if s.Project.State != project.StateFailed {
		t.Fatalf("the project is %s", s.Project.State)
	}
	dir := filepath.Join(b.engine.Workspace.ProjectDir(s.Project), "review-"+"agy")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("a retry could not continue the review: %v", err)
	}
	if stopped {
		b.stop()
	}
	b.command(id, discardBuild)
	if stopped {
		b.restart()
		b.start()
	}
	b.eventually("the checkout is removed", func() bool {
		_, err := os.Stat(dir)
		return errors.Is(err, os.ErrNotExist)
	})
}

func TestParallelReviewRetriesOnlyMissingReport(t *testing.T) {
	b, programs := reviewBench(t)
	b.engine.LimitCooldown = 50 * time.Millisecond
	var attempts atomic.Int32
	programs["agy"].hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Stage == "correctness" {
			switch attempts.Add(1) {
			case 1:
				return &agent.Result{SessionID: "first", ResumeState: "usage-1"}, &agent.LimitError{Agent: "agy"}
			case 2:
				if turn.SessionID != "first" || turn.ResumeState != "usage-1" {
					t.Error("did not resume the limited reviewer")
				}
				return &agent.Result{SessionID: "second", ResumeState: "usage-2"}, &agent.LimitError{Agent: "agy"}
			case 3:
				if turn.SessionID != "second" || turn.ResumeState != "usage-2" {
					t.Error("did not use the latest session after a second limit")
				}
			}
		} else if turn.SessionID != "" || turn.ResumeState != "" {
			t.Error("resumed correctness review during cleanup")
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "Keep completed reports [sim:one-task]")
	b.completed(s, done)
	var limited, finished int
	for _, r := range b.runs(id) {
		if r.TaskID != s.ReviewAfter(1).ID || r.Stage != project.StageCorrectness {
			continue
		}
		if r.Status == project.RunLimited {
			limited++
		} else if r.Status == project.RunSucceeded {
			finished++
		}
	}
	if limited != 2 || finished != 3 || attempts.Load() != 3 {
		t.Fatalf("limited %d finished %d attempts %d", limited, finished, attempts.Load())
	}
}

// A reviewer continues as soon as its own limit ends, even if another one has to wait longer.
func TestLimitBesideHeldReviewer(t *testing.T) {
	b, programs := reviewBench(t)
	b.engine.LimitCooldown = 10 * time.Millisecond
	b.engine.gates["agy"].hold(time.Now().Add(time.Hour))
	var attempts atomic.Int32
	programs["codex"].hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.BuildReview && h.Stage == "correctness" && attempts.Add(1) == 1 {
			return &agent.Result{SessionID: "limited"}, &agent.LimitError{Agent: "codex"}
		}
		return run(ctx, turn)
	}
	id := b.approved(scratch, "Wait for one of them [sim:one-task]")
	b.eventually("the other reviewers are done", func() bool {
		succeeded, held := 0, 0
		for _, r := range b.runs(id) {
			switch {
			case r.Kind != project.RunReview || r.TaskID != b.snapshot(id).ReviewAfter(1).ID:
			case r.Status == project.RunSucceeded:
				succeeded++
			case r.Status == project.RunQueued && r.Agent == "agy" && !r.NotBefore.IsZero():
				held++
			}
		}
		return succeeded == 2 && held == 1
	})
	if err := b.engine.LiftHold(t.Context(), "agy"); err != nil {
		t.Fatal(err)
	}
	b.completed(b.settle(id), done)
	if attempts.Load() != 2 {
		t.Errorf("codex ran %d times", attempts.Load())
	}
}

func TestParallelQuotaSessionsAreSeparate(t *testing.T) {
	b, programs := reviewBench(t)
	b.engine.LimitCooldown = time.Millisecond
	var resumed atomic.Int32
	for name, program := range programs {
		var limited atomic.Bool
		program.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
			if h.Kind == "review" && h.BuildReview && h.Stage == "cleanup" {
				if limited.CompareAndSwap(false, true) {
					return &agent.Result{SessionID: "review-" + name, ResumeState: "usage-" + name}, &agent.LimitError{Agent: name}
				}
				if turn.SessionID != "review-"+name || turn.ResumeState != "usage-"+name || !strings.HasSuffix(turn.Prompt, "Continue.") {
					t.Errorf("%s did not resume its own cleanup review", name)
				}
				resumed.Add(1)
			}
			return run(ctx, turn)
		}
	}
	_, s := b.build(scratch, "Resume each reviewer separately [sim:one-task]")
	b.completed(s, done)
	if resumed.Load() != 3 {
		t.Fatalf("resumed %d reviewers", resumed.Load())
	}
}

func TestParallelReportsSurviveInterruption(t *testing.T) {
	for _, mode := range []string{"pause", "restart"} {
		t.Run(mode, func(t *testing.T) {
			b, _ := reviewBench(t)
			registry := b.engine.Agents
			gate := b.engine.gates["agy"]
			if err := gate.acquire(t.Context(), time.Time{}, func(time.Time) {}, nil); err != nil {
				t.Fatal(err)
			}
			id := b.approved(scratch, "Two completed reviewers [sim:one-task]")
			b.eventually("two saved reports", func() bool {
				rid := b.snapshot(id).ReviewAfter(1).ID
				if rid == "" {
					return false
				}
				count := 0
				for _, r := range b.runs(id) {
					if r.Kind == project.RunReview && r.Stage == project.StageCorrectness && r.Status == project.RunSucceeded && r.TaskID == rid {
						count++
					}
				}
				return count == 2
			})
			records, err := b.store.Records(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			rid := records.Snapshot().ReviewAfter(1).ID
			its := records.TaskIterations(rid)
			if len(its) != 1 || its[0].ReviewComplete || len(its[0].Reviewers) != 2 {
				t.Fatal("wrong partial history", its)
			}
			if mode == "restart" {
				b.stop()
				b.restart(func(e *Engine) {
					e.Agents = registry
					for _, name := range routing.RealBuildReviewers() {
						e.gates[name] = newGate(1)
					}
				})
				b.start()
			} else {
				b.command(id, project.Pause{})
				b.expect(id, project.PhaseImplementation, project.StatePaused)
				gate.release()
				b.command(id, project.Resume{})
			}
			b.completed(b.settle(id), done)
			records, err = b.store.Records(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			its = records.TaskIterations(rid)
			if len(its) < 1 || !its[0].ReviewComplete || len(its[0].Reviewers) != 3 {
				t.Fatal("wrong final history", its)
			}
			for _, r := range records.Runs {
				if r.TaskID == rid && r.Status == project.RunInterrupted && (r.Agent != "agy" || r.Error != "") {
					t.Errorf("unexpected interruption %+v", r)
				}
			}
		})
	}
}
