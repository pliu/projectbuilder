package sqlite

import (
	"database/sql"
	"os"
	"path/filepath"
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
		Details: project.Details{Name: "n"}, Brief: "b", Source: project.SourceNew, Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"},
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
	if got, err := s.Snapshot(t.Context(), p.ID); err != nil || got.Project != p {
		t.Errorf("after reopening: %+v, %v", got.Project, err)
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "user_version": "11"} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", pragma, got, err, want)
		}
	}
}

func TestUnsupportedSchema(t *testing.T) {
	for _, version := range []string{"0", "7", "8", "9", "99"} {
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

func TestSessionHistoryOnExistingDatabase(t *testing.T) {
	ctx := t.Context()
	s, id, path := historyFixture(t, 0)
	// Recreate a version 11 database from before per-run session storage.
	if _, err := s.db.Exec("DROP TABLE run_sessions; ALTER TABLE runs DROP COLUMN output_run_id"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, path)
	now := time.Now()
	r := project.Run{ID: "inspection", ProjectID: id, Agent: "claude", Kind: project.RunInspect,
		Status: project.RunRunning, CreatedAt: now, StartedAt: now}
	if err := s.CreateRun(ctx, r, project.Event{Type: project.EventRunChanged, ProjectID: id, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	c := project.Conversation{ConversationKey: r.Conversation(), Agent: r.Agent, Independent: true, SessionID: "early"}
	if err := s.RecordSession(ctx, r.ID, c); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RunConversation(ctx, r.ID); err != nil || got != c {
		t.Fatalf("before return: %+v, %v", got, err)
	}
	c.SessionID, c.ResumeState = "replacement", "usage"
	c.Quota = project.QuotaScope{Action: project.InspectProduct, Checkpoint: "base"}
	if err := s.RecordUsage(ctx, r.ID, project.RunUsage{LimitedUntil: now.Add(time.Hour)}, c); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, path)
	if err := s.InterruptOpenRuns(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RunConversation(ctx, r.ID); err != nil || got != c {
		t.Fatalf("after restart: %+v, %v", got, err)
	}
	if _, err := s.Conversation(ctx, r.Conversation()); err != store.ErrNotFound {
		t.Fatalf("inspection left a shared conversation: %v", err)
	}
}
