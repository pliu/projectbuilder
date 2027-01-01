package project

import (
	"fmt"
	"slices"
	"time"
)

// A proposal covers one implementation checkpoint. The code and all its
// design edits stand or fall together. Only the server supplies the diffs.
type DesignEdit struct {
	File       string `json:"file"`
	Summary    string `json:"summary"`
	Reason     string `json:"reason"`
	Diff       string `json:"diff"`
	Cumulative string `json:"cumulative"`
	Text       string `json:"text"`
}

type CorrectionState string

const (
	CorrectionPending   CorrectionState = "pending"
	CorrectionOwner     CorrectionState = "owner"
	CorrectionApproved  CorrectionState = "approved"
	CorrectionRejected  CorrectionState = "rejected"
	CorrectionDiscarded CorrectionState = "discarded"
)

type Correction struct {
	Revision      int             `json:"revision"`
	Task          int             `json:"task"`
	AfterTask     int             `json:"after_task"`
	Stage         Stage           `json:"stage"`
	Iteration     int             `json:"iteration"`
	Base          string          `json:"base"`
	Checkpoint    string          `json:"checkpoint"`
	Commit        string          `json:"commit"`
	Proposer      string          `json:"proposer"`
	ProposedAt    time.Time       `json:"proposed_at"`
	OwnerQuestion string          `json:"owner_question"`
	Files         []DesignEdit    `json:"files"`
	Reviewer      string          `json:"reviewer"`
	Review        string          `json:"review"`
	ReviewedAt    time.Time       `json:"reviewed_at"`
	State         CorrectionState `json:"state"`
	Owner         string          `json:"owner"`
	Note          string          `json:"note"`
	DecidedAt     time.Time       `json:"decided_at"`
}

type CorrectionReview struct {
	Decision CorrectionState
	Reason   string
}

func (c *Batch) LastCorrection() *Correction {
	if len(c.Corrections) == 0 {
		return nil
	}
	return &c.Corrections[len(c.Corrections)-1]
}

func (v Correction) matches(t Task) bool {
	return v.Task == t.Number && v.AfterTask == t.AfterTask && v.Stage == t.Stage && v.Iteration == t.Iteration
}

func (b *builder) propose(s Snapshot, r Implemented) error {
	t, ok := s.CurrentTask()
	if !ok || t.Status != TaskImplementing || r.CheckpointSHA == "" || r.CheckpointSHA == t.CheckpointSHA {
		return fmt.Errorf("missing design correction checkpoint")
	}
	p := &b.Project
	c := p.Work.Current()
	c.Corrections = append(c.Corrections, Correction{
		Revision: p.CurrentRevision, Task: t.Number, AfterTask: t.AfterTask, Stage: t.Stage, Iteration: t.Iteration,
		Base: t.CheckpointSHA, Checkpoint: r.CheckpointSHA, Proposer: p.Agents.Implementer, ProposedAt: b.now,
		OwnerQuestion: r.OwnerQuestion, Files: r.Corrections, State: CorrectionPending,
	})
	r.Corrections = nil
	c.PendingImplementation = &r
	b.event(EventWork, "Proposed design correction for %s · %s", t.Label(), c.LastCorrection().Files[0].Summary)
	return nil
}

func (b *builder) decideCorrection(s Snapshot, decision CorrectionState, reason string) error {
	p := &b.Project
	c := p.Work.Current()
	v := c.LastCorrection()
	t, ok := s.CurrentTask()
	if !ok || v == nil || c.PendingImplementation == nil || v.Checkpoint != c.PendingImplementation.CheckpointSHA || t.CheckpointSHA != v.Base || !v.matches(t) {
		return errWorkConflict
	}
	switch v.State {
	case CorrectionPending:
		v.Reviewer, v.Review, v.ReviewedAt = p.Agents.Reviewer, reason, b.now
		// A reviewer cannot waive a request for an owner decision.
		if v.OwnerQuestion != "" && decision == CorrectionApproved {
			decision = CorrectionOwner
		}
	case CorrectionOwner:
		v.Owner, v.Note = b.actor, reason
	default:
		return errWorkConflict
	}
	v.State = decision
	if decision == CorrectionOwner {
		p.State = StateWaiting
		b.event(EventWork, "Design correction for %s needs your decision · %s", t.Label(), reason)
		return nil
	}
	pending := *c.PendingImplementation
	c.PendingImplementation = nil
	v.DecidedAt, p.State = b.now, StateActive
	b.event(EventWork, "Design correction for %s %s · %s", t.Label(), decision, reason)
	switch decision {
	case CorrectionApproved:
		// Only now consume the responses, advance the round or finish the task.
		return b.succeed(s, pending)
	case CorrectionRejected:
		// The next attempt starts from the unchanged task checkpoint.
		n := 0
		for _, prev := range slices.Backward(c.Corrections) {
			if prev.State != CorrectionRejected || !prev.matches(t) {
				break
			}
			n++
		}
		// A manual retry grants another set of attempts.
		if n%MaxAttempts == 0 {
			p.State = StateFailed
			p.Error = fmt.Sprintf("Repeatedly rejected design correction for %s. Retry with guidance to revise or withdraw it. %s", t.Label(), reason)
			b.event(EventFailed, "%s", p.Error)
		}
		return nil
	default:
		return fmt.Errorf("invalid design decision %q", decision)
	}
}
