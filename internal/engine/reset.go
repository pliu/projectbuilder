package engine

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// While a repo has changes that must not last, its project folder has a note with the
// commit to return to. An active project is reset before its next turn, but a human
// can stop it first. The note makes sure that a reset which failed, or which the
// server didn't live to see, is done at the next start.

// needsReset writes the note.
func (e *Engine) needsReset(p project.Project, sha string) error {
	name := workspace.ResetFile(e.Workspace, p)
	// A new file, since an agent could have put a link where a fixed name points.
	f, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+"-")
	if err != nil {
		return err
	}
	_, err = f.WriteString(sha)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		os.Remove(f.Name())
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
	return os.Remove(workspace.ResetFile(e.Workspace, p))
}

// reset returns the repo to a commit, with the approved design exactly as it is there.
func (e *Engine) reset(ctx context.Context, p project.Project, sha string) error {
	return e.whole(ctx, p, sha, func(ctx context.Context, dir string) error {
		if err := gitops.KeepExact(ctx, dir, p.DocsDir()); err != nil {
			return err
		}
		return gitops.ResetTo(ctx, dir, sha)
	})
}

// finishReset resets the repo if that is still to be done.
func (e *Engine) finishReset(ctx context.Context, p project.Project) error {
	name := workspace.ResetFile(e.Workspace, p)
	root, err := safefile.OpenDir(filepath.Dir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // not set up yet, or removed by a human
	}
	if err != nil {
		return err
	}
	defer root.Close()
	sha, err := safefile.Read(root, filepath.Base(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return e.reset(ctx, p, string(sha))
}
