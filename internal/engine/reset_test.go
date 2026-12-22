package engine

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// cancellingStore calls a function when the engine has finished its recovery and is
// about to start the workers.
type cancellingStore struct {
	store.Store
	before func()
}

func (c cancellingStore) ActiveProjectIDs(ctx context.Context) ([]string, error) {
	c.before()
	return c.Store.ActiveProjectIDs(ctx)
}

// A human can stop an active project before its worker resets the repo.
func TestCancelDuringStart(t *testing.T) {
	b, id := stoppedReview(t, project.Pause{})
	if err := b.commitCommand(t.Context(), id, project.Resume{}); err != nil {
		t.Fatal(err)
	}
	b.restart(func(e *Engine) {
		e.Store = cancellingStore{e.Store, func() {
			if err := b.commitCommand(t.Context(), id, project.Cancel{Build: 1}); err != nil {
				t.Error(err)
			}
		}}
	})
	b.start()
	b.stop()
	b.expectCleanRepo(id)
}

// If the server dies while the design is being restored, its files are gone from the
// index.
func TestDesignIsRestoredAfterACrash(t *testing.T) {
	b, id := stoppedReview(t, project.Cancel{Build: 1})
	b.restart()
	b.start()
	b.stop()
	s := b.snapshot(id)
	task, ok := s.CurrentTask()
	if !ok || task.CheckpointSHA == "" {
		t.Fatalf("task %+v", task)
	}
	err := b.engine.whole(t.Context(), s.Project, task.CheckpointSHA, func(context.Context, string) error {
		b.git(id, "rm", "-r", "-q", "--cached", s.Project.DocsDir())
		return os.ErrClosed
	})
	if err == nil {
		t.Fatal("no error")
	}
	b.restart()
	b.start()
	b.expectCleanRepo(id)
}

// If the server dies while the design is being published, nothing of it stays, even in
// a repo that ignores the folder.
func TestPublishingIsUndoneAfterACrash(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	addFile(t, d, ".gitignore", "docs/\n")
	b.start()
	id := b.createFrom(d, "x")
	s := b.untilDesign(id)
	p := s.Project
	b.stop()
	err := b.engine.whole(t.Context(), p, p.BaseSHA, func(ctx context.Context, dir string) error {
		return cmp.Or(b.workspace.PublishDesign(p, 1, *s.Revision), gitops.Stage(ctx, dir, p.DocsDir()), os.ErrClosed)
	})
	if !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	b.restart()
	b.start()
	b.stop()
	b.expectCleanRepo(id)
	if _, err := os.Stat(filepath.Join(b.repo(id), p.DocsDir())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the design is still there: %v", err)
	}
}

// The note only says that there is something to undo. What to return to is stored.
func TestChangedResetFile(t *testing.T) {
	b, id := stoppedReview(t, project.Cancel{Build: 1})
	s := b.snapshot(id)
	for _, note := range []string{"", "nonsense", s.Project.BaseSHA} {
		if err := os.WriteFile(workspace.ResetFile(b.workspace, s.Project), []byte(note), 0o644); err != nil {
			t.Fatal(err)
		}
		b.restart()
		b.start()
		b.stop()
		b.expectCleanRepo(id)
		if got := b.git(id, "rev-parse", "HEAD"); got != s.Tasks[0].CheckpointSHA {
			t.Errorf("note %q: the repo is at %s", note, got)
		}
	}
}

// Once a project is completed, nothing is undone any more.
func TestNoteInCompletedProject(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "x")
	b.completed(s, done, done, done)
	b.stop()
	mine := filepath.Join(b.repo(id), "mine.txt")
	err := cmp.Or(os.WriteFile(mine, nil, 0o644), os.WriteFile(workspace.ResetFile(b.workspace, s.Project), nil, 0o644))
	if err != nil {
		t.Fatal(err)
	}
	b.restart()
	b.start()
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("the human's file: %v", err)
	}
}

// Nothing of a cancelled review stays, also if git ignores it.
func TestCancelledReviewLeavesNoIgnoredFiles(t *testing.T) {
	b := newBench(t)
	const extra = "docs/architecture/todo-app/extra.md"
	reviewing := make(chan struct{})
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "implement" {
			if err := os.WriteFile(filepath.Join(turn.WorkDir, ".gitignore"), []byte("extra.md\n"), 0o644); err != nil {
				return nil, err
			}
		}
		if h.Kind != "review" {
			return run(ctx, turn)
		}
		err := cmp.Or(
			os.WriteFile(filepath.Join(turn.WorkDir, extra), nil, 0o644),
			os.MkdirAll(filepath.Join(turn.WorkDir, "new"), 0o755),
			os.WriteFile(filepath.Join(turn.WorkDir, "new/.gitignore"), []byte("junk"), 0o644),
			os.WriteFile(filepath.Join(turn.WorkDir, "new/junk"), nil, 0o644))
		close(reviewing)
		<-ctx.Done()
		return nil, cmp.Or(err, ctx.Err())
	}
	id := b.approved(scratch, "x")
	<-reviewing
	b.command(id, project.Cancel{Build: 1})
	b.eventually("the review has ended", func() bool { return b.lastRun(id).Ended() })
	b.stop()
	b.expectCleanRepo(id)
	for _, name := range []string{extra, "new"} {
		if _, err := os.Stat(filepath.Join(b.repo(id), name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
}

// If work could not be saved, it is undone when the project stops and not at the next
// start, when the human may have gone on in the repo.
func TestHumanGoesOnAfterFailure(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "implement" {
			if err := os.WriteFile(filepath.Join(turn.WorkDir, "unreadable"), []byte("x"), 0); err != nil {
				return nil, err
			}
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "x")
	if s.Project.State != project.StateFailed {
		t.Fatalf("the project is %s", s.Project.State)
	}
	b.expectCleanRepo(id)
	mine := filepath.Join(b.repo(id), "mine.txt")
	if err := os.WriteFile(mine, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	b.command(id, project.Cancel{Build: 1})
	b.stop()
	b.restart()
	b.start()
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("the human's file: %v", err)
	}
}

// On a disk that ignores case, these folders of the user are also the design's.
func TestDesignBesideSimilarFolder(t *testing.T) {
	for _, name := range []string{"Docs/guide.md", "docs/Architecture/guide.md"} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			_, d := remote(t)
			addFile(t, d, name, "mine")
			id, s := b.build(d, "x")
			b.completed(s, done, done, done)
			b.expectCleanRepo(id)
			if got := b.git(id, "show", "HEAD:"+name); got != "mine" {
				t.Errorf("the user's file is %q", got)
			}
			b.git(id, "cat-file", "-e", s.Project.DesignCommit+":"+s.Project.DocsDir()+"/overview.md")
			if got := b.git(id, "diff", "--name-only", s.Project.DesignCommit, "HEAD"); got != "simulated/task-1.md\nsimulated/task-2.md\nsimulated/task-3.md" {
				t.Errorf("changed since the design: %s", got)
			}
		})
	}
}

