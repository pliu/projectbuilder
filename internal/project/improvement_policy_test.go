package project

import (
	"errors"
	"slices"
	"testing"
)

func TestSessionCostIncludesInterruptedAndUnpricedTurns(t *testing.T) {
	i := newSession(t).s.Project.Improvement
	r := Run{Session: i.Current().Session, StartedAt: t0, Status: RunInterrupted, RunUsage: RunUsage{CostUSD: new(0.25)}}
	failed := r
	failed.Status, failed.CostUSD = RunFailed, nil
	if spent, unknown := i.Spend([]Run{r, failed}); spent != 0.25 || !unknown {
		t.Fatal(spent, unknown)
	}
}

func TestQueuedPlannerExpiresWithoutChangingHistory(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	w.s.PreviousBuilds = []Build{w.s.Build()}
	p.Phase = PhasePlanning
	p.Improvement.Stage = "build"
	p.Improvement.Current().Build = 2
	a := Next(w.s)
	queued := NewRun(w.s, a, w.now)
	c, err := Advance(w.s, a, Outcome{Now: p.Improvement.Deadline, Run: &queued, Result: ImprovementResult{Action: a.Kind, Limit: DeadlineReached}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Run.Status != RunInterrupted {
		t.Errorf("unstarted planner marked %s", c.Run.Status)
	}
	records := Records{Runs: []Run{{ID: "prior", Kind: RunPlan, Status: RunSucceeded}, *c.Run}, Revisions: []DesignRevision{{Number: 1}}, Events: []Event{{Type: EventDesignReady}}}
	h := records.History()
	if len(h) != 1 || h[0].Planner == nil || h[0].Planner.ID != "prior" {
		t.Fatal("expired planner erased prior history")
	}
}

func TestRankedProposalsAtLimit(t *testing.T) {
	for _, automatic := range []bool{true, false} {
		limit := DeadlineReached
		w := newSession(t)
		p := &w.s.Project
		p.Improvement.Current().Settings.Automatic = automatic
		w.advance(ImprovementResult{Action: InspectProduct})
		suggestion := Proposal{Title: "Simplify"}
		w.advance(ImprovementResult{Action: RankProposals, Proposals: []Proposal{suggestion}, LimitAfter: limit})
		if p.Improvement.Current().Selected != "" || slices.Contains(w.s.AllowedImprovements(w.now), SelectProposal) {
			t.Fatal("selection at limit", limit)
		}
		w.expect(PhaseCompleted, StateFinished, Wait)
		w.must(Improve{Version: p.Version, Operation: StartImprovement, Settings: p.Improvement.Current().Settings})
		if p.Improvement.repeated(suggestion) {
			t.Fatal("unattempted work suppressed")
		}
	}
}

func TestExpiredSelection(t *testing.T) {
	w := newSession(t)
	w.advance(ImprovementResult{Action: InspectProduct})
	w.advance(ImprovementResult{Action: RankProposals, Proposals: []Proposal{{Title: "A"}}})
	p := &w.s.Project
	w.now = p.Improvement.Deadline
	err := w.apply(Improve{Version: p.Version, Operation: SelectProposal, Proposal: p.Improvement.Current().Proposals[0].ID})
	if !errors.Is(err, ErrConflict) || slices.Contains(w.s.AllowedImprovements(w.now), SelectProposal) {
		t.Fatal("selection available after the deadline")
	}
	w.expect(PhaseCompleted, StateWaiting, Wait)
}

func TestReviewAuthority(t *testing.T) {
	for _, tc := range []struct {
		review                      ReviewContext
		approve, unchecked, checked bool
	}{
		{ReviewContext{}, true, false, true},
		{ReviewContext{SimulatedReviewer: true}, false, false, false},
		{ReviewContext{SimulatedReviewer: true, SimulatedAuthors: true}, true, true, true},
	} {
		if tc.review.MayApprove() != tc.approve || tc.review.canPromote(ImprovementSettings{}) != tc.unchecked || tc.review.canPromote(ImprovementSettings{Check: "test"}) != tc.checked {
			t.Error(tc)
		}
		r := ProductReview{Verdict: VerdictPass}.ForReviewer(tc.review)
		if (r.Verdict == VerdictPass) != tc.approve {
			t.Error(r)
		}
	}
}

func TestImprovementScopeAndDecision(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage = "scope"
	i.Current().Settings.Automatic = true
	w.s.Project.Phase = PhaseApproval
	w.advance(ImprovementResult{Action: CheckScope, Verdict: "inconclusive"})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.Improvement.Stage != "build" {
		t.Fatal("did not escalate to owner")
	}
	w.s.Project.Phase = PhaseImplementation
	w.s.Project.State = StateActive
	i = w.s.Project.Improvement
	i.Stage = "evaluate"
	i.Current().Diff = "diff"
	i.Current().After = &Measurement{}
	w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: "pass"})
	w.expect(PhaseImplementation, StateWaiting, Wait)
	if w.s.Project.Improvement.Stage != "decision" {
		t.Fatal("automatically accepted without verification")
	}
}

