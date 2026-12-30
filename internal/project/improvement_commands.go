package project

import (
	"fmt"
	"slices"
	"strings"
)

// ImprovementOperation is a versioned owner decision. AllowedImprovements
// drives both the project page and validation in Apply.
type ImprovementOperation string

const (
	StartImprovement    ImprovementOperation = "start"
	PublishImprovements ImprovementOperation = "publish"
	SelectBatch         ImprovementOperation = "select"
	DismissProposal     ImprovementOperation = "dismiss"
	DeferProposal       ImprovementOperation = "defer"
	AcceptImprovement   ImprovementOperation = "accept"
	RejectImprovement   ImprovementOperation = "reject"
	RerunEvaluation     ImprovementOperation = "rerun"
	RequestBatchChanges ImprovementOperation = "changes"
	SyncUpstream        ImprovementOperation = "sync"
	DiscardImprovement  ImprovementOperation = "discard"
)

type Selection struct {
	Proposal string
	Text     string
}

type Improve struct {
	Items     []Selection
	Version   int
	Operation ImprovementOperation
	Settings  ImprovementSettings
	Proposal  string
	Text      string
}

func allowedDuringImprovement(p Project, a ActionName) bool {
	i := p.Improvement
	if i != nil && i.Operation != "" {
		return a == ActionRetry
	}
	if !i.Live() {
		return true
	}
	if i.Stage == ImprovementPromote {
		return a == ActionRetry
	}
	if a == ActionCancel || a == ActionContinue {
		return false
	}
	if a == ActionApprove || a == ActionFeedback || a == ActionAnswers {
		return i.Stage == ImprovementBuild
	}
	return true
}

func (s Snapshot) AllowedImprovements() []ImprovementOperation {
	p := s.Project
	i := p.Improvement
	// The controller checks the branch before abandoning a failed sync or promotion.
	if i != nil && (i.Operation != "" || i.Stage == ImprovementPromote) {
		if p.State == StateFailed {
			return []ImprovementOperation{DiscardImprovement}
		}
		return nil
	}
	if !i.Live() {
		if p.Phase != PhaseCompleted || p.State != StateFinished || s.Accepted().EndSHA == "" {
			return nil
		}
		ops := []ImprovementOperation{StartImprovement}
		if p.Source == SourceGit {
			ops = append(ops, SyncUpstream)
		}
		if i != nil && len(i.Unpublished) > 0 {
			ops = append(ops, PublishImprovements)
		}
		return ops
	}

	ops := []ImprovementOperation{DiscardImprovement}
	if p.State == StateWaiting {
		switch i.Stage {
		case ImprovementSelect:
			if len(i.Unpublished) > 0 {
				ops = append(ops, PublishImprovements)
			}
			return append(ops, SelectBatch, DismissProposal, DeferProposal)
		case ImprovementDecision:
			ops = append(ops, RerunEvaluation, RejectImprovement, RequestBatchChanges)
			c := i.Current()
			if (c.Verdict == VerdictPass || c.Verdict == VerdictInconclusive) && c.After != nil && c.After.Exit == 0 {
				ops = append(ops, AcceptImprovement)
			}
		}
	}
	return ops
}

// endOperation returns to the waiting session, if there is one.
func (p *Project) endOperation() {
	i := p.Improvement
	i.Operation, i.SyncTarget, p.State = "", "", StateFinished
	if i.Live() {
		p.State = StateWaiting
	}
	p.clearAttempt()
}

func invalidImprovement(msg string) error {
	return &InvalidError{Fields: map[string]string{"improvement": msg}}
}

var errImprovementConflict = fmt.Errorf("%w: refresh the project before changing this improvement", ErrConflict)

