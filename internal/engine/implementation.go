package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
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
		var files []string
		for _, edit := range done.Corrections {
			if a.snapshot.Revision == nil || !slices.ContainsFunc(a.snapshot.Revision.Documents, func(d project.Document) bool { return d.Path == edit.File }) {
				return fmt.Errorf("%w: %q is not a document of the approved revision", gitops.ErrDesignEdit, edit.File)
			}
			files = append(files, edit.File)
		}
		var err error
		done.CheckpointSHA, err = gitops.Checkpoint(ctx, dir, t.CheckpointSHA, p.DocsDir(), fmt.Sprintf("%s: %s iteration %d", label, t.Stage, t.Iteration), files...)
		if err != nil {
			return err
		}
		for i := range done.Corrections {
			e := &done.Corrections[i]
			e.Text, e.Diff, e.Cumulative, err = gitops.DesignChange(ctx, dir, p.DesignCommit, t.CheckpointSHA, done.CheckpointSHA, p.DocsDir()+"/"+e.File)
			if err != nil {
				return err
			}
		}
		return err
	})
	if errors.Is(err, gitops.ErrDesignEdit) {
		return nil, &roles.OutputError{Problems: []string{err.Error()}}
	}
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
