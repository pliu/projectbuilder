package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"time"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

// action is one action that is being performed.
type action struct {
	*Engine
	project.Action
	log      *slog.Logger
	snapshot project.Snapshot
	run      *project.Run // the agent's turn, once it has been recorded
}

// perform carries out the action.
func (a *action) perform(ctx context.Context) (result project.Result) {
	defer func() {
		if r := recover(); r != nil {
			result = project.Failed{Kind: project.FailureFatal, Message: a.panicked(r).Error()}
		}
	}()
	var err error
	switch a.Kind {
	case project.PrepareRepo:
		result, err = a.prepareRepo(ctx)
	case project.PublishDesign:
		result, err = a.publishDesign(ctx)
	case project.RunPlanner, project.DoBreakdown:
		result, err = a.turn(ctx)
	case project.StartTask:
		result, err = a.startTask(ctx)
	case project.DoImplement:
		result, err = a.implement(ctx)
	case project.DoReview:
		result, err = a.review(ctx)
	case project.FinalizeTask:
		result, err = a.finalizeTask(ctx)
	case project.StartDelivery:
		result = project.DeliveryStarted{}
	case project.Deliver:
		result, err = a.deliver(ctx)
	}
	if err != nil {
		return project.Failed{Kind: failureKind(err), Message: err.Error()}
	}
	return result
}

var (
	errUnavailable = errors.New("is not available")
	errInternal    = errors.New("internal error")
	errNotSaved    = errors.New("the turn's usage could not be saved")
	errNoRoom      = errors.New("the design can't be added")
)

func (a *action) panicked(value any) error {
	a.log.Error("panic", "panic", value, "stack", string(debug.Stack()))
	return fmt.Errorf("%w: %v", errInternal, value)
}

// permanent lists errors that repeating an action can't fix.
var permanent = []error{
	gitops.ErrInvalidSource, gitops.ErrAccess, gitops.ErrNotFound, gitops.ErrEmpty, gitops.ErrRejected,
	hosting.ErrNoToken, hosting.ErrBadToken, hosting.ErrNotFound, hosting.ErrReadOnly, hosting.ErrRejected,
	errUnavailable, errInternal, errNotSaved, errNoRoom,
}

func failureKind(err error) project.FailureKind {
	if slices.ContainsFunc(permanent, func(p error) bool { return errors.Is(err, p) }) {
		return project.FailureFatal
	}
	return project.FailureRetryable
}

// save writes the outcome of the action. When the context ends, it finishes a
// write but does not start one.
func (a *action) save(ctx context.Context, result project.Result) error {
	change, err := project.Advance(a.snapshot, a.Action, project.Outcome{Now: time.Now(), Run: a.run, Result: result})
	if err != nil {
		return err
	}
	return a.persist(ctx, func() error {
		return a.Store.Commit(context.WithoutCancel(ctx), a.snapshot.Project.ID, change)
	})
}

func (a *action) prepareRepo(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	if err := a.Workspace.Create(p); err != nil {
		return nil, err
	}
	var sha string
	var err error
	if p.Source == project.SourceNew {
		sha, err = gitops.Init(ctx, a.repo())
	} else {
		src := gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}
		sha, err = gitops.Clone(ctx, src, a.repo(), p.BaseBranch, p.WorkBranch)
	}
	if err == nil {
		err = roomForDesign(a.repo(), p.DocsDir())
	}
	return project.RepoPrepared{BaseSHA: sha}, err
}

// roomForDesign makes sure that the design can be added without replacing anything of
// the user's. It is better to know before any agent has worked.
func roomForDesign(repo, docsDir string) error {
	root, err := os.OpenRoot(repo)
	if err != nil {
		return err
	}
	defer root.Close()
	for dir := path.Dir(docsDir); dir != "."; dir = path.Dir(dir) {
		if info, err := root.Lstat(dir); err == nil && !info.IsDir() {
			return fmt.Errorf("%w: the design goes to %s, but %s in the repository is not a folder", errNoRoom, docsDir, dir)
		}
		// Git has no empty folders, except in place of submodules.
		if files, err := fs.ReadDir(root.FS(), dir); err == nil && len(files) == 0 {
			return fmt.Errorf("%w: the design goes to %s, but %s in the repository is a submodule", errNoRoom, docsDir, dir)
		}
	}
	if _, err := root.Lstat(docsDir); err == nil {
		return fmt.Errorf("%w: the repository already has %s; cancel this project and create it under another name", errNoRoom, docsDir)
	}
	return nil
}

// onlyApproved removes documents that were not part of the design when the human
// approved it, and makes sure that the others are there. Reading them doesn't show that
// if the disk ignores upper and lower case.
func onlyApproved(docsDir string, approved []project.Document) error {
	root, err := os.OpenRoot(docsDir)
	if err != nil {
		return err
	}
	defer root.Close()
	found := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if slices.ContainsFunc(approved, func(a project.Document) bool { return a.Path == name }) {
			found++
			return nil
		}
		return root.Remove(name)
	})
	if err == nil && found < len(approved) {
		err = errors.New("the approved design is incomplete: the name of a document has changed")
	}
	return err
}

// publishDesign commits the approved design as the only change since the start.
// A planner may have edited the repo against its instructions.
func (a *action) publishDesign(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	// This also keeps git from converting the design.
	if err := a.reset(ctx, p, p.BaseSHA); err != nil {
		return nil, err
	}
	for _, d := range a.snapshot.Revision.Documents {
		if _, err := a.Workspace.ReadDesign(p, p.CurrentRevision, d.Path); err != nil {
			return nil, fmt.Errorf("an approved document can't be used: %w", err)
		}
	}
	var done project.DesignPublished
	err := a.whole(ctx, p, p.BaseSHA, func(ctx context.Context, dir string) (err error) {
		if err := a.Workspace.PublishDesign(p, p.CurrentRevision); err != nil {
			return err
		}
		if err := onlyApproved(filepath.Join(dir, p.DocsDir()), a.snapshot.Revision.Documents); err != nil {
			return err
		}
		if err := gitops.Stage(ctx, dir, p.DocsDir()); err != nil {
			return err
		}
		done.Commit, err = gitops.Checkpoint(ctx, dir, "Add the architecture of "+p.Name)
		return err
	})
	return done, err
}
