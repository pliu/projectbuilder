package workspace

import (
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

var todo = project.Project{Slug: "todo-app", DirName: "todo-app-3f9a1c2e"}

type fixture struct {
	*testing.T
	Disk
	dir string // the project's folder
	run RunDir
}

// attempt is a run with its own output folder.
func attempt(id string) project.Run { return project.Run{ID: id, OutputRunID: id} }

func setup(t *testing.T) *fixture {
	t.Helper()
	data := t.TempDir()
	f := &fixture{T: t, Disk: NewDisk(data), dir: filepath.Join(data, "projects", todo.DirName)}
	f.ok(f.Create(todo))
	run, err := f.NewRun(todo, attempt("r1"), "the prompt")
	f.ok(err)
	f.run = run
	return f
}

func (f *fixture) ok(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}

func (f *fixture) write(dir string, files map[string]string) {
	f.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		f.ok(os.MkdirAll(filepath.Dir(path), 0o755))
		f.ok(os.WriteFile(path, []byte(content), 0o644))
	}
}

// expect compares the files below dir, which is relative to the project.
func (f *fixture) expect(dir string, want map[string]string) {
	f.Helper()
	got := map[string]string{}
	root := filepath.Join(f.dir, dir)
	f.ok(filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		got[strings.TrimPrefix(path, root+"/")] = string(b)
		return err
	}))
	if !maps.Equal(got, want) {
		f.Errorf("%s contains %v, want %v", dir, got, want)
	}
}

func TestLayout(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"overview.md": "o", "modules/storage.md": "s", "001-storage.md": "t"})
	f.ok(f.Create(todo)) // again, as after a restart
	f.ok(os.Mkdir(f.CandidateDir(todo), 0o755))
	f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"overview.md", "modules/storage.md"}))
	f.ok(f.ImportTasks(todo, f.run.Files(), 1, []string{"001-storage.md"}))
	f.ok(f.PublishDesign(todo, f.approve(1, []string{"overview.md", "modules/storage.md"})))
	f.expect("", map[string]string{
		"candidate/docs/architecture/todo-app/overview.md":        "o",
		"candidate/docs/architecture/todo-app/modules/storage.md": "s",
		"design/rev-001/overview.md":                              "o",
		"design/rev-001/modules/storage.md":                       "s",
		"design/approved-001/overview.md":                         "o",
		"design/approved-001/modules/storage.md":                  "s",
		"tasks-001/001-storage.md":                                "t",
		"runs/r1/prompt.md":                                       "the prompt",
		"runs/r1/log.txt":                                         "",
		"runs/r1/output/overview.md":                              "o",
		"runs/r1/output/modules/storage.md":                       "s",
		"runs/r1/output/001-storage.md":                           "t",
	})
	entries, err := os.ReadDir(f.dir)
	f.ok(err)
	if len(entries) != 4 {
		t.Errorf("unexpected entries in the project folder: %v", entries)
	}
	if b, err := f.ReadDesign(todo, project.DesignRevision{Number: 1}, "modules/storage.md"); err != nil || string(b) != "s" {
		t.Errorf("got %q, %v", b, err)
	}
	if b, err := f.ReadTask(todo, 1, "001-storage.md"); err != nil || string(b) != "t" {
		t.Errorf("got %q, %v", b, err)
	}
}

func TestRun(t *testing.T) {
	f := setup(t)
	if f.RunDir(todo, "r1") != f.run || f.run.Output() != filepath.Join(f.dir, "runs/r1/output") {
		t.Errorf("got %+v", f.run)
	}
	for _, line := range []string{"one\n", "two\n"} {
		w, err := f.RunDir(todo, "r1").Log()
		f.ok(err)
		_, err = io.WriteString(w, line)
		f.ok(errors.Join(err, w.Close()))
	}
	log, err := f.OpenLog(todo, "r1")
	f.ok(err)
	defer log.Close()
	_, err = log.Seek(4, io.SeekStart)
	f.ok(err)
	if b, err := io.ReadAll(log); err != nil || string(b) != "two\n" {
		t.Errorf("log: %q, %v", b, err)
	}
	if b, err := f.run.Prompt(); err != nil || string(b) != "the prompt" {
		t.Errorf("prompt: %q, %v", b, err)
	}
	if _, err := f.NewRun(todo, attempt("r1"), "other"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("reusing a run: %v", err)
	}
	if _, err := f.OpenLog(todo, "r2"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing run: %v", err)
	}
	f.write(f.dir, map[string]string{"log.txt": "x", "tasks-001/log.txt": "x", "tasks-001/prompt.md": "x", "tasks-001/output/a.md": "x"})
	for _, id := range []string{"", ".", "..", "../tasks-001", "r1/../../tasks-001", "/etc", `a\b`, "a\x00"} {
		_, logErr := f.OpenLog(todo, id)
		_, promptErr := f.RunDir(todo, id).Prompt()
		_, newErr := f.NewRun(todo, attempt(id), "")
		for _, err := range []error{logErr, promptErr, newErr, f.ImportTasks(todo, f.RunDir(todo, id).Files(), 1, []string{"a.md"})} {
			if !errors.Is(err, ErrInvalidFile) {
				t.Errorf("run id %q: %v", id, err)
			}
		}
	}
}

