package project

// ReviewContext describes which roles use test agents. Only a fully
// simulated build can be approved by a simulated reviewer.
type ReviewContext struct {
	SimulatedReviewer bool
	SimulatedAuthors  bool
}

func (r ReviewContext) MayApprove() bool {
	return !r.SimulatedReviewer || r.SimulatedAuthors
}

func (i *Improvement) nextAction() ActionKind {
	switch i.Stage {
	case "check_item": // Older sessions saved before the item's tasks were created.
		return ResumeItem
	case ImprovementFocus:
		return EvaluateItem
	case ImprovementRollback:
		return RollbackItem
	case ImprovementFeedback:
		return ReviewFeedback
	case ImprovementSync:
		return SyncBranch
	case ImprovementInspect:
		return InspectProduct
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

func (b *builder) evaluateCandidate(s Snapshot, r ImprovementResult) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	c.Verify = r.Verify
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
	if !c.Settings.Delegated && c.Verdict == VerdictPass && r.Review.MayApprove() {
		i.Stage = ImprovementPromote
	} else if c.Verdict == VerdictFail && c.Repairs < MaxRepairRounds && c.Diff != "" {
		c.Repairs++
		b.repairBatch(s, "Repair integrated batch", c.Reason+"\n"+c.Evaluation+"\n"+c.After.Log)
	} else {
		i.Stage = ImprovementDecision
		p.State = StateWaiting
	}
}
