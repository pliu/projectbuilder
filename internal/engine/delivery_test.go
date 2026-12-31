package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestDeliveryRetryUsesReviewedCommit(t *testing.T) {
	b := newBench(t)
	b.hosting.nextErr = fmt.Errorf("wrapped: %w", hosting.ErrBadToken)
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, s := b.build(d, "[sim:one-task]")
	b.completed(s, done)
	b.command(id, project.Operate{Operation: project.PublishWork})
	if s = b.expect(id, project.PhaseCompleted, project.StateFailed); s.Project.Attempt != 1 {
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

// A problem with publishing takes nothing away from the accepted build.
func TestUnpublishedBuildIsKept(t *testing.T) {
	b := newBench(t)
	b.hosting.nextErr = hosting.ErrBadToken
	_, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, s := b.build(d, "[sim:one-task]")
	b.completed(s, done)
	b.command(id, project.Operate{Operation: project.PublishWork})
	b.expect(id, project.PhaseCompleted, project.StateFailed)
	b.command(id, discardBuild) // only the attempt to publish it
	b.completed(b.settle(id), done)
	if got := runGit(t, b.repoDir(id), "rev-parse", "HEAD"); got != b.snapshot(id).Accepted().EndSHA || len(b.hosting.open) != 0 {
		t.Errorf("the repo is at %s, pull requests %v", got, b.hosting.open)
	}
	published := b.operate(id, project.PublishWork)
	if len(b.hosting.open) != 1 || published.Project.PRURL == "" || !strings.Contains(b.hosting.open[0].Body, "1. Storage (done)") {
		t.Errorf("pull requests %v", b.hosting.open)
	}
}
