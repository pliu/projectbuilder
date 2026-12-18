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
	i.Stage = "prepare"
	b.Project.State = StateActive
}

func (b *builder) finishCycle(decision, reason string, stop bool) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	c.Decision, c.Reason = decision, reason
	if selected := c.SelectedProposal(); selected != nil {
		selected.Status, selected.Reason = decision, reason
	}
	p.Attempt, p.Guidance, p.Error = 0, "", ""
	if c.Build != 0 || p.FinishedAt.IsZero() {
		b.finish(PhaseCompleted)
	} else {
		p.State = StateFinished
	}
	base := c.Base
	if decision == "accepted" {
		base = c.Candidate
		if p.Delivery == DeliveryPullRequest || p.Delivery == DeliveryDryRun {
			i.Unpublished = append(i.Unpublished, c.Build)
		}
	}
	b.event(EventImprovement, "Cycle %d %s. %s", c.Number, decision, reason)
	switch {
	case stop:
		i.StopReason = reason
	case i.StopAfter:
		i.StopReason = "Stopped after this cycle"
	case c.Number >= c.Settings.MaxCycles:
		i.StopReason = "Cycle limit reached"
	case !b.now.Before(i.Deadline):
		i.StopReason = "Deadline reached"
	case decision == "rejected" && c.Number > 1 && i.Cycles[len(i.Cycles)-2].Decision == "rejected":
		i.StopReason = "Two consecutive rejections"
	default:
		v := c.Settings
		if i.NextMission != "" {
			v.Mission = i.NextMission
			i.NextMission = ""
		}
		i.Cycles = append(i.Cycles, Cycle{Session: c.Session, Number: c.Number + 1, Base: base, Settings: v})
		p.State = StateActive
		i.Stage = "inspect"
		return
	}
	i.Stage = "finished"
}

type ImprovementResult struct {
	Limit                    string
	Action                   ActionKind
	Summary                  string
	Proposals                []Proposal
	Measurement              *Measurement
	Candidate, Diff, Verdict string
	Evidence, Hashes         []string
	Published                Delivered
}

func (b *builder) advanceImprovement(s Snapshot, r ImprovementResult) error {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	if r.Limit != "" {
		if r.Limit == unknownCost {
			p.State = StatePaused
			i.StopReason = r.Limit
			b.event(EventImprovement, "Paused because turn cost is unknown")
			return nil
		}
		b.finishCycle("discarded", r.Limit, true)
		return nil
	}
	b.event(EventImprovement, "Cycle %d · %s", c.Number, r.Summary)
	switch r.Action {
	case InspectProduct:
		c.Critique = r.Summary
		i.Stage = "rank"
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
			b.finishCycle("no_change", r.Summary, true)
		} else if c.Settings.Automatic {
			b.selectProposal(&c.Proposals[0], "")
		} else {
			i.Stage = "select"
			p.State = StateWaiting
		}
	case PrepareCandidate:
		c.Before = r.Measurement
		if err := b.continueBuild(s, c.Brief); err != nil {
			return err
		}
		c.Build = s.Build().Number + 1
		i.Stage = "build"
	case CheckScope:
		i.Stage = "build"
		if r.Verdict != "pass" || p.Agents.Reviewer == "simulated" && p.Agents.Implementer != "simulated" {
			p.State = StateWaiting
			break
		}
		if err := b.approve(s, p.CurrentRevision, r.Hashes); err != nil {
			return err
		}
		b.event(EventApproved, "Delegated approval of revision %d", p.CurrentRevision)
	case MeasureCandidate:
		c.After, c.Candidate, c.Diff = r.Measurement, r.Candidate, r.Diff
		i.Stage = "evaluate"
	case EvaluateCandidate:
		b.evaluateCandidate(s, r)
	case PromoteCandidate:
		b.finishCycle("accepted", c.Reason, false)
	case PublishAccepted:
		if err := p.recordDelivery(r.Published); err != nil {
			return err
		}
		i.Stage = "finished"
		p.State = StateFinished
	}
	return nil
}

func (b *builder) evaluateCandidate(s Snapshot, r ImprovementResult) {
	p := &b.Project
	i := p.Improvement
	c := i.Current()
	c.Verdict = r.Verdict
	c.Evidence = r.Evidence
	c.Reason = r.Summary
	if c.Diff == "" {
		c.Verdict = "fail"
		c.Reason = "No product changes"
	}
	if c.After.Exit != 0 {
		c.Verdict = "fail"
		c.Reason = "Required check failed"
	}
	for _, t := range s.BuildTasks() {
		if t.Status == TaskDoneWithIssues {
			c.Verdict = "fail"
			c.Reason = "Unresolved defects"
		}
	}
	// A simulated review cannot authorize real code. A fully simulated
	// workflow exercises delegation without requiring a project toolchain.
	simulated := p.Agents == (Agents{Planner: "simulated", Implementer: "simulated", Reviewer: "simulated"})
	verified := simulated || (p.Agents.Reviewer != "simulated" && c.Settings.Check != "")
	if c.Settings.Automatic && c.Verdict == "pass" && verified {
		i.Stage = "promote"
	} else if c.Settings.Automatic && c.Verdict == "fail" {
		b.finishCycle("rejected", c.Reason, false)
	} else {
		i.Stage = "decision"
		p.State = StateWaiting
	}
}
