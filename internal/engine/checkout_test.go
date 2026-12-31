package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestCancelImplement(t *testing.T) {
	b := newBench(t)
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
	b.command(id, discardBuild)
	b.eventually("turn stops", func() bool { return b.lastRun(id).Ended() })
	b.stopAndRestart()
	if got := runGit(t, b.repoDir(id), "status", "--porcelain"); got != "" {
		t.Errorf("the owner's copy has %s", got)
	}
	b.agent.hook = nil
	b.command(id, ownWork("Start over [sim:one-task]"))
	b.untilDesign(id)
	b.command(id, project.Approve{Revision: 2})
	b.completed(b.settle(id), project.TaskImplementing, project.TaskPending, project.TaskPending, done)
	b.expectClean(id)
	b.expectNowhere(id, "partial.txt")
}

// Model an existing PR on the work branch with a different base. The provider
// detects this before pushing, as covered by hosting.TestTargetPreflightAndRetarget.
func TestTargetConflict(t *testing.T) {
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	b := newBench(t)
	b.hosting.targetErr = hosting.ErrRejected
	b.start()
	id := b.createFrom(d, "[sim:one-task]")
	p := b.untilDesign(id).Project
	runGit(t, dir, "branch", p.WorkBranch, p.BaseSHA)
	b.command(id, project.Approve{Revision: p.CurrentRevision})
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	b.command(id, project.Operate{Operation: project.PublishWork})
	b.expect(id, project.PhaseCompleted, project.StateFailed)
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
	id, first := b.build(d, "first [sim:one-task]")
	b.completed(first, done)
	first = b.operate(id, project.PublishWork)
	b.command(id, ownWork("follow-up [sim:never-pass]"))
	s := b.untilDesign(id)
	b.stop()
	b.command(id, project.Approve{Revision: 2})
	draft := filepath.Join(b.workspace.DesignDir(s.Project, 2), "overview.md")
	if err := os.WriteFile(draft, []byte("later edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(b.savedDir(id), "local.txt")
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
	b.expect(id, project.PhaseImplementation, project.StateWaiting) // the final check failed
	b.operate(id, project.AcceptBatch)
	next := b.operate(id, project.PublishWork)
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

// The owner may try out a build that waits for them. What that leaves in the candidate is
// not kept, and blocks nothing.
func TestStrayFilesInCandidate(t *testing.T) {
	stray := func(b *bench, id string) {
		dir := b.workspace.CandidateDir(b.snapshot(id).Project)
		if err := errors.Join(os.WriteFile(filepath.Join(dir, "stray.txt"), []byte("x"), 0o600), os.WriteFile(filepath.Join(dir, "simulated/task-1.md"), []byte("x"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(b *bench, id string) {
		s := b.expect(id, project.PhaseCompleted, project.StateFinished)
		if got := b.git(id, "log", "--format=", "--name-only", s.Project.BaseSHA+"..HEAD", "--", "stray.txt"); got != "" {
			t.Error("the build took it over")
		}
		if got := b.git(id, "show", "HEAD:simulated/task-1.md"); got == "x" {
			t.Error("the build took over the edit")
		}
	}
	t.Run("resume", func(t *testing.T) {
		b, id := stoppedReview(t, project.Pause{})
		b.restart()
		b.start()
		stray(b, id)
		b.command(id, project.Resume{})
		check(b, id)
	})
	t.Run("request changes", func(t *testing.T) {
		b := newBench(t)
		id, _ := b.build(scratch, "[sim:one-task] [sim:inconclusive]")
		stray(b, id)
		b.command(id, project.Operate{Operation: project.RequestBatchChanges, Text: "Sort them"})
		b.expect(id, project.PhaseImplementation, project.StateWaiting)
		b.operate(id, project.AcceptBatch)
		check(b, id)
	})
}
