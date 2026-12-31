package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/codex"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// untilFirstTask waits for the first task's commit and stops the engine.
func (b *bench) untilFirstTask(id string) project.Task {
	b.Helper()
	b.eventually("the first task is finished", func() bool {
		tasks := b.snapshot(id).Tasks
		return len(tasks) > 0 && tasks[0].Finished()
	})
	b.stop()
	return b.snapshot(id).Tasks[0]
}

// An agent that can't start leaves the work that it was to continue.
func TestUnavailableAgentKeepsWork(t *testing.T) {
	for _, kind := range []string{"plan", "implement", "review"} {
		for _, restart := range []bool{false, true} {
			t.Run(kind+map[bool]string{false: "/pause", true: "/restart"}[restart], func(t *testing.T) {
				b := newBench(t)
				working := make(chan struct{})
				calls := 0
				var file string
				b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
					if h.Kind != kind || h.BuildReview || calls == 2 {
						return run(ctx, turn)
					}
					if calls++; calls == 1 {
						file = filepath.Join(turn.WorkDir, "partial.txt")
						err := errors.Join(turn.OnSession("session"), os.WriteFile(file, nil, 0o600))
						close(working)
						<-ctx.Done()
						return &agent.Result{SessionID: "session"}, errors.Join(err, ctx.Err())
					}
					if _, err := os.Stat(file); err != nil || turn.SessionID != "session" || !strings.HasSuffix(turn.Prompt, "Continue.") {
						t.Errorf("did not continue in session %q: %v", turn.SessionID, err)
					}
					return run(ctx, turn)
				}
				b.start()
				id := b.create("Log in again")
				if kind != "plan" {
					b.untilDesign(id)
					b.command(id, project.Approve{Revision: 1})
				}
				<-working
				if restart {
					b.stop()
					b.agent.unavailable.Store(true)
					b.restart()
					b.start()
				} else {
					b.command(id, project.Pause{})
					b.settle(id)
					b.agent.unavailable.Store(true) // since the last check
					b.command(id, project.Resume{})
				}
				if s := b.settle(id).Project; s.State != project.StateFailed || !strings.Contains(s.Error, "logged in") {
					t.Fatalf("the project is %s: %s", s.State, s.Error)
				}
				b.stopAndRestart() // must not tidy it up either
				if _, err := os.Stat(file); err != nil {
					t.Error("the work is gone")
				}
				if p, err := b.control().Project(t.Context(), id); err != nil || p.Stopping {
					t.Errorf("a reset is announced: %v", err)
				}
				b.agent.unavailable.Store(false)
				b.command(id, project.Retry{})
				if kind == "plan" {
					b.untilDesign(id)
				} else {
					b.untilFirstTask(id)
				}
				if calls != 2 {
					t.Errorf("got %d calls", calls)
				}
			})
		}
	}
}

// pausingStore pauses the project just before the outcome of a turn is saved.
type pausingStore struct {
	store.Store
	pause func()
	armed *atomic.Bool
}

func (s pausingStore) Commit(ctx context.Context, id string, c project.Change) error {
	if s.armed.CompareAndSwap(true, false) {
		s.pause()
	}
	return s.Store.Commit(ctx, id, c)
}

