package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/store/sqlite"
	"github.com/pliu/projectbuilder/internal/testgit"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func TestMain(m *testing.M) {
	testgit.UseDirectGit()
	m.Run()
}

func TestTurnEffort(t *testing.T) {
	var a action
	for _, tc := range []struct {
		kind project.RunKind
		want string
	}{
		{project.RunInspect, "xhigh"},
		{project.RunPlan, "xhigh"},
		{project.RunScope, "high"},
		{project.RunBreakdown, "xhigh"},
		{project.RunImplement, "high"},
		{project.RunReview, "high"},
		{project.RunFeedback, "high"},
		{project.RunEvaluate, "high"},
		{project.RunProduct, "high"},
	} {
		a.run = &project.Run{Kind: tc.kind}
		if turn := a.agentTurn(roles.Input{}, project.Conversation{}); turn.Effort != tc.want {
			t.Errorf("%s: effort %q, want %q", tc.kind, turn.Effort, tc.want)
		}
	}
}

// testAgent is the simulated agent with an optional replacement for its turns.
type testAgent struct {
	*simulated.Agent
	// hook runs the turn if it is set. It can call run for the normal behavior.
	hook        func(ctx context.Context, t agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error)
	unavailable atomic.Bool
	turns       atomic.Int32
}

type runFunc func(context.Context, agent.Turn) (*agent.Result, error)

func (a *testAgent) Available(context.Context) bool { return !a.unavailable.Load() }

func (a *testAgent) Run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	a.turns.Add(1)
	if a.hook == nil {
		return a.Agent.Run(ctx, t)
	}
	h, err := simulated.ParseHeader(t.Prompt)
	if err != nil {
		return nil, err
	}
	return a.hook(ctx, t, h, a.Agent.Run)
}

// bench is an engine with a real store, workspace and git.
type bench struct {
	*testing.T
	store     store.Store
	workspace workspace.Disk
	agent     *testAgent
	hosting   *fakeHosting
	engine    *Engine
	slots     int // of the agent
	agents    project.Agents
}

// control returns the service that the API uses.
func (b *bench) control() *control.Service {
	return control.New(control.Deps{Store: b.store, Workspace: b.workspace, Agents: b.engine.Agents, Wake: b.engine.Wake, Interrupt: b.engine.Interrupt, Busy: b.engine.Busy})
}

func newBench(t *testing.T, change ...func(*Engine)) *bench {
	t.Helper()
	t.Parallel()
	return newSerialBench(t, change...)
}

func newSerialBench(t *testing.T, change ...func(*Engine)) *bench {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	disk := workspace.NewDisk(dir)
	b := &bench{T: t, store: db, workspace: disk, agent: &testAgent{Agent: simulated.New(0)}, hosting: &fakeHosting{}, slots: 2,
		agents: project.Agents{Planner: simulated.Name, Implementer: simulated.Name, Reviewer: simulated.Name}}
	b.restart(change...)
	t.Cleanup(func() {
		b.stop()
		db.Close()
	})
	return b
}

// restart replaces the engine with a new one, which the caller starts.
func (b *bench) restart(change ...func(*Engine)) {
	b.Helper()
	agents, err := agent.NewRegistry(nil, b.agent)
	if err != nil {
		b.Fatal(err)
	}
	agents.Refresh(b.Context())
	b.engine = New(Deps{
		Store: b.store, Workspace: b.workspace, Agents: agents, Hosting: b.hosting, Log: slog.New(slog.NewTextHandler(b.Output(), nil)),
		AgentTimeout: time.Minute, MaxConcurrency: b.slots, LimitCooldown: time.Hour,
	})
	b.engine.retryDelay, b.engine.storeDelay = time.Millisecond, time.Millisecond
	for _, c := range change {
		c(b.engine)
	}
}

func (b *bench) start() {
	b.Helper()
	if err := b.engine.Start(b.Context()); err != nil {
		b.Fatal(err)
	}
}

func (b *bench) stop() {
	b.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.engine.Stop(ctx); err != nil {
		b.Error(err)
	}
}

// stopAndRestart is an orderly shutdown followed by a new start.
func (b *bench) stopAndRestart() {
	b.Helper()
	b.stop()
	b.restart()
	b.start()
}

func (b *bench) create(brief string) string {
	b.Helper()
	return b.createFrom(scratch, brief)
}

func (b *bench) createFrom(d project.Draft, brief string) string {
	b.Helper()
	d.Details, d.Brief = project.Details{Name: "Todo app"}, brief
	d.Agents = b.agents
	p, ev, err := project.New(d, "local", time.Now())
	if err == nil {
		err = b.store.CreateProject(b.Context(), p, ev)
	}
	if err != nil {
		b.Fatal(err)
	}
	b.engine.Wake(p.ID)
	return p.ID
}

// command does what the control package does for a human's request.
func (b *bench) command(id string, r project.Request) {
	b.Helper()
	if approval, ok := r.(project.Approve); ok {
		s := b.control()
		p, err := s.Project(b.Context(), id)
		if err != nil {
			b.Fatal(err)
		}
		if err := s.Do(b.Context(), id, project.Approve{Revision: approval.Revision, Hashes: p.Revisions[len(p.Revisions)-1].Hashes}); err != nil {
			b.Fatal(err)
		}
		return
	}
	for {
		err := b.commitCommand(b.Context(), id, r)
		if errors.Is(err, store.ErrStale) {
			continue
		}
		if err != nil {
			b.Fatal(err)
		}
		break
	}
	b.engine.Interrupt(id)
	b.engine.Wake(id)
}

// commitCommand tries once and doesn't tell the engine.
func (b *bench) commitCommand(ctx context.Context, id string, r project.Request) error {
	c, err := project.Apply(b.snapshot(id), project.Command{Actor: "local", Now: time.Now(), Request: r})
	if err != nil {
		return err
	}
	return b.store.Commit(ctx, id, c)
}

func (b *bench) snapshot(id string) project.Snapshot {
	b.Helper()
	s, err := b.store.Snapshot(b.Context(), id)
	if err != nil {
		b.Fatal(err)
	}
	return s
}

