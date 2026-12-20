package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

// The steps below can be repeated after a crash. Those that work on the code first
// return the repo to a commit that has been saved, so whatever an earlier attempt left
// is undone.

// startTask starts from the last finished task, or the design.
func (a *action) startTask(ctx context.Context) (project.Result, error) {
	base := savedCommit(a.snapshot)
	if a.task().RepairBrief != "" {
		p := a.snapshot.Project
		if err := gitops.CheckContinuation(ctx, a.repo(), p.WorkBranch, base, p.DocsDir()); err != nil {
			return nil, fmt.Errorf("%w: %v", errCheckout, err)
		}
	}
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

func (a *action) repo() string { return a.Workspace.RepoDir(a.snapshot.Project) }

// task returns the task that the action is about.
func (a *action) task() project.Task {
	t, _ := a.snapshot.CurrentTask() // Next took the action from it
	return t
}
