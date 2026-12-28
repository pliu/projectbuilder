package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

// While a repo has changes that must not last, its project folder has a note that says
// so. An active project is reset before its next turn, but a human
// can stop it first. The note makes sure that the reset is then done as soon as the
// project has stopped, before the human works in the repo, or else at the next start.

// whole makes a change to the repo that would do damage if only a part were done. A
// human can't interrupt it. If it fails, the repo is to be reset.
func (e *Engine) whole(ctx context.Context, p project.Project, change func(ctx context.Context, dir string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.Workspace.MarkReset(p); err != nil {
		return err
	}
	// The caller clears the marker only after accepting this change.
	return change(context.WithoutCancel(ctx), e.Workspace.RepoDir(p))
}

// reset returns the repo to a commit, with the approved design exactly as it is there.
func (e *Engine) reset(ctx context.Context, p project.Project, sha string) error {
	err := e.whole(ctx, p, func(ctx context.Context, dir string) error {
		// ResetTo keeps ignored files, also those that an agent added to the design. It
		// comes last, because some disks take a folder of the user's for the design's if
		// only upper and lower case differ.
		if err := restoreDesign(ctx, dir, p, sha); err != nil {
			return err
		}
		return gitops.ResetTo(ctx, dir, sha)
	})
	if err != nil {
		return err
	}
	return e.Workspace.ClearReset(p)
}

// restoreDesign makes the design exactly what it is in a commit.
func restoreDesign(ctx context.Context, dir string, p project.Project, sha string) error {
	if err := gitops.KeepExact(ctx, dir, p.DocsDir()); err != nil {
		return err
	}
	return gitops.RestorePath(ctx, dir, sha, p.DocsDir())
}

// tidyStored tidies up after the last shutdown or crash.
func (e *Engine) tidyStored(ctx context.Context, id string) {
	r, err := e.Store.Records(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			e.Log.Error("cannot read the project", "project", id, "error", err)
		}
		return
	}
	e.tidy(ctx, r)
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
	e.tryReset(ctx, p)
}

// tryReset finishes a reset. If that fails, a later turn or start tries again.
func (e *Engine) tryReset(ctx context.Context, p project.Project) {
	if err := e.finishReset(ctx, p); err != nil && ctx.Err() == nil {
		e.Log.Error("cannot reset the repo", "project", p.ID, "error", err)
	}
}

// finishReset resets the repo if that is still to be done.
func (e *Engine) finishReset(ctx context.Context, p project.Project) error {
	if p.Phase == project.PhaseCompleted {
		return nil // nothing was left to undo, and the repo may have the human's work
	}
	if pending, err := e.Workspace.PendingReset(p); err != nil || !pending {
		return err
	}
	s, err := e.Store.Snapshot(ctx, p.ID)
	if err != nil {
		return err
	}
	sha := s.SavedCommit()
	if sha == "" {
		return fmt.Errorf("reset pending but the repo has no saved commit")
	}
	return e.reset(ctx, p, sha)
}

// Recheck just before changing a checkout. The owner decision can precede
// the worker by a pause, a restart or a long-running baseline check.
func (a *action) requireClean(ctx context.Context, commit string) error {
	p := a.snapshot.Project
	if err := gitops.CheckContinuation(ctx, a.repo(), p.WorkBranch, commit, p.DocsDir()); err != nil {
		return fmt.Errorf("%w at %s (expected %s): %v", errCheckout, a.repo(), commit, err)
	}
	return nil
}
