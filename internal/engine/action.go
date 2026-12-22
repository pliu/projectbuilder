package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// action is one action that is being performed.
type action struct {
	*Engine
	project.Action
	log       *slog.Logger
	snapshot  project.Snapshot
	rounds    []project.QuestionRound
	revisions []project.DesignRevision
	runs      []project.Run
	run       *project.Run // the agent's turn, once it has been recorded
	reviewer  string       // only set on a build reviewer
}

// perform carries out the action.
func (a *action) perform(ctx context.Context) (result project.Result) {
	defer func() {
		if r := recover(); r != nil {
			result = project.Failed{Kind: project.FailureFatal, Message: a.panicked(r).Error()}
		}
	}()
	// A stored project may refer to an agent disabled on this server.
	// Stop before touching the checkout, running a different role or pushing.
	agents := a.snapshot.Project.Agents
	for _, name := range []string{agents.Planner, agents.Implementer, agents.Reviewer} {
		if _, ok := a.Agents.Get(name); !ok {
			return project.Failed{Kind: project.FailureFatal, Message: fmt.Sprintf("The agent %q is not enabled on this server. Enable it and retry.", name)}
		}
	}
	var err error
	if i := a.snapshot.Project.Improvement; i.Live() && a.ChecksLimits() {
		if reason := i.Limit(time.Now()); reason != "" {
			return project.ImprovementResult{Action: a.Kind, Limit: reason}
		}
	}
	switch a.Kind {
	case project.PrepareCandidate:
		result, err = a.prepareCandidate(ctx)
	case project.CheckScope:
		result, err = a.checkScope(ctx)
	case project.MeasureCandidate:
		result, err = a.measureCandidate(ctx)
	case project.PromoteCandidate:
		result, err = a.promoteCandidate(ctx)
	case project.PublishAccepted:
		var delivered project.Delivered
		delivered, err = a.deliver(ctx)
		result = project.ImprovementResult{Action: a.Kind, Published: delivered, Summary: "Prepared accepted improvements for delivery"}
	case project.PrepareRepo:
		result, err = a.prepareRepo(ctx)
	case project.PublishDesign:
		result, err = a.publishDesign(ctx)
	case project.RunPlanner, project.DoBreakdown, project.InspectProduct, project.RankProposals, project.EvaluateCandidate:
		result, err = a.turn(ctx)
	case project.StartTask:
		result, err = a.startTask(ctx)
	case project.DoImplement:
		result, err = a.implement(ctx)
	case project.DoReview:
		result, err = a.review(ctx)
	case project.FinalizeTask:
		result, err = a.finalizeTask(ctx)
	case project.EvaluateProduct:
		result, err = a.turn(ctx)
		if r, ok := result.(project.ProductReview); ok {
			result = r.ForReviewer(a.reviewContext())
		}
	case project.Deliver:
		result, err = a.deliver(ctx)
	}
	if err != nil {
		return project.Failed{Kind: failureKind(err), Message: err.Error()}
	}
	return result
}

var (
	errCheckout    = errors.New("checkout changed")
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
	errUnavailable, errInternal, errNotSaved, errNoRoom, errCheckout, workspace.ErrFrozen,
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
	outcome := project.Outcome{Now: time.Now(), Run: a.run, Result: result}
	for {
		// An extension can move the deadline while a ranking or evaluation
		// is running. Check the deadline against the snapshot we save.
		if r, ok := result.(project.ImprovementResult); ok && r.Limit == project.NoLimit && (a.Kind == project.EvaluateCandidate || a.Kind == project.RankProposals) {
			r.Review = a.reviewContext()
			r.LimitAfter = a.snapshot.Project.Improvement.Limit(outcome.Now)
			outcome.Result = r
		}
		change, err := project.Advance(a.snapshot, a.Action, outcome)
		if err != nil {
			return err
		}
		err = a.persist(ctx, func() error {
			return a.Store.Commit(context.WithoutCancel(ctx), a.snapshot.Project.ID, change)
		})
		if errors.Is(err, store.ErrStale) && a.snapshot.Project.Improvement.Live() {
			fresh, e := a.Store.Snapshot(ctx, a.snapshot.Project.ID)
			if e == nil && fresh.Project.OnlySteeredSince(a.snapshot.Project) {
				// A queued turn that hit the old deadline never ran. Let the
				// worker retry it with the new deadline.
				if r, ok := result.(project.ImprovementResult); ok && r.Limit == project.DeadlineReached && !fresh.Project.Improvement.Expired(outcome.Now) {
					return err
				}
				a.snapshot = fresh
				continue
			}
		}
		if err == nil {
			switch result.(type) {
			case project.DesignPublished, project.Implemented, project.TaskFinalized:
				if clearErr := a.Workspace.ClearReset(a.snapshot.Project); clearErr != nil {
					a.log.Error("cannot clear reset marker", "error", clearErr)
				}
			}
		}
		return err
	}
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

// publishDesign commits the approved design as the only change since the start.
func (a *action) publishDesign(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	// Approval and publication can be separated by a pause or shutdown.
	if err := a.finishReset(ctx, p); err != nil {
		return nil, err
	}
	if err := a.requireClean(ctx, p.BaseSHA); err != nil {
		return nil, err
	}
	// This also keeps git from converting the design.
	if err := a.reset(ctx, p, p.BaseSHA); err != nil {
		return nil, err
	}
	var done project.DesignPublished
	err := a.whole(ctx, p, p.BaseSHA, func(ctx context.Context, dir string) (err error) {
		if err := a.Workspace.PublishDesign(p, a.snapshot.BuildNumber(), *a.snapshot.Revision); err != nil {
			return fmt.Errorf("the approved design can't be used: %w", err)
		}
		files := paths(a.snapshot.Revision.Documents)
		if p.Source == project.SourceGit {
			imported := p.BaseSHA
			if len(a.snapshot.PreviousBuilds) > 0 {
				imported = a.snapshot.PreviousBuilds[0].StartSHA
			}
			kept, err := gitops.RestoreImportedFiles(ctx, dir, imported, p.DocsDir(), files)
			if err != nil {
				return err
			}
			files = append(files, kept...)
		}
		if err := gitops.Stage(ctx, dir, p.DocsDir()); err != nil {
			return err
		}
		message := "Add the architecture of " + p.Name
		if a.snapshot.AcceptedPrevious().Number > 0 {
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
