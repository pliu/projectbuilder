package project

import (
	"errors"
	"slices"
	"testing"
)

func TestAuditPublication(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	p.Delivery = DeliveryPullRequest
	w.s.PreviousBuilds = []Build{{Number: 1, EndSHA: "good", LastTask: 1}, {Number: 2, EndSHA: "better", LastTask: 2}}
	w.s.Tasks = append(w.s.Tasks, Task{Number: 2, Status: TaskDone, CommitSHA: "better"}, Task{Number: 3, Status: TaskDone, CommitSHA: "rejected"})
	p.Brief = "Rejected work"
	p.State = StateFinished
	p.Improvement = &Improvement{Stage: "finished", Unpublished: []int{2}, Cycles: []Cycle{{Build: 2, Decision: "accepted", Candidate: "better"}, {Build: 3, Decision: "rejected", Candidate: "rejected"}}}
	w.must(Improve{Operation: PublishImprovements, Version: p.Version})
	w.advance(ImprovementResult{Action: PublishAccepted, Published: Delivered{PRURL: "pr-for-build-2", PRTitle: "publish", PRBody: "Accepted change"}})
	if w.s.Accepted().PRURL != "pr-for-build-2" || w.s.Build().PRURL != "" {
		t.Error("publication attributed to rejected build")
	}
}

func TestAuditBlockedPromotion(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	w.s.PreviousBuilds = []Build{w.s.Build()}
	p.Phase = PhaseImplementation
	p.BaseSHA = "good"
	c := p.Improvement.Current()
	c.Build = 2
	c.Candidate = "missing"
	p.Improvement.Stage = "promote"
	w.advance(Failed{Kind: FailureFatal, Message: "cannot recover candidate commit"})
	if !slices.Contains(AllowedActions(w.s), ActionRetry) || !slices.Contains(w.s.AllowedImprovements(w.now), DiscardImprovement) {
		t.Error("no recovery operation besides retry")
	}
}

func TestAuditDecisionEvidence(t *testing.T) {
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

func TestAuditBudget(t *testing.T) {
	i := newSession(t).s.Project.Improvement
	i.Current().Settings.Budget = 1.31
	var runs []Run
	for _, cost := range []float64{0.05, 0.05, 0.21, 0.16, 0.48, 0.18, 0.18} {
		runs = append(runs, Run{Session: i.Current().Session, StartedAt: t0, RunUsage: RunUsage{CostUSD: &cost}})
	}
	if i.Limit(t0, runs[:len(runs)-1]) != "" {
		t.Fatal("stopped below the cap")
	}
	if i.Limit(t0, runs) == "" {
		spent, _ := i.Spend(runs)
		t.Errorf("another turn allowed at $1.31, reported %.17f", spent)
	}
}

func TestAuditQueuedDeadline(t *testing.T) {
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

func TestAuditExpiredRerun(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	w.s.PreviousBuilds = []Build{w.s.Build()}
	p.Phase, p.State = PhaseImplementation, StateWaiting
	i := p.Improvement
	i.Stage = "decision"
	c := i.Current()
	c.Build, c.Verdict, c.After = 2, "inconclusive", &Measurement{}
	w.now = i.Deadline
	if err := w.apply(Improve{Version: p.Version, Operation: RerunEvaluation}); errors.Is(err, ErrConflict) {
		w.expect(PhaseImplementation, StateWaiting, Wait)
		return
	}
	t.Fatal("rerun allowed after deadline")
}

func TestRerunDeadlineKeepsPreviousDecision(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	p.Phase, p.State = PhaseImplementation, StateWaiting
	i := p.Improvement
	i.Stage = ImprovementDecision
	c := i.Current()
	c.Build, c.Verdict, c.After, c.Evaluation = 2, VerdictPass, &Measurement{Log: "original"}, "original verdict"
	w.must(Improve{Version: p.Version, Operation: RerunEvaluation})
	w.advance(ImprovementResult{Action: MeasureCandidate, Measurement: &Measurement{Log: "new"}})
	w.now = i.Deadline
	w.advance(ImprovementResult{Action: EvaluateCandidate, Limit: DeadlineReached})
	w.expect(PhaseImplementation, StateWaiting, Wait)
	c = p.Improvement.Current()
	if c.After.Log != "original" || c.Rerun != nil || c.Evaluation != "original verdict" || !slices.Contains(w.s.AllowedImprovements(w.now), AcceptImprovement) {
		t.Fatal("previous decision unavailable")
	}
}

func TestFinalEvaluationStopsAtBudget(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	p.Phase = PhaseImplementation
	i := p.Improvement
	i.Stage = ImprovementEvaluate
	c := i.Current()
	c.Build, c.After, c.Diff = 2, &Measurement{}, "code"
	w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: VerdictPass, LimitAfter: SpendingReached})
	if slices.Contains(w.s.AllowedImprovements(w.now), RerunEvaluation) {
		t.Fatal("allowed paid evaluation at cap")
	}
	w.must(Improve{Version: p.Version, Operation: AcceptImprovement})
	w.advance(ImprovementResult{Action: PromoteCandidate})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if len(p.Improvement.Cycles) != 1 || p.Improvement.Current().Decision != CycleAccepted {
		t.Fatal("extra cycle after final evaluation")
	}
}

func TestProgressAfterRejectedBuild(t *testing.T) {
	for _, status := range []TaskStatus{TaskDone, TaskDoneWithIssues} {
		s := Snapshot{Project: Project{Phase: PhaseCompleted, Improvement: &Improvement{Cycles: []Cycle{{Build: 2, Decision: CycleRejected}, {Build: 3, Decision: CycleDiscarded}}}},
			PreviousBuilds: []Build{{Number: 1, LastTask: 1}, {Number: 2, LastTask: 2}}, Tasks: []Task{{Number: 1, Status: status}, {Number: 2, Status: TaskDoneWithIssues}}}
		if tasks := s.ProgressTasks(); len(tasks) != 1 || tasks[0].Number != 1 || tasks[0].Status != status {
			t.Fatal(tasks)
		}
		s.Project.Improvement.Cycles = append([]Cycle{{Build: 1, Decision: CycleRejected}}, s.Project.Improvement.Cycles...)
		if len(s.ProgressTasks()) != 0 {
			t.Fatal("imported baseline has tasks")
		}
	}
}

func TestFailedRerunCheckVetoesAcceptanceAtDeadline(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	p.Phase = PhaseImplementation
	i := p.Improvement
	i.Stage = ImprovementEvaluate
	c := i.Current()
	c.Build, c.Verdict, c.After, c.Rerun = 2, VerdictPass, &Measurement{Log: "previous"}, &Measurement{Exit: 1}
	w.now = i.Deadline
	w.advance(ImprovementResult{Action: EvaluateCandidate, Limit: DeadlineReached})
	if slices.Contains(w.s.AllowedImprovements(w.now), AcceptImprovement) || p.Improvement.Current().After.Log != "previous" {
		t.Fatal("failed check bypassed or previous evidence lost")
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
