package project

import "testing"

func TestSessionCostIncludesInterruptedAndUnpricedTurns(t *testing.T) {
	i := newSession(t).s.Project.Improvement
	r := Run{Session: i.Current().Session, StartedAt: t0, Status: RunInterrupted, RunUsage: RunUsage{CostUSD: new(0.25)}}
	failed := r
	failed.Status, failed.CostUSD = RunFailed, nil
	if spent, unknown := i.Spend([]Run{r, failed}); spent != 0.25 || !unknown {
		t.Fatal(spent, unknown)
	}
	running, other := failed, failed
	running.Status, other.Session = RunRunning, "other"
	if spent, unknown := i.Spend([]Run{r, running, other}); spent != 0.25 || unknown {
		t.Fatal("counted a running turn or another session", spent, unknown)
	}
}

func TestReviewAuthority(t *testing.T) {
	for _, tc := range []struct {
		review  ReviewContext
		approve bool
	}{
		{ReviewContext{}, true},
		{ReviewContext{SimulatedReviewer: true}, false},
		{ReviewContext{SimulatedReviewer: true, SimulatedAuthors: true}, true},
	} {
		if tc.review.MayApprove() != tc.approve {
			t.Error(tc)
		}
		r := ProductReview{Verdict: VerdictPass}.ForReviewer(tc.review)
		if (r.Verdict == VerdictPass) != tc.approve {
			t.Error(r)
		}
	}
}

func TestUnclearScopeNeedsOwner(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage = "scope"
	i.Current().Settings.Delegated = true
	w.s.Project.Phase = PhaseApproval
	w.advance(ImprovementResult{Action: CheckScope, Verdict: "inconclusive"})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.Improvement.Stage != "build" {
		t.Fatal("did not escalate to owner")
	}
}
