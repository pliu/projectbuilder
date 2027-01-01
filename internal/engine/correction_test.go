package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

const designFile = "docs/architecture/todo-app/overview.md"

func proposeEdit(turn agent.Turn, hint string) error {
	path := filepath.Join(turn.WorkDir, designFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path, append(data, []byte("\n"+hint+"\n")...), 0600); err != nil {
		return err
	}
	out := filepath.Join(turn.OutputDir, "result.json")
	data, err = os.ReadFile(out)
	if err != nil {
		return err
	}
	var v map[string]any
	if err = json.Unmarshal(data, &v); err != nil {
		return err
	}
	v["design_corrections"] = []map[string]string{{"file": "overview.md", "summary": "Replace the hint", "reason": "Playtest evidence"}}
	data, err = json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(out, data, 0600)
}

func TestDesignCorrection(t *testing.T) {
	b := newBench(t)
	const hint = "ONE RELAY CAN HOLD BOTH BRIDGES"
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		result, err := run(ctx, turn)
		if err != nil {
			return result, err
		}
		if h.Kind == "implement" && h.Task == 1 {
			return result, proposeEdit(turn, hint)
		}
		if h.Kind == "scope" {
			if !strings.Contains(turn.Prompt, "+"+hint) || !strings.Contains(turn.Prompt, "Playtest evidence") {
				return result, fmt.Errorf("missing proposal: %s", turn.Prompt)
			}
			return result, os.WriteFile(filepath.Join(turn.WorkDir, designFile), []byte("reviewer edit"), 0600)
		}
		if h.Kind == "review" || h.Kind == "evaluate" || h.Kind == "implement" {
			data, err := os.ReadFile(filepath.Join(turn.WorkDir, designFile))
			if err != nil || !strings.Contains(string(data), hint) {
				return result, fmt.Errorf("lost correction: %s, %v", data, err)
			}
		}
		return result, nil
	}
	id, s := b.build(scratch, "Improve the hint")
	b.completed(s, done, done, done)
	v := s.Project.Work.Current().LastCorrection()
	if v == nil || v.State != project.CorrectionApproved || v.Commit != s.Tasks[0].CommitSHA || v.ProposedAt.IsZero() || v.DecidedAt.IsZero() || v.Reviewer == "" || v.Review == "" {
		t.Fatalf("missing audit: %+v", v)
	}
	original, err := b.control().Design(t.Context(), id, 1, "overview.md")
	if err != nil || strings.Contains(string(original.Text), hint) {
		t.Fatalf("changed approval: %s %v", original.Text, err)
	}
	current, err := b.control().DesignAt(t.Context(), id, 1, "overview.md", v.Checkpoint)
	if err != nil || !strings.HasSuffix(string(current.Text), hint+"\n") || strings.TrimSpace(string(current.Text)) != b.git(id, "show", "main:"+designFile) {
		t.Fatalf("wrong current design: %s, %v", current.Text, err)
	}
}

func TestCorrectionDecision(t *testing.T) {
	for _, op := range []project.WorkOperation{project.ApproveCorrection, project.RejectCorrection} {
		t.Run(string(op), func(t *testing.T) {
			b := newBench(t)
			b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
				if h.Kind == "scope" {
					return &agent.Result{}, os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(`{"decision":"owner","reason":"This changes scope."}`), 0600)
				}
				result, err := run(ctx, turn)
				if err != nil || h.Kind != "implement" || h.Task != 1 {
					return result, err
				}
				if strings.Contains(turn.Prompt, "The owner rejected") {
					if !strings.Contains(turn.Prompt, "Keep the old hint") {
						return result, errors.New("lost feedback")
					}
					return result, nil
				}
				return result, proposeEdit(turn, "different scope")
			}
			id, s := b.build(scratch, "x [sim:one-task]")
			v := s.Project.Work.Current().LastCorrection()
			if v == nil || v.State != project.CorrectionOwner || s.Project.State != project.StateWaiting || s.Tasks[0].CheckpointSHA != v.Base {
				t.Fatalf("unreviewed checkpoint: %+v %s", v, s.Project.Error)
			}
			b.stopAndRestart()
			if _, err := b.control().DesignAt(t.Context(), id, 1, "overview.md", v.Checkpoint); err == nil {
				t.Fatal("unapproved design exposed as current")
			}
			if err := b.control().Do(t.Context(), id, project.Operate{Version: s.Project.Version, Operation: op, Proposal: "other"}); !errors.Is(err, project.ErrConflict) {
				t.Fatalf("stale decision: %v", err)
			}
			b.command(id, project.Operate{Operation: op, Proposal: v.Checkpoint, Text: "Keep the old hint"})
			s = b.settle(id)
			b.completed(s, done)
			v = s.Project.Work.Current().LastCorrection()
			if v.Owner == "" || v.Note == "" || v.Review == "" || (v.State == project.CorrectionApproved) != (op == project.ApproveCorrection) || strings.Contains(b.git(id, "show", "main:"+designFile), "different scope") != (op == project.ApproveCorrection) {
				t.Fatalf("wrong outcome: %+v", v)
			}
		})
	}
}
