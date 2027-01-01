package project

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	MaxRepairRounds   = 3
	MaxBaselineChecks = 12
)

type WorkResult struct {
	Disposition      string
	Removed          []int // numbers of all items that feedback has removed from the batch
	Verify           string
	Action           ActionKind
	Summary          string
	Checks           []BaselineCheck
	Proposals        []Proposal
	Measurement      *Measurement
	Candidate, Diff  string
	Verdict          Verdict
	Evidence, Hashes []string
}

func (b *builder) advanceWork(s Snapshot, r WorkResult) error {
	p := &b.Project
	i := p.Work
	if r.Action == SyncBranch {
		if i.SyncTarget == "" {
			i.SyncTarget = r.Candidate
			b.event(EventWork, "Prepared upstream sync at %s", r.Candidate)
		} else {
			p.AcceptedSHA = i.SyncTarget
			p.endOperation()
			b.event(EventWork, "Synced accepted branch at %s", p.AcceptedSHA)
		}
		return nil
	}
	c := i.Current()
	p.recordChecks(r.Action, r.Checks)
	b.event(EventWork, "%s · %s", c.label(), r.Summary)
	switch r.Action {
	case ReviewFeedback:
		feedback := c.Feedback[len(c.Feedback)-1]
		for n := range c.Items {
			c.Items[n].Removed = c.Settings.Discover && slices.Contains(r.Removed, n+1)
		}
		p.Brief += "\nOwner revision request (supersedes conflicting original criteria):\n" + feedback
		if r.Disposition == "replan" {
			c.RevisionBase = c.Candidate
			p.DesignCommit = ""
			p.Phase, i.Stage = PhasePlanning, WorkBuild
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
			b.finishBatch(BatchNoChange, r.Summary)
		} else {
			i.Stage, p.State = WorkSelect, StateWaiting
		}
	case MeasureBaseline:
		c.Before = r.Measurement
		b.startBuild(s, c)
		i.Stage = WorkBuild
	case CheckScope:
		i.Stage = WorkBuild
		if r.Verdict != VerdictPass || len(r.Hashes) == 0 {
			p.State, c.Escalation = StateWaiting, r.Summary
			break
		}
		if err := b.approve(s, p.CurrentRevision, r.Hashes); err != nil {
			return err
		}
		b.event(EventApproved, "Delegated approval of revision %d", p.CurrentRevision)
	case MeasureCandidate:
		c.clearEvaluation() // of an earlier measurement
		c.After, c.Candidate, c.Diff = r.Measurement, r.Candidate, r.Diff
		i.Stage = WorkEvaluate
	case EvaluateCandidate:
		b.evaluateCandidate(s, r)
	case PromoteCandidate:
		b.finishBatch(BatchAccepted, c.Reason)
	}
	return nil
}

func (p *Project) recordChecks(kind ActionKind, checks []BaselineCheck) {
	c := p.PlanningBaseline(kind)
	if c == nil || len(checks) == 0 {
		return
	}
	// Preserve earlier snapshots and keep the latest observation per command
	// and toolchain, including failures and checks that could not run.
	merged := slices.Clone(c.Checks)
	for _, check := range checks {
		merged = slices.DeleteFunc(merged, func(old BaselineCheck) bool {
			return old.Command == check.Command && old.Toolchain == check.Toolchain
		})
		merged = append(merged, check)
	}
	c.Checks = merged[max(0, len(merged)-MaxBaselineChecks):]
}

// assignTasks records which of the tasks about to be added belong to each item.
func (b *builder) assignTasks(s Snapshot, r TasksWritten) error {
	c := b.Project.Work.Current()
	if !c.Settings.Discover {
		r.Counts = []int{len(r.Tasks)}
	}
	if len(c.Items) != len(r.Counts) {
		return errors.New("missing task partition")
	}
	last := len(s.Tasks)
	for n, count := range r.Counts {
		if count < 1 {
			return fmt.Errorf("invalid task count for item %d", n+1)
		}
		c.Items[n].FirstTask, c.Items[n].LastTask = last+1, last+count
		last += count
	}
	if last != len(s.Tasks)+len(r.Tasks) {
		return errors.New("the counts do not match the tasks")
	}
	return nil
}

// trackItem updates the status of the item that a task belongs to. The full
// build review and the candidate's evaluation check the outcomes of all items.
func (b *builder) trackItem(s Snapshot, t Task) {
	c := b.Project.Work.Current()
	n := slices.IndexFunc(c.Items, func(it BatchItem) bool { return it.FirstTask <= t.Number && t.Number <= it.LastTask })
	if n < 0 {
		// A repair of the integrated batch. It can provide what an item without changes
		// of its own turned out to lack, and only the evaluation knows which one.
		if t.Finished() && t.CommitSHA != t.BaseSHA {
			for i := range c.Items {
				if it := &c.Items[i]; it.Status == ItemSatisfied && !it.Removed {
					it.Status = ItemPassed
				}
			}
		}
		return
	}
	item := &c.Items[n]
	if !t.Finished() {
		item.Status = ItemBuilding
		return
	}
	if t.Number < item.LastTask {
		return
	}
	item.Status = ItemPassed
	if t.CommitSHA == s.Tasks[item.FirstTask-1].BaseSHA {
		item.Status = ItemSatisfied
	}
	b.task = 0
	if c.Settings.Discover {
		b.event(EventWork, "Item %d %s", n+1, item.Status)
	}
}

