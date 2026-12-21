package project

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func newSession(t *testing.T) *world {
	w := newWorld(t)
	w.s.Project.Phase = PhaseCompleted
	w.s.Project.State = StateFinished
	w.s.Project.CurrentRevision = 1
	w.s.Tasks = []Task{{Number: 1, Status: TaskDone, CommitSHA: "good"}}
	w.must(Improve{Version: w.s.Project.Version, Operation: "start", Settings: ImprovementSettings{
		Mission: "Simplify entry", Scope: "Entry form only", Strategy: "simplify", MaxCycles: 3, Minutes: 90, Budget: 5,
	}})
	return w
}

func TestImprovementOwnershipAndStaleCommands(t *testing.T) {
	w := newSession(t)
	before := w.s.Project
	if err := w.apply(Continue{Revision: 1, Brief: "Other changes"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Improve{Operation: "steer", Text: "Accessibility", Version: before.Version})
	if !w.s.Project.OnlySteeredSince(before) || before.Improvement.NextMission != "" {
		t.Fatal("steering mutated the snapshot or invalidated active work")
	}
	if err := w.apply(Improve{Operation: "discard", Version: before.Version}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Pause{})
	w.must(Resume{})
	if w.s.Project.OnlySteeredSince(before) {
		t.Fatal("an interrupted result remains valid")
	}
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Continue{Revision: 1, Brief: "New work"})
	if w.s.Project.BaseSHA != "good" {
		t.Fatal("lost baseline")
	}
}

func TestImprovementLimits(t *testing.T) {
	i := newSession(t).s.Project.Improvement
	known := 2.5
	r := Run{Session: i.Current().Session, StartedAt: t0, Status: RunInterrupted, RunUsage: RunUsage{CostUSD: &known}}
	if i.Limit(i.Deadline, nil) != DeadlineReached {
		t.Fatal("deadline ignored")
	}
	if i.Limit(t0, []Run{r}) != "" {
		t.Fatal("stopped too early")
	}
	if i.Limit(t0, []Run{r, r}) != SpendingReached {
		t.Fatal("interrupted turns not accounted for")
	}
	r.Status = RunFailed
	r.CostUSD = nil
	if i.Limit(t0, []Run{r}) != UnknownCost {
		t.Fatal("unpriced failure ignored")
	}
	r.Status = RunLimited
	if i.Limit(t0, []Run{r}) != UnknownCost {
		t.Fatal("missing price treated as free")
	}
	r.CostUSD = new(0.0)
	if i.Limit(t0, []Run{r}) != NoLimit {
		t.Fatal("explicit zero price treated as unknown")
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

func TestAbandonedRevision(t *testing.T) {
	w := newWorld(t)
	w.s.Project.Phase = PhasePlanning
	w.s.Project.CurrentRevision = 2
	w.s.Revision = &DesignRevision{Number: 2, Comments: []Comment{{ID: "abandoned"}}}
	w.s.PreviousBuilds = []Build{{Number: 1, Revision: 1, EndSHA: "good"}, {Number: 2, Revision: 2}}
	w.s.Project.Improvement = &Improvement{Stage: "finished", Cycles: []Cycle{{Build: 2, Decision: "discarded"}}}
	if w.s.AcceptedPrevious().EndSHA != "good" {
		t.Fatal("lost accepted baseline")
	}
	w.advance(DesignWritten{Summary: "Fresh design", Documents: []Document{{Path: "overview.md"}}})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.CurrentRevision != 3 {
		t.Fatal("reused a revision")
	}
}

func TestImprovementStopsAfterTwoRejections(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Current().Decision = "rejected"
	i.Cycles = append(i.Cycles, Cycle{Settings: i.Current().Settings, Number: 2})
	i.Stage = "decision"
	w.s.Project.State = StateWaiting
	w.must(Improve{Operation: "reject", Version: w.s.Project.Version})
	if w.s.Project.Improvement.Live() {
		t.Fatal("rejections did not end session")
	}
}

func TestImprovementNoOp(t *testing.T) {
	w := newSession(t)
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "No issue"})
	w.advance(ImprovementResult{Action: RankProposals, Summary: "No opportunities"})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.BuildNumber() != 1 || w.s.Accepted().EndSHA != "good" || !w.s.Project.Improvement.Deadline.Equal(t0.Add(91*time.Minute)) {
		t.Fatal("unexpected no-op state")
	}
}

func TestImportNeedsGitAndOneMode(t *testing.T) {
	settings := ImprovementSettings{Mission: "Improve accessibility", Scope: "Navigation", Strategy: "polish", MaxCycles: 1, Minutes: 30}
	d := Draft{Details: Details{Name: "Website"}, Agents: Agents{"planner", "implementer", "reviewer"}, Source: SourceNew, Improvement: &settings}
	invalid(t, d.Validate(), "improvement")
	d.Source, d.RepoURL, d.Brief = SourceGit, "/repo", "Build from brief"
	invalid(t, d.Validate(), "improvement")
	d.Brief = ""
	settings.Mission = ""
	invalid(t, d.Validate(), "improvement.mission")
	settings.Mission = "Improve navigation"
	p, _, err := New(d, "owner", t0)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.s.Project = p
	w.expect(PhaseSetup, StateActive, PrepareRepo)
	w.must(Pause{})
	w.must(Resume{})
	w.advance(RepoPrepared{BaseSHA: "release"})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	i := w.s.Project.Improvement
	if !i.Deadline.Equal(w.now.Add(30*time.Minute)) || i.Current().Base != "release" || i.Current().Settings != settings {
		t.Fatalf("lost import settings: %+v", i)
	}
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Improve{Operation: "start", Version: w.s.Project.Version, Settings: settings})
	if w.s.Project.Improvement.Current().Base != "release" || w.s.Accepted().Number != 0 {
		t.Fatal("new session lost imported baseline")
	}
}

