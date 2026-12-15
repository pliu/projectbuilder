package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func TestCancelImplement(t *testing.T) {
	b := newSerialBench(t)
	editing := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h roles.Header, run runFunc) (*agent.Result, error) {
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
// detects this before pushing, as covered by hosting.TestAuditBase.
func TestTargetConflict(t *testing.T) {
	dir, d := remote(t)
	d.GitHub, d.DeliverSimulated = true, true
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
	d.GitHub, d.DeliverSimulated = true, true
	id, first := b.build(d, "first")
	b.completed(first, done, done, done)
	b.command(id, project.Continue{Revision: 1, Brief: "follow-up [sim:never-pass]"})
	s := b.untilDesign(id)
	b.stop()
	b.command(id, project.Approve{Revision: 2})
	draft := filepath.Join(workspace.DesignDir(b.workspace, s.Project, 2), "overview.md")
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
