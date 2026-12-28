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
	Workspace workspace.Disk
	Agents    *agent.Registry
	Hosting   hosting.Provider

	GitHubToken       string         // may be empty
	AllowTestDelivery bool           // allow test agents to publish to the remote
	Defaults          project.Agents // preselected for new projects

	// The engine's functions, called after a change has been saved.
	Wake, Interrupt func(projectID string)
	Busy            func(projectID string) bool
	// LiftHold is the engine's too. It concerns an agent instead of a project.
	LiftHold func(ctx context.Context, agent string) error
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

// actor is who makes every request, since there is no login.
const actor = "local"

// Do applies a request to the project's current state. If the engine changes
// the state at the same time, the request is checked again on the new one.
func (s *Service) Do(ctx context.Context, id string, r project.Request) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	for {
		snapshot, err := s.Store.Snapshot(ctx, id)
		if err != nil {
			return err
		}
		if _, discarding := r.(project.DiscardWork); discarding {
			// The end of a turn that is still stopping would restore its session.
			if s.Busy != nil && s.Busy(id) {
				return fmt.Errorf("%w: the agent is still stopping. Try again in a moment", project.ErrConflict)
			}
			records, err := s.Store.Records(ctx, id)
			if err != nil {
				return err
			}
			r = project.DiscardWork{Runs: records.Suspended()}
		}
		change, err := project.Apply(snapshot, project.Command{Actor: actor, Now: time.Now(), Request: r})
		if err != nil {
			return err
		}
		guard := snapshot.CheckoutGuard(r)
		switch r.(type) {
		case project.Resume, project.Retry:
			// A quick resume can race rollback. The worker completes recovery
			// and checks the clean checkpoint before continuing.
			if guard != nil {
				pending, err := s.Workspace.PendingReset(snapshot.Project)
				if err != nil {
					return err
				}
				if pending {
					guard = nil
				}
			}
		}
		if guard != nil {
			p := snapshot.Project
			if guard.BranchOnly {
				if err := gitops.CheckBranch(ctx, s.Workspace.AcceptedDir(p), p.WorkBranch, guard.Commit); err != nil {
					return fmt.Errorf("%w: discard requires branch %s at %s. If the candidate was promoted, save any local edits and retry to record acceptance", project.ErrConflict, p.WorkBranch, guard.Commit)
				}
			} else if err := gitops.CheckContinuation(ctx, s.Workspace.RepoDir(p), p.WorkBranch, guard.Commit, p.DocsDir()); err != nil {
				return fmt.Errorf("%w: %s (expected %s): %v", project.ErrConflict, s.Workspace.RepoDir(p), guard.Commit, err)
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
		if _, approving := r.(project.Approve); approving {
			if err := s.Workspace.SaveApproval(snapshot.Project, change.Revisions[0]); err != nil {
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
		if snapshot.Project.State == project.StateActive {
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
		ProjectID: id, Type: project.EventDetailsChanged, Message: strings.Join(changes, ". "), Actor: actor, CreatedAt: time.Now(),
	})
}

// missing turns the error for a missing file into ErrNotFound.
func missing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}