// If a pause arrives when the agent has finished, its work is kept as well.
func TestPauseBeforeResultIsSaved(t *testing.T) {
	for _, kind := range []string{"plan", "breakdown", "implement", "review", "evaluate"} {
		t.Run(kind, func(t *testing.T) {
			b := newBench(t)
			var id string
			var armed atomic.Bool
			b.engine.Store = pausingStore{b.store, func() {
				if err := b.commitCommand(t.Context(), id, project.Pause{}); err != nil {
					t.Error(err)
				}
			}, &armed}
			calls := 0
			var file string
			b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
				if h.Kind != kind || h.BuildReview || calls == 2 {
					return run(ctx, turn)
				}
				if calls++; calls == 1 {
					file = filepath.Join(turn.WorkDir, "finished.txt")
					if err := os.WriteFile(file, nil, 0o600); err != nil {
						return nil, err
					}
					r, err := run(ctx, turn)
					armed.Store(true)
					return r, err
				}
				if _, err := os.Stat(file); err != nil || turn.SessionID == "" || !strings.HasSuffix(turn.Prompt, "Continue.") {
					t.Errorf("did not continue in session %q: %v", turn.SessionID, err)
				}
				// The planner's session knew nothing about this turn when it started.
				_, sent, inherited := strings.Cut(turn.Prompt, "read them in `")
				if inherited != (kind == "breakdown") {
					t.Errorf("prompt %q", turn.Prompt)
				}
				if name, _, _ := strings.Cut(sent, "`"); inherited {
					if data, err := os.ReadFile(name); err != nil || !strings.Contains(string(data), turn.OutputDir) {
						t.Errorf("no instructions in %s: %v", name, err)
					}
				}
				return run(ctx, turn)
			}
			b.start()
			id = b.create("Pause late" + map[bool]string{true: " [sim:one-task]"}[kind == "evaluate"])
			if kind != "plan" {
				b.untilDesign(id)
				b.command(id, project.Approve{Revision: 1})
			}
			if s := b.settle(id).Project.State; s != project.StatePaused {
				t.Fatalf("the project is %s", s)
			}
			if _, err := os.Stat(file); err != nil {
				t.Error("the finished work is gone")
			}
			b.command(id, project.Resume{})
			switch kind {
			case "plan":
				b.untilDesign(id)
			case "breakdown":
				b.untilTasks(id)
			case "evaluate":
				b.expect(id, project.PhaseCompleted, project.StateFinished)
			default:
				task := b.untilFirstTask(id)
				files := b.git(id, "show", "--name-only", "--format=", task.CommitSHA)
				if strings.Contains(files, "finished.txt") != (kind == "implement") {
					t.Errorf("the task changed %s", files)
				}
			}
			if calls != 2 {
				t.Errorf("got %d calls", calls)
			}
		})
	}
}

// A turn that has failed stays failed if a pause arrives, so that the agent is told why.
func TestPauseBeforeFailureIsSaved(t *testing.T) {
	for _, build := range []bool{false, true} {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("build review %t, late %t", build, late), func(t *testing.T) {
				if build && late {
					t.Skip("the reviewer's failure is saved already")
				}
				b := newBench(t)
				var id string
				var armed atomic.Bool
				if late {
					b.engine.Store = pausingStore{b.store, func() {
						if err := b.commitCommand(t.Context(), id, project.Pause{}); err != nil {
							t.Error(err)
						}
					}, &armed}
				} else {
					b.engine.Store = failingStore{Store: b.store, usage: func() error {
						if armed.CompareAndSwap(true, false) {
							b.command(id, project.Pause{})
						}
						return nil
					}}
				}
				calls := 0
				b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
					if build != h.BuildReview || !build && (h.Kind != "implement" || h.Task != 1) || calls == 2 {
						return run(ctx, turn)
					}
					if calls++; calls == 1 {
						armed.Store(true)
						return &agent.Result{SessionID: "session"}, os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(`{"kind":"nonsense"}`), 0o600)
					}
					if !strings.Contains(turn.Prompt, "What was wrong with the last output") {
						t.Errorf("the agent is not told what was wrong: %s", turn.Prompt)
					}
					return run(ctx, turn)
				}
				id = b.approved(scratch, "Fail late [sim:one-task]")
				b.expect(id, project.PhaseImplementation, project.StatePaused)
				if r := b.lastRun(id); r.Status != failed || r.Error == "" {
					t.Errorf("the turn is %s: %q", r.Status, r.Error)
				}
				b.expectClean(id)
				b.command(id, project.Resume{})
				if build {
					b.completed(b.settle(id), done)
				} else {
					b.untilFirstTask(id)
				}
				if calls != 2 {
					t.Errorf("got %d calls", calls)
				}
			})
		}
	}
}

// A pause during the check of the login doesn't hide why the agent failed.
func TestPauseWhileCheckingLogin(t *testing.T) {
	b := newBench(t)
	var id string
	var armed atomic.Bool
	b.agent.checking = func() {
		if armed.CompareAndSwap(true, false) {
			b.command(id, project.Pause{})
		}
	}
	calls := 0
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if calls++; calls == 1 {
			armed.Store(true)
			return &agent.Result{SessionID: "session"}, errors.New("crashed")
		}
		return run(ctx, turn)
	}
	id = b.create("Crash")
	b.start()
	b.expect(id, project.PhasePlanning, project.StatePaused)
	if r := b.lastRun(id); r.Status != failed || r.Error != "crashed" {
		t.Errorf("the turn is %s: %q", r.Status, r.Error)
	}
}

