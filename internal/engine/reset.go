package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// While a repo has changes that must not last, its project folder has a note that says
// so. An active project is reset before its next turn, but a human
// can stop it first. The note makes sure that the reset is then done as soon as the
// project has stopped, before the human works in the repo, or else at the next start.

// needsReset writes the note.
func (e *Engine) needsReset(p project.Project, sha string) error {
	dir, name := filepath.Split(workspace.ResetFile(e.Workspace, p))
	root, err := safefile.OpenDir(filepath.Clean(dir))
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(name); err == nil && info.IsDir() {
		return nil // an agent's, but it says the same
	}
	// A new file, since an agent could have put a link where a fixed name points.
	tmp := name + "-" + project.NewID()
	if err = safefile.Create(root, tmp, []byte(sha)); err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

// whole makes a change to the repo that would do damage if only a part were done. A
// human can't interrupt it. If it fails, the repo is to be reset to the commit.
func (e *Engine) whole(ctx context.Context, p project.Project, sha string, change func(ctx context.Context, dir string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.needsReset(p, sha); err != nil {
		return err
	}
	if err := change(context.WithoutCancel(ctx), e.Workspace.RepoDir(p)); err != nil {
		return err
	}
	note := workspace.ResetFile(e.Workspace, p)
	if info, err := os.Lstat(note); err == nil && info.IsDir() {
		return os.Rename(note, note+"-"+project.NewID()) // it may not be removable
	}
	return os.Remove(note)
}

// reset returns the repo to a commit, with the approved design exactly as it is there.
func (e *Engine) reset(ctx context.Context, p project.Project, sha string) error {
	return e.whole(ctx, p, sha, func(ctx context.Context, dir string) error {
		// ResetTo keeps ignored files, also those that an agent added to the design. It
		// comes last, because some disks take a folder of the user's for the design's if
		// only upper and lower case differ.
		if err := restoreDesign(ctx, dir, p, sha); err != nil {
			return err
		}
		return gitops.ResetTo(ctx, dir, sha)
	})
}

// restoreDesign makes the design exactly what it is in a commit.
func restoreDesign(ctx context.Context, dir string, p project.Project, sha string) error {
	if err := gitops.KeepExact(ctx, dir, p.DocsDir()); err != nil {
		return err
	}
	return gitops.RestorePath(ctx, dir, sha, p.DocsDir())
}

// savedCommit returns the commit that the project's next work starts from.
func savedCommit(s project.Snapshot) string {
	sha := cmp.Or(s.Project.DesignCommit, s.Project.BaseSHA)
	for _, t := range s.BuildTasks() {
		if !t.Finished() {
			return cmp.Or(t.CheckpointSHA, sha)
		}
		sha = t.CommitSHA
	}
	return sha
}

// tryReset finishes a reset. If that fails, a later turn or start tries again.
func (e *Engine) tryReset(ctx context.Context, p project.Project) {
	if err := e.finishReset(ctx, p); err != nil && ctx.Err() == nil {
		e.Log.Error("cannot reset the repo", "project", p.ID, "error", err)
	}
}

// finishReset resets the repo if that is still to be done. The commit comes from the
// stored state, because an agent could have changed the note.
func (e *Engine) finishReset(ctx context.Context, p project.Project) error {
	if p.Phase == project.PhaseCompleted {
		return nil // nothing was left to undo, and the repo may have the human's work
	}
	note := workspace.ResetFile(e.Workspace, p)
	if _, err := os.Lstat(note); errors.Is(err, fs.ErrNotExist) {
		return nil // nothing to undo, or no project folder
	} else if err != nil {
		return err
	}
	s, err := e.Store.Snapshot(ctx, p.ID)
	if err != nil {
		return err
	}
	sha := savedCommit(s)
	if sha == "" {
		return fmt.Errorf("%s exists, but the repo has no saved commit", note)
	}
	return e.reset(ctx, p, sha)
}