func (s Snapshot) improve(cmd Command, r Improve) (Change, error) {
	if r.Version != s.Project.Version || !slices.Contains(s.AllowedImprovements(), r.Operation) {
		return Change{}, errImprovementConflict
	}
	text := strings.TrimSpace(r.Text)
	if len(text) > 16000 {
		return Change{}, invalidImprovement("Use at most 16000 bytes")
	}
	b := begin(s, cmd.Actor, cmd.Now)
	p := &b.Project
	i := p.Improvement
	switch r.Operation {
	case StartImprovement:
		var validation InvalidError
		r.Settings.validate(&validation)
		if err := validation.orNil(); err != nil {
			return Change{}, err
		}
		p.clearAttempt()
		b.startImprovement(r.Settings, s.Accepted().EndSHA)
	case SyncUpstream, PublishImprovements:
		if i == nil {
			i = &Improvement{Stage: ImprovementFinished}
			p.Improvement = i
		}
		i.Operation, p.State = r.Operation, StateActive
	case SelectBatch:
		if err := b.selectBatch(r.Items); err != nil {
			return Change{}, err
		}
	case DismissProposal, DeferProposal:
		v := i.Current().proposal(r.Proposal)
		if v == nil || (v.Status != ProposalOpen && v.Status != ProposalDeferred) {
			return Change{}, errImprovementConflict
		}
		switch r.Operation {
		case DismissProposal:
			v.Status, v.Reason = ProposalDismissed, text
			if !slices.ContainsFunc(i.Current().Proposals, func(v Proposal) bool { return v.Status != ProposalDismissed }) {
				b.finishBatch(BatchNoChange, "All proposals dismissed", true)
			}
		case DeferProposal:
			v.Status, v.Reason = ProposalDeferred, text
		}
	case AcceptImprovement:
		i.Stage, p.State = ImprovementPromote, StateActive
	case RerunEvaluation:
		i.Stage, p.State = ImprovementMeasure, StateActive
	case RejectImprovement:
		b.finishBatch(BatchRejected, "Rejected by owner", false)
	case RequestBatchChanges:
		if err := b.requestFeedback(r.Items, text); err != nil {
			return Change{}, err
		}
	case DiscardImprovement:
		if i.Operation != "" {
			p.endOperation()
		} else {
			b.finishBatch(BatchDiscarded, "Stopped by owner", true)
		}
	}
	b.event(EventImprovement, "Improvement session · %s", r.Operation)
	return b.Change, nil
}

func (b *builder) startImprovement(v ImprovementSettings, base string) {
	p := &b.Project
	v.Mission, v.Scope, v.Check = strings.TrimSpace(v.Mission), strings.TrimSpace(v.Scope), strings.TrimSpace(v.Check)
	if p.Improvement == nil || p.Improvement.Stage == ImprovementSetup {
		p.Improvement = &Improvement{}
	}
	b.startBatch(Batch{Session: derivedID(p.ID, "improvement", p.Version), Number: 1, Base: base, Settings: v})
}

// Owner order is authoritative. A new assessment never authorizes work.
func (b *builder) selectBatch(choices []Selection) error {
	i := b.Project.Improvement
	c := i.Current()
	if len(choices) == 0 || len(choices) > 10 {
		return invalidImprovement("Select one to ten proposals")
	}
	for _, choice := range choices {
		v := c.proposal(choice.Proposal)
		if v == nil || (v.Status != ProposalOpen && v.Status != ProposalDeferred) {
			return errImprovementConflict
		}
		text := strings.TrimSpace(choice.Text)
		if text == "" {
			text = v.Title + "\n" + v.Benefit
		}
		if len(text) > 16000 {
			return invalidImprovement("Use at most 16000 bytes per brief")
		}
		v.Status = ProposalSelected
		c.Items = append(c.Items, BatchItem{Proposal: v.ID, Brief: text, Status: ItemQueued})
	}
	i.Stage, b.Project.State = ImprovementPrepare, StateActive
	return nil
}

func (b *builder) requestFeedback(items []Selection, text string) error {
	i := b.Project.Improvement
	c := i.Current()
	var lines []string
	if text != "" {
		lines = append(lines, text)
	}
	seen := map[string]bool{}
	for _, v := range items {
		n := slices.IndexFunc(c.Items, func(it BatchItem) bool { return it.Proposal == v.Proposal })
		if n < 0 || seen[v.Proposal] || strings.TrimSpace(v.Text) == "" {
			return invalidImprovement("Give feedback on selected improvements only")
		}
		seen[v.Proposal] = true
		lines = append(lines, fmt.Sprintf("Item %d (%s): %s", n+1, c.proposal(v.Proposal).Title, strings.TrimSpace(v.Text)))
	}
	feedback := strings.Join(lines, "\n")
	if feedback == "" || len(feedback) > 16000 {
		return invalidImprovement("Give feedback using at most 16000 bytes")
	}
	c.Feedback = append(c.Feedback, feedback)
	i.Stage, b.Project.State = ImprovementFeedback, StateActive
	return nil
}
