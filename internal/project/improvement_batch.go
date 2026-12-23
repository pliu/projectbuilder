package project

func (b *builder) finishBatch(decision BatchDecision, reason string, stop bool) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	c.Decision, c.Reason = decision, reason

	for j := range c.Proposals {
		v := &c.Proposals[j]
		if v.Status == "selected" || v.Status == "passed" {
			v.Status, v.Reason = string(decision), reason
		}
	}
	p.clearAttempt()
	if c.Build != 0 || p.FinishedAt.IsZero() {
		b.finish(PhaseCompleted)
	} else {
		p.State = StateFinished
	}
	base := c.Base
	if decision == BatchAccepted {
		base = c.Candidate
		if p.Delivery == DeliveryPullRequest || p.Delivery == DeliveryDryRun {
			i.Unpublished = append(i.Unpublished, c.Build)
		}
	}
	b.event(EventImprovement, "Batch %d %s. %s", c.Number, decision, reason)
	if !stop {
		b.startBatch(Batch{Session: c.Session, Number: c.Number + 1, Base: base, Settings: c.Settings})
		return
	}
	i.StopReason = reason
	i.Stage = ImprovementFinished
}

type ImprovementResult struct {
	Disposition      string
	Verify           string
	Review           ReviewContext
	Action           ActionKind
	Summary          string
	Checks           []BaselineCheck
	Proposals        []Proposal
	Measurement      *Measurement
	Candidate, Diff  string
	Verdict          Verdict
	Evidence, Hashes []string
	Published        Delivered
}

func (b *builder) advanceImprovement(s Snapshot, r ImprovementResult) error {
	p := &b.Project
	i := p.Improvement
	if r.Action == SyncBranch {
		if i.SyncTarget == "" {
			i.SyncTarget = r.Candidate
			b.event(EventImprovement, "Prepared upstream sync at %s", r.Candidate)
		} else {
			i.SyncedBuild, i.SyncedSHA = s.Accepted().Number, i.SyncTarget
			i.SyncTarget, i.Stage, p.State = "", ImprovementFinished, StateFinished
			b.event(EventImprovement, "Synced accepted branch at %s", i.SyncedSHA)
		}
		return nil
	}
	c := i.Current()
	p.recordChecks(r.Action, r.Checks)
	b.event(EventImprovement, "Batch %d · %s", c.Number, r.Summary)
	switch r.Action {
	case CheckItem:
		b.checkItem(s, r)
	case EvaluateItem:
		b.evaluateItem(s, r)
	case RollbackItem:
		b.rolledBack(s)
	case ReviewFeedback:
		feedback := c.Feedback[len(c.Feedback)-1]
		p.Brief += "\nOwner revision request (supersedes conflicting original criteria):\n" + feedback
		if r.Disposition == "replan" {
			c.RevisionBase = c.Candidate
			p.DesignCommit = ""
			p.Phase, i.Stage = PhasePlanning, ImprovementBuild
		} else {
			b.repairBatch(s, "Apply owner feedback", feedback)
		}
	case InspectProduct:
		c.Critique = r.Summary
		i.Stage = ImprovementRank
	case RankProposals:
		c.Ranking = r.Summary
		for n, v := range r.Proposals {
			v.Status = i.proposalStatus(v)
			if v.Status == "" {
				continue
			}
			v.ID = derivedID(c.Session, "proposal", c.Number, n)
			v.Reason = ""
			c.Proposals = append(c.Proposals, v)
		}
		if len(c.Proposals) == 0 {
			b.finishBatch(BatchNoChange, r.Summary, true)
		} else {
			i.Stage, p.State = ImprovementSelect, StateWaiting
		}
	case PrepareCandidate:
		c.Before = r.Measurement
		if err := b.continueBuild(s, c.Brief); err != nil {
			return err
		}
		c.Build = s.Build().Number + 1
		i.Stage = ImprovementBuild
	case CheckScope:
		i.Stage = ImprovementBuild
		if r.Verdict != VerdictPass || !r.Review.MayApprove() || len(r.Hashes) == 0 {
			p.State = StateWaiting
			break
		}
		if err := b.approve(s, p.CurrentRevision, r.Hashes); err != nil {
			return err
		}
		b.event(EventApproved, "Delegated approval of revision %d", p.CurrentRevision)
	case MeasureCandidate:
		c.After, c.Candidate, c.Diff = r.Measurement, r.Candidate, r.Diff
		i.Stage = ImprovementEvaluate
	case EvaluateCandidate:
		b.evaluateCandidate(s, r)
	case PromoteCandidate:
		b.finishBatch(BatchAccepted, c.Reason, false)
	case PublishAccepted:
		if err := p.recordDelivery(r.Published); err != nil {
			return err
		}
		if target := s.Accepted(); target.Number < s.BuildNumber() {
			target.PRURL, target.PRTitle, target.PRBody = p.PRURL, p.PRTitle, p.PRBody
			b.Publication = &target
			p.PRURL, p.PRTitle, p.PRBody = "", "", ""
		}
		if c.Decision == "" && c.Build == 0 {
			i.Stage, p.State = ImprovementSelect, StateWaiting
		} else {
			i.Stage, p.State = ImprovementFinished, StateFinished
		}
	}
	return nil
}
