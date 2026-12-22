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
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "user_version": "9"} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", pragma, got, err, want)
		}
	}
}

func TestUnsupportedSchema(t *testing.T) {
	for _, version := range []string{"0", "6", "99"} {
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

func TestUpgradeReviewCheckpoints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v7.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(schema, "    previous_checkpoint_sha TEXT NOT NULL DEFAULT '',\n", "", 1)
	old = strings.Replace(old, "    final_correctness_round INTEGER NOT NULL DEFAULT 0,\n", "", 1)
	if _, err = db.Exec(old + "\nPRAGMA user_version = 7;"); err != nil {
		t.Fatal(err)
	}
	legacy := &Store{db: db}
	p, event, err := project.New(project.Draft{
		Details: project.Details{Name: "Existing project"}, Brief: "Improve storage", Source: project.SourceNew,
		Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "b"},
	}, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.Phase, p.State, p.DesignCommit = project.PhaseImplementation, project.StateActive, "design"
	if err := legacy.CreateProject(t.Context(), p, event); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tasks (id,project_id,number,title,path,status,stage,iteration,base_sha,checkpoint_sha,commit_sha,implementer_summary)
		VALUES ('task',?,1,'Storage','storage.md','reviewing','correctness',2,'base','saved','','Fixed it')`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != schemaVersion {
		t.Fatalf("schema %d: %v", version, err)
	}
	snapshot, err := s.Snapshot(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	task, ok := snapshot.CurrentTask()
	if !ok || task.CheckpointSHA != "saved" || task.ReviewBase(snapshot.Project) != "base" || task.Iteration != 2 || project.Next(snapshot).Kind != project.DoReview {
		t.Fatalf("lost in-progress review: %+v", task)
	}
}

func TestUpgradeBuildRounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v8.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(schema, "    final_correctness_round INTEGER NOT NULL DEFAULT 0,\n", "", 1)
	if _, err := db.Exec(old + "\nPRAGMA user_version = 8;"); err != nil {
		t.Fatal(err)
	}
	p, event, err := project.New(project.Draft{
		Details: project.Details{Name: "Existing build"}, Brief: "Improve storage", Source: project.SourceNew,
		Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "b"},
	}, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.Phase, p.State, p.DesignCommit = project.PhaseImplementation, project.StateActive, "design"
	if err := (&Store{db: db}).CreateProject(t.Context(), p, event); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tasks (id,project_id,number,title,path,status,stage,iteration,base_sha,checkpoint_sha,commit_sha,implementer_summary) VALUES
		('task',?,1,'Storage','storage.md','done','correctness',2,'base','saved','done',''),
		('build',?,-1,'build 1','','implementing','correctness',3,'done','saved','','')`, p.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO runs (id,project_id,task_id,stage,iteration,kind,agent,status,summary,error,created_at) VALUES
		('task-fix',?,'task','correctness',2,'implement','a','succeeded','','',?),
		('fix',?,'build','correctness',2,'implement','a','succeeded','','',?),
		('review',?,'build','correctness',2,'review','b','succeeded','check','',?),
		('retry',?,'build','correctness',3,'implement','a','interrupted','','',?)`,
		p.ID, ts(time.Now()), p.ID, ts(time.Now()), p.ID, ts(time.Now()), p.ID, ts(time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	work, err := s.Work(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := work.Snapshot().CurrentTask()
	if !ok || r.Status != project.TaskImplementing || r.Iteration != 2 || len(work.Runs) != 3 || work.Runs[1].ID != "review" {
		t.Fatalf("wrong pending build response: %+v, runs %+v", r, work.Runs)
	}
	runs, err := s.Runs(t.Context(), p.ID)
	if err != nil || len(runs) != 4 || runs[0].Iteration != 2 || runs[1].Iteration != 1 || runs[2].Iteration != 2 || runs[3].Iteration != 2 {
		t.Fatalf("upgraded attempts: %+v, %v", runs, err)
	}
}
