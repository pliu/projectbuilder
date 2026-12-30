package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestDeliveryRetryUsesReviewedCommit(t *testing.T) {
	b := newBench(t)
	b.hosting.nextErr = fmt.Errorf("wrapped: %w", hosting.ErrBadToken)
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, s := b.build(d, "[sim:one-task]")
	if s.Project.State != project.StateFailed || s.Project.Phase != project.PhaseDelivery || s.Project.Attempt != 1 {
		t.Fatal(s.Project)
	}
	reviewed := s.Tasks[len(s.Tasks)-1].CommitSHA
	ref, repo := s.Project.WorkBranch, b.repoDir(id)
	if got := runGit(t, dir, "rev-parse", ref); got != reviewed {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(repo, "unreviewed.txt"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "unreviewed.txt")
	runGit(t, repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "local experiment")
	extra := runGit(t, repo, "rev-parse", "HEAD")
	b.command(id, project.Retry{})
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	if runGit(t, repo, "rev-parse", "HEAD") != extra {
		t.Error("local experiment was overwritten")
	}
	if got := runGit(t, dir, "rev-parse", ref); got != reviewed {
		t.Errorf("pushed local experiment %s instead of %s", got, reviewed)
	}
}

// If the server dies after it has updated the repo, the build can't be cancelled any more.
func TestCancelAfterPromotion(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "product" { // the owner begins to work
			if err := os.WriteFile(filepath.Join(filepath.Dir(turn.WorkDir), "repo", "mine.txt"), nil, 0o600); err != nil {
				return nil, err
			}
		}
		return run(ctx, turn)
	}
	id, failed := b.build(scratch, "[sim:one-task]")
	p := failed.Project
	if p.Phase != project.PhaseDelivery || p.State != project.StateFailed || p.AcceptedSHA != p.BaseSHA {
		t.Fatalf("delivered beside the owner's work: %+v", p)
	}
	if err := os.Remove(filepath.Join(b.repoDir(id), "mine.txt")); err != nil {
		t.Fatal(err)
	}
	if err := gitops.Promote(t.Context(), b.repoDir(id), b.workspace.CandidateDir(p), p.WorkBranch, p.BaseSHA, failed.SavedCommit(), p.DocsDir()); err != nil {
		t.Fatal(err)
	}
	if err := b.control().Do(t.Context(), id, project.Cancel{Build: 1}); !errors.Is(err, project.ErrConflict) {
		t.Fatalf("cancelled: %v", err)
	}
	b.command(id, project.Retry{})
	b.completed(b.settle(id), done)
}

func TestStoppedPromotion(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "[sim:one-task]")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := action{Engine: b.engine, snapshot: s}
	if err := a.promote(ctx, s.Accepted().EndSHA, "unknown"); !errors.Is(err, context.Canceled) {
		t.Errorf("%s: got %v", id, err)
	}
}

func TestFinishWithoutPublishing(t *testing.T) {
	b := newBench(t)
	b.hosting.nextErr = hosting.ErrBadToken
	_, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, s := b.build(d, "[sim:one-task]")
	if s.Project.Phase != project.PhaseDelivery || s.Project.State != project.StateFailed {
		t.Fatalf("delivered: %+v", s.Project)
	}
	b.command(id, project.FinishLocal{Build: 1})
	b.completed(b.settle(id), done)
	if got := runGit(t, b.repoDir(id), "rev-parse", "HEAD"); got != b.snapshot(id).Accepted().EndSHA || len(b.hosting.open) != 0 {
		t.Errorf("the repo is at %s, pull requests %v", got, b.hosting.open)
	}
	published := b.improve(id, project.PublishImprovements)
	if len(b.hosting.open) != 1 || published.Project.PRURL == "" {
		t.Errorf("pull requests %v", b.hosting.open)
	}
}
