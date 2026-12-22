package sqlite

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

func TestDiscardedPlannerCannotResumeAfterContinue(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "race.db"))
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, ev, err := project.New(project.Draft{Details: project.Details{Name: "x"}, Source: project.SourceGit, RepoURL: "/repo", Brief: "first candidate", Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"}}, "owner", time.Now())
	must(err)
	p.Phase = project.PhasePlanning
	p.BaseSHA = "original"
	p.Improvement = &project.Improvement{Stage: "build", Cycles: []project.Cycle{{Number: 1, Session: "first", Base: "original", Build: 1}}}
	must(s.CreateProject(ctx, p, ev))
	snap := func() project.Snapshot { ss, err := s.Snapshot(ctx, p.ID); must(err); return ss }
	r := project.NewRun(snap(), project.Next(snap()), time.Now())
	r.Status = project.RunRunning
	r.StartedAt = time.Now()
	must(s.CreateRun(ctx, r, project.Event{ProjectID: p.ID, Type: project.EventRunChanged, CreatedAt: time.Now(), Actor: project.ActorSystem}))
	apply := func(req project.Request) {
		ch, err := project.Apply(snap(), project.Command{Request: req, Now: time.Now(), Actor: "owner"})
		must(err)
		must(s.Commit(ctx, p.ID, ch))
	}
	apply(project.Improve{Version: p.Version, Operation: "discard"})
	apply(project.Continue{Revision: 0, Brief: "manual"})
	// The cancelled turn finishes recording usage after Continue
	// has already cleared the prior planner conversation.
	must(s.RecordUsage(ctx, r.ID, project.RunUsage{}, project.Conversation{ConversationKey: r.Conversation(), Agent: r.Agent, SessionID: "from-discarded-candidate"}))
	next := project.NewRun(snap(), project.Next(snap()), time.Now())
	old, err := s.Conversation(ctx, next.Conversation())
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("new brief=%s, planner loads %q err=%v", snap().Project.Brief, old.SessionID, err)
	}
}

func TestDecisionAfterInterruptedRerunSurvivesRestart(t *testing.T) {
	for _, exit := range []int{0, 7} {
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "decision.db")
		db := open(t, path)
		now := time.Now()
		p, ev, err := project.New(project.Draft{
			Details: project.Details{Name: "Candidate"}, Source: project.SourceNew, Brief: "First",
			Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"},
		}, "owner", now)
		if err != nil {
			t.Fatal(err)
		}
		p.Phase = project.PhaseImplementation
		p.Improvement = &project.Improvement{
			Stage: project.ImprovementEvaluate, Deadline: now.Add(time.Hour),
			Cycles: []project.Cycle{{
				Session: "session", Number: 1, Build: 1,
				Verdict: project.VerdictPass, After: &project.Measurement{Log: "previous"},
				Rerun: &project.Measurement{Exit: exit},
			}},
		}
		if err := db.CreateProject(ctx, p, ev); err != nil {
			t.Fatal(err)
		}
		r, err := db.Work(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		result := project.ImprovementResult{Action: project.EvaluateCandidate, Limit: project.DeadlineReached}
		change, err := project.Advance(r.Snapshot(), project.Action{Kind: result.Action}, project.Outcome{Now: now, Result: result})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Commit(ctx, p.ID, change); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		s, err := open(t, path).Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		c := s.Project.Improvement.Current()
		ops := s.AllowedImprovements(now)
		if c.Rerun != nil || c.After == nil || c.After.Log != "previous" ||
			!slices.Contains(ops, project.RejectImprovement) ||
			slices.Contains(ops, project.RerunEvaluation) || slices.Contains(ops, project.AcceptImprovement) != (exit == 0) {
			t.Errorf("exit %d: restored comparison %+v, operations %v", exit, c, ops)
		}
	}
}

func TestLegacyCostBlocks(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "old.db"))
	ctx := t.Context()
	for _, block := range []string{"budget", "unknown_cost"} {
		p, ev, err := project.New(project.Draft{Details: project.Details{Name: block}, Source: project.SourceNew, Brief: "Test", Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"}}, "owner", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		p.State = project.StateWaiting
		p.Improvement = &project.Improvement{Stage: project.ImprovementSelect, BlockedBy: project.ImprovementLimit(block), StopReason: "old cost block", Cycles: []project.Cycle{{Number: 1, Session: "first", Proposals: []project.Proposal{{Title: "Keep this proposal", Status: "open"}}}}}
		if err := db.CreateProject(ctx, p, ev); err != nil {
			t.Fatal(err)
		}
		s, err := db.Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s.Project.State != project.StateWaiting || s.Project.Improvement.StopReason != "" || !slices.Contains(s.AllowedImprovements(time.Now()), project.SelectProposal) {
			t.Fatal(s.Project)
		}
	}
}
