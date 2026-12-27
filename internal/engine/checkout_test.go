package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/control"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestCancelImplement(t *testing.T) {
	b := newSerialBench(t)
	editing := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "implement" {
			return run(ctx, turn)
		}
		if err := os.WriteFile(filepath.Join(turn.WorkDir, "partial.txt"), []byte("incomplete"), 0o644); err != nil {
			t.Error(err)
		}
		close(editing)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	id := b.approved(scratch, "x")
	<-editing
	b.command(id, project.Cancel{Build: 1})
	b.eventually("turn stops", func() bool { return b.lastRun(id).Ended() })
	b.stopAndRestart()
	b.expectCleanRepo(id)
}

// Model an existing PR on the work branch with a different base. The provider
// detects this before pushing, as covered by hosting.TestTargetPreflightAndRetarget.
func TestTargetConflict(t *testing.T) {
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	b := newSerialBench(t)
	b.hosting.targetErr = hosting.ErrRejected
	b.start()
	id := b.createFrom(d, "x")
	p := b.untilDesign(id).Project
	runGit(t, dir, "branch", p.WorkBranch, p.BaseSHA)
	b.command(id, project.Approve{Revision: p.CurrentRevision})
	b.expect(id, project.PhaseDelivery, project.StateFailed)
	if got := runGit(t, dir, "rev-parse", p.WorkBranch); got != p.BaseSHA {
		t.Errorf("rejected delivery still moved the remote branch from %s to %s", p.BaseSHA, got)
	}
}

// Stop the worker between the decision and publication to exercise the same
// gap as a server restart or a delayed wake after approval.
func TestFollowupPublication(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, first := b.build(d, "first")
	b.completed(first, done, done, done)
	b.command(id, project.Continue{Revision: 1, Brief: "follow-up [sim:never-pass]"})
	s := b.untilDesign(id)
	b.stop()
	b.command(id, project.Approve{Revision: 2})
	draft := filepath.Join(b.workspace.DesignDir(s.Project, 2), "overview.md")
	if err := os.WriteFile(draft, []byte("later edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(b.repo(id), "local.txt")
	if err := os.WriteFile(local, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.restart()
	b.start()
	failed := b.settle(id)
	if failed.Project.State != project.StateFailed || !strings.Contains(failed.Project.Error, "local changes") {
		t.Fatal(failed.Project)
	}
	if data, err := os.ReadFile(local); err != nil || string(data) != "mine" {
		t.Fatalf("lost local edits %q: %v", data, err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	b.command(id, project.Retry{})
	next := b.expect(id, project.PhaseCompleted, project.StateFinished)
	if got := b.git(id, "show", "HEAD:"+s.Project.DocsDir()+"/overview.md"); !strings.Contains(got, "follow-up") || strings.Contains(got, "later edit") {
		t.Fatal(got)
	}
	if len(b.hosting.open) != 1 {
		t.Fatalf("got %d open pull requests", len(b.hosting.open))
	}
	pr := b.hosting.open[0]
	if !pr.Draft || pr.PreviousBody != first.Project.PRBody || pr.Body != next.Project.PRBody || !strings.Contains(pr.Body, "Unresolved defects") {
		t.Fatalf("reused pull request %+v", pr)
	}
}

func TestProtectOwnerEditsOnResumeAndRetry(t *testing.T) {
	b, id := stoppedReview(t, project.Pause{})
	b.restart()
	b.start()
	b.expectCleanRepo(id)
	s := b.snapshot(id)
	tracked := filepath.Join(b.repo(id), "simulated/task-1.md")
	added := filepath.Join(b.repo(id), "owner-notes.txt")
	original, err := os.ReadFile(tracked)
	if err != nil {
		t.Fatal(err)
	}
	service := control.New(control.Deps{Store: b.store, Workspace: b.workspace, Agents: b.engine.Agents, Wake: b.engine.Wake, Interrupt: b.engine.Interrupt})
	write := func(file string, data []byte) {
		t.Helper()
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(tracked, []byte("owner"))
	if err := service.Do(t.Context(), id, project.Resume{}); !errors.Is(err, project.ErrConflict) {
		t.Fatalf("resume: %v", err)
	}
	write(tracked, original)
	// The owner can edit again after the controller checks but before the worker wakes.
	write(added, []byte("owner"))
	b.command(id, project.Resume{})
	failed := b.expect(id, project.PhaseImplementation, project.StateFailed)
	if !strings.Contains(failed.Project.Error, s.SavedCommit()) {
		t.Fatal(failed.Project.Error)
	}
	if err := service.Do(t.Context(), id, project.Retry{Guidance: ""}); !errors.Is(err, project.ErrConflict) {
		t.Fatalf("retry: %v", err)
	}
	if data, err := os.ReadFile(added); err != nil || string(data) != "owner" {
		t.Fatalf("lost edits %q %v", data, err)
	}
	if err := os.Remove(added); err != nil {
		t.Fatal(err)
	}
	if err := service.Do(t.Context(), id, project.Retry{Guidance: ""}); err != nil {
		t.Fatal(err)
	}
	b.completed(b.settle(id), done, done, done)
}