func (b *bench) runs(id string) []project.Run {
	b.Helper()
	records, err := b.store.Records(b.Context(), id)
	runs := records.Runs
	if err != nil {
		b.Fatal(err)
	}
	return runs
}

func (b *bench) eventually(what string, done func() bool) {
	b.Helper()
	for deadline := time.Now().Add(3 * time.Minute); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.Fatalf("timed out waiting until %s", what)
		}
	}
}

// settle waits until the project needs a human.
func (b *bench) settle(id string) project.Snapshot {
	b.Helper()
	// Wake registers the worker synchronously. Avoid repeatedly loading the
	// entire project from SQLite while the worker is still processing it.
	var s project.Snapshot
	b.eventually("the project needs a human", func() bool {
		if b.engine.Busy(id) {
			return false
		}
		s = b.snapshot(id)
		return s.Project.State != project.StateActive
	})
	return s
}

func (b *bench) expect(id string, phase project.Phase, state project.RunState) project.Snapshot {
	b.Helper()
	s := b.settle(id)
	if p := s.Project; p.Phase != phase || p.State != state {
		b.Fatalf("the project is %s in %s, want %s in %s: %s", p.State, p.Phase, state, phase, p.Error)
	}
	return s
}

// untilDesign answers all questions.
func (b *bench) untilDesign(id string) project.Snapshot {
	b.Helper()
	s := b.settle(id)
	for s.Project.Phase == project.PhasePlanning && s.Project.State == project.StateWaiting {
		b.command(id, project.SubmitAnswers{Round: s.Round.Number})
		s = b.settle(id)
	}
	return b.expect(id, project.PhaseApproval, project.StateWaiting)
}

func (b *bench) untilTasks(id string) {
	b.Helper()
	b.eventually("there are tasks", func() bool { return len(b.snapshot(id).Tasks) == 3 })
}

func (b *bench) git(id string, args ...string) string {
	b.Helper()
	return runGit(b.T, b.repo(id), args...)
}

// expectCommitSubjects compares the first lines of all commits, newest first.
func (b *bench) expectCommitSubjects(id, ref, want string) {
	b.Helper()
	if got := b.git(id, "log", "--format=%s", ref); got != want {
		b.Errorf("commits on %s:\n%s\nwant:\n%s", ref, got, want)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeRepo turns a folder into a repo with one commit on trunk.
func makeRepo(t *testing.T, dir string) {
	t.Helper()
	runGit(t, dir, "init", "-q", "-b", "trunk")
	runGit(t, dir, "add", "--force", "--", ".")
	runGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "Theirs")
}

// statuses returns how the turns of a kind ended, oldest first.
func (b *bench) statuses(id string, kind project.RunKind) []project.RunStatus {
	var out []project.RunStatus
	for _, r := range b.runs(id) {
		if r.Kind == kind {
			out = append(out, r.Status)
		}
	}
	return out
}

func (b *bench) equal(what string, got, want []project.RunStatus) {
	b.Helper()
	if !slices.Equal(got, want) {
		b.Errorf("%s: got %v, want %v", what, got, want)
	}
}

const (
	succeeded   = project.RunSucceeded
	failed      = project.RunFailed
	limited     = project.RunLimited
	interrupted = project.RunInterrupted
)

func TestUntilBreakdown(t *testing.T) {
	b := newBench(t)
	var sessions sync.Map
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Task > 0 {
			return run(ctx, turn)
		}
		sessions.Store(turn.SessionID, true)
		// This planner doesn't keep to its instructions.
		err := os.WriteFile(filepath.Join(turn.WorkDir, "stray.txt"), []byte("x"), 0o644)
		for _, dir := range turn.ReadDirs {
			if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
				err = cmp.Or(err, fmt.Errorf("cannot read %s: %v", dir, statErr))
			}
		}
		if err != nil {
			return nil, err
		}
		return run(ctx, turn)
	}
	b.start()
	id := b.create("A todo list")
	b.untilDesign(id)
	b.command(id, project.RequestChanges{Revision: 1, Comments: []project.NewComment{{Document: "overview.md", Body: "REJECTED WORDING"}}})
	s := b.expect(id, project.PhaseApproval, project.StateWaiting)
	if s.Project.CurrentRevision != 2 {
		t.Errorf("revision %d", s.Project.CurrentRevision)
	}
	b.command(id, project.Approve{Revision: 2})
	b.untilTasks(id)

	s = b.snapshot(id)
	for _, task := range s.Tasks {
		if text, err := b.workspace.ReadTask(s.Project, s.TaskBuild(task.Number), task.Path); err != nil || !strings.Contains(string(text), "## Goal") {
			t.Errorf("task %d: %v", task.Number, err)
		}
	}
	b.expectCommitSubjects(id, s.Project.DesignCommit, "Add the architecture of Todo app\nInitial commit")
	want := "docs/architecture/todo-app/modules/interface.md\ndocs/architecture/todo-app/modules/storage.md\ndocs/architecture/todo-app/overview.md"
	if got := b.git(id, "ls-tree", "-r", "--name-only", s.Project.DesignCommit); got != want {
		t.Errorf("committed files: %s", got)
	}
	if got := b.git(id, "show", s.Project.DesignCommit+":docs/architecture/todo-app/overview.md"); !strings.Contains(got, "REJECTED WORDING") {
		t.Error("the commit does not contain revision 2, which quotes the comment")
	}
	for _, r := range b.runs(id) {
		if r.Role() != project.RolePlanner {
			continue // the first task has started
		}
		if r.Status != succeeded || r.Duration == nil || r.CostUSD == nil || r.Tokens == nil || r.Summary == "" || r.StartedAt.Before(r.CreatedAt) || r.FinishedAt.IsZero() {
			t.Errorf("run %+v", r)
		}
	}
	n := 0
	sessions.Range(func(any, any) bool { n++; return true })
	if n != 2 { // none at first, then always the same
		t.Errorf("%d conversations", n)
	}
}