func TestImprovementActions(t *testing.T) {
	w := newSession(t)
	send := func(op ImprovementOperation) error {
		return w.apply(Improve{Operation: op, Version: w.s.Project.Version})
	}
	allowed := func(op ImprovementOperation) bool {
		return slices.Contains(w.s.AllowedImprovements(w.now), op)
	}
	if !allowed(SteerNextCycle) || !allowed(StopAfterCycle) || allowed(AcceptImprovement) {
		t.Fatal("unexpected assessment actions", w.s.AllowedImprovements(w.now))
	}
	if err := send(StopAfterCycle); err != nil || allowed(SteerNextCycle) || allowed(StopAfterCycle) {
		t.Fatal("still offering another cycle", err, w.s.AllowedImprovements(w.now))
	}
	i := w.s.Project.Improvement
	i.Stage, w.s.Project.State = "decision", StateWaiting
	c := i.Current()
	c.Verdict, c.After = "pass", &Measurement{Exit: 1}
	if allowed(AcceptImprovement) || !errors.Is(send(AcceptImprovement), ErrConflict) || !allowed(RerunEvaluation) {
		t.Fatal("failed verification must block acceptance")
	}
	c.After.Exit = 0
	if !allowed(AcceptImprovement) || send(AcceptImprovement) != nil || allowed(DiscardImprovement) {
		t.Fatal("promotion should lock the decision")
	}
}

func TestFailedPublicationCanBeAbandonedAndRetried(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage, i.Unpublished, w.s.Project.State = "publish", []int{1}, StateFailed
	w.must(Improve{Version: w.s.Project.Version, Operation: DiscardImprovement})
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.expect(PhaseCompleted, StateActive, PublishAccepted)
	if !slices.Equal(w.s.Project.Improvement.Unpublished, []int{1}) {
		t.Fatal("abandoning publication lost accepted work")
	}
}

func TestUnknownEvaluationCostKeepsDecision(t *testing.T) {
	for _, duringRerun := range []bool{false, true} {
		w := newSession(t)
		p := &w.s.Project
		p.Phase = PhaseImplementation
		i := p.Improvement
		i.Stage = ImprovementEvaluate
		c := i.Current()
		c.Build, c.Diff, c.After = 2, "change", &Measurement{}
		if duringRerun {
			c.Verdict = VerdictPass
			w.advance(ImprovementResult{Action: EvaluateCandidate, Limit: UnknownCost})
		} else {
			w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: VerdictPass, LimitAfter: UnknownCost})
		}
		ops := w.s.AllowedImprovements(w.now)
		if !slices.Contains(ops, AcceptImprovement) || !slices.Contains(ops, RejectImprovement) || slices.Contains(ops, RerunEvaluation) {
			t.Fatal(ops)
		}
		w.must(Improve{Version: p.Version, Operation: RemoveBudget})
		if !slices.Contains(w.s.AllowedImprovements(w.now), RerunEvaluation) {
			t.Fatal("rerun unavailable after lifting cap")
		}
	}
}

func TestRankedProposalsAtLimit(t *testing.T) {
	for _, automatic := range []bool{true, false} {
		for _, limit := range []ImprovementLimit{SpendingReached, DeadlineReached, UnknownCost} {
			w := newSession(t)
			p := &w.s.Project
			p.Improvement.Current().Settings.Automatic = automatic
			w.advance(ImprovementResult{Action: InspectProduct})
			suggestion := Proposal{Title: "Simplify"}
			w.advance(ImprovementResult{Action: RankProposals, Proposals: []Proposal{suggestion}, LimitAfter: limit})
			if p.Improvement.Current().Selected != "" || slices.Contains(w.s.AllowedImprovements(w.now), SelectProposal) {
				t.Fatal("selection at limit", limit)
			}
			if limit == UnknownCost {
				w.must(Improve{Version: p.Version, Operation: RemoveBudget})
				if automatic {
					w.expect(PhaseCompleted, StateActive, PrepareCandidate)
				} else if !slices.Contains(w.s.AllowedImprovements(w.now), SelectProposal) {
					t.Fatal("lost ranking")
				}
			} else {
				w.expect(PhaseCompleted, StateFinished, Wait)
				w.must(Improve{Version: p.Version, Operation: StartImprovement, Settings: p.Improvement.Current().Settings})
				if p.Improvement.repeated(suggestion) {
					t.Fatal("unattempted work suppressed")
				}
			}
		}
	}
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
