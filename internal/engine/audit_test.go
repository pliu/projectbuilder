package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

func TestAuditDelivery(t *testing.T) {
	b := newSerialBench(t)
	b.hosting.nextErr = hosting.ErrBadToken
	dir, d := remote(t)
	d.GitHub, d.DeliverSimulated = true, true
	id, s := b.build(d, "x")
	if s.Project.State != project.StateFailed || s.Project.Phase != project.PhaseDelivery {
		t.Fatal(s.Project)
	}
	reviewed := s.Tasks[len(s.Tasks)-1].CommitSHA
	ref := s.Project.WorkBranch
	if got := runGit(t, dir, "rev-parse", ref); got != reviewed {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(b.repo(id), "unreviewed.txt"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	b.git(id, "add", "unreviewed.txt")
	b.git(id, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "local experiment")
	extra := b.git(id, "rev-parse", "HEAD")
	b.command(id, project.Retry{})
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	if b.git(id, "rev-parse", "HEAD") != extra {
		t.Error("local experiment was overwritten")
	}
	if got := runGit(t, dir, "rev-parse", ref); got != reviewed {
		t.Errorf("pushed local experiment %s instead of %s", got, reviewed)
	}
}

func TestAuditPlanner(t *testing.T) {
	b := newSerialBench(t)
	seen := make(chan bool, 1)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h roles.Header, run runFunc) (*agent.Result, error) {
		path := filepath.Join(turn.WorkDir, "draft.txt")
		if h.Kind == "plan" && h.Attempt == 1 {
			if err := os.WriteFile(path, []byte("scratch"), 0600); err != nil {
				return nil, err
			}
			return nil, errors.New("crash")
		}
		if h.Kind == "plan" {
			_, err := os.Stat(path)
			seen <- err == nil
		}
		return run(ctx, turn)
	}
	b.start()
	id := b.create("x")
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	if <-seen {
		t.Error("retry saw file from crashed planner")
	}
}

func TestAuditDesign(t *testing.T) {
	b := newSerialBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h roles.Header, run runFunc) (*agent.Result, error) {
		r, err := run(ctx, turn)
		if err != nil || h.Kind != "plan" || h.Round != 2 {
			return r, err
		}
		file := filepath.Join(turn.OutputDir, "result.json")
		buf, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var obj map[string]any
		if err := json.Unmarshal(buf, &obj); err != nil {
			return nil, err
		}
		obj["documents"] = append(obj["documents"].([]any), map[string]string{"file": "extra/.git/notes.md", "title": "Notes"})
		buf, err = json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(file, buf, 0600); err != nil {
			return nil, err
		}
		dir := filepath.Join(turn.OutputDir, "extra", ".git")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		return r, os.WriteFile(filepath.Join(dir, "notes.md"), []byte("approved extra notes"), 0600)
	}
	b.start()
	id := b.create("x")
	s := b.settle(id)
	for s.Project.Phase == project.PhasePlanning && s.Project.State == project.StateWaiting {
		b.command(id, project.SubmitAnswers{Round: s.Round.Number})
		s = b.settle(id)
	}
	if s.Project.State != project.StateFailed || !strings.Contains(s.Project.Error, ".git") {
		t.Fatalf("expected rejection before review, got %+v", s.Project)
	}
}

func TestAuditExpiredHold(t *testing.T) {
	b := newSerialBench(t)
	g := b.engine.gates[b.agent.Name()]
	g.free = 0
	defer g.release()
	b.start()
	id := b.create("x")
	b.eventually("queued", func() bool { return len(b.runs(id)) == 1 })
	g.hold(time.Now().Add(2 * time.Second))
	b.eventually("hold recorded", func() bool { return !b.runs(id)[0].NotBefore.IsZero() })
	b.eventually("expired hold cleared while queued", func() bool {
		run := b.runs(id)[0]
		return !time.Now().Before(g.holdUntil()) && run.Status == project.RunQueued && run.NotBefore.IsZero()
	})
}