func TestExistingRepo(t *testing.T) {
	b := newBench(t)
	src := t.TempDir()
	makeRepo(t, src)
	b.start()
	id := b.createFrom(project.Draft{Source: project.SourceGit, Delivery: project.DeliveryLocalBranch, RepoURL: src, BaseBranch: "trunk"}, "Improve it")
	s := b.untilDesign(id)
	b.expectCommitSubjects(id, s.Project.WorkBranch, "Theirs")
	gone := b.createFrom(project.Draft{Source: project.SourceGit, Delivery: project.DeliveryLocalBranch, RepoURL: filepath.Join(src, "gone"), BaseBranch: "trunk"}, "Improve it")
	s = b.expect(gone, project.PhaseSetup, project.StateFailed)
	if s.Project.Attempt != 1 {
		t.Errorf("a missing repo was tried %d times", s.Project.Attempt)
	}
}

func TestInvalidOutput(t *testing.T) {
	b := newBench(t)
	b.start()
	id := b.create("[sim:invalid]")
	b.untilDesign(id)
	b.command(id, project.Approve{Revision: 1})
	s := b.expect(id, project.PhaseBreakdown, project.StateFailed)
	if !strings.Contains(s.Project.Error, "002-missing.md") {
		t.Errorf("error: %s", s.Project.Error)
	}
	n := 0
	for _, r := range b.runs(id) {
		if r.Kind != project.RunBreakdown {
			continue
		}
		prompt, err := b.workspace.RunDir(s.Project, r.ID).Prompt()
		if err != nil {
			t.Fatal(err)
		}
		if told := strings.Contains(string(prompt), `lists "002-missing.md"`); told != (n > 0) {
			t.Errorf("attempt %d: told about the problems: %v", n+1, told)
		}
		if r.CostUSD == nil || !strings.Contains(r.Error, "002-missing.md") {
			t.Errorf("attempt %d: %+v", n+1, r)
		}
		n++
	}
	b.command(id, project.Retry{})
	b.untilTasks(id)
	b.equal("breakdown", b.statuses(id, project.RunBreakdown), []project.RunStatus{failed, failed, failed, succeeded})
}

// blockOnce makes the first turn wait until it is cancelled. The channel is
// closed when the turn has begun.
func (b *bench) blockOnce() <-chan struct{} {
	begun := make(chan struct{})
	var once atomic.Bool
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if once.CompareAndSwap(false, true) {
			close(begun)
			<-ctx.Done()
			// It completes its work nevertheless.
			return run(context.WithoutCancel(ctx), turn)
		}
		return run(ctx, turn)
	}
	return begun
}

func TestPause(t *testing.T) {
	b := newBench(t)
	begun := b.blockOnce()
	b.start()
	id := b.create("x")
	<-begun
	b.command(id, project.Pause{})
	b.eventually("the turn has ended", func() bool { return b.runs(id)[0].Ended() })
	r := b.runs(id)[0]
	if r.Status != interrupted || r.CostUSD == nil || r.Duration == nil || r.FinishedAt.IsZero() {
		t.Errorf("run %+v", r)
	}
	if s := b.snapshot(id); s.Project.State != project.StatePaused || s.Project.Attempt != 0 || s.Round != nil {
		t.Errorf("project %+v", s.Project)
	}
	b.command(id, project.Resume{})
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	b.equal("planning", b.statuses(id, project.RunPlan), []project.RunStatus{interrupted, succeeded})
}

// A turn that ends in the moment a human pauses is discarded, but paid for.
func TestDiscardedResult(t *testing.T) {
	b := newBench(t)
	var id string
	created := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		<-created
		if err := b.commitCommand(ctx, id, project.Cancel{Build: 1}); err != nil {
			return nil, err
		}
		return run(ctx, turn)
	}
	b.start()
	id = b.create("x")
	close(created)
	b.expect(id, project.PhaseCancelled, project.StateFinished)
	b.eventually("the turn has ended", func() bool { return b.runs(id)[0].Ended() })
	if r := b.runs(id)[0]; r.Status != interrupted || r.CostUSD == nil || b.snapshot(id).Round != nil {
		t.Errorf("run %+v", r)
	}
}

func TestConcurrency(t *testing.T) {
	b := newBench(t)
	b.slots = 1
	b.restart()
	var running, most atomic.Int32
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		most.Store(max(most.Load(), running.Add(1)))
		defer running.Add(-1)
		time.Sleep(5 * time.Millisecond)
		return run(ctx, turn)
	}
	b.start()
	ids := []string{b.create("a"), b.create("b"), b.create("c")}
	for _, id := range ids {
		b.expect(id, project.PhasePlanning, project.StateWaiting)
	}
	if most.Load() != 1 {
		t.Errorf("%d turns at once", most.Load())
	}
}