func TestUnsafeDocuments(t *testing.T) {
	outside := t.TempDir()
	// Each case puts something in place and returns the name that refers to it.
	for name, prepare := range map[string]func(f *fixture, dir string) string{
		"parent": func(f *fixture, dir string) string {
			f.write(dir, map[string]string{"../up.md": "x"})
			return "../up.md"
		},
		"inner parent": func(f *fixture, dir string) string { return "modules/../good.md" },
		"absolute":     func(f *fixture, dir string) string { return filepath.Join(dir, "good.md") },
		"empty":        func(f *fixture, dir string) string { return "" },
		"folder":       func(f *fixture, dir string) string { return "." },
		"git's folder": func(f *fixture, dir string) string {
			f.write(dir, map[string]string{"extra/.GIT/notes.md": "x"})
			return "extra/.GIT/notes.md"
		},
		"backslash":  func(f *fixture, dir string) string { f.write(dir, map[string]string{`a\b.md`: "x"}); return `a\b.md` },
		"other type": func(f *fixture, dir string) string { f.write(dir, map[string]string{"x.html": "x"}); return "x.html" },
		"too large": func(f *fixture, dir string) string {
			f.write(dir, map[string]string{"big.md": strings.Repeat("x", safefile.MaxSize+1)})
			return "big.md"
		},
		"md folder": func(f *fixture, dir string) string { f.write(dir, map[string]string{"d.md/x.md": "x"}); return "d.md" },
		"named pipe": func(f *fixture, dir string) string {
			f.ok(syscall.Mkfifo(filepath.Join(dir, "pipe.md"), 0o644))
			return "pipe.md"
		},
		"link out": func(f *fixture, dir string) string {
			f.write(outside, map[string]string{"secret.md": "x"})
			f.ok(os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, "link.md")))
			return "link.md"
		},
		"hard link": func(f *fixture, dir string) string {
			f.write(outside, map[string]string{"hard.md": "x"})
			f.ok(os.Link(filepath.Join(outside, "hard.md"), filepath.Join(dir, "hard.md")))
			return "hard.md"
		},
		"link inside": func(f *fixture, dir string) string {
			f.ok(os.Symlink("good.md", filepath.Join(dir, "link.md")))
			return "link.md"
		},
		"linked folder": func(f *fixture, dir string) string {
			f.write(dir, map[string]string{"real/x.md": "x"})
			f.ok(os.Symlink("real", filepath.Join(dir, "linked")))
			return "linked/x.md"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			out := f.run.Output()
			f.write(out, map[string]string{"old.md": "old", "good.md": "good"})
			f.ok(f.ImportTasks(todo, f.run.Files(), 1, []string{"old.md"}))
			f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"old.md"}))
			bad := prepare(f, out)
			for _, err := range []error{
				f.ImportTasks(todo, f.run.Files(), 1, []string{"good.md", bad}), f.ImportDesign(todo, f.run.Files(), 1, []string{"good.md", bad}),
			} {
				if !errors.Is(err, ErrInvalidFile) {
					t.Errorf("import: %v", err)
				}
			}
			f.expect("tasks-001", map[string]string{"old.md": "old"})
			f.expect("design", map[string]string{"rev-001/old.md": "old"})

			f = setup(t)
			f.write(f.dir, map[string]string{"tasks-001/good.md": "good", "design/rev-001/good.md": "good"})
			_, taskErr := f.ReadTask(todo, 1, prepare(f, filepath.Join(f.dir, "tasks-001")))
			_, designErr := f.ReadDesign(todo, project.DesignRevision{Number: 1}, prepare(f, filepath.Join(f.dir, "design/rev-001")))
			for _, err := range []error{taskErr, designErr} {
				if !errors.Is(err, ErrInvalidFile) {
					t.Errorf("read: %v", err)
				}
			}
		})
	}
}

