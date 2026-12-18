package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

// The steps below can be repeated after a crash. Those that work on the code first
// return the repo to a commit that has been saved, so whatever an earlier attempt left
// is undone.

// startTask starts from the last finished task, or the design.
func (a *action) startTask(ctx context.Context) (project.Result, error) {
	base := savedCommit(a.snapshot)
	return project.TaskStarted{BaseSHA: base}, a.reset(ctx, a.snapshot.Project, base)
}

func (a *action) implement(ctx context.Context) (project.Result, error) {
	t := a.task()
	if err := a.reset(ctx, a.snapshot.Project, t.CheckpointSHA); err != nil {
		return nil, err
	}
	if err := a.Workspace.MarkReset(a.snapshot.Project, t.CheckpointSHA); err != nil {
		return nil, err
	}
	result, err := a.turn(ctx)
	done, ok := result.(project.Implemented)
	if err != nil || !ok {
		return result, err
	}
	p := a.snapshot.Project
	err = a.whole(ctx, p, t.CheckpointSHA, func(ctx context.Context, dir string) error {
		if err := restoreDesign(ctx, dir, p, p.DesignCommit); err != nil {
			return err
		}
		var err error
		done.CheckpointSHA, err = gitops.Checkpoint(ctx, dir, fmt.Sprintf("Task %d: %s iteration %d", t.Number, t.Stage, t.Iteration))
		return err
	})
	return done, err
}

func (a *action) review(ctx context.Context) (_ project.Result, err error) {
	p, sha := a.snapshot.Project, a.task().CheckpointSHA
	if err := a.reset(ctx, p, sha); err != nil {
		return nil, err
	}
	if err := a.Workspace.MarkReset(p, sha); err != nil {
		return nil, err
	}
	// Reviewers can't change code, also when they are stopped.
	defer func() { err = errors.Join(err, a.reset(context.WithoutCancel(ctx), p, sha)) }()
	return a.turn(ctx)
}

func (a *action) finalizeTask(ctx context.Context) (project.Result, error) {
	p, t := a.snapshot.Project, a.task()
	if err := a.reset(ctx, p, t.CheckpointSHA); err != nil {
		return nil, err
	}
	var done project.TaskFinalized
	err := a.whole(ctx, p, t.CheckpointSHA, func(ctx context.Context, dir string) (err error) {
		done.Commit, err = gitops.Squash(ctx, dir, t.BaseSHA, fmt.Sprintf("Task %d: %s", t.Number, t.Title))
		return err
	})
	return done, err
}

func (a *action) deliver(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	if p.Delivery != project.DeliveryDryRun && p.Delivery != project.DeliveryPullRequest {
		return project.Delivered{}, nil
	}
	if p.Candidate() {
		return nil, fmt.Errorf("unaccepted improvement cannot be delivered")
	}
	text := roles.DescribePullRequest(a.snapshot)
	sha := savedCommit(a.snapshot)
	if i := p.Improvement; i != nil && len(i.Unpublished) > 0 {
		if i.Stage == "publish" {
			sha = a.snapshot.Accepted().EndSHA
			text.Body = ""
			text.HasDefects = false
		}
		var lines []string
		for _, n := range i.Unpublished {
			for _, c := range i.Cycles {
				if c.Build == n && c.Decision == "accepted" {
					for _, v := range c.Proposals {
						if v.ID == c.Selected {
							lines = append(lines, fmt.Sprintf("- Build %d · %s (%s)", n, markdown.Escape(markdown.OneLine(v.Title)), c.Candidate))
						}
					}
				}
			}
		}
		text.Body = markdown.Shorten("## Accepted improvements\n\n"+strings.Join(lines, "\n")+"\n\n"+text.Body, 60000)
	}
	result := project.Delivered{PRTitle: text.Title, PRBody: text.Body}
	if p.Delivery == project.DeliveryDryRun {
		return result, nil
	}
	repo, ok := a.Hosting.Match(p.RepoURL)
	if !ok {
		return nil, fmt.Errorf("%w: %s can't open a pull request for %s", hosting.ErrRejected, a.Hosting.Name(), p.RepoURL)
	}
	previous := a.snapshot.Previous()
	if p.Improvement != nil {
		if p.PRBody != "" {
			previous = a.snapshot.Build()
		} else {
			for _, b := range slices.Backward(a.snapshot.PreviousBuilds) {
				if b.PRBody != "" {
					previous = b
					break
				}
			}
		}
	}
	pr := hosting.PullRequest{
		Title: text.Title, Body: text.Body, Head: p.WorkBranch, Base: p.BaseBranch, Draft: text.HasDefects,
		PreviousTitle: previous.PRTitle, PreviousBody: previous.PRBody,
	}
	url, err := a.publish(ctx, repo, gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}, sha, pr)
	if err != nil {
		return nil, err
	}
	result.PRURL = url
	return result, nil
}

// publish preflights the destination, exports only the saved commit, and
// reports whether a failure happened after the branch was already updated.
func (a *action) publish(ctx context.Context, repo hosting.Repo, dst gitops.Source, sha string, pr hosting.PullRequest) (string, error) {
	if err := a.Hosting.CheckTarget(ctx, repo, pr.Head, pr.Base); err != nil {
		return "", err
	}
	if err := gitops.Push(ctx, a.repo(), dst, pr.Head, sha); err != nil {
		return "", err
	}
	url, err := a.Hosting.OpenPR(ctx, repo, pr)
	if err != nil {
		return "", fmt.Errorf("branch %s was pushed, but the pull request could not be updated: %w", pr.Head, err)
	}
	return url, nil
}

func (a *action) repo() string { return a.Workspace.RepoDir(a.snapshot.Project) }

// task returns the task that the action is about.
func (a *action) task() project.Task {
	t, _ := a.snapshot.CurrentTask() // Next took the action from it
	return t
}