func TestEveryTurnResumesItsQuotaSession(t *testing.T) {
	b := newBench(t)
	b.engine.LimitCooldown = time.Millisecond
	var pending, work, output string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "scope" {
			return run(ctx, turn) // always starts over
		}
		if pending == "" {
			pending = project.NewID()
			work, output = turn.WorkDir, turn.OutputDir
			for _, dir := range []string{work, output} {
				if err := os.WriteFile(filepath.Join(dir, "draft"), []byte(pending), 0600); err != nil {
					return nil, err
				}
			}
			if err := turn.OnSession(pending); err != nil {
				return nil, err
			}
			// No final result. The early session ID is all we have.
			return nil, &agent.LimitError{Agent: simulated.Name}
		}
		if turn.SessionID != pending {
			t.Errorf("%s %s task %d: did not resume the quota session", h.Kind, h.Stage, h.Task)
		}
		if turn.WorkDir != work || turn.OutputDir != output || !strings.HasSuffix(turn.Prompt, "Continue.") || !strings.Contains(turn.FullPrompt, output) || !strings.Contains(turn.FullPrompt, "partial work") {
			t.Errorf("%s did not continue in the same workspace with a complete fallback", h.Kind)
		}
		for _, dir := range []string{turn.WorkDir, turn.OutputDir} {
			file := filepath.Join(dir, "draft")
			if data, err := os.ReadFile(file); err != nil || string(data) != pending {
				t.Errorf("%s lost partial file %s: %v", h.Kind, file, err)
			} else if err := os.Remove(file); err != nil {
				return nil, err
			}
		}
		pending = ""
		return run(ctx, turn)
	}
	_, draft := remote(t)
	draft.Improvement = &project.ImprovementSettings{Mission: "Improve entry", Delegated: true}
	b.start()
	id := b.createFrom(draft, "")
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	s := b.improve(id, project.SelectBatch)
	if s.Project.Improvement.Stage != project.ImprovementDecision {
		t.Fatalf("expected a batch decision, got %s", s.Project.Improvement.Stage)
	}
	runs := slices.DeleteFunc(b.runs(id), func(r project.Run) bool { return r.Kind == project.RunScope })
	if len(runs) == 0 || len(runs)%2 != 0 {
		t.Fatalf("unexpected number of attempts: %d", len(runs))
	}
	for i := 0; i < len(runs); i += 2 {
		first, next := runs[i], runs[i+1]
		if first.Conversation.SessionID == "" || !first.MetLimit() || first.Status != limited || next.OutputRunID != first.ID {
			t.Fatalf("missing quota session for %s: %+v", first.Kind, first)
		}
		if next.Conversation.SessionID != first.Conversation.SessionID || next.MetLimit() || next.Status != succeeded {
			t.Fatalf("missing completed session for %s: %+v", next.Kind, next)
		}
	}
}

func TestLimit(t *testing.T) {
	// The second project must finish Git setup within the hold. Keep this
	// wall-clock test out of the parallel builds, especially under -race.
	b := newSerialBench(t)
	var first atomic.Bool
	const wait = 3 * time.Second
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		if first.CompareAndSwap(false, true) {
			r, _ := run(ctx, turn)
			return r, fmt.Errorf("wrapped: %w", &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(wait)})
		}
		return run(ctx, turn)
	}
	b.start()
	one := b.create("one")
	b.eventually("the limit is hit", func() bool { r := b.runs(one); return len(r) > 0 && r[0].Status == limited })
	until := b.runs(one)[0].NotBefore
	two := b.create("two")
	for _, id := range []string{one, two} {
		b.eventually("the next turn is held", func() bool {
			r := b.runs(id)
			return len(r) > 0 && r[len(r)-1].Status == project.RunQueued && r[len(r)-1].NotBefore.Equal(until)
		})
	}
	// The limit also holds after a restart.
	b.stopAndRestart()
	for _, id := range []string{one, two} {
		s := b.expect(id, project.PhasePlanning, project.StateWaiting)
		if s.Project.Attempt != 0 {
			t.Error("the limit counted as an attempt")
		}
		runs := b.runs(id)
		if last := runs[len(runs)-1]; last.StartedAt.Before(until) || !last.NotBefore.IsZero() {
			t.Errorf("run %+v started before %v", last, until)
		}
	}
	b.equal("one", b.statuses(one, project.RunPlan), []project.RunStatus{limited, interrupted, succeeded})
	b.equal("two", b.statuses(two, project.RunPlan), []project.RunStatus{interrupted, succeeded})
}

// The user can end a hold early, for all projects and also for later starts.
func TestLiftHold(t *testing.T) {
	b := newBench(t)
	b.slots = 1
	b.restart()
	var turns, resumed atomic.Int32
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		if turn.SessionID == "kept" {
			resumed.Add(1)
		}
		if turns.Add(1) <= 2 { // the limit still applies when the hold is lifted for the first time
			return &agent.Result{SessionID: "kept"}, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Hour)}
		}
		return run(ctx, turn)
	}
	held := func(id string) bool {
		r := b.runs(id)
		return len(r) > 0 && r[len(r)-1].Status == project.RunQueued && !r[len(r)-1].NotBefore.IsZero()
	}
	b.start()
	one := b.create("one")
	b.eventually("the limit is met", func() bool { return turns.Load() == 1 && held(one) })
	if err := b.engine.LiftHold(t.Context(), simulated.Name); err != nil {
		t.Fatal(err)
	}
	b.eventually("the limit is met again", func() bool { return turns.Load() == 2 && held(one) })
	two := b.create("two")
	b.eventually("the other project is held too", func() bool { return held(two) })

	if err := b.engine.LiftHold(t.Context(), simulated.Name); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{one, two} {
		if s := b.expect(id, project.PhasePlanning, project.StateWaiting); s.Project.Attempt != 0 {
			t.Error("the limit counted as an attempt")
		}
	}
	if resumed.Load() != 2 {
		t.Errorf("the session was resumed %d times", resumed.Load())
	}
	b.stopAndRestart()
	if until := b.engine.gates[simulated.Name].holdUntil(); until.After(time.Now()) {
		t.Errorf("held until %v after a restart", until)
	}
	if err := b.engine.LiftHold(t.Context(), "unknown"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown agent: %v", err)
	}
}

func TestLimitWithoutTime(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, &agent.LimitError{Agent: simulated.Name}
	}
	b.start()
	id := b.create("x")
	b.eventually("the limit is hit", func() bool { r := b.runs(id); return len(r) > 1 && !r[1].NotBefore.IsZero() })
	r := b.runs(id)[0]
	if wait := time.Until(r.NotBefore); wait < 59*time.Minute || wait > time.Hour {
		t.Errorf("held for %v", wait)
	}
	if r.Duration == nil || r.CostUSD != nil || r.CostSource != project.CostUnknown {
		t.Errorf("run %+v", r)
	}
}

