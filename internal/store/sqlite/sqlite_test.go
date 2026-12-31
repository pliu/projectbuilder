package sqlite

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/store/storetest"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store { return open(t, filepath.Join(t.TempDir(), "test.db")) })
}

func TestReopen(t *testing.T) {
	// The characters are special in a URI.
	dir := filepath.Join(t.TempDir(), "a ?b#c%20")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "test.db")
	s := open(t, path)
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	p, ev, err := project.New(project.Draft{
		Details: project.Details{Name: "n"}, Work: project.WorkSettings{Mission: "b"}, Source: project.SourceNew, Delivery: project.DeliveryNone, Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"},
	}, "me", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateProject(t.Context(), p, ev); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the database is in the wrong place: %v", err)
	}
	s = open(t, path)
	if got, err := s.Snapshot(t.Context(), p.ID); err != nil || !reflect.DeepEqual(got.Project, p) {
		t.Errorf("after reopening: %+v, %v", got.Project, err)
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "user_version": fmt.Sprint(schemaVersion)} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", pragma, got, err, want)
		}
	}
}

func TestUnsupportedSchema(t *testing.T) {
	for _, version := range []string{"0", "99"} {
		t.Run(version, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "test.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("CREATE TABLE existing (id INTEGER); PRAGMA user_version = " + version); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "unsupported database version") {
				t.Fatalf("got %v", err)
			}
			var tables string
			if err := db.QueryRow("SELECT group_concat(name) FROM sqlite_schema WHERE type='table'").Scan(&tables); err != nil || tables != "existing" {
				t.Fatalf("database changed: %q, %v", tables, err)
			}
		})
	}
}

func TestSessionHistorySurvivesReopening(t *testing.T) {
	ctx := t.Context()
	s, id, path := historyFixture(t, 0)
	now := time.Now()
	r := project.Run{ID: "inspection", ProjectID: id, Agent: "claude", Kind: project.RunInspect,
		Status: project.RunRunning, CreatedAt: now, StartedAt: now}
	if err := s.CreateRun(ctx, r, project.Event{Type: project.EventRunChanged, ProjectID: id, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	c := project.Conversation{SessionID: "early"}
	if err := s.RecordSession(ctx, r.ID, c); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Records(ctx, id); err != nil || got.Runs[0].Conversation != c {
		t.Fatalf("before return: %+v, %v", got, err)
	}
	c.SessionID, c.ResumeState = "replacement", "usage"
	if err := s.RecordUsage(ctx, project.Run{ID: r.ID, NotBefore: now.Add(time.Hour), Conversation: c}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, path)
	if err := s.InterruptOpenRuns(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Records(ctx, id); err != nil || got.Runs[0].Conversation != c {
		t.Fatalf("after restart: %+v, %v", got, err)
	}
}

func historyFixture(t *testing.T, n int) (*Store, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "worker.db")
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, ev, err := project.New(project.Draft{Details: project.Details{Name: "Example"}, Source: project.SourceNew, Delivery: project.DeliveryNone, Work: project.WorkSettings{Mission: "First"}, Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"}}, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.Phase = project.PhaseCompleted
	p.Work = &project.Work{Stage: project.WorkInspect}
	for j := 1; j <= n; j++ {
		p.Work.Batches = append(p.Work.Batches, project.Batch{
			Number: j, Build: j, Decision: project.BatchAccepted, Base: "base", Candidate: "head",
			Items: []project.BatchItem{{Proposal: "selected", Status: "passed"}}, Proposals: []project.Proposal{{ID: "selected", Title: "Keep this"}},
			Diff: strings.Repeat("a", 24000), After: &project.Measurement{Log: strings.Repeat("b", 8192)},
		})
	}
	p.Work.Batches = append(p.Work.Batches, project.Batch{Session: "new", Number: 1})
	if err := db.CreateProject(t.Context(), p, ev); err != nil {
		t.Fatal(err)
	}
	return db, p.ID, path
}

func TestWorkerCommitsPreserveArchivedEvidence(t *testing.T) {
	db, id, path := historyFixture(t, 100)
	for range 2 {
		r, err := db.Records(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		p := r.Project
		c := p.Work.Batches[0]
		proposal := c.ItemProposal(c.Items[0])
		if c.Build != 1 || c.Base != "base" || c.Candidate != "head" || c.Decision != project.BatchAccepted ||
			proposal == nil || proposal.Title != "Keep this" {
			t.Fatalf("worker history: %+v", c)
		}
		p.Version++
		if err := db.Commit(t.Context(), id, project.Change{Project: p, BaseVersion: p.Version - 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path)
	r, err := db.Records(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	batches := r.Project.Work.Batches
	if len(batches) != 101 || batches[99].Number != 100 || len(batches[0].Diff) != 24000 || batches[99].After == nil || len(batches[99].After.Log) != 8192 || batches[100].Session != "new" {
		t.Fatal("lost or reordered history")
	}
}
