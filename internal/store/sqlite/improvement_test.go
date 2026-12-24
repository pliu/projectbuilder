package sqlite

import (
	"errors"
	"path/filepath"

	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

func TestDiscardedPlannerCannotResumeAfterContinue(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "race.db"))
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, ev, err := project.New(project.Draft{Details: project.Details{Name: "x"}, Source: project.SourceGit, RepoURL: "/repo", Brief: "first candidate", Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"}}, "owner", time.Now())
	must(err)
	p.Phase = project.PhasePlanning
	p.BaseSHA, p.AcceptedSHA = "original", "original"
	p.Improvement = &project.Improvement{Stage: "build", Batches: []project.Batch{{Number: 1, Session: "first", Base: "original", Build: 1}}}
	must(s.CreateProject(ctx, p, ev))
	snap := func() project.Snapshot { ss, err := s.Snapshot(ctx, p.ID); must(err); return ss }
	r := project.NewRun(snap(), project.Next(snap()), time.Now())
	r.Status = project.RunRunning
	r.StartedAt = time.Now()
	must(s.CreateRun(ctx, r, project.Event{ProjectID: p.ID, Type: project.EventRunChanged, CreatedAt: time.Now(), Actor: project.ActorSystem}))
	apply := func(req project.Request) {
		ch, err := project.Apply(snap(), project.Command{Request: req, Now: time.Now(), Actor: "owner"})
		must(err)
		must(s.Commit(ctx, p.ID, ch))
	}
	apply(project.Improve{Version: p.Version, Operation: "discard"})
	apply(project.Continue{Revision: 0, Brief: "manual"})
	// The cancelled turn finishes recording usage after Continue
	// has already cleared the prior planner conversation.
	must(s.RecordUsage(ctx, r.ID, project.RunUsage{}, project.Conversation{ConversationKey: r.Conversation(), Agent: r.Agent, SessionID: "from-discarded-candidate"}))
	next := project.NewRun(snap(), project.Next(snap()), time.Now())
	old, err := s.Conversation(ctx, next.Conversation())
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("new brief=%s, planner loads %q err=%v", snap().Project.Brief, old.SessionID, err)
	}
}
