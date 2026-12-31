package sqlite

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

// version5 makes a database as the last version left it.
func version5(t *testing.T, statements ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old, err := os.ReadFile("testdata/schema5.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range append([]string{string(old), "PRAGMA user_version = 5"}, statements...) {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%v in %s", err, statement)
		}
	}
	return path
}

func oldProject(id, brief, phase, state string, accepted int, work, review string) string {
	sha := ""
	if accepted > 0 {
		sha = fmt.Sprintf("end%d", accepted)
	}
	return fmt.Sprintf(`INSERT INTO projects VALUES ('%s', 's', 'dir-%[1]s', 'Project %[1]s', '', '%s', 'new', '', 'main', 'start', 'main',
		%d, '%s', 'a', 'b', 'c', '%s', '%s', '', '', 0, 0, '', 'none', '', '', '', 7,
		'2026-12-01T00:00:00.000000000Z', '2026-12-02T00:00:00.000000000Z', '2026-12-02T00:00:00.000000000Z', '%s', '%s')`,
		id, brief, accepted, sha, phase, state, work, review)
}

const passed = `{"Commit":"x","Verdict":"pass","Summary":"Works","Evidence":["Opened it"]}`

func oldBatch(number, build int, base, decision string) string {
	data, _ := json.Marshal(map[string]any{"number": number, "build": build, "base": base, "decision": decision,
		"settings": map[string]any{"mission": "Simplify", "scope": "All", "delegated": true, "check": "make"}})
	return string(data)
}

func TestConvert(t *testing.T) {
	previous := func(number, lastTask int, brief, review string) string {
		return fmt.Sprintf(`INSERT INTO previous_builds VALUES ('a', %d, '%s', 'start%[1]d', 'end%[1]d', 0, 0, %[3]d, '', '', '', '2026-12-02T00:00:00.000000000Z', '%s')`,
			number, brief, lastTask, review)
	}
	path := version5(t,
		// A brief, a batch, another brief, and an inspection that led to nothing
		oldProject("a", "Third", "completed", "finished", 3, `{"operation":"","stage":"finished","batches":[`+oldBatch(2, 0, "end3", "")+`],"unpublished":[2]}`, passed),
		previous(1, 2, "First", passed),
		previous(2, 3, "Second", "null"),
		`INSERT INTO improvement_history VALUES ('a', 1, '`+oldBatch(1, 2, "end1", "accepted")+`')`,
		`INSERT INTO events (id, project_id, type, message, actor, created_at, task) VALUES
			(5, 'a', 'product_review', 'Reviewed', 'local', '2026-12-01T00:00:00.000000000Z', 0), (9, 'a', 'approved', 'Approved', 'local', '2026-12-01T00:00:00.000000000Z', 0)`,
		oldProject("b", "Given up", "cancelled", "finished", 0, "null", "null"),
		oldProject("c", "", "cancelled", "finished", 0, "null", "null"),
	)
	s := open(t, path)

	type batch struct {
		Number, Build int
		Discover      bool
		Mission, Base string
		Decision      project.BatchDecision
	}
	batches := func(id string) (project.Snapshot, []batch) {
		t.Helper()
		snapshot, err := s.Snapshot(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Project.Work == nil || snapshot.Project.Work.Stage != project.WorkFinished {
			t.Fatalf("work of %s: %+v", id, snapshot.Project.Work)
		}
		var out []batch
		for _, b := range snapshot.Project.Work.Batches {
			out = append(out, batch{b.Number, b.Build, b.Settings.Discover, b.Settings.Mission, b.Base, b.Decision})
		}
		return snapshot, out
	}
	a, got := batches("a")
	want := []batch{
		{0, 1, false, "First", "start1", project.BatchAccepted},
		{1, 2, true, "Simplify", "end1", project.BatchAccepted},
		{0, 3, false, "Third", "start", project.BatchAccepted},
		{2, 0, true, "Simplify", "end3", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("batches:\n%+v\nwant\n%+v", got, want)
	}
	first := a.Project.Work.Batches[0]
	if first.Verdict != project.VerdictPass || first.Evaluation != "Works" || !reflect.DeepEqual(first.Evidence, []string{"Opened it"}) ||
		first.Candidate != "end1" || first.Items[0].FirstTask != 1 || first.Items[0].LastTask != 2 {
		t.Errorf("first batch: %+v", first)
	}
	if !reflect.DeepEqual(a.Project.Work.Unpublished, []int{2}) || a.Project.Version != 7 || len(a.PreviousBuilds) != 2 {
		t.Errorf("project: %+v", a.Project)
	}
	if _, got := batches("b"); !reflect.DeepEqual(got, []batch{{0, 1, false, "Given up", "start", project.BatchDiscarded}}) {
		t.Errorf("cancelled: %+v", got)
	}
	if _, got := batches("c"); len(got) != 1 {
		t.Errorf("cancelled before a brief: %+v", got)
	}
	events, err := list(t.Context(), s.db, scanString, "SELECT id || type FROM events ORDER BY id")
	if err != nil || !reflect.DeepEqual(events, []string{"5work", "9approved"}) {
		t.Errorf("events %v, %v", events, err)
	}
	var keys int
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&keys); err != nil || keys != 1 {
		t.Errorf("foreign keys %d, %v", keys, err)
	}

	backups, _ := filepath.Glob(path + ".v5-*")
	if len(backups) != 1 {
		t.Fatalf("backups %v", backups)
	}
	old, err := sql.Open("sqlite", backups[0])
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var version, projects int
	if err := old.QueryRow("SELECT (SELECT user_version FROM pragma_user_version), count(*) FROM projects").Scan(&version, &projects); err != nil || version != 5 || projects != 3 {
		t.Errorf("backup: version %d with %d projects, %v", version, projects, err)
	}
	s.Close()
	open(t, path) // it is converted once
	if again, _ := filepath.Glob(path + ".v5-*"); len(again) != 1 {
		t.Errorf("backups after opening again: %v", again)
	}
}

func TestConvertWaitsForUnfinishedProjects(t *testing.T) {
	path := version5(t,
		oldProject("a", "x", "completed", "finished", 1, "null", passed),
		oldProject("b", "x", "implementation", "paused", 0, "null", "null"),
	)
	_, err := Open(t.Context(), path)
	if err == nil || !strings.Contains(err.Error(), "Project b") || strings.Contains(err.Error(), "Project a") {
		t.Fatalf("got %v", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, projects int
	if err := db.QueryRow("SELECT (SELECT user_version FROM pragma_user_version), count(improvement) FROM projects").Scan(&version, &projects); err != nil || version != 5 || projects != 2 {
		t.Errorf("version %d with %d projects, %v", version, projects, err)
	}
	if backups, _ := filepath.Glob(path + ".v5-*"); len(backups) != 0 {
		t.Errorf("backups %v", backups)
	}
}
