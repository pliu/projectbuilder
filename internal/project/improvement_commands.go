package project

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// ImprovementOperation is a versioned owner decision. AllowedImprovements
// drives both the project page and validation in Apply.
type ImprovementOperation string

const MaxImprovementMinutes = 43200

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
	ExtendDeadline      ImprovementOperation = "extend"
	RemoveBudget        ImprovementOperation = "remove_budget"
	DiscardImprovement  ImprovementOperation = "discard"
)

func allowedDuringImprovement(p Project, a ActionName) bool {
	i := p.Improvement
	if !i.Live() {
		return true
	}
	if i.Stage == ImprovementPromote || i.Stage == ImprovementPublish {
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

func (s Snapshot) AllowedImprovements(now time.Time) []ImprovementOperation {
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

	// The controller checks the branch before abandoning a failed promotion.
	switch i.Stage {
	case ImprovementPromote, ImprovementPublish:
		if p.State == StateFailed {
			return []ImprovementOperation{DiscardImprovement}
		}
		return nil
	}
	ops := []ImprovementOperation{DiscardImprovement}
	if !i.Deadline.IsZero() && !i.Expired(now) && i.Current().Settings.Minutes < MaxImprovementMinutes {
		ops = append(ops, ExtendDeadline)
	}
	canStart := !i.Expired(now) && i.BlockedBy == NoLimit
	if c := i.Current(); canStart && !i.StopAfter && c.Number < c.Settings.MaxCycles {
		ops = append(ops, StopAfterCycle, SteerNextCycle)
	}
	if (p.State == StatePaused || p.State == StateWaiting) && i.BlockedBy == UnknownCost && !i.Expired(now) {
		ops = append(ops, RemoveBudget)
	}
	if p.State == StateWaiting {
		switch i.Stage {
		case ImprovementSelect:
			if canStart {
				return append(ops, SelectProposal, DismissProposal, DeferProposal)
			}
		case ImprovementDecision:
			if canStart {
				ops = append(ops, RerunEvaluation)
			}
			ops = append(ops, RejectImprovement)
			c := i.Current()
			if (c.Verdict == VerdictPass || c.Verdict == VerdictInconclusive) && c.After != nil && c.After.Exit == 0 {
				ops = append(ops, AcceptImprovement)
			}
		}
	}
	return ops
}

func invalidImprovement(msg string) error {
	return &InvalidError{Fields: map[string]string{"improvement": msg}}
}

// Adjustments preserve the work of the turn in progress.
func (r Improve) Adjustment() bool {
	return r.Operation == StopAfterCycle || r.Operation == SteerNextCycle || r.Operation == ExtendDeadline
}

func (p Project) OnlySteeredSince(previous Project) bool {
	i, old := p.Improvement, previous.Improvement
	return i.Live() && old.Live() && i.Current().Session == old.Current().Session &&
		p.Version > previous.Version && p.Version-previous.Version == i.Adjustments-old.Adjustments
}

var errImprovementConflict = fmt.Errorf("%w: refresh the project before changing this improvement", ErrConflict)

func (s Snapshot) improve(cmd Command, r Improve) (Change, error) {
	if i := s.Project.Improvement; i.Live() && i.Expired(cmd.Now) && (r.Operation == SelectProposal || r.Operation == RerunEvaluation) {
		return Change{}, fmt.Errorf("%w: deadline reached. Decide on the existing result or discard this cycle and start a new session", ErrConflict)
	}
	if r.Version != s.Project.Version || !slices.Contains(s.AllowedImprovements(cmd.Now), r.Operation) {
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
		p.clearAttempt()
		p.startImprovement(r.Settings, s.Accepted().EndSHA, cmd.Now)
	case PublishImprovements:
		i.Stage, p.State = ImprovementPublish, StateActive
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
				b.finishCycle(CycleNoChange, "All proposals dismissed", true)
			}
		case DeferProposal:
			v.Status, v.Reason = "deferred", text
		}
	case AcceptImprovement:
		i.Stage, p.State = ImprovementPromote, StateActive
	case RerunEvaluation:
		i.Stage, p.State = ImprovementMeasure, StateActive
	case RejectImprovement:
		b.finishCycle(CycleRejected, text, false)
	case StopAfterCycle:
		i.StopAfter, i.NextMission = true, ""
	case ExtendDeadline:
		if r.Minutes < 1 || r.Minutes > MaxImprovementMinutes-i.Current().Settings.Minutes {
			return Change{}, invalidImprovement("Add at least one minute and keep the total session within 30 days")
		}
		i.Deadline = i.Deadline.Add(time.Duration(r.Minutes) * time.Minute)
		i.Current().Settings.Minutes += r.Minutes
		b.event(EventImprovement, "Extended deadline by %d minutes to %s", r.Minutes, i.Deadline.Format(time.RFC3339))
		return b.Change, nil
	case RemoveBudget:
		i.Current().Settings.Budget = 0
		i.setLimit(NoLimit)
		if i.Stage == ImprovementSelect && i.Current().Settings.Automatic {
			b.selectProposal(&i.Current().Proposals[0], "")
		}
	case SteerNextCycle:
		if text == "" {
			return Change{}, invalidImprovement("Enter the next mission")
		}
		i.NextMission = text
	case DiscardImprovement:
		if i.Stage == ImprovementPublish {
			i.Stage, p.State = ImprovementFinished, StateFinished
			p.clearAttempt()
		} else {
			b.finishCycle(CycleDiscarded, "Stopped by owner", true)
		}
	}
	b.event(EventImprovement, "Improvement session · %s", r.Operation)
	return b.Change, nil
}