func TestRejectionPreservesEvaluationEvidence(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	w.s.PreviousBuilds = []Build{w.s.Build()}
	p.Phase = PhaseImplementation
	p.Improvement.Stage = "evaluate"
	p.Improvement.Current().Build = 2
	c := p.Improvement.Current()
	c.After = &Measurement{}
	c.Diff = "change"
	c.Settings.MaxCycles = 1
	w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: "inconclusive", Summary: "Missing timing comparison"})
	w.must(Improve{Operation: RejectImprovement, Version: p.Version, Text: "Rejected by owner"})
	if c := p.Improvement.Current(); c.Evaluation != "Missing timing comparison" || c.Reason != "Rejected by owner" {
		t.Error("lost evaluation rationale in cycle history")
	}
}

func TestFinalEvaluationStopsAtDeadline(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	p.Phase = PhaseImplementation
	i := p.Improvement
	i.Stage = ImprovementEvaluate
	c := i.Current()
	c.Build, c.After, c.Diff = 2, &Measurement{}, "code"
	w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: VerdictPass, LimitAfter: DeadlineReached})
	if slices.Contains(w.s.AllowedImprovements(w.now), RerunEvaluation) {
		t.Fatal("allowed evaluation after deadline")
	}
	w.must(Improve{Version: p.Version, Operation: AcceptImprovement})
	w.advance(ImprovementResult{Action: PromoteCandidate})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if len(p.Improvement.Cycles) != 1 || p.Improvement.Current().Decision != CycleAccepted {
		t.Fatal("extra cycle after final evaluation")
	}
}

func TestEvaluationLimitsPreserveOwnerDecision(t *testing.T) {
	for _, tc := range []struct {
		name string
		exit int
	}{
		{"deadline", 0},
		{"failed rerun at deadline", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSession(t)
			p := &w.s.Project
			p.Phase = PhaseImplementation
			i := p.Improvement
			i.Stage = ImprovementEvaluate
			c := i.Current()
			c.Build, c.Diff, c.After = 2, "change", &Measurement{Log: "original"}
			result := ImprovementResult{Action: EvaluateCandidate, Verdict: VerdictPass, Summary: "original verdict"}
			w.advance(result)
			w.must(Improve{Version: p.Version, Operation: RerunEvaluation})
			w.advance(ImprovementResult{Action: MeasureCandidate, Measurement: &Measurement{Log: "new", Exit: tc.exit}})
			w.now = i.Deadline
			w.advance(ImprovementResult{Action: EvaluateCandidate, Limit: DeadlineReached})
			w.expect(PhaseImplementation, StateWaiting, Wait)
			c = p.Improvement.Current()
			if c.After.Log != "original" || c.Rerun != nil || c.Evaluation != "original verdict" {
				t.Fatal("lost the previous comparison")
			}
			ops := w.s.AllowedImprovements(w.now)
			if slices.Contains(ops, AcceptImprovement) != (tc.exit == 0) || !slices.Contains(ops, RejectImprovement) || slices.Contains(ops, RerunEvaluation) {
				t.Fatal(ops)
			}
			if err := w.apply(Improve{Version: p.Version, Operation: RerunEvaluation}); !errors.Is(err, ErrConflict) {
				t.Fatalf("rerun allowed at limit: %v", err)
			}
		})
	}
}
