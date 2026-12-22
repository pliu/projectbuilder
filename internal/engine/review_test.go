package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestReviewRisk(t *testing.T) {
	change := func(file, content string) string {
		return "diff --git " + file + " " + file + "\n--- /dev/null\n+++ " + file + "\n@@ -0,0 +1 @@\n" + content + "\n"
	}
	test := change("worker_test.go", "+func TestWorker() { go task() }")
	for _, tc := range []struct {
		diff string
		want int
	}{
		{test + change("README.md", "+func Open() { retry() }"), 0},
		{change("tests/queue.ts", "+await db.commit()") + change("queue.spec.ts", "+timeout"), 0},
		{change("latest.go", "+go work()") + test, parallelReviewThreshold},
		{change("FooTest.java", "+public int work()"), 0},
		{change("worker.go", "+// await db.commit()"), 0},
		{change("worker.go", "+func helper() {}"), 2},
		{change("worker.go", "+var m sync.Mutex\n+var m2 sync.Mutex") + test, parallelReviewThreshold},
		{change("worker.go", "+time.NewTimer(delay)") + test, parallelReviewThreshold},
		{change("client.go", "+retryWithBackoff()") + test, parallelReviewThreshold},
		{change("worker.go", "+var m sync.Mutex\n-time.After(timeout)") + test, 2 * parallelReviewThreshold},
		{change("worker.go", "+func Start() {}") + test, 2},
		{change("worker.go", "+func Start() {}"), 4},
		{change("store.rs", "+transaction.commit()") + test, parallelReviewThreshold},
		{change("db.js", "+await db.commit()") + test, 2 * parallelReviewThreshold},
		{change("worker.go", strings.Repeat("+x\n", 301)), 3},
		{strings.Repeat(change("worker.go", "+x"), 9) + test, 1},
	} {
		if got, why := reviewRisk(tc.diff); got != tc.want {
			t.Errorf("score %d (%s), want %d for %.100s", got, why, tc.want, tc.diff)
		}
	}
}

func TestMergeReviews(t *testing.T) {
	first := project.Reviewed{Findings: []project.Finding{{File: "x.go", Title: "Lost update!", Body: "Evidence"}}}
	second := project.Reviewed{Findings: []project.Finding{
		{File: "./x.go", Line: 7, Title: "Lost update", Body: "Other evidence"},
		{File: "x.go", Line: 7, Title: "Broken deadline", Body: "Another defect"},
		{File: "y.go", Line: 7, Title: "Lost update", Body: "Different file"},
	}}
	got := mergeReviews(first, second, "claude", "risk 5")
	if len(got.Findings) != 3 || got.Findings[0].Line != 7 || !strings.Contains(got.Findings[0].Body, "Other evidence") || !strings.Contains(got.Findings[1].Body, "[agy]") {
		t.Fatal(got)
	}
}

// Give both test programs the real-agent policy while keeping every call local.
type reviewAgent struct {
	*testAgent
	name string
}

func (r reviewAgent) Name() string   { return r.name }
func (r reviewAgent) TestOnly() bool { return false }

func reviewBench(t *testing.T) (*bench, *testAgent) {
	b := newBench(t)
	other := &testAgent{Agent: simulated.New(0)}
	registry, err := agent.NewRegistry(nil, reviewAgent{b.agent, simulated.Name}, reviewAgent{other, agy.Name})
	if err != nil {
		t.Fatal(err)
	}
	registry.Refresh(t.Context())
	b.engine.Agents = registry
	b.engine.gates[agy.Name] = newGate(1)
	return b, other
}

func addComplexity(turn agent.Turn, h simulated.Header) error {
	if h.Kind == "implement" && h.Task == 1 && h.Iteration == 1 {
		// Concurrency alone should trigger a second review even with tests.
		if err := os.WriteFile(filepath.Join(turn.WorkDir, "worker_test.go"), []byte("package worker\nimport \"testing\"\nfunc TestWork(t *testing.T) { work() }\n"), 0600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(turn.WorkDir, "worker.go"), []byte("package worker\nfunc work() { go func() {}() }\n"), 0600)
	}
	return nil
}