// addFile commits a file to the repo that a project will start from.
func addFile(t *testing.T, d project.Draft, name, content string) {
	t.Helper()
	work := t.TempDir()
	runGit(t, work, "clone", "-q", d.RepoURL, ".")
	file := filepath.Join(work, name)
	if err := cmp.Or(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(content), 0o644)); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", ".")
	runGit(t, work, "-c", "user.name=x", "-c", "user.email=x", "commit", "-q", "-m", "Add a file")
	runGit(t, work, "push", "-q")
}

// A cancel must not kill git while it commits, since that leaves locks behind.
func TestCancelWhileCommitting(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"Add the architecture", "Task 1: correctness", "Task 1: Storage"} {
		t.Run(message, func(t *testing.T) {
			// A stand-in for git that takes its time for this commit.
			bin := t.TempDir()
			script := `#!/bin/sh
case "$*" in
*commit-tree*"$SLOW_COMMIT"*) touch "$SLOW_DIR/started"; sleep 1; "$REAL_GIT" "$@"; code=$?; touch "$SLOW_DIR/finished"; exit $code;;
esac
exec "$REAL_GIT" "$@"
`
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("REAL_GIT", real)
			t.Setenv("SLOW_COMMIT", message)
			t.Setenv("SLOW_DIR", bin)
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			b := newSerialBench(t)
			id := b.approved(scratch, "x")
			exists := func(name string) bool { _, err := os.Stat(filepath.Join(bin, name)); return err == nil }
			b.eventually("git commits", func() bool { return exists("started") })
			b.command(id, project.Cancel{Build: 1})
			b.stop()
			if !exists("finished") {
				t.Error("git was killed")
			}
			b.restart()
			b.start()
			b.stop()
			if got, want := b.git(id, "rev-parse", "HEAD"), b.snapshot(id).SavedCommit(); got != want {
				t.Errorf("discarded commit %s still checked out after restart, want %s", got, want)
			}
		})
	}
}

// An agent could replace the project folder with a link to another one.
func TestResetFileStaysInProjectFolder(t *testing.T) {
	b, id := stoppedReview(t, project.Cancel{Build: 1})
	p := b.snapshot(id).Project
	dir, outside := filepath.Dir(workspace.ResetFile(b.workspace, p)), t.TempDir()
	b.rename(dir, dir+".away")
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	if err := b.workspace.MarkReset(p, "sha"); err == nil {
		t.Error("no error")
	}
	if files, err := os.ReadDir(outside); err != nil || len(files) > 0 {
		t.Errorf("written outside: %v, %v", files, err)
	}
}

// Agents can write to the project folder.
func TestPlantedResetFile(t *testing.T) {
	b, id := stoppedReview(t, project.Cancel{Build: 1})
	file := workspace.ResetFile(b.workspace, b.snapshot(id).Project)
	outside := filepath.Join(t.TempDir(), "x")
	for name, plant := range map[string]func() error{
		"folder": func() error {
			t.Cleanup(func() {
				moved, _ := filepath.Glob(file + "-*")
				for _, name := range moved {
					os.Chmod(name, 0o755) // so that the test's folder can be removed
				}
			})
			return cmp.Or(os.MkdirAll(filepath.Join(file, "x"), 0o755), os.Chmod(file, 0o555))
		},
		"pipe": func() error { return syscall.Mkfifo(file, 0o644) },
		"link": func() error { return os.Symlink(outside, file) },
	} {
		if err := os.WriteFile(outside, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if err := plant(); err != nil {
			t.Fatal(err)
		}
		b.restart()
		b.start() // does not wait for the pipe
		b.stop()
		b.expectCleanRepo(id)
		if err := b.workspace.MarkReset(b.snapshot(id).Project, "sha"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != "sha" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
		if got, err := os.ReadFile(outside); err != nil || string(got) != "mine" {
			t.Errorf("%s: the file outside is %q, %v", name, got, err)
		}
	}
}