func TestPanicFailsOneProject(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Brief == "bad" {
			panic("boom")
		}
		return run(ctx, turn)
	}
	b.start()
	bad, good := b.create("bad"), b.create("good")
	if s := b.expect(bad, project.PhasePlanning, project.StateFailed); !strings.Contains(s.Project.Error, "boom") {
		t.Errorf("error: %s", s.Project.Error)
	}
	b.expect(good, project.PhasePlanning, project.StateWaiting)
	b.equal("bad", b.statuses(bad, project.RunPlan), []project.RunStatus{failed})
	if r := b.runs(bad)[0]; r.Duration == nil || *r.Duration > time.Second {
		t.Errorf("duration %v", r.Duration)
	}
	// The slot has been released.
	b.expect(b.create("good"), project.PhasePlanning, project.StateWaiting)
	b.expect(b.create("good"), project.PhasePlanning, project.StateWaiting)
}

func TestRetryDelay(t *testing.T) {
	const delay = 100 * time.Millisecond
	b := newBench(t, func(e *Engine) { e.retryDelay = delay })
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, errors.New("crashed")
	}
	b.start()
	id := b.create("x")
	b.expect(id, project.PhasePlanning, project.StateFailed)
	runs := b.runs(id)
	if len(runs) != 3 {
		t.Fatalf("%d attempts", len(runs))
	}
	if first, second := runs[1].CreatedAt.Sub(runs[0].FinishedAt), runs[2].CreatedAt.Sub(runs[1].FinishedAt); first < delay || second < 4*delay {
		t.Errorf("waited %v and %v", first, second)
	}

	b.engine.retryDelay = time.Hour
	id = b.create("x")
	b.eventually("an attempt has failed", func() bool { return b.snapshot(id).Project.Attempt == 1 })
	b.command(id, project.Pause{})
	b.eventually("the worker has ended", func() bool {
		b.engine.mu.Lock()
		defer b.engine.mu.Unlock()
		return b.engine.workers[id] == nil
	})
}

func TestUnavailable(t *testing.T) {
	b := newBench(t)
	b.agent.unavailable.Store(true)
	b.engine.Agents.Refresh(t.Context())
	b.start()
	id := b.create("x")
	s := b.expect(id, project.PhasePlanning, project.StateFailed)
	if !strings.Contains(s.Project.Error, simulated.Name) || s.Project.Attempt != 1 || b.agent.turns.Load() != 0 {
		t.Errorf("after %d attempts: %s", s.Project.Attempt, s.Project.Error)
	}
	if r := b.runs(id)[0]; r.Status != failed || !r.StartedAt.IsZero() {
		t.Errorf("run %+v", r)
	}
	// Being logged out is noticed when a turn fails, whatever the last check said.
	b.agent.unavailable.Store(false)
	b.engine.Agents.Refresh(t.Context())
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		b.agent.unavailable.Store(true)
		return nil, errors.New("please log in")
	}
	b.command(id, project.Retry{})
	s = b.expect(id, project.PhasePlanning, project.StateFailed)
	if !strings.Contains(s.Project.Error, "is not available") || !strings.Contains(s.Project.Error, "please log in") || b.agent.turns.Load() != 1 {
		t.Errorf("after %d turns: %s", b.agent.turns.Load(), s.Project.Error)
	}
	// It works at once when the problem is fixed.
	b.agent.hook = nil
	b.agent.unavailable.Store(false)
	b.command(id, project.Retry{})
	b.expect(id, project.PhasePlanning, project.StateWaiting)
}

func TestTimeout(t *testing.T) {
	b := newBench(t, func(e *Engine) { e.AgentTimeout = 20 * time.Millisecond })
	b.blockOnce()
	b.start()
	id := b.create("x")
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	r := b.runs(id)[0]
	if r.Status != failed || !strings.Contains(r.Error, "did not finish within 20ms") || r.CostUSD == nil {
		t.Errorf("run %+v", r)
	}
}

func TestStopAndRestart(t *testing.T) {
	b := newBench(t)
	begun := b.blockOnce()
	b.start()
	id := b.create("x")
	<-begun
	b.stop()
	b.equal("planning", b.statuses(id, project.RunPlan), []project.RunStatus{interrupted})
	if s := b.snapshot(id); s.Round != nil || b.runs(id)[0].CostUSD == nil {
		t.Error("the interrupted turn's result was used, or its usage was not")
	}
	b.engine.Wake(id) // does nothing
	if len(b.runs(id)) != 1 {
		t.Error("a stopped engine started a turn")
	}
	b.restart()
	b.start()
	b.expect(id, project.PhasePlanning, project.StateWaiting)
}

func TestStopDeadline(t *testing.T) {
	b := newBench(t)
	begun, end := make(chan struct{}), make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		close(begun)
		<-end // ignores the context
		return run(ctx, turn)
	}
	b.start()
	b.create("x")
	<-begun
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := b.engine.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	close(end)
}

// A human's change must not make other projects run into the same limit.
func TestLimitOfDiscardedTurn(t *testing.T) {
	b := newBench(t)
	begun := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		close(begun)
		<-ctx.Done()
		return nil, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Hour)}
	}
	b.start()
	id := b.create("x")
	<-begun
	b.command(id, project.Pause{})
	b.eventually("the turn has ended", func() bool { return b.runs(id)[0].Ended() })
	b.stopAndRestart()
	other := b.create("y")
	b.eventually("the other project is held", func() bool { r := b.runs(other); return len(r) == 1 && !r[0].NotBefore.IsZero() })
	if n := b.agent.turns.Load(); n != 1 {
		t.Errorf("%d turns", n)
	}
}

func TestAccounting(t *testing.T) {
	b := newBench(t)
	inner := b.store
	failures := 0
	const slow = 300 * time.Millisecond
	b.engine.Store = failingStore{Store: inner, usage: func() error {
		if failures++; failures <= 2 {
			return errors.New("busy")
		}
		return nil
	}, update: func(project.Run) { time.Sleep(slow) }}
	var called time.Time
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		called = time.Now()
		return run(ctx, turn)
	}
	b.start()
	id := b.create("x")
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	b.stop()
	b.equal("planning", b.statuses(id, project.RunPlan), []project.RunStatus{succeeded})
	if r := b.runs(id)[0]; r.CostUSD == nil || r.Duration == nil || *r.Duration >= slow || called.Sub(r.StartedAt) >= slow {
		t.Errorf("called at %v, run %+v", called, r)
	}

	// If it can't be saved at all, the agent must not be called again, not even
	// after a limit.
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now()}
	}
	b.agent.turns.Store(0)
	b.restart(func(e *Engine) {
		e.Store = failingStore{Store: inner, usage: func() error { return errors.New("disk full") }}
	})
	b.start()
	b.command(id, project.SubmitAnswers{Round: 1})
	s := b.expect(id, project.PhasePlanning, project.StateFailed)
	if b.agent.turns.Load() != 1 || !strings.Contains(s.Project.Error, "disk full") {
		t.Errorf("after %d turns: %s", b.agent.turns.Load(), s.Project.Error)
	}
}

