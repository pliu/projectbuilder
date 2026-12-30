package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestDeliveryRetryUsesReviewedCommit(t *testing.T) {
	b := newBench(t)
	b.hosting.nextErr = fmt.Errorf("wrapped: %w", hosting.ErrBadToken)
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, s := b.build(d, "x")
	if s.Project.State != project.StateFailed || s.Project.Phase != project.PhaseDelivery || s.Project.Attempt != 1 {
		t.Fatal(s.Project)
	}
	reviewed := s.Tasks[len(s.Tasks)-1].CommitSHA
	ref, repo := s.Project.WorkBranch, b.accepted(id)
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