func TestImportProblems(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"a.md": "a", "full.md": strings.Repeat("x", safefile.MaxSize)})
	for _, files := range [][]string{nil, {"a.md", "a.md"}, {"a.md", "A.md"}, {"missing.md"}, {"a.md/b.md"}, {strings.Repeat("a", 300) + ".md"}} {
		if err := f.ImportTasks(todo, f.run.Files(), 1, files); !errors.Is(err, ErrInvalidFile) {
			t.Errorf("%v: %v", files, err)
		}
	}
	err := f.ImportTasks(todo, f.run.Files(), 1, []string{"one.md", "a.md", "two.txt"})
	if err == nil || !strings.Contains(err.Error(), "one.md") || !strings.Contains(err.Error(), "two.txt") {
		t.Errorf("the error should name every problem: %v", err)
	}
	f.expect("tasks-001", map[string]string{})
	f.ok(f.ImportTasks(todo, f.run.Files(), 1, []string{"full.md"}))
	for _, name := range []string{"missing.md", "full.md/x.md"} {
		if _, err := f.ReadTask(todo, 1, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("read %s: %v", name, err)
		}
	}
	if _, err := f.ReadDesign(todo, project.DesignRevision{Number: 9}, "a.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("read from a missing revision: %v", err)
	}
}

// Either the disk keeps both spellings, or the documents are refused.
func TestNamesThatAreOne(t *testing.T) {
	for _, files := range [][]string{
		{"caf\u00e9.md", "cafe\u0301.md"}, {"modules/a.md", "Modules/b.md"}, {"caf\u00e9/a.md", "cafe\u0301/b.md"},
	} {
		f := setup(t)
		f.write(f.run.Output(), map[string]string{files[0]: "a", files[1]: "b"})
		entries, err := os.ReadDir(f.run.Output())
		f.ok(err)
		err = f.ImportTasks(todo, f.run.Files(), 1, files)
		if len(entries) == 2 {
			f.ok(err)
			continue
		}
		if !errors.Is(err, ErrInvalidFile) {
			t.Errorf("%q: %v", files, err)
		}
		f.expect("tasks-001", map[string]string{})
	}
}

func TestHardLinkedRunFiles(t *testing.T) {
	f := setup(t)
	outside := t.TempDir()
	f.write(outside, map[string]string{"x": "x"})
	for _, name := range []string{"log.txt", "prompt.md"} {
		path := filepath.Join(f.dir, "runs/r1", name)
		f.ok(os.Remove(path))
		f.ok(os.Link(filepath.Join(outside, "x"), path))
	}
	_, readErr := f.OpenLog(todo, "r1")
	_, writeErr := f.run.Log()
	_, promptErr := f.run.Prompt()
	for _, err := range []error{readErr, writeErr, promptErr} {
		if !errors.Is(err, ErrInvalidFile) {
			t.Errorf("got %v", err)
		}
	}
}

func TestLinkedOutputFolder(t *testing.T) {
	f := setup(t)
	f.write(f.dir, map[string]string{"elsewhere/a.md": "a"})
	f.ok(os.Remove(f.run.Output()))
	f.ok(os.Symlink(filepath.Join(f.dir, "elsewhere"), f.run.Output()))
	if err := f.ImportTasks(todo, f.run.Files(), 1, []string{"a.md"}); !errors.Is(err, ErrInvalidFile) {
		t.Errorf("got %v", err)
	}
}

func TestLinkedProjectFolder(t *testing.T) {
	f := setup(t)
	outside := t.TempDir()
	p := project.Project{DirName: "linked"}
	f.ok(os.Symlink(outside, filepath.Join(filepath.Dir(f.dir), p.DirName)))
	if err := f.Create(p); err == nil {
		t.Error("created a project through a link")
	}
	if _, err := f.NewRun(p, attempt("r"), ""); err == nil {
		t.Error("created a run through a link")
	}
	if err := f.MarkReset(p); err == nil {
		t.Error("noted a reset through a link")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("wrote through the link: %v", entries)
	}
}