// Things that happen while a turn is being recorded as running must still keep the
// agent from starting.
func TestLastMoment(t *testing.T) {
	for name, hold := range map[string]bool{"limit": true, "pause": false} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			writing, proceed := make(chan struct{}), make(chan struct{})
			var once sync.Once
			b.engine.Store = failingStore{Store: b.store, updated: func(r project.Run) {
				if r.Status == project.RunRunning {
					once.Do(func() {
						close(writing)
						<-proceed
					})
				}
			}}
			b.start()
			id := b.create("x")
			<-writing
			if hold {
				b.engine.gates[simulated.Name].hold(time.Now().Add(time.Hour))
			} else {
				b.command(id, project.Pause{})
			}
			close(proceed)
			want := interrupted
			if hold {
				want = project.RunQueued
			}
			b.eventually("the turn is "+string(want), func() bool { return b.runs(id)[0].Status == want })
			if r := b.runs(id)[0]; b.agent.turns.Load() != 0 || !r.StartedAt.IsZero() || r.NotBefore.IsZero() == hold {
				t.Errorf("%d turns, run %+v", b.agent.turns.Load(), r)
			}
		})
	}
}

// A crash before the result is saved must not lose the time until which to wait.
func TestLimitIsSavedWithUsage(t *testing.T) {
	b := newBench(t)
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, &agent.LimitError{Agent: simulated.Name, RetryAt: until}
	}
	b.engine.Store = failingStore{Store: b.store, fail: func(c project.Change) error {
		if c.Run != nil {
			return errors.New("disk full")
		}
		return nil
	}, update: func(r project.Run) {
		if r.Ended() {
			panic("crash")
		}
	}}
	b.start()
	id := b.create("x")
	b.eventually("the usage is saved", func() bool { r := b.runs(id); return len(r) == 1 && r[0].Duration != nil })
	if r := b.runs(id)[0]; !r.NotBefore.Equal(until) {
		t.Errorf("run %+v, want %v", r, until)
	}
}

func TestPanicWhileStarting(t *testing.T) {
	b := newBench(t)
	b.slots = 1
	var once sync.Once
	b.restart(func(e *Engine) {
		e.Store = failingStore{Store: b.store, update: func(r project.Run) {
			if r.Status == project.RunRunning {
				once.Do(func() { panic("boom") })
			}
		}}
	})
	b.start()
	b.expect(b.create("x"), project.PhasePlanning, project.StateFailed)
	b.expect(b.create("y"), project.PhasePlanning, project.StateWaiting) // with the same slot
}

func TestPastLimit(t *testing.T) {
	b := newBench(t)
	var limits atomic.Int32
	b.agent.hook = func(ctx context.Context, turn agent.Turn, _ simulated.Header, run runFunc) (*agent.Result, error) {
		if limits.Add(1) == 1 {
			return nil, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(-time.Second)}
		}
		return run(ctx, turn)
	}
	b.start()
	b.expect(b.create("x"), project.PhasePlanning, project.StateWaiting)
}

// cancelOnWarn is a log handler that stops the engine when an action has failed,
// which is after the check whether it was interrupted.
type cancelOnWarn struct {
	slog.Handler
	engine *Engine
}

func (c cancelOnWarn) Enabled(context.Context, slog.Level) bool { return true }
func (c cancelOnWarn) WithAttrs([]slog.Attr) slog.Handler       { return c }
func (c cancelOnWarn) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn {
		c.engine.stop()
	}
	return nil
}

// The turn had failed before the server stopped. Its record says why, but the project
// has not used up an attempt.
func TestStopBeforeSaving(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, errors.New("boom")
	}
	b.engine.Log = slog.New(cancelOnWarn{engine: b.engine})
	b.start()
	id := b.create("x")
	b.eventually("the turn has ended", func() bool { r := b.runs(id); return len(r) == 1 && r[0].Ended() })
	if r := b.runs(id)[0]; r.Status != failed || !strings.Contains(r.Error, "boom") {
		t.Errorf("the turn is %s: %q", r.Status, r.Error)
	}
	if n := b.snapshot(id).Project.Attempt; n != 0 {
		t.Errorf("%d attempts", n)
	}
}

func TestStopWhileSaving(t *testing.T) {
	b := newBench(t)
	inner, failing := b.store, make(chan struct{})
	b.engine.storeDelay = time.Minute
	b.engine.Store = failingStore{Store: inner, fail: func(c project.Change) error {
		if c.Round == nil {
			return nil
		}
		select {
		case <-failing:
			return nil
		default:
			close(failing)
			return errors.New("busy")
		}
	}}
	b.start()
	id := b.create("x")
	<-failing
	b.stop()
	b.equal("planning", b.statuses(id, project.RunPlan), []project.RunStatus{interrupted})
	if b.snapshot(id).Round != nil {
		t.Error("the result was published")
	}
}

// The design is committed even if the repo ignores its folder.
func TestIgnoredDesign(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	addFile(t, d, ".gitignore", "/docs/\n")
	id := b.approved(d, "x")
	b.eventually("the design is published", func() bool { return b.snapshot(id).Project.DesignCommit != "" })
	if got := b.git(id, "show", "--format=", "--name-only", b.snapshot(id).Project.DesignCommit); strings.Count(got, "docs/architecture/todo-app/") != 3 {
		t.Errorf("committed files: %s", got)
	}
}

