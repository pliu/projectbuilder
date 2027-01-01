package project

import (
	"fmt"
	"slices"
	"strings"
)

// WorkOperation is a versioned owner decision. AllowedOperations
// drives both the project page and validation in Apply.
type WorkOperation string

const (
	ApproveCorrection   WorkOperation = "approve_correction"
	RejectCorrection    WorkOperation = "reject_correction"
	StartWork           WorkOperation = "start"
	PublishWork         WorkOperation = "publish"
	SelectBatch         WorkOperation = "select"
	DismissProposal     WorkOperation = "dismiss"
	DeferProposal       WorkOperation = "defer"
	AcceptBatch         WorkOperation = "accept"
	RejectBatch         WorkOperation = "reject"
	RerunEvaluation     WorkOperation = "rerun"
	RequestBatchChanges WorkOperation = "changes"
	SyncUpstream        WorkOperation = "sync"
	DiscardBatch        WorkOperation = "discard"
)

type Selection struct {
	Proposal string
	Text     string
}

type Operate struct {
	Items     []Selection
	Version   int
	Operation WorkOperation
	Settings  WorkSettings
	Proposal  string
	Text      string
}

// uninterruptible reports whether the owner can only retry, once the step has failed. It
// moves the accepted branch, or publishes it.
func (p Project) uninterruptible() bool {
	return p.Work.Operation != "" || p.Work.Stage == WorkPromote
}

func (s Snapshot) AllowedOperations() []WorkOperation {
	p := s.Project
	i := p.Work
	// The controller checks the branch before abandoning a failed sync or promotion.
	if p.uninterruptible() {
		if p.State == StateFailed {
			return []WorkOperation{DiscardBatch}
		}
		return nil
	}
	if !i.Live() {
		if p.Phase != PhaseCompleted {
			return nil
		}
		ops := []WorkOperation{StartWork}
		if p.Source == SourceGit {
			ops = append(ops, SyncUpstream)
		}
		if len(i.Unpublished) > 0 {
			ops = append(ops, PublishWork)
		}
		return ops
	}

	ops := []WorkOperation{DiscardBatch}
	if p.State == StateWaiting {
		switch i.Stage {
		case WorkBuild:
			if v := i.Current().LastCorrection(); v != nil && v.State == CorrectionOwner {
				return append(ops, ApproveCorrection, RejectCorrection)
			}
		case WorkSelect:
			if len(i.Unpublished) > 0 {
				ops = append(ops, PublishWork)
			}
			return append(ops, SelectBatch, DismissProposal, DeferProposal)
		case WorkDecision:
			ops = append(ops, RerunEvaluation, RejectBatch, RequestBatchChanges)
			if i.Current().Acceptable() {
				ops = append(ops, AcceptBatch)
			}
		}
	}
	return ops
}

// endOperation returns to the waiting session, if there is one.
func (p *Project) endOperation() {
	i := p.Work
	i.Operation, i.SyncTarget, p.State = "", "", StateFinished
	if i.Live() {
		p.State = StateWaiting
	}
	p.clearAttempt()
}

func invalidWork(msg string) error {
	return &InvalidError{Fields: map[string]string{"work": msg}}
}

var errWorkConflict = fmt.Errorf("%w: refresh the project before you decide", ErrConflict)