// The repo is the human's, so a build must never be mistaken to be there.
func TestSavedDir(t *testing.T) {
	f := setup(t)
	batch := &project.Work{Stage: project.WorkBuild, Batches: []project.Batch{{Build: 2, RevisionBase: "evaluated"}}}
	first := &project.Work{Stage: project.WorkBuild, Batches: []project.Batch{{Build: 1}}}
	for name, c := range map[string]struct {
		project   project.Project
		candidate bool
	}{
		"planning":              {project.Project{Phase: project.PhasePlanning, BaseSHA: "base", Work: first}, false},
		"design published":      {project.Project{Phase: project.PhaseBreakdown, BaseSHA: "base", DesignCommit: "design", Work: first}, true},
		"evaluation":            {project.Project{Phase: project.PhaseImplementation, BaseSHA: "base", DesignCommit: "design", Work: first}, true},
		"completed":             {project.Project{Phase: project.PhaseCompleted, BaseSHA: "base", DesignCommit: "design", Work: first}, false},
		"design to be replaced": {project.Project{Phase: project.PhasePlanning, BaseSHA: "base", Work: batch}, true},
	} {
		p := c.project
		p.DirName = todo.DirName
		want := f.RepoDir(p)
		if c.candidate {
			want = f.CandidateDir(p)
		}
		if got := f.SavedDir(p); got != want {
			t.Errorf("%s: %s", name, got)
		}
		f.ok(f.MarkReset(p))
		// Only the candidate is ever reset.
		if pending, err := f.PendingReset(p); err != nil || pending != c.candidate {
			t.Errorf("%s: pending reset %t, %v", name, pending, err)
		}
	}
}

func TestRunOfAnotherProject(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"a.md": "a"})
	other := project.Project{DirName: "other"}
	f.ok(f.Create(other))
	run, err := f.NewRun(other, attempt("r1"), "")
	f.ok(err)
	if err := f.ImportTasks(todo, run.Files(), 1, []string{"a.md"}); err == nil {
		t.Error("imported from a run of another project")
	}
	f.expect("tasks-001", map[string]string{})
}

func TestImportOverReadOnlyFolder(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"a.md": "new"})
	f.write(f.dir, map[string]string{"tasks-001/locked/old.md": "old"})
	f.ok(os.Chmod(filepath.Join(f.dir, "tasks-001/locked"), 0o555))
	f.ok(f.ImportTasks(todo, f.run.Files(), 1, []string{"a.md"}))
	if left, _ := filepath.Glob(filepath.Join(f.dir, ".projectbuilder-*")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
	f.expect("tasks-001", map[string]string{"a.md": "new"})
}

func TestRepeatedImport(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"a.md": "1", "modules/b.md": "1"})
	f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"a.md", "modules/b.md"}))
	f.ok(f.ImportTasks(todo, f.run.Files(), 1, []string{"a.md", "modules/b.md"}))
	f.write(f.run.Output(), map[string]string{"a.md": "2"})
	f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"a.md"}))
	f.ok(f.ImportTasks(todo, f.run.Files(), 1, []string{"a.md"}))
	f.ok(f.ImportDesign(todo, f.run.Files(), 2, []string{"modules/b.md"}))
	f.expect("design", map[string]string{"rev-001/a.md": "2", "rev-002/modules/b.md": "1"})
	f.expect("tasks-001", map[string]string{"a.md": "2"})
}

func revisionWith(number int, files []string) project.DesignRevision {
	r := project.DesignRevision{Number: number}
	for _, file := range files {
		r.Documents = append(r.Documents, project.Document{Path: file})
	}
	return r
}

// approve freezes a revision of the design, as the owner's approval does.
func (f fixture) approve(number int, files []string) project.DesignRevision {
	f.Helper()
	r := revisionWith(number, files)
	for _, file := range files {
		b, err := f.ReadDesign(todo, r, file)
		f.ok(err)
		r.Hashes = append(r.Hashes, DocumentHash(file, b))
	}
	f.ok(f.SaveApproval(todo, r))
	r.Decision = project.DecisionApproved
	return r
}

func TestPublish(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"overview.md": "1", "modules/b.md": "1", "c.md": "2"})
	f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"overview.md", "modules/b.md"}))
	f.ok(f.ImportDesign(todo, f.run.Files(), 2, []string{"c.md"}))
	own := map[string]string{"main.go": "m", "docs/readme.md": "r", "docs/architecture/other/x.md": "x"}
	f.write(f.CandidateDir(todo), own)
	f.write(f.CandidateDir(todo), map[string]string{"docs/architecture/todo-app/old.md": "old"})
	f.write(filepath.Join(filepath.Dir(f.CandidateDir(todo)), designDir(1)), map[string]string{".DS_Store": "x", "draft.md": "x"})
	files := map[int][]string{1: {"overview.md", "modules/b.md"}, 2: {"c.md"}}
	for revision, design := range map[int]map[string]string{
		1: {"docs/architecture/todo-app/overview.md": "1", "docs/architecture/todo-app/modules/b.md": "1"},
		2: {"docs/architecture/todo-app/c.md": "2"},
	} {
		f.ok(f.PublishDesign(todo, f.approve(revision, files[revision])))
		maps.Copy(design, own)
		f.expect("candidate", design)
	}
	frozen := f.approve(1, files[1])
	f.ok(os.Remove(filepath.Join(filepath.Dir(f.CandidateDir(todo)), "design/approved-001/overview.md")))
	if err := f.PublishDesign(todo, frozen); !errors.Is(err, ErrFrozen) {
		t.Errorf("missing document: %v", err)
	}
}

