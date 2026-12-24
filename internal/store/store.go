// Package store defines how projects are persisted.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

var (
	// ErrNotFound means that the requested record does not exist.
	ErrNotFound = errors.New("not found")
	// ErrStale means that a change was based on an outdated state.
	ErrStale = errors.New("the project has changed in the meantime")
)

// CheckChange makes sure that a change advances the version by one and that
// everything in it belongs to the given project. Implementations call it before
// they write anything. They must also check the project of each finding's task.
func CheckChange(id string, c project.Change) error {
	if c.Project.Version != c.BaseVersion+1 {
		return fmt.Errorf("the change goes from version %d to %d", c.BaseVersion, c.Project.Version)
	}
	owners := []string{c.Project.ID}
	if c.Round != nil {
		owners = append(owners, c.Round.ProjectID)
	}
	for _, r := range c.Revisions {
		owners = append(owners, r.ProjectID)
	}
	for _, t := range c.Tasks {
		owners = append(owners, t.ProjectID)
	}
	if c.BuildReview != nil {
		owners = append(owners, c.BuildReview.ProjectID)
	}
	if c.Run != nil {
		owners = append(owners, c.Run.ProjectID)
	}
	for _, e := range c.Events {
		owners = append(owners, e.ProjectID)
	}
	for _, o := range owners {
		if o != id {
			return fmt.Errorf("a change to project %s contains a record of project %q", id, o)
		}
	}
	return nil
}

// Store persists projects. Implementations must pass storetest.Run.
type Store interface {
	CreateProject(ctx context.Context, p project.Project, ev project.Event) error
	// ListProjects returns all projects, most recently updated first.
	ListProjects(ctx context.Context) ([]project.Summary, error)
	// Snapshot returns a consistent view of a project, with all its findings.
	Snapshot(ctx context.Context, id string) (project.Snapshot, error)
	// Work reads one engine step, including its retry history.
	// Archived batches omit bulky evidence. Use Records for display.
	Work(ctx context.Context, id string) (project.Records, error)
	// Records reads the workflow, documents' metadata and all runs in one
	// transaction. Only History needs events.
	Records(ctx context.Context, id string) (project.Records, error)
	ActiveProjectIDs(ctx context.Context) ([]string, error)
	// Recovery returns reset candidates and the latest hold per agent across all projects.
	Recovery(ctx context.Context) ([]project.Project, map[string]time.Time, error)

	// Commit applies a workflow change and its events in one transaction. It
	// returns ErrStale if the project's version is not c.BaseVersion. It does
	// not write the project's details or the usage of c.Run. Archiving a
	// build also ends its planner conversation in this same transaction.
	Commit(ctx context.Context, id string, c project.Change) error
	// UpdateDetails changes the name and notes, and when the project was updated,
	// without affecting the workflow. It also records the event.
	UpdateDetails(ctx context.Context, id string, d project.Details, ev project.Event) error

	// CreateRun and UpdateRun also record an event, so that the UI sees the
	// change. They do not write the run's usage.
	CreateRun(ctx context.Context, r project.Run, ev project.Event) error
	UpdateRun(ctx context.Context, r project.Run, ev project.Event) error
	// RecordSession stores an early session ID without changing the role's
	// conversation or marking this run as quota-limited.
	RecordSession(ctx context.Context, runID string, c project.Conversation) error
	// RecordUsage saves what a turn took, including the end of a usage limit it
	// met, together with its conversation. It does not depend on the project's
	// version, so a discarded result is still accounted for. A conversation
	// without a session id is not saved. Any other must be the one that the run is
	// part of.
	RecordUsage(ctx context.Context, runID string, u project.RunUsage, c project.Conversation) error
	// InterruptOpenRuns marks every queued or running run as interrupted, and
	// records an event for each. It is called once at startup, when none of them
	// can still be going on.
	InterruptOpenRuns(ctx context.Context) error

	Run(ctx context.Context, id string) (project.Run, error)
	// Runs returns a project's runs in the order they were created.
	Runs(ctx context.Context, projectID string) ([]project.Run, error)
	// Revisions includes each revision's documents and comments.
	Revisions(ctx context.Context, projectID string) ([]project.DesignRevision, error)
	// History returns the project's exchanges, oldest first.
	History(ctx context.Context, projectID string) ([]project.HistoryEntry, error)
	// RunConversation returns the session of this exact attempt, or ErrNotFound.
	RunConversation(ctx context.Context, runID string) (project.Conversation, error)
	// Conversation returns the continuing role session, or ErrNotFound.
	Conversation(ctx context.Context, k project.ConversationKey) (project.Conversation, error)
	// LastEventID returns zero for an empty timeline.
	LastEventID(ctx context.Context) (int64, error)
	// RunFolder returns the project folder name for an existing run.
	RunFolder(ctx context.Context, runID string) (string, error)
	// EventsAfter returns events of all projects, oldest first.
	EventsAfter(ctx context.Context, afterID int64, limit int) ([]project.Event, error)
	// ProjectEvents returns a project's events, newest first. A beforeID of 0
	// starts at the newest.
	ProjectEvents(ctx context.Context, projectID string, beforeID int64, limit int) ([]project.Event, error)

	Close() error
}
