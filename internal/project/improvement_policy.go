package project

import "fmt"

// ReviewContext describes which roles use test agents. Only a fully
// simulated build can be approved by a simulated reviewer.
type ReviewContext struct {
	SimulatedReviewer bool
	SimulatedAuthors  bool
}

func (r ReviewContext) MayApprove() bool {
	return !r.SimulatedReviewer || r.SimulatedAuthors
}

func (r ReviewContext) canPromote(v ImprovementSettings) bool {
	return r.MayApprove() && (r.SimulatedReviewer || v.Check != "")
}

func (i *Improvement) nextAction() ActionKind {
	switch i.Stage {
	case ImprovementInspect:
		return InspectProduct
	case ImprovementRank:
		return RankProposals
	case ImprovementPrepare:
		return PrepareCandidate
	case ImprovementScope:
		return CheckScope
	case ImprovementMeasure:
		return MeasureCandidate
	case ImprovementEvaluate:
		return EvaluateCandidate
	case ImprovementPromote:
		return PromoteCandidate
	case ImprovementPublish:
		return PublishAccepted
	default:
		return Wait
	}
}

func (b *builder) stopAtLimit(reason ImprovementLimit) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()

	i.setLimit(reason)
	if c.Verdict != "" && (i.Stage == ImprovementMeasure || i.Stage == ImprovementEvaluate) {
		// Keep the last complete comparison. A known failing check on
		// the new attempt must still veto acceptance.
		if c.Rerun != nil && c.Rerun.Exit != 0 {
			c.Verdict = VerdictFail
			c.Reason = fmt.Sprintf("Required check failed on rerun (exit %d). The previous comparison is shown below.", c.Rerun.Exit)
		}
		c.Rerun = nil
		i.Stage, p.State = ImprovementDecision, StateWaiting
		b.event(EventImprovement, "Kept the previous evaluation. %s", i.StopReason)
		return
	}
	if reason == UnknownCost {
		p.State = StatePaused
		b.event(EventImprovement, "Paused because turn cost is unknown")
		return
	}
	b.finishCycle(CycleDiscarded, i.StopReason, true)
}

func (b *builder) evaluateCandidate(s Snapshot, r ImprovementResult) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	if c.Rerun != nil {
		c.After, c.Rerun = c.Rerun, nil
	}
	i.setLimit(r.LimitAfter)
	c.Evaluation = r.Summary
	c.Verdict = r.Verdict
	c.Evidence = r.Evidence
	c.Reason = r.Summary
	if c.Diff == "" {
		c.Verdict = VerdictFail
		c.Reason = "No product changes"
	}
	if c.After.Exit != 0 {
		c.Verdict = VerdictFail
		c.Reason = "Required check failed"
	}
	for _, t := range s.ReviewedWork(s.BuildTasks()) {
		if t.Status == TaskDoneWithIssues {
			c.Verdict = VerdictFail
			c.Reason = "Unresolved defects"
		}
	}
	if c.Settings.Automatic && c.Verdict == VerdictPass && r.Review.canPromote(c.Settings) {
		i.Stage = ImprovementPromote
	} else if c.Settings.Automatic && c.Verdict == VerdictFail {
		b.finishCycle(CycleRejected, c.Reason, false)
	} else {
		i.Stage = ImprovementDecision
		p.State = StateWaiting
	}
}