func TestPublishThroughLinks(t *testing.T) {
	for _, link := range []string{"docs", "docs/architecture", "docs/architecture/todo-app"} {
		for _, inside := range []bool{false, true} {
			f := setup(t)
			f.write(f.run.Output(), map[string]string{"overview.md": "new"})
			f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"overview.md"}))
			target := t.TempDir()
			if inside {
				target = filepath.Join(f.CandidateDir(todo), "elsewhere")
			}
			f.write(target, map[string]string{"keep.md": "k"})
			at := filepath.Join(f.CandidateDir(todo), link)
			f.ok(os.MkdirAll(filepath.Dir(at), 0o755))
			f.ok(os.Symlink(target, at))
			if err := f.PublishDesign(todo, f.approve(1, []string{"overview.md"})); err == nil || !strings.Contains(err.Error(), link) {
				t.Errorf("%s: %v", link, err)
			}
			entries, err := os.ReadDir(target)
			f.ok(err)
			if len(entries) != 1 {
				t.Errorf("%s: wrote through the link: %v", link, entries)
			}
		}
	}
}

func TestImportUsesValidatedBytes(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"a.md": "checked"})
	files := f.run.Files()
	_, err := files.Read("a.md")
	f.ok(err)
	f.write(f.run.Output(), map[string]string{"a.md": "changed"})
	f.ok(f.ImportTasks(todo, files, 1, []string{"a.md"}))
	got, err := f.ReadTask(todo, 1, "a.md")
	f.ok(err)
	if string(got) != "checked" {
		t.Fatalf("imported %q", got)
	}
}

func TestOutputPath(t *testing.T) {
	for _, rel := range []string{".", "runs", "runs/r1", "runs/r1/output", "runs/r1/output/result.json"} {
		f := setup(t)
		f.write(f.run.Output(), map[string]string{"result.json": "{}"})
		name := filepath.Join(f.dir, rel)
		moved := filepath.Join(filepath.Dir(f.dir), "moved")
		f.ok(os.Rename(name, moved))
		f.ok(os.Symlink(moved, name))
		if _, err := f.run.Files().Read("result.json"); err == nil {
			t.Errorf("read through link %s", rel)
		}
	}
	f := setup(t)
	f.ok(os.Remove(f.run.Output()))
	if _, err := f.run.Files().Read("result.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing output: %v", err)
	}
}

func TestApprovedDesignRequiresFrozenEvidence(t *testing.T) {
	f := setup(t)
	f.write(f.run.Output(), map[string]string{"overview.md": "draft"})
	f.ok(f.ImportDesign(todo, f.run.Files(), 1, []string{"overview.md"}))
	r := revisionWith(1, []string{"overview.md"})
	draft := r
	draft.Hashes = []string{DocumentHash("overview.md", []byte("draft"))}
	if err := f.PublishDesign(todo, draft); !errors.Is(err, ErrFrozen) {
		t.Fatalf("published a draft: %v", err)
	}
	r.Decision = project.DecisionApproved
	if _, err := f.ReadDesign(todo, r, "overview.md"); err == nil {
		t.Fatal("read an editable draft as the approved design")
	}
	if err := f.PublishDesign(todo, r); !errors.Is(err, ErrFrozen) {
		t.Fatalf("published without approval hashes: %v", err)
	}
}

func TestDropPartial(t *testing.T) {
	dir := t.TempDir()
	d := NewDisk(dir)
	if err := d.DropPartial(); err != nil {
		t.Fatalf("without projects: %v", err)
	}
	p := project.Project{DirName: "todo"}
	if err := d.Create(p); err != nil {
		t.Fatal(err)
	}
	root := d.ProjectDir(p)
	partial := func(c string) string { return ".projectbuilder-partial-" + strings.Repeat(c, 26) }
	for _, name := range []string{partial("A") + "/new/locked", partial("B") + "/new", partial("C") + "/old", partial("C") + "/new", partial("E") + "/old/locked", ".projectbuilder-partial-mine", "repo.partial-backup", "staging-notes", "repo", "review-agy"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Chmod(filepath.Join(root, partial("A"), "new"), 0o500), os.WriteFile(filepath.Join(root, partial("D")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := d.DropPartial(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{partial("C"), partial("D"), ".projectbuilder-partial-mine", "design", "repo", "repo.partial-backup", "review-agy", "runs", "staging-notes", "tasks-001"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("left %v, want %v: %v", got, want, err)
	}
}