// failingStore fails or slows down writes. Each function is optional.
type failingStore struct {
	store.Store
	fail    func(project.Change) error
	usage   func() error
	update  func(project.Run) // before the write
	updated func(project.Run) // after it
}

func (f failingStore) UpdateRun(ctx context.Context, r project.Run, ev project.Event) error {
	if f.update != nil {
		f.update(r)
	}
	err := f.Store.UpdateRun(ctx, r, ev)
	if f.updated != nil {
		f.updated(r)
	}
	return err
}

func (f failingStore) RecordUsage(ctx context.Context, id string, u project.RunUsage, c project.Conversation) error {
	if f.usage != nil {
		if err := f.usage(); err != nil {
			return err
		}
	}
	return f.Store.RecordUsage(ctx, id, u, c)
}

func (f failingStore) Commit(ctx context.Context, id string, c project.Change) error {
	if f.fail != nil {
		if err := f.fail(c); err != nil {
			return err
		}
	}
	return f.Store.Commit(ctx, id, c)
}

func TestUnsavableResult(t *testing.T) {
	b := newBench(t)
	inner := b.store
	b.engine.Store = failingStore{Store: inner, fail: func(c project.Change) error {
		if c.Round != nil {
			return errors.New("disk full")
		}
		return nil
	}}
	b.start()
	id := b.create("x")
	s := b.expect(id, project.PhasePlanning, project.StateFailed)
	if !strings.Contains(s.Project.Error, "disk full") || b.agent.turns.Load() != 1 {
		t.Errorf("after %d turns: %s", b.agent.turns.Load(), s.Project.Error)
	}
	b.equal("planning", b.statuses(id, project.RunPlan), []project.RunStatus{failed})

	// If not even the failure can be saved, that is tried until it works, without
	// another turn.
	var tries atomic.Int32
	b.restart(func(e *Engine) {
		e.Store = failingStore{Store: inner, fail: func(project.Change) error {
			if tries.Add(1) > 4*storeAttempts {
				return nil
			}
			return errors.New("disk full")
		}}
	})
	b.command(id, project.Retry{})
	b.start()
	b.expect(id, project.PhasePlanning, project.StateFailed)
	b.equal("planning", b.statuses(id, project.RunPlan), []project.RunStatus{failed, failed})
	if n := b.agent.turns.Load(); n != 2 {
		t.Errorf("%d turns", n)
	}
}

func TestImportWithExistingDesign(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	const docs = "docs/architecture/todo-app"
	const overview = docs + "/overview.md"
	addFile(t, d, overview, "existing overview")
	addFile(t, d, docs+"/adr/one.md", "existing decision")
	addFile(t, d, docs+"/data flow.png", "binary\x00diagram")
	addFile(t, d, docs+"/obsolete.md", "deleted later")
	// Model a planner that extends the checkout's overview in its draft.
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		result, err := run(ctx, turn)
		if err != nil || h.Kind != "plan" || h.Round < 2 {
			return result, err
		}
		if !strings.Contains(turn.Prompt, docs) {
			t.Error("planner was not directed to the existing architecture")
		}
		prior, err := os.ReadFile(filepath.Join(turn.WorkDir, overview))
		if err != nil {
			return nil, err
		}
		file := filepath.Join(turn.OutputDir, "overview.md")
		draft, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		return result, os.WriteFile(file, append(append(prior, '\n'), draft...), 0o644)
	}
	b.start()
	id := b.createFrom(d, "first change")
	p := b.untilDesign(id).Project
	if p.DocsDir() != docs || b.git(id, "rev-parse", "HEAD") != p.BaseSHA {
		t.Fatal("import moved or changed the existing design")
	}
	b.stopAndRestart()
	b.command(id, project.Approve{Revision: 1})
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	// Upstream adds a file to the same folder and deletes another.
	addFile(t, d, docs+"/adr/two.md", "upstream decision")
	work := t.TempDir()
	runGit(t, work, "clone", "-q", d.RepoURL, ".")
	runGit(t, work, "rm", "-q", docs+"/obsolete.md")
	runGit(t, work, "-c", "user.name=x", "-c", "user.email=x", "commit", "-q", "-m", "Remove a file")
	runGit(t, work, "push", "-q")
	b.improve(id, project.SyncUpstream)
	b.command(id, project.Continue{Brief: "second change", Revision: 1})
	b.untilDesign(id)
	b.command(id, project.Approve{Revision: 2})
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	if diff := b.git(id, "diff", "--name-only", p.BaseSHA, "HEAD", "--", docs+"/adr/one.md", docs+"/data flow.png"); diff != "" {
		t.Errorf("changed supporting files: %s", diff)
	}
	if files := b.git(id, "ls-files", docs); !strings.Contains(files, docs+"/adr/two.md") || strings.Contains(files, "obsolete.md") {
		t.Errorf("lost upstream's changes: %s", files)
	}
	got := b.git(id, "show", "HEAD:"+overview)
	for _, want := range []string{"existing overview", "first change", "second change"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	b.expectCleanRepo(id)
}

