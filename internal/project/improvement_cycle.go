package project

import (
	"fmt"
	"strings"
)

func (b *builder) selectProposal(v *Proposal, edit string) {
	i := b.Project.Improvement
	c := i.Current()
	v.Status = "selected"
	c.Selected = v.ID
	if edit == "" {
		edit = v.Title + "\n" + v.Benefit
	}
	c.Brief = fmt.Sprintf("%s\nMission: %s\nAllowed scope: %s\nEvidence: %s\nRequired outcomes:\n- %s\nPreserve all unrelated behavior.", edit, c.Settings.Mission, c.Settings.Scope, v.Evidence, strings.Join(v.Criteria, "\n- "))
	i.Stage = ImprovementPrepare
	b.Project.State = StateActive
}

func (b *builder) finishCycle(decision CycleDecision, reason string, stop bool) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	c.Decision, c.Reason = decision, reason
	c.Rerun = nil
	if selected := c.SelectedProposal(); selected != nil {
		selected.Status, selected.Reason = string(decision), reason
	}
	p.Attempt, p.Guidance, p.Error = 0, "", ""
	if c.Build != 0 || p.FinishedAt.IsZero() {
		b.finish(PhaseCompleted)
	} else {
		p.State = StateFinished
	}
	base := c.Base
	if decision == CycleAccepted {
		base = c.Candidate
		if p.Delivery == DeliveryPullRequest || p.Delivery == DeliveryDryRun {
			i.Unpublished = append(i.Unpublished, c.Build)
		}
	}
	b.event(EventImprovement, "Cycle %d %s. %s", c.Number, decision, reason)
	switch {
	case stop:
		i.StopReason = reason
	case i.BlockedBy != NoLimit:
		// The final turn reached a limit. Preserve it through promotion.
	case i.StopAfter:
		i.StopReason = "Stopped after this cycle"
	case c.Number >= c.Settings.MaxCycles:
		i.StopReason = "Cycle limit reached"
	case !b.now.Before(i.Deadline):
		i.setLimit(DeadlineReached)
	case decision == CycleRejected && c.Number > 1 && i.Cycles[len(i.Cycles)-2].Decision == CycleRejected:
		i.StopReason = "Two consecutive rejections"
	default:
		v := c.Settings
		if i.NextMission != "" {
			v.Mission = i.NextMission
			i.NextMission = ""
		}
		i.Cycles = append(i.Cycles, Cycle{Session: c.Session, Number: c.Number + 1, Base: base, Settings: v})
		p.State = StateActive
		i.Stage = ImprovementInspect
		return
	}
	i.Stage = ImprovementFinished
}

type ImprovementResult struct {
	Limit            ImprovementLimit
	LimitAfter       ImprovementLimit
	CanDelegate      bool
	Action           ActionKind
	Summary          string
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
	c := i.Current()
	if r.Limit != NoLimit {
		i.setLimit(r.Limit)
		if r.Limit == UnknownCost {
			p.State = StatePaused
			b.event(EventImprovement, "Paused because turn cost is unknown")
			return nil
		}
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
			return nil
		}
		b.finishCycle(CycleDiscarded, i.StopReason, true)
		return nil
	}
	b.event(EventImprovement, "Cycle %d · %s", c.Number, r.Summary)
	switch r.Action {
	case InspectProduct:
		c.Critique = r.Summary
		i.Stage = ImprovementRank
	case RankProposals:
		c.Ranking = r.Summary
		for n, v := range r.Proposals {
			if i.repeated(v) {
				continue
			}
			v.ID = derivedID(c.Session, "proposal", c.Number, n)
			v.Status = "open"
			v.Reason = ""
			c.Proposals = append(c.Proposals, v)
		}
		if len(c.Proposals) == 0 {
			b.finishCycle(CycleNoChange, r.Summary, true)
		} else if c.Settings.Automatic {
			b.selectProposal(&c.Proposals[0], "")
		} else {
			i.Stage = ImprovementSelect
			p.State = StateWaiting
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
		if r.Verdict != VerdictPass || !r.CanDelegate {
			p.State = StateWaiting
			break
		}
		if err := b.approve(s, p.CurrentRevision, r.Hashes); err != nil {
			return err
		}
		b.event(EventApproved, "Delegated approval of revision %d", p.CurrentRevision)
	case MeasureCandidate:
		if c.Verdict != "" {
			c.Rerun = r.Measurement
		} else {
			c.After, c.Candidate, c.Diff = r.Measurement, r.Candidate, r.Diff
		}
		i.Stage = ImprovementEvaluate
	case EvaluateCandidate:
		b.evaluateCandidate(s, r)
	case PromoteCandidate:
		b.finishCycle(CycleAccepted, c.Reason, false)
	case PublishAccepted:
		if err := p.recordDelivery(r.Published); err != nil {
			return err
		}
		if target := s.Accepted(); target.Number < s.BuildNumber() {
			target.PRURL, target.PRTitle, target.PRBody = p.PRURL, p.PRTitle, p.PRBody
			b.Publication = &target
			p.PRURL, p.PRTitle, p.PRBody = "", "", ""
		}
		i.Stage = ImprovementFinished
		p.State = StateFinished
	}
	return nil
}

func (b *builder) evaluateCandidate(s Snapshot, r ImprovementResult) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	if c.Rerun != nil {
		c.After, c.Rerun = c.Rerun, nil
	}
	if r.LimitAfter != UnknownCost {
		i.setLimit(r.LimitAfter)
	}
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
	for _, t := range s.BuildTasks() {
		if t.Status == TaskDoneWithIssues {
			c.Verdict = VerdictFail
			c.Reason = "Unresolved defects"
		}
	}
	if c.Settings.Automatic && c.Verdict == VerdictPass && r.CanDelegate {
		i.Stage = ImprovementPromote
	} else if c.Settings.Automatic && c.Verdict == VerdictFail {
		b.finishCycle(CycleRejected, c.Reason, false)
	} else {
		i.Stage = ImprovementDecision
		p.State = StateWaiting
	}
}