// The implementer may commit its own work and switch to another branch. The work is kept,
// unless the project's branch was reset or moved to something else.
func TestOwnCommitsAreKept(t *testing.T) {
	for name, kept := range map[string]bool{"ahead": true, "elsewhere": false, "other branch": true, "renamed branch": true, "detached": true} {
		t.Run(name, func(t *testing.T) {
			var b *bench
			calls := 0
			b, id := interruptedImplementer(t, func(call int, turn agent.Turn) {
				calls = call
				_, err := os.Stat(filepath.Join(turn.WorkDir, "partial.txt"))
				if (err == nil) != kept || strings.HasSuffix(turn.Prompt, interruption) != kept {
					t.Errorf("kept %v: %v, prompt %s", kept, err, turn.Prompt)
				}
			})
			b.command(id, project.Pause{})
			b.settle(id)
			commit := []string{"-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "mine"}
			switch name {
			case "elsewhere":
				b.git(id, "reset", "-q", "--soft", "HEAD~1")
			case "other branch":
				b.git(id, "switch", "-q", "-c", "feature")
			case "renamed branch":
				b.git(id, "branch", "-m", "feature")
			case "detached":
				b.git(id, "switch", "-q", "--detach")
			}
			b.git(id, "add", "partial.txt")
			b.git(id, commit...)
			if err := b.commitCommand(t.Context(), id, project.Resume{}); err != nil {
				t.Fatal(err)
			}
			b.engine.Wake(id)
			task := b.untilFirstTask(id)
			if calls != 2 || strings.Contains(b.git(id, "show", "--name-only", "--format=", task.CommitSHA), "partial.txt") != kept {
				t.Errorf("after %d calls, the commit is wrong", calls)
			}
			if got := b.git(id, "rev-parse", task.CommitSHA+"~1"); got != task.BaseSHA {
				t.Errorf("the task starts from %s, want %s", got, task.BaseSHA)
			}
		})
	}
}

// A failed reviewer is not hidden behind another one's usage limit.
func TestFailureBesideHeldReviewer(t *testing.T) {
	b, programs := reviewBench(t)
	var limits, crashes atomic.Int32
	programs[agy.Name].hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if !h.BuildReview || h.Stage != "correctness" {
			return run(ctx, turn)
		}
		file := filepath.Join(turn.WorkDir, "partial.txt")
		if limits.Add(1) == 1 {
			return &agent.Result{SessionID: "held"}, errors.Join(os.WriteFile(file, nil, 0o600), &agent.LimitError{Agent: agy.Name, RetryAt: time.Now().Add(time.Hour)})
		}
		if _, err := os.Stat(file); err != nil || turn.SessionID != "held" || !strings.HasSuffix(turn.Prompt, "Continue.") {
			t.Errorf("did not continue in session %q: %v", turn.SessionID, err)
		}
		return run(ctx, turn)
	}
	programs[codex.Name].hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.BuildReview && h.Kind == "review" && crashes.Add(1) <= project.MaxAttempts {
			return nil, errors.New("crashed")
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "Fail beside a limit [sim:one-task]")
	if s.Project.State != project.StateFailed || !strings.Contains(s.Project.Error, "codex review: crashed") || strings.Contains(s.Project.Error, errAbandoned.Error()) {
		t.Fatalf("the project is %s: %s", s.Project.State, s.Project.Error)
	}
	if err := b.engine.LiftHold(t.Context(), agy.Name); err != nil {
		t.Fatal(err)
	}
	b.command(id, project.Retry{})
	b.completed(b.settle(id), done)
	if limits.Load() != 2 {
		t.Errorf("agy ran %d times", limits.Load())
	}
}

// A pause that arrives while a timed-out agent shuts down doesn't hide the timeout.
func TestPauseAfterTimeout(t *testing.T) {
	b := newBench(t, func(e *Engine) { e.AgentTimeout = 20 * time.Millisecond })
	timedOut, paused := make(chan struct{}), make(chan struct{})
	b.agent.hook = func(ctx context.Context, _ agent.Turn, _ simulated.Header, _ runFunc) (*agent.Result, error) {
		<-ctx.Done()
		close(timedOut)
		<-paused
		return &agent.Result{SessionID: "session"}, ctx.Err()
	}
	b.start()
	id := b.create("x")
	<-timedOut
	b.command(id, project.Pause{})
	close(paused)
	b.eventually("the worker ends", func() bool { return !b.engine.Busy(id) })
	if r := b.lastRun(id); r.Status != failed || !strings.Contains(r.Error, "did not finish within") {
		t.Errorf("the turn is %s: %q", r.Status, r.Error)
	}
}