func (s Snapshot) operate(cmd Command, r Operate) (Change, error) {
	if r.Version != s.Project.Version || !slices.Contains(s.AllowedOperations(), r.Operation) {
		return Change{}, errWorkConflict
	}
	text := strings.TrimSpace(r.Text)
	if len(text) > 16000 {
		return Change{}, invalidWork("Use at most 16000 bytes")
	}
	b := begin(s, cmd.Actor, cmd.Now)
	p := &b.Project
	i := p.Work
	switch r.Operation {
	case ApproveCorrection, RejectCorrection:
		v := i.Current().LastCorrection()
		if v == nil || r.Proposal != v.Checkpoint {
			return Change{}, errWorkConflict
		}
		decision := CorrectionApproved
		if r.Operation == RejectCorrection {
			decision = CorrectionRejected
		}
		if err := b.decideCorrection(s, decision, text); err != nil {
			return Change{}, err
		}
	case StartWork:
		var validation InvalidError
		r.Settings.validate(&validation, p.Blank())
		if err := validation.orNil(); err != nil {
			return Change{}, err
		}
		p.clearAttempt()
		b.startWork(r.Settings, s.Accepted().EndSHA)
	case SyncUpstream, PublishWork:
		i.Operation, p.State = r.Operation, StateActive
	case SelectBatch:
		if err := b.selectBatch(r.Items); err != nil {
			return Change{}, err
		}
	case DismissProposal, DeferProposal:
		v := i.Current().proposal(r.Proposal)
		if v == nil || (v.Status != ProposalOpen && v.Status != ProposalDeferred) {
			return Change{}, errWorkConflict
		}
		switch r.Operation {
		case DismissProposal:
			v.Status, v.Reason = ProposalDismissed, text
			if !slices.ContainsFunc(i.Current().Proposals, func(v Proposal) bool { return v.Status != ProposalDismissed }) {
				b.finishBatch(BatchNoChange, "All proposals dismissed")
			}
		case DeferProposal:
			v.Status, v.Reason = ProposalDeferred, text
		}
	case AcceptBatch:
		i.Stage, p.State = WorkPromote, StateActive
	case RerunEvaluation:
		i.Stage, p.State, p.Guidance = WorkMeasure, StateActive, text
	case RejectBatch:
		b.finishBatch(BatchRejected, "Rejected by owner")
	case RequestBatchChanges:
		if err := b.requestFeedback(r.Items, text); err != nil {
			return Change{}, err
		}
	case DiscardBatch:
		if i.Operation != "" {
			p.endOperation()
		} else {
			b.finishBatch(BatchDiscarded, "Stopped by owner")
		}
	}
	b.event(EventWork, "Owner request · %s", r.Operation)
	return b.Change, nil
}

func (b *builder) startWork(v WorkSettings, base string) {
	p := &b.Project
	v.Mission, v.Scope, v.Check = strings.TrimSpace(v.Mission), strings.TrimSpace(v.Scope), strings.TrimSpace(v.Check)
	if !v.Discover {
		v.Scope = "" // the brief says everything
	}
	if p.Work.Stage == WorkSetup {
		p.Work.Batches = nil // replace the setup placeholder with the first batch
	}
	first := Batch{Session: derivedID(p.ID, "work", p.Version), Base: base, Settings: v}
	if v.Discover {
		first.Number = 1
	}
	b.startBatch(first)
}

// Owner order is authoritative. A new assessment never authorizes work.
func (b *builder) selectBatch(choices []Selection) error {
	i := b.Project.Work
	c := i.Current()
	if len(choices) == 0 || len(choices) > 10 {
		return invalidWork("Select one to ten proposals")
	}
	for _, choice := range choices {
		v := c.proposal(choice.Proposal)
		if v == nil || (v.Status != ProposalOpen && v.Status != ProposalDeferred) {
			return errWorkConflict
		}
		text := strings.TrimSpace(choice.Text)
		if text == "" {
			text = v.Title + "\n" + v.Benefit
		}
		if len(text) > 16000 {
			return invalidWork("Use at most 16000 bytes per brief")
		}
		v.Status = ProposalSelected
		c.Items = append(c.Items, BatchItem{Proposal: v.ID, Brief: text, Status: ItemQueued})
	}
	i.Stage, b.Project.State = WorkPrepare, StateActive
	return nil
}

func (b *builder) requestFeedback(items []Selection, text string) error {
	i := b.Project.Work
	c := i.Current()
	var lines []string
	if text != "" {
		lines = append(lines, text)
	}
	seen := map[string]bool{}
	for _, v := range items {
		n := slices.IndexFunc(c.Items, func(it BatchItem) bool { return it.Proposal == v.Proposal })
		if !c.Settings.Discover || n < 0 || seen[v.Proposal] || strings.TrimSpace(v.Text) == "" {
			return invalidWork("Give feedback on selected items only")
		}
		seen[v.Proposal] = true
		lines = append(lines, fmt.Sprintf("Item %d (%s): %s", n+1, c.proposal(v.Proposal).Title, strings.TrimSpace(v.Text)))
	}
	feedback := strings.Join(lines, "\n")
	if feedback == "" || len(feedback) > 16000 {
		return invalidWork("Give feedback using at most 16000 bytes")
	}
	c.Feedback = append(c.Feedback, feedback)
	i.Stage, b.Project.State = WorkFeedback, StateActive
	return nil
}