func TestDesignDirectoryAliases(t *testing.T) {
	const docs = "docs/architecture/todo-app"
	root := t.TempDir()
	actual := filepath.Join(root, "docs/architecture/Todo-App")
	if err := cmp.Or(os.MkdirAll(actual, 0o755), os.WriteFile(filepath.Join(actual, "notes.md"), nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(filepath.Join(root, docs))
	if err := roomForDesign(root, docs); errors.Is(err, errNoRoom) != (statErr == nil) {
		t.Fatalf("case alias: %v, stat: %v", err, statErr)
	}
	link := "docs/architecture/linked"
	if err := os.Symlink("Todo-App", filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	if err := roomForDesign(root, link); !errors.Is(err, errNoRoom) {
		t.Fatalf("linked design: %v", err)
	}
}

// A repo in which the design has no place is refused before any agent works on it.
func TestNoRoomForDesign(t *testing.T) {
	for name, want := range map[string]string{
		"docs":                       "docs in the repository is not a folder",
		"docs/architecture":          "docs/architecture in the repository is not a folder",
		"docs/architecture/todo-app": "docs/architecture/todo-app in the repository is not a folder",
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			_, d := remote(t)
			addFile(t, d, name, "mine")
			b.start()
			id := b.createFrom(d, "x")
			s := b.expect(id, project.PhaseSetup, project.StateFailed)
			if !strings.Contains(s.Project.Error, want) || s.Project.Attempt != 1 || b.agent.turns.Load() != 0 {
				t.Errorf("after %d turns and %d attempts: %s", b.agent.turns.Load(), s.Project.Attempt, s.Project.Error)
			}
		})
	}
}

// Stop after approval so a test can change the frozen copy before publication.
func (b *bench) frozenDesign() (string, string) {
	b.Helper()
	b.start()
	id := b.create("x")
	p := b.untilDesign(id).Project
	b.stop()
	b.command(id, project.Approve{Revision: 1})
	b.restart()
	return id, filepath.Join(b.workspace.ProjectDir(p), "design", "approved-001")
}

func TestRenamedDocumentIsNotLeftOut(t *testing.T) {
	b := newBench(t)
	id, dir := b.frozenDesign()
	if err := os.Rename(filepath.Join(dir, "overview.md"), filepath.Join(dir, "Overview.md")); err != nil {
		t.Fatal(err)
	}
	b.start()
	b.eventually("the design is published or refused", func() bool {
		p := b.snapshot(id).Project
		return p.DesignCommit != "" || p.State == project.StateFailed
	})
	// Some disks find it under its old name.
	if sha := b.snapshot(id).Project.DesignCommit; sha != "" && !strings.Contains(b.git(id, "show", "--format=", "--name-only", sha), "/overview.md") {
		t.Error("the document was left out")
	}
}

// What else is in the design folder is not published.
func TestMissingDocumentIsNamed(t *testing.T) {
	b := newBench(t)
	id, dir := b.frozenDesign()
	file := filepath.Join(dir, "overview.md")
	text, err := os.ReadFile(file)
	if err := cmp.Or(err, os.Remove(file), os.WriteFile(filepath.Join(dir, "draft.md"), text, 0o644), os.Symlink("draft.md", filepath.Join(dir, "draft-2.md"))); err != nil {
		t.Fatal(err)
	}
	b.start()
	if s := b.expect(id, project.PhaseBreakdown, project.StateFailed); !strings.Contains(s.Project.Error, "the approved design can't be used") {
		t.Errorf("the error is %s", s.Project.Error)
	}
	if err := os.WriteFile(file, text, 0o644); err != nil {
		t.Fatal(err)
	}
	b.command(id, project.Retry{})
	b.untilTasks(id)
	got := b.git(id, "show", "--format=", "--name-only", b.snapshot(id).Project.DesignCommit)
	if !strings.Contains(got, "/overview.md") || strings.Contains(got, "draft") {
		t.Errorf("committed files: %s", got)
	}
}

func TestSubmoduleInPlaceOfDesign(t *testing.T) {
	for _, dir := range []string{"docs", "docs/architecture", "docs/architecture/todo-app"} {
		t.Run(dir, func(t *testing.T) {
			b := newBench(t)
			src := t.TempDir()
			makeRepo(t, src)
			head := strings.TrimSpace(runGit(t, src, "rev-parse", "HEAD"))
			runGit(t, src, "update-index", "--add", "--cacheinfo", "160000,"+head+","+dir)
			runGit(t, src, "commit", "-qm", "submodule")
			b.start()
			id := b.createFrom(project.Draft{Source: project.SourceGit, Delivery: project.DeliveryLocalBranch, RepoURL: src, BaseBranch: "trunk"}, "x")
			if s := b.expect(id, project.PhaseSetup, project.StateFailed); !strings.Contains(s.Project.Error, dir+" in the repository is a submodule") {
				t.Errorf("%s: %s", dir, s.Project.Error)
			}
		})
	}
}

// A time with a monotonic part would be late after the computer has slept.
func TestHoldFollowsTheClock(t *testing.T) {
	g := newGate(1)
	g.hold(time.Now().Add(time.Hour))
	if g.until != g.until.Round(0) {
		t.Errorf("held until %v", g.until)
	}
}

func TestFinalMessageIsInTheLog(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		r, err := run(ctx, turn)
		if r != nil {
			r.Message = "That was all."
		}
		return r, err
	}
	b.start()
	id := b.create("x")
	s := b.settle(id)
	log, err := b.workspace.OpenLog(s.Project, b.lastRun(id).ID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if text, err := io.ReadAll(log); err != nil || !strings.HasSuffix(string(text), "That was all.\n") {
		t.Errorf("the log is %q, %v", text, err)
	}
}

// Every change must be noticed, also while a worker is exiting.
func TestNoWakeIsLost(t *testing.T) {
	b := newBench(t)
	b.start()
	id := b.create("x")
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	b.agent.hook = func(context.Context, agent.Turn, simulated.Header, runFunc) (*agent.Result, error) {
		return nil, fmt.Errorf("wrapped: %w", errUnavailable) // fails at once
	}
	b.command(id, project.SubmitAnswers{Round: 1})
	for range 100 {
		b.expect(id, project.PhasePlanning, project.StateFailed)
		if err := b.commitCommand(t.Context(), id, project.Retry{}); err != nil {
			t.Fatal(err)
		}
		b.engine.Wake(id)
	}
	b.expect(id, project.PhasePlanning, project.StateFailed)
}

func TestDisabledAgentOnRestart(t *testing.T) {
	b := newBench(t)
	id := b.create("saved project")
	empty, err := agent.NewRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}
	b.engine.Agents = empty
	b.start()
	s := b.expect(id, project.PhaseSetup, project.StateFailed)
	if !strings.Contains(s.Project.Error, simulated.Name) || len(b.runs(id)) > 0 {
		t.Fatalf("ran with a disabled agent: %+v", s.Project)
	}
	b.stopAndRestart()
	b.command(id, project.Retry{})
	b.expect(id, project.PhasePlanning, project.StateWaiting)
}