// A planner that names a branch in its disposable checkout can still continue there.
func TestPlannerOnOwnBranchContinues(t *testing.T) {
	b := newBench(t)
	working := make(chan struct{})
	calls := 0
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		file := filepath.Join(turn.WorkDir, "partial.txt")
		if calls++; calls == 1 {
			runGit(t, turn.WorkDir, "switch", "-q", "-c", "testing")
			err := errors.Join(turn.OnSession("session"), os.WriteFile(file, nil, 0o600))
			close(working)
			<-ctx.Done()
			return &agent.Result{SessionID: "session"}, errors.Join(err, ctx.Err())
		}
		if calls == 2 {
			if _, err := os.Stat(file); err != nil {
				t.Errorf("lost unfinished work: %v", err)
			}
		}
		return run(ctx, turn)
	}
	b.start()
	id := b.create("x")
	<-working
	b.command(id, project.Pause{})
	b.eventually("paused", func() bool { return !b.engine.Busy(id) })
	b.command(id, project.Resume{})
	b.untilDesign(id)
}

// stoppingStore stops the work right after the project has been read.
type stoppingStore struct {
	store.Store
	stop func()
}

func (s stoppingStore) Records(ctx context.Context, id string) (project.Records, error) {
	defer s.stop()
	return s.Store.Records(ctx, id)
}

// A second pause can arrive before a stopped turn has gone on.
func TestSecondPauseKeepsWork(t *testing.T) {
	for _, kind := range []string{"plan", "implement"} {
		t.Run(kind, func(t *testing.T) {
			b := newBench(t)
			working := make(chan string, 1)
			b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
				if h.Kind != kind {
					return run(ctx, turn)
				}
				file := filepath.Join(turn.WorkDir, "partial.txt")
				err := os.WriteFile(file, nil, 0o600)
				if err == nil {
					_, err = run(ctx, turn)
				}
				working <- file
				<-ctx.Done()
				return &agent.Result{SessionID: "s"}, errors.Join(err, ctx.Err())
			}
			b.start()
			id := b.create("Pause twice")
			if kind != "plan" {
				b.untilDesign(id)
				b.command(id, project.Approve{Revision: 1})
			}
			file := <-working
			b.command(id, project.Pause{})
			b.settle(id)
			b.stop()
			if err := b.commitCommand(t.Context(), id, project.Resume{}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			b.restart(func(e *Engine) { e.Store = stoppingStore{e.Store, cancel} })
			b.engine.step(ctx, id)
			if _, err := os.Stat(file); err != nil {
				t.Errorf("the work is gone: %v", err)
			}
		})
	}
}

// A pause that stops a check says nothing about the repo, and one that comes before the
// promotion prevents it.
func TestStoppedWorkOnTheRepo(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := action{Engine: &Engine{Deps: Deps{Workspace: workspace.NewDisk(t.TempDir())}}}
	for name, err := range map[string]error{"check": a.requireClean(ctx, "commit"), "promotion": a.promote(ctx, "base", "commit")} {
		if !errors.Is(err, context.Canceled) || errors.Is(err, errCheckout) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A pause can arrive when setup has made the repo but not saved that. The owner may begin to
// work there before they resume.
func TestPauseBeforeSetupIsSaved(t *testing.T) {
	for _, source := range []string{"scratch", "import"} {
		t.Run(source, func(t *testing.T) {
			b := newBench(t)
			d := scratch
			if source == "import" {
				_, d = remote(t)
			}
			id := b.createFrom(d, "x")
			var armed atomic.Bool
			armed.Store(true)
			b.engine.Store = pausingStore{b.store, func() {
				if err := b.commitCommand(t.Context(), id, project.Pause{}); err != nil {
					t.Error(err)
				}
			}, &armed}
			b.start()
			if p := b.expect(id, project.PhaseSetup, project.StatePaused).Project; p.BaseSHA != "" {
				t.Fatal("setup was saved")
			}
			mine := filepath.Join(b.repoDir(id), "mine.txt")
			if err := os.WriteFile(mine, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			b.command(id, project.Resume{})
			if p := b.untilDesign(id).Project; p.BaseSHA != runGit(t, b.repoDir(id), "rev-parse", "HEAD") {
				t.Errorf("the project starts from %q", p.BaseSHA)
			}
			if _, err := os.Stat(mine); err != nil {
				t.Errorf("the owner's file: %v", err)
			}
		})
	}
}
