package sqlite

import (
	"cmp"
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
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "user_version": "7"} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", pragma, got, err, want)
		}
	}
}

// Events from before they had a task are kept, with their ids.
func TestEventMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := open(t, path)
	p, ev, err := project.New(project.Draft{
		Details: project.Details{Name: "n"}, Brief: "b", Source: project.SourceNew, Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"},
	}, "me", time.Now())
	if err := cmp.Or(err, s.CreateProject(t.Context(), p, ev)); err != nil {
		t.Fatal(err)
	}
	first, err := migrations.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, old, _ := strings.Cut(string(first), "CREATE TABLE events")
	for _, q := range []string{
		"ALTER TABLE projects DROP COLUMN product_review", "ALTER TABLE tasks DROP COLUMN repair_brief", "DROP TABLE improvement_history", "ALTER TABLE runs DROP COLUMN build", "ALTER TABLE projects DROP COLUMN improvement", "ALTER TABLE runs DROP COLUMN session", "ALTER TABLE runs DROP COLUMN cycle", "DROP TABLE previous_builds", "ALTER TABLE design_revisions DROP COLUMN approved_hashes", "DROP TABLE events", "CREATE TABLE events" + old, "PRAGMA user_version = 1",
		"INSERT INTO events VALUES (7, '" + p.ID + "', 'retried', 'm', 'me', '2026-12-03T00:00:00.000000000Z')",
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s = open(t, path)
	edit := project.Event{ProjectID: p.ID, Type: project.EventDetailsChanged, Message: "e", Actor: "me", CreatedAt: time.Now(), Task: 2}
	if err := s.UpdateDetails(t.Context(), p.ID, project.Details{Name: "new"}, edit); err != nil {
		t.Fatal(err)
	}
	got, err := s.EventsAfter(t.Context(), 0, 10)
	if err != nil || len(got) != 2 || got[0].ID != 7 || got[0].Message != "m" || got[0].Task != 0 || got[1].ID != 8 || got[1].Task != 2 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(t.Context(), path); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("got %v", err)
	}
}
