package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

// While the candidate has changes that must not last, its project folder has a note that
// says so. The next work there begins with a reset, but the project can stop first. The note
// makes sure that the reset is then done as soon as it has stopped, or else at the next start.

// whole makes a change to the candidate that would do damage if only a part were done. A
// human can't interrupt it. If it fails, the candidate is to be reset.
func (e *Engine) whole(ctx context.Context, p project.Project, change func(ctx context.Context, dir string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.Workspace.MarkReset(p); err != nil {
		return err
	}
	// The caller clears the marker only after accepting this change.
	return change(context.WithoutCancel(ctx), e.Workspace.CandidateDir(p))
}

// reset returns the candidate to a commit.
func (e *Engine) reset(ctx context.Context, p project.Project, sha string) error {
	if err := e.beginReset(ctx, p, sha); err != nil {
		return err
	}
	return e.Workspace.ClearReset(p)
}

// resetAll is like reset, but removes ignored files too. It is for work that goes on after the
// owner has had the candidate to try. What they left there must not get into a commit if a
// change to the ignore rules reveals it.
func (e *Engine) resetAll(ctx context.Context, p project.Project, sha string) error {
	err := e.whole(ctx, p, func(ctx context.Context, dir string) error {
		return gitops.ResetAll(ctx, dir, sha, p.DocsDir())
	})
	if err != nil {
		return err
	}
	return e.Workspace.ClearReset(p)
}

// beginReset returns the candidate to a commit for changes that must not last yet.
func (e *Engine) beginReset(ctx context.Context, p project.Project, sha string) error {
	return e.whole(ctx, p, func(ctx context.Context, dir string) error {
		return gitops.ResetTo(ctx, dir, sha, p.DocsDir())
	})
}

// tidy removes what the turns of a project that has stopped left unfinished, unless a
// suspended turn is to continue with it. A failure can also leave one, if the agent did not
// start again or another reviewer failed.
func (e *Engine) tidy(ctx context.Context, r project.Records) {
	p := r.Project
	canContinue := p.State == project.StatePaused || p.State == project.StateActive || p.State == project.StateFailed
	if canContinue && len(r.Suspended()) > 0 {
		return
	}
	if err := e.Workspace.DropTurnDirs(p); err != nil {
		e.Log.Error("cannot remove the checkouts of stopped turns", "project", p.ID, "error", err)
	}
	pending, err := e.Workspace.PendingReset(p)
	if err == nil && pending {
		err = e.reset(ctx, p, r.Snapshot().SavedCommit())
	}
	if err != nil && ctx.Err() == nil {
		e.Log.Error("cannot reset the candidate", "project", p.ID, "error", err)
	}
}

// requireClean checks the owner's repo again just before using it. Their decision can precede
// the worker by a pause, a restart or a long-running baseline check.
func (a *action) requireClean(ctx context.Context, commit string) error {
	p := a.snapshot.Project
	dir := a.Workspace.RepoDir(p)
	if err := gitops.CheckContinuation(ctx, dir, p.WorkBranch, commit); err != nil {
		if ctx.Err() != nil {
			return ctx.Err() // the check was only stopped
		}
		return fmt.Errorf("%w at %s (expected %s): %v", errCheckout, dir, commit, err)
	}
	return nil
}
