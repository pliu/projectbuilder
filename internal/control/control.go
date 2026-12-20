// Package control offers everything a human can do or look at. The HTTP server is
// a thin layer on top of it.
package control

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// ErrNotFound means that a project, or something in it, does not exist. Commands
// also return project.ErrConflict and *project.InvalidError.
var ErrNotFound = store.ErrNotFound

// Deps is what the service works with.
type Deps struct {
	Store     store.Store
	Workspace workspace.Workspace
	Agents    *agent.Registry
	Hosting   hosting.Provider

	GitHubToken       string         // may be empty
	AllowTestDelivery bool           // allow test agents to publish to the remote
	Defaults          project.Agents // preselected for new projects

	// The engine's functions, called after a change has been saved.
	Wake, Interrupt func(projectID string)
	Busy            func(projectID string) bool
}

// Service carries out commands and queries.
type Service struct {
	Deps
	probe func(context.Context, gitops.Source) (gitops.RemoteInfo, error)
	// Held while changing a project and telling the engine, so that the engine
	// hears of changes in the order in which they were saved. Otherwise a late
	// interrupt for a pause could end the work that a resume has started.
	changing sync.Mutex
}

// New returns a service.
func New(d Deps) *Service { return &Service{Deps: d, probe: gitops.Probe} }

type actorKey struct{}

// WithActor returns a context for requests by the given person.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// actor returns who makes the request. Without a login, that is always the same.
func actor(ctx context.Context) string {
	if a, ok := ctx.Value(actorKey{}).(string); ok {
		return a
	}
	return "local"
}

// SubmitAnswers answers a round of questions, by question id.
func (s *Service) SubmitAnswers(ctx context.Context, id string, round int, answers map[string]string) error {
	return s.command(ctx, id, project.SubmitAnswers{Round: round, Answers: answers})
}

// Approve accepts a design revision.
func (s *Service) Approve(ctx context.Context, id string, revision int, hashes []string) error {
	return s.command(ctx, id, project.Approve{Revision: revision, Hashes: hashes})
}

// RequestChanges sends comments on a design revision to the planner.
func (s *Service) RequestChanges(ctx context.Context, id string, revision int, comments []project.NewComment) error {
	return s.command(ctx, id, project.RequestChanges{Revision: revision, Comments: comments})
}

// Pause stops the current turn and does nothing more until Resume.
func (s *Service) Pause(ctx context.Context, id string) error {
	return s.command(ctx, id, project.Pause{})
}

// Resume continues a paused project.
func (s *Service) Resume(ctx context.Context, id string) error {
	return s.command(ctx, id, project.Resume{})
}

// Retry continues a failed project. Guidance for the agent is optional.
func (s *Service) Retry(ctx context.Context, id, guidance string) error {
	return s.command(ctx, id, project.Retry{Guidance: guidance})
}

// Improve applies a versioned command to the improvement session.
func (s *Service) Improve(ctx context.Context, id string, r project.Improve) error {
	return s.command(ctx, id, r)
}

// Continue starts a new brief at the result of the completed build.
func (s *Service) Continue(ctx context.Context, id string, revision int, brief string) error {
	return s.command(ctx, id, project.Continue{Revision: revision, Brief: brief})
}

func (s *Service) DecideProductReview(ctx context.Context, id string, r project.DecideProductReview) error {
	return s.command(ctx, id, r)
}

// Cancel ends a project and keeps its folder.
func (s *Service) Cancel(ctx context.Context, id string, build int) error {
	return s.command(ctx, id, project.Cancel{Build: build})
}

