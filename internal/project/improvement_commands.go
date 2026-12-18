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
	SelectProposal      ImprovementOperation = "select"
	DismissProposal     ImprovementOperation = "dismiss"
	DeferProposal       ImprovementOperation = "defer"
	AcceptImprovement   ImprovementOperation = "accept"
	RejectImprovement   ImprovementOperation = "reject"
	RerunEvaluation     ImprovementOperation = "rerun"
	StopAfterCycle      ImprovementOperation = "stop"
	SteerNextCycle      ImprovementOperation = "steer"
	RemoveBudget        ImprovementOperation = "remove_budget"
	DiscardImprovement  ImprovementOperation = "discard"
)

func allowedDuringImprovement(p Project, a ActionName) bool {
	i := p.Improvement
	if !i.Live() {
		return true
	}
	if i.Stage == "promote" || i.Stage == "publish" {
		return a == ActionRetry
	}
	if a == ActionCancel || a == ActionContinue {
		return false
	}
	if a == ActionApprove || a == ActionFeedback || a == ActionAnswers {
		return i.Stage == "build"
	}
	return true
}

func (s Snapshot) AllowedImprovements() []ImprovementOperation {
	p := s.Project
	i := p.Improvement
	if !i.Live() {
		if p.Phase != PhaseCompleted || p.State != StateFinished || s.Accepted().EndSHA == "" {
			return nil
		}
		ops := []ImprovementOperation{StartImprovement}
		if i != nil && len(i.Unpublished) > 0 {
			ops = append(ops, PublishImprovements)
		}
		return ops
	}

	// Promotion and publication must finish atomically. A failed publication
	// can be abandoned without losing the commits waiting to be published.
	switch i.Stage {
	case "promote":
		return nil
	case "publish":
		if p.State == StateFailed {
			return []ImprovementOperation{DiscardImprovement}
		}
		return nil
	}
	ops := []ImprovementOperation{DiscardImprovement}
	if c := i.Current(); !i.StopAfter && c.Number < c.Settings.MaxCycles {
		ops = append(ops, StopAfterCycle, SteerNextCycle)
	}
	if p.State == StatePaused && i.StopReason == unknownCost {
		return append(ops, RemoveBudget)
	}
	if p.State == StateWaiting {
		switch i.Stage {
		case "select":
			return append(ops, SelectProposal, DismissProposal, DeferProposal)
		case "decision":
			ops = append(ops, RerunEvaluation, RejectImprovement)
			c := i.Current()
			if c.Verdict != "fail" && c.After != nil && c.After.Exit == 0 {
				ops = append(ops, AcceptImprovement)
			}
		}
	}
	return ops
}

func invalidImprovement(msg string) error {
	return &InvalidError{Fields: map[string]string{"improvement": msg}}
}

// Adjustments only affect the boundary after this cycle. They do not
// invalidate the result of the turn in progress.
func (r Improve) Adjustment() bool {
	return r.Operation == StopAfterCycle || r.Operation == SteerNextCycle
}

func (p Project) OnlySteeredSince(previous Project) bool {
	i, old := p.Improvement, previous.Improvement
	return i.Live() && old.Live() && i.Current().Session == old.Current().Session &&
		p.Version > previous.Version && p.Version-previous.Version == i.Adjustments-old.Adjustments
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
	if r.Adjustment() {
		i.Adjustments++
	}
	switch r.Operation {
	case StartImprovement:
		var validation InvalidError
		r.Settings.validate(&validation)
		if err := validation.orNil(); err != nil {
			return Change{}, err
		}
		p.startImprovement(r.Settings, s.Accepted().EndSHA, cmd.Now)
	case PublishImprovements:
		i.Stage, p.State = "publish", StateActive
	case SelectProposal, DismissProposal, DeferProposal:
		v := i.Current().proposal(r.Proposal)
		if v == nil || (v.Status != "open" && v.Status != "deferred") {
			return Change{}, errImprovementConflict
		}
		switch r.Operation {
		case SelectProposal:
			b.selectProposal(v, text)
		case DismissProposal:
			v.Status, v.Reason = "dismissed", text
			if !slices.ContainsFunc(i.Current().Proposals, func(v Proposal) bool { return v.Status != "dismissed" }) {
				b.finishCycle("no_change", "All proposals dismissed", true)
			}
		case DeferProposal:
			v.Status, v.Reason = "deferred", text
		}
	case AcceptImprovement:
		i.Stage, p.State = "promote", StateActive
	case RerunEvaluation:
		i.Stage, p.State = "measure", StateActive
	case RejectImprovement:
		b.finishCycle("rejected", text, false)
	case StopAfterCycle:
		i.StopAfter, i.NextMission = true, ""
	case RemoveBudget:
		i.Current().Settings.Budget = 0
		i.StopReason = ""
	case SteerNextCycle:
		if text == "" {
			return Change{}, invalidImprovement("Enter the next mission")
		}
		i.NextMission = text
	case DiscardImprovement:
		if i.Stage == "publish" {
			i.Stage, p.State = "finished", StateFinished
			p.Error, p.Attempt = "", 0
		} else {
			b.finishCycle("discarded", "Stopped by owner", true)
		}
	}
	b.event(EventImprovement, "Improvement session · %s", r.Operation)
	return b.Change, nil
}
