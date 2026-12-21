package sqlite

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

func TestAuditDiscardedPlanner(t *testing.T) {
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
	p.BaseSHA = "original"
	p.Improvement = &project.Improvement{Stage: "build", Cycles: []project.Cycle{{Number: 1, Session: "first", Base: "original", Build: 1}}}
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

func TestInlineImprovementHistoryIsArchivedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	s := open(t, path)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, ev, err := project.New(project.Draft{Details: project.Details{Name: "x"}, Source: project.SourceNew, Brief: "first", Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"}}, "owner", time.Now())
	must(err)
	must(s.CreateProject(ctx, p, ev))
	// The previous schema kept every cycle in the project row. Model an
	// upgraded database before its first commit with the new version.
	i := project.Improvement{Stage: project.ImprovementInspect}
	for n := 1; n <= 100; n++ {
		i.Cycles = append(i.Cycles, project.Cycle{Session: "session", Number: n, Decision: project.CycleRejected, Diff: strings.Repeat("a", 24000), After: &project.Measurement{Log: strings.Repeat("b", 8192)}})
	}
	i.Cycles = append(i.Cycles, project.Cycle{Session: "next", Number: 1})
	data, err := json.Marshal(i)
	must(err)
	_, err = s.db.Exec("UPDATE projects SET improvement=? WHERE id=?", string(data), p.ID)
	must(err)
	for n := range 2 {
		snap, err := s.Work(ctx, p.ID)
		must(err)
		p = snap.Project
		if len(p.Improvement.Cycles) != 101 || n == 1 && p.Improvement.Cycles[0].Diff != "" {
			t.Fatal("unexpected worker history")
		}
		base := p.Version
		p.Version++
		must(s.Commit(ctx, p.ID, project.Change{Project: p, BaseVersion: base}))
	}
	var size, count int
	must(s.db.QueryRow("SELECT length(improvement),(SELECT count(*) FROM improvement_history) FROM projects").Scan(&size, &count))
	if size >= 2000 || count != 100 {
		t.Fatalf("project row has %d bytes and %d archived cycles", size, count)
	}
	must(s.Close())
	s = open(t, path)
	records, err := s.Records(ctx, p.ID)
	must(err)
	cycles := records.Project.Improvement.Cycles
	if len(cycles) != 101 || cycles[99].Number != 100 || cycles[0].Diff != i.Cycles[0].Diff || cycles[99].After.Log != i.Cycles[99].After.Log || cycles[100].Session != "next" {
		t.Fatal("lost or reordered history")
	}
}
