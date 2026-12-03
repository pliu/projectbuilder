package engine

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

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
			if err := b.commitCommand(t.Context(), id, project.Cancel{}); err != nil {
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
	b, id := stoppedReview(t, project.Cancel{})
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

// Agents can write to the project folder.
func TestPlantedResetFile(t *testing.T) {
	b, id := stoppedReview(t, project.Cancel{})
	file := workspace.ResetFile(b.workspace, b.snapshot(id).Project)
	outside := filepath.Join(t.TempDir(), "x")
	for name, plant := range map[string]func() error{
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
		if err := b.engine.needsReset(b.snapshot(id).Project, "sha"); err != nil {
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