func (b *builder) evaluateCandidate(s Snapshot, r WorkResult) {
	p := &b.Project
	i := p.Work
	c := i.Current()
	c.Verify = r.Verify
	c.Evaluation = r.Summary
	c.Verdict = r.Verdict
	c.Evidence = r.Evidence
	c.Reason = "" // only set if it differs from the evaluation
	if c.Diff == "" {
		c.Verdict = VerdictFail
		c.Reason = "No product changes"
	}
	// A failed evaluation says more than that defects are open.
	if s.FinalReview().Status == TaskDoneWithIssues && c.Verdict != VerdictFail {
		c.Verdict = VerdictFail
		c.Reason = "Unresolved defects"
	}
	if c.After.Exit != 0 {
		c.Verdict = VerdictFail
		c.Reason = "Required check failed"
	}
	if !c.Settings.Delegated && c.Verdict == VerdictPass {
		i.Stage = WorkPromote
	} else if c.Verdict == VerdictFail && c.Repairs < MaxRepairRounds && c.Diff != "" {
		c.Repairs++
		report := c.Reason + "\n" + defectList(s.OpenDefects(s.FinalReview())) + "\nEvaluation\n" + c.Evaluation
		if c.Settings.Check != "" {
			report += fmt.Sprintf("\n\nThe owner's verification command\n%s\n\nIt returned exit code %d with this output\n%s", c.Settings.Check, c.After.Exit, c.After.Log)
		}
		b.repairBatch(s, "Address the final check", strings.TrimSpace(report))
	} else {
		i.Stage = WorkDecision
		p.State = StateWaiting
	}
}

// defectList describes what a build review left open, for the repair.
func defectList(defects []Finding) string {
	var out strings.Builder
	for _, f := range defects {
		fmt.Fprintf(&out, "\n- %s", f.Title)
		if f.File != "" {
			fmt.Fprintf(&out, " (%s:%d)", f.File, f.Line)
		}
		fmt.Fprintf(&out, "\n%s\n", f.Body)
		if f.ResponseNote != "" {
			fmt.Fprintf(&out, "Implementer's response: %s. %s\n", f.ResponseAction, f.ResponseNote)
		}
	}
	return out.String()
}

func (b *builder) repairBatch(s Snapshot, title, brief string) {
	i := b.Project.Work
	c := i.Current()
	c.clearEvaluation()
	c.After, c.Diff = nil, ""
	i.Stage, b.Project.State, b.Project.Phase = WorkBuild, StateActive, PhaseImplementation
	b.task = b.appendTask(s, Document{Title: title}, "Apply the following changes to the finished product. Reproduce reported problems first. Make the smallest change that fulfills the approved design, add regression checks and preserve unrelated behavior.\n"+brief)
	b.event(EventWork, "Added task %d · %s", b.task, title)
}

// finishBatch decides on the batch. Another assessment follows a build of the agents' own
// proposals, unless the owner has stopped it.
func (b *builder) finishBatch(decision BatchDecision, reason string) {
	p := &b.Project
	i := p.Work
	c := i.Current()
	c.Decision, c.Reason, c.Inspection = decision, reason, nil
	if c.PendingImplementation != nil {
		c.PendingImplementation = nil
		c.LastCorrection().State, c.LastCorrection().DecidedAt = CorrectionDiscarded, b.now
	}

	for _, it := range c.Items {
		v := c.ItemProposal(it)
		switch {
		case v == nil: // the owner's own brief
		case it.Removed:
			v.Status, v.Reason = ProposalDismissed, "Removed after feedback"
		case it.Status == ItemSatisfied && (decision == BatchAccepted || decision == BatchNoChange):
			v.Status = ProposalSatisfied
		default: // without the batch, a change that satisfied one of its other items is gone
			v.Status = ProposalStatus(decision)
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
			i.Unpublished = append(i.Unpublished, c.Build) // until the owner publishes it
		}
	}
	message := fmt.Sprintf("%s %s", c.label(), decision)
	if reason != "" {
		message += ". " + reason
	}
	b.event(EventWork, "%s", message)
	if c.Settings.Discover && c.Build > 0 && decision != BatchDiscarded {
		b.startBatch(Batch{Session: c.Session, Number: c.Number + 1, Base: base, Settings: c.Settings})
		return
	}
	i.Stage = WorkFinished
}

func (b *builder) startBatch(next Batch) {
	i := b.Project.Work
	i.Stage, b.Project.State = WorkInspect, StateActive
	if !next.Settings.Discover {
		next.Items = []BatchItem{{Status: ItemQueued}}
		i.Stage = WorkPrepare
	}
	i.Batches = append(i.Batches, next)
}

// label names the batch for the owner.
func (c *Batch) label() string {
	if c.Settings.Discover {
		return fmt.Sprintf("Batch %d", c.Number)
	}
	if c.Build == 0 {
		return "Next build"
	}
	return fmt.Sprintf("Build %d", c.Build)
}
