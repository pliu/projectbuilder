package project

import (
	"fmt"
	"slices"
)

func (b *builder) finishBatch(decision BatchDecision, reason string, stop bool) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	c.Decision, c.Reason, c.Inspection = decision, reason, nil

	for _, it := range c.Items {
		if it.Removed {
			v := c.ItemProposal(it)
			v.Status, v.Reason = "dismissed", "Removed after feedback"
		}
	}
	for j := range c.Proposals {
		v := &c.Proposals[j]
		// Without the batch, a change that satisfied one of its other items is gone.
		undone := v.Status == "satisfied" && (decision == BatchDiscarded || decision == BatchRejected)
		if v.Status == "selected" || v.Status == "passed" || undone {
			v.Status = string(decision)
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
		p.AcceptedBuild, p.AcceptedSHA = c.Build, c.Candidate
		if p.Delivery == DeliveryPullRequest || p.Delivery == DeliveryDryRun {
			i.Unpublished = append(i.Unpublished, c.Build)
		}
	}
	message := fmt.Sprintf("Batch %d %s", c.Number, decision)
	if reason != "" {
		message += ". " + reason
	}
	b.event(EventImprovement, "%s", message)
	if !stop {
		b.startBatch(Batch{Session: c.Session, Number: c.Number + 1, Base: base, Settings: c.Settings})
		return
	}
	i.Stage = ImprovementFinished
}

type ImprovementResult struct {
	Disposition      string
	Removed          []int // numbers of all items that feedback has removed from the batch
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
}

func (b *builder) advanceImprovement(s Snapshot, r ImprovementResult) error {
	p := &b.Project
	i := p.Improvement
	if r.Action == SyncBranch {
		if i.SyncTarget == "" {
			i.SyncTarget = r.Candidate
			b.event(EventImprovement, "Prepared upstream sync at %s", r.Candidate)
		} else {
			p.AcceptedSHA = i.SyncTarget
			p.endOperation()
			b.event(EventImprovement, "Synced accepted branch at %s", p.AcceptedSHA)
		}
		return nil
	}
	c := i.Current()
	p.recordChecks(r.Action, r.Checks)
	b.event(EventImprovement, "Batch %d · %s", c.Number, r.Summary)
	switch r.Action {
	case ReviewFeedback:
		feedback := c.Feedback[len(c.Feedback)-1]
		for n := range c.Items {
			c.Items[n].Removed = slices.Contains(r.Removed, n+1)
		}
		p.Brief += "\nOwner revision request (supersedes conflicting original criteria):\n" + feedback
		if r.Disposition == "replan" {
			c.RevisionBase = c.Candidate
			p.DesignCommit = ""
			p.Phase, i.Stage = PhasePlanning, ImprovementBuild
		} else {
			b.repairBatch(s, "Apply owner feedback", feedback)
		}
	case InspectProduct:
		if c.Inspection == nil {
			c.Inspection = &Inspection{Summary: r.Summary, Proposals: r.Proposals}
			break
		}
		c.Critique, c.Inspection = r.Summary, nil // the summary covers both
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
		if err := b.continueBuild(s, c.brief()); err != nil {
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
		c.clearEvaluation() // of an earlier measurement
		c.After, c.Candidate, c.Diff = r.Measurement, r.Candidate, r.Diff
		i.Stage = ImprovementEvaluate
	case EvaluateCandidate:
		b.evaluateCandidate(s, r)
	case PromoteCandidate:
		b.finishBatch(BatchAccepted, c.Reason, false)
	}
	return nil
}
