package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

// Every function below can be repeated after a crash. Each first returns the repo
// to a commit that has been saved, so whatever an earlier attempt left is undone.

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
	result, err := a.turn(ctx)
	done, ok := result.(project.Implemented)
	if err != nil || !ok {
		return result, err
	}
	p := a.snapshot.Project
	err = a.whole(ctx, p, t.CheckpointSHA, func(ctx context.Context, dir string) error {
		if err := gitops.KeepExact(ctx, dir, p.DocsDir()); err != nil {
			return err
		}
		if err := gitops.RestorePath(ctx, dir, p.DesignCommit, p.DocsDir()); err != nil {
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
	if err := a.needsReset(p, sha); err != nil {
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
	text := roles.DescribePullRequest(a.snapshot)
	result := project.Delivered{PRTitle: text.Title, PRBody: text.Body}
	if p.Delivery == project.DeliveryDryRun {
		return result, nil
	}
	repo, ok := a.Hosting.Match(p.RepoURL)
	if !ok {
		return nil, fmt.Errorf("%w: %s can't open a pull request for %s", hosting.ErrRejected, a.Hosting.Name(), p.RepoURL)
	}
	if err := gitops.Push(ctx, a.repo(), gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}, p.WorkBranch); err != nil {
		return nil, err
	}
	var err error
	result.PRURL, err = a.Hosting.OpenPR(ctx, repo, hosting.PullRequest{
		Title: text.Title, Body: text.Body, Head: p.WorkBranch, Base: p.BaseBranch, Draft: text.HasDefects,
	})
	return result, err
}

func (a *action) repo() string { return a.Workspace.RepoDir(a.snapshot.Project) }

// task returns the task that the action is about.
func (a *action) task() project.Task {
	t, _ := a.snapshot.CurrentTask() // Next took the action from it
	return t
}
