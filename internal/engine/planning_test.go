package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestPlannerRetryGetsCleanCheckout(t *testing.T) {
	b := newBench(t)
	seen := make(chan bool, 1)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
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

func TestQuotaRetryWithMissingOutput(t *testing.T) {
	b := newBench(t)
	b.engine.LimitCooldown = time.Millisecond
	var output string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		scratch := filepath.Join(turn.WorkDir, "partial.txt")
		if output == "" {
			output = turn.OutputDir
			if err := os.WriteFile(scratch, []byte("draft"), 0600); err != nil {
				return nil, err
			}
			if err := os.Remove(output); err != nil {
				return nil, err
			}
			return &agent.Result{SessionID: "draft"}, &agent.LimitError{Agent: simulated.Name}
		}
		if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) || turn.SessionID != "draft" || output == turn.OutputDir || !strings.Contains(turn.Prompt, turn.OutputDir) || !strings.Contains(turn.Prompt, "checkout was reset") {
			t.Error("missing output did not trigger a full retry from the checkpoint")
		}
		return run(ctx, turn)
	}
	b.start()
	b.expect(b.create("Resume with missing output"), project.PhasePlanning, project.StateWaiting)
}
