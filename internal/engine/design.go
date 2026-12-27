package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

// roomForDesign accepts an existing architecture directory, but no links,
// files or submodules in its place or above it.
func roomForDesign(repo, docsDir string) error {
	root, err := os.OpenRoot(repo)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := "."
	// Git looks up the imported paths by exact name, even when the disk
	// resolves another spelling to the same directory.
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return err
	}
	exact := true
	for part := range strings.SplitSeq(docsDir, "/") {
		exact = exact && slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == part })
		dir = path.Join(dir, part)
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: the design goes to %s, but %s in the repository is not a folder", errNoRoom, docsDir, dir)
		}
		// Git has no empty folders, except in place of submodules.
		entries, err = fs.ReadDir(root.FS(), dir)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return fmt.Errorf("%w: the design goes to %s, but %s in the repository is a submodule", errNoRoom, docsDir, dir)
		}
	}
	if !exact {
		return fmt.Errorf("%w: the repository spells %s differently on this disk", errNoRoom, docsDir)
	}
	return nil
}

// replacedDocuments lists the documents that a new design retires if it omits
// them: those of the accepted design, and of the build's own earlier revisions if
// feedback on a batch changed it. A rejected build left none in the repo.
func (a *action) replacedDocuments() (files []string) {
	for _, r := range a.revisions {
		if r.Decision == project.DecisionApproved &&
			(r.Number == a.snapshot.Accepted().Revision || r.Number > a.snapshot.Previous().Revision) {
			files = append(files, paths(r.Documents)...)
		}
	}
	return files
}

// publishDesign commits the approved design as the only change since the start.
func (a *action) publishDesign(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	// Approval and publication can be separated by a pause or shutdown.
	if err := a.finishReset(ctx, p); err != nil {
		return nil, err
	}
	if err := a.requireClean(ctx, p.DesignBase()); err != nil {
		return nil, err
	}
	// This also keeps git from converting the design.
	if err := a.reset(ctx, p, p.DesignBase()); err != nil {
		return nil, err
	}
	var done project.DesignPublished
	err := a.whole(ctx, p, func(ctx context.Context, dir string) (err error) {
		if err := a.Workspace.PublishDesign(p, *a.snapshot.Revision); err != nil {
			return fmt.Errorf("the approved design can't be used: %w", err)
		}
		files := paths(a.snapshot.Revision.Documents)
		imported := p.BaseSHA
		if len(a.snapshot.PreviousBuilds) > 0 {
			imported = a.snapshot.PreviousBuilds[0].StartSHA
		}
		kept, err := gitops.RestoreOtherFiles(ctx, dir, imported, p.DocsDir(), files, a.replacedDocuments())
		if err != nil {
			return err
		}
		files = append(files, kept...)
		if err := gitops.Stage(ctx, dir, p.DocsDir()); err != nil {
			return err
		}
		message := "Add the architecture of " + p.Name
		if a.snapshot.Accepted().Number > 0 {
			message = fmt.Sprintf("Update the architecture of %s for build %d", p.Name, a.snapshot.BuildNumber())
		}
		done.Commit, err = gitops.CommitDesign(ctx, dir, message)
		if err != nil {
			return err
		}
		return gitops.CheckDocuments(ctx, dir, done.Commit, p.DocsDir(), files)
	})
	return done, err
}
