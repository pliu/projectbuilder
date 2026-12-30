package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

func (a *action) implement(ctx context.Context) (project.Result, error) {
	t := a.task()
	result, err := a.turn(ctx)
	done, ok := result.(project.Implemented)
	if err != nil || !ok {
		return result, err
	}
	p := a.snapshot.Project
	err = a.whole(ctx, p, func(ctx context.Context, dir string) error {
		label := fmt.Sprintf("Task %d", t.Number)
		if t.IsBuildReview() {
			label = "Review of " + t.Label()
		}
		var err error
		done.CheckpointSHA, err = gitops.Checkpoint(ctx, dir, p.DesignCommit, p.DocsDir(), fmt.Sprintf("%s: %s iteration %d", label, t.Stage, t.Iteration))
		return err
	})
	return done, err
}

func (a *action) review(ctx context.Context) (project.Result, error) {
	if a.task().IsBuildReview() {
		return a.buildReview(ctx, routing.BuildReviewers(a.Agents, a.snapshot.Project.Agents.Reviewer))
	}
	return a.turn(ctx)
}

func (a *action) finalizeTask(ctx context.Context) (project.Result, error) {
	p, t := a.snapshot.Project, a.task()
	if err := a.reset(ctx, p, t.CheckpointSHA); err != nil {
		return nil, err
	}
	var done project.TaskFinalized
	err := a.whole(ctx, p, func(ctx context.Context, dir string) (err error) {
		message := fmt.Sprintf("Task %d: %s", t.Number, t.Title)
		if t.IsBuildReview() {
			message = "Address review findings for " + t.Label()
		}
		done.Commit, err = gitops.Squash(ctx, dir, p.DocsDir(), t.BaseSHA, message)
		return err
	})
	return done, err
}

// task returns the task that the action is about.
func (a *action) task() project.Task {
	t, _ := a.snapshot.CurrentTask() // Next took the action from it
	return t
}