// command applies a request to the project's current state. If the engine changes
// the state at the same time, the request is checked again on the new one.
func (s *Service) command(ctx context.Context, id string, r project.Request) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	for {
		snapshot, err := s.Store.Snapshot(ctx, id)
		if err != nil {
			return err
		}
		change, err := project.Apply(snapshot, project.Command{Actor: actor(ctx), Now: time.Now(), Request: r})
		if err != nil {
			return err
		}
		// A promotion can fail after Git has already fast-forwarded. Only
		// abandon it at the recorded baseline. Leave local edits untouched.
		if op, ok := r.(project.Improve); ok && op.Operation == project.DiscardImprovement && snapshot.Project.Improvement.Stage == project.ImprovementPromote {
			p := snapshot.Project
			if err := gitops.CheckBranch(ctx, workspace.AcceptedDir(s.Workspace, p), p.WorkBranch, p.Improvement.Current().Base); err != nil {
				return fmt.Errorf("%w: discard requires branch %s at %s. If the candidate was promoted, save any local edits and retry to record acceptance", project.ErrConflict, p.WorkBranch, p.Improvement.Current().Base)
			}
		}
		if decision, ok := r.(project.DecideProductReview); ok && decision.Decision == project.RequestProductFix {
			p := snapshot.Project
			if err := gitops.CheckContinuation(ctx, s.Workspace.RepoDir(p), p.WorkBranch, p.ProductReview.Commit, p.DocsDir()); err != nil {
				return fmt.Errorf("%w: %v", project.ErrConflict, err)
			}
		}
		_, approving := r.(project.Approve)
		// Planning uses a separate checkout. Check again on approval in case
		// someone edited the project while the design was under review.
		if snapshot.RequiresCleanCheckout(r) {
			p := change.Project
			if err := gitops.CheckContinuation(ctx, s.Workspace.RepoDir(p), p.WorkBranch, p.BaseSHA, p.DocsDir()); err != nil {
				return fmt.Errorf("%w: %v", project.ErrConflict, err)
			}
		}
		// A completed build owns no unfinished changes. Never let a leftover
		// marker authorize a reset of the human's checkout during planning.
		if _, continuing := r.(project.Continue); continuing {
			pending, err := s.Workspace.PendingReset(snapshot.Project)
			if err != nil {
				return err
			}
			if pending {
				if err := s.Workspace.ClearReset(snapshot.Project); err != nil {
					return err
				}
			}
		}
		// The lock covers the frozen copy and the decision. A crash before
		// commit leaves a copy that the next approval can safely replace.
		if approving {
			if err := s.Workspace.SaveApproval(snapshot.Project, snapshot.BuildNumber(), change.Revisions[0]); err != nil {
				return err
			}
		}
		err = s.Store.Commit(ctx, id, change)
		if errors.Is(err, store.ErrStale) {
			continue
		}
		if err != nil {
			return err
		}
		adjustment, _ := r.(project.Improve)
		if snapshot.Project.State == project.StateActive && !adjustment.Adjustment() {
			s.Interrupt(id) // it was working
		}
		s.Wake(id)
		return nil
	}
}

// Edit holds the details to change. A nil field stays as it is.
type Edit struct{ Name, Notes *string }

// UpdateDetails changes a project's details, which is always possible.
func (s *Service) UpdateDetails(ctx context.Context, id string, e Edit) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	snapshot, err := s.Store.Snapshot(ctx, id)
	if err != nil {
		return err
	}
	old := snapshot.Project.Details
	d := old
	if e.Name != nil {
		d.Name = strings.TrimSpace(*e.Name)
	}
	if e.Notes != nil {
		d.Notes = *e.Notes
	}
	if d.Name == "" {
		return &project.InvalidError{Fields: map[string]string{"name": "is required"}}
	}
	var changes []string
	if d.Name != old.Name {
		changes = append(changes, fmt.Sprintf("Renamed from “%s” to “%s”", old.Name, d.Name))
	}
	if d.Notes != old.Notes {
		changes = append(changes, "Notes edited")
	}
	if len(changes) == 0 {
		return nil
	}
	return s.Store.UpdateDetails(ctx, id, d, project.Event{
		ProjectID: id, Type: project.EventDetailsChanged, Message: strings.Join(changes, ". "), Actor: actor(ctx), CreatedAt: time.Now(),
	})
}

// missing turns the error for a missing file into ErrNotFound.
func missing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}