func TestParallelCorrectness(t *testing.T) {
	b, other := reviewBench(t)
	primary := make(chan agent.Turn, 1)
	peer := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if err := addComplexity(turn, h); err != nil {
			return nil, err
		}
		if h.Kind == "review" && h.Task == 1 && h.Stage == "correctness" && h.Iteration == 1 {
			select {
			case primary <- turn:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			select {
			case <-peer:
			case <-time.After(10 * time.Second):
				return nil, errors.New("secondary review did not overlap")
			}
		}
		if h.Kind == "implement" && h.Task == 1 && h.Iteration == 2 && len(h.Findings) != 2 {
			t.Errorf("implementer received %v", h.Findings)
		}
		return run(ctx, turn)
	}
	other.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "review" || h.Stage != "correctness" || turn.SessionID != "" || turn.Effort != "xhigh" {
			return nil, errors.New("wrong reviewer context")
		}
		findings := "[]"
		if h.Task == 1 && h.Iteration == 1 {
			select {
			case p := <-primary:
				if turn.WorkDir == p.WorkDir || turn.OutputDir == p.OutputDir || runGit(t, p.WorkDir, "rev-parse", "HEAD") != runGit(t, turn.WorkDir, "rev-parse", "HEAD") {
					t.Error("reviewers need separate copies of the same checkpoint")
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			close(peer)
			if err := os.WriteFile(filepath.Join(turn.WorkDir, "peer-only"), []byte("isolated"), 0600); err != nil {
				return nil, err
			}
			findings = `[{"title":"race","body":"write races with callback"},{"title":"timeout","body":"deadline not enforced"}]`
		}
		if h.Task == 1 && h.Iteration == 2 && !strings.Contains(turn.Prompt, "disputed") {
			t.Error("missing dispute")
		}
		data := fmt.Sprintf(`{"summary":"Checked independently","findings":%s}`, findings)
		cost := 0.25
		return &agent.Result{Model: "gemini-4-neon-xhigh", SessionID: "agy-only", CostUSD: &cost, CostSource: agent.CostCalculated}, os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(data), 0600)
	}
	id, s := b.build(scratch, "Parallel review")
	b.completed(s, done, done, done)
	if _, err := os.Stat(filepath.Join(b.repo(id), "peer-only")); !os.IsNotExist(err) {
		t.Fatal("peer edited primary")
	}
	var peerRuns int
	for _, r := range b.runs(id) {
		if r.Agent == agy.Name && r.TaskID == s.Tasks[0].ID {
			peerRuns++
			if r.Status != project.RunSucceeded || r.CostUSD == nil || *r.CostUSD != 0.25 || r.Stage != project.StageCorrectness {
				t.Fatalf("peer run %+v", r)
			}
		}
	}
	if peerRuns != 2 {
		t.Fatalf("got %d peer turns, want one for complexity and one for dispute", peerRuns)
	}
	records, err := b.store.Records(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	first := records.TaskIterations(s.Tasks[0].ID)[0]
	if first.SecondReviewer == nil || first.SecondReviewer.Agent != agy.Name || first.Reviewer == nil ||
		first.Reviewer.Agent != simulated.Name || !strings.Contains(first.Reviewer.Summary, "Checked independently") || len(first.Findings) != 2 {
		t.Fatalf("combined history: %+v", first)
	}
	conversation, err := b.store.Conversation(t.Context(), project.ConversationKey{ProjectID: id, Role: project.RoleReviewer, TaskID: s.Tasks[0].ID})
	if err != nil || conversation.Agent == agy.Name || conversation.SessionID == "agy-only" {
		t.Fatal("peer replaced primary conversation", err)
	}
}

func TestParallelReviewPause(t *testing.T) {
	b, other := reviewBench(t)
	started := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if err := addComplexity(turn, h); err != nil {
			return nil, err
		}
		return run(ctx, turn)
	}
	other.hook = func(ctx context.Context, _ agent.Turn, _ simulated.Header, _ runFunc) (*agent.Result, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	id := b.approved(scratch, "Pause both reviews")
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("second reviewer did not start")
	}
	b.command(id, project.Pause{})
	b.expect(id, project.PhaseImplementation, project.StatePaused)
	var interrupted int
	for _, r := range b.runs(id) {
		if r.Kind == project.RunReview {
			if r.Status != project.RunInterrupted {
				t.Fatalf("review after pause: %+v", r)
			}
			interrupted++
		}
	}
	if interrupted != 2 {
		t.Fatalf("interrupted %d reviewers", interrupted)
	}
}

func TestSecondOpinionQuota(t *testing.T) {
	b, other := reviewBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "review" && h.Stage == "correctness" && h.Task == 1 {
			return &agent.Result{}, os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(`{"summary":"Check","confidence":"low","findings":[]}`), 0600)
		}
		return run(ctx, turn)
	}
	other.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, &agent.LimitError{Agent: agy.Name, RetryAt: time.Now().Add(time.Hour)}
	}
	id, s := b.build(scratch, "Second opinion with quota limit")
	b.completed(s, done, done, done)
	var limited, incomplete int
	for _, r := range b.runs(id) {
		if r.Agent == agy.Name && r.Status == project.RunLimited {
			limited++
		}
		if strings.Contains(r.Summary, "Second review incomplete") {
			incomplete++
		}
	}
	if limited != 1 || incomplete != 1 {
		t.Fatalf("limited %d incomplete %d", limited, incomplete)
	}
}
