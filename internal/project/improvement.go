package project

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func (i *Improvement) Live() bool      { return i != nil && i.Stage != "finished" && i.Stage != "setup" }
func (i *Improvement) Current() *Cycle { return &i.Cycles[len(i.Cycles)-1] }
func (i *Improvement) clone() *Improvement {
	if i == nil {
		return nil
	}
	v := *i
	v.Cycles = slices.Clone(i.Cycles)
	if len(i.Cycles) > 0 {
		v.Current().Proposals = slices.Clone(i.Current().Proposals)
	}
	v.Unpublished = slices.Clone(i.Unpublished)
	return &v
}

func (p Project) Candidate() bool {
	i := p.Improvement
	return i.Live() && i.Stage != "publish" && i.Current().Build != 0 && i.Current().Decision == ""
}

// Accepted skips all abandoned attempts, including those stopped before breakdown.
func (s Snapshot) Accepted() Build {
	return s.acceptedFrom(s.Build())
}

func (s Snapshot) AcceptedPrevious() Build {
	return s.acceptedFrom(s.Previous())
}

func (s Snapshot) acceptedFrom(b Build) Build {
	if i := s.Project.Improvement; i != nil {
		for _, c := range slices.Backward(i.Cycles) {
			if c.Build == b.Number && c.Decision != "accepted" && b.Number > 0 {
				if b.Number == 1 {
					return Build{EndSHA: c.Base}
				}
				b = s.PreviousBuilds[b.Number-2]
			}
		}
	}
	return b
}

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

func (v ImprovementSettings) validate(errs *InvalidError) {
	errs.require("improvement.mission", v.Mission)
	errs.require("improvement.scope", v.Scope)
	if len(v.Mission)+len(v.Scope)+len(v.Check) > 16000 {
		errs.add("improvement", "Use at most 16000 bytes for the mission, scope and check together")
	}
	if !slices.Contains([]string{"balanced", "polish", "expand", "harden", "optimize", "simplify"}, v.Strategy) {
		errs.add("improvement.strategy", "Choose a strategy")
	}
	if v.MaxCycles < 1 || v.MaxCycles > 100 {
		errs.add("improvement.max_cycles", "Choose 1–100 cycles")
	}
	if v.Minutes < 1 || v.Minutes > 43200 {
		errs.add("improvement.minutes", "Choose 1–43200 minutes")
	}
	if v.Budget < 0 {
		errs.add("improvement.budget", "Enter a nonnegative budget")
	}
}

func (p *Project) startImprovement(v ImprovementSettings, base string, now time.Time) {
	v.Check = strings.TrimSpace(v.Check)
	if p.Improvement == nil || p.Improvement.Stage == "setup" {
		p.Improvement = &Improvement{}
	}
	i := p.Improvement
	i.Stage = "inspect"
	i.StopReason = ""
	i.StopAfter = false
	i.NextMission = ""
	i.Deadline = now.Add(time.Duration(v.Minutes) * time.Minute)
	i.Cycles = append(i.Cycles, Cycle{Session: derivedID(p.ID, "improvement", p.Version), Number: 1, Base: base, Settings: v})
}

func invalidImprovement(msg string) error {
	return &InvalidError{Fields: map[string]string{"improvement": msg}}
}

// Adjustments only affect the boundary after this cycle. They do not
// invalidate the result of the turn in progress.
func (r Improve) Adjustment() bool { return r.Operation == "stop" || r.Operation == "steer" }

func (p Project) OnlySteeredSince(previous Project) bool {
	i, old := p.Improvement, previous.Improvement
	return i.Live() && old.Live() && i.Current().Session == old.Current().Session &&
		p.Version > previous.Version && p.Version-previous.Version == i.Adjustments-old.Adjustments
}

func (s Snapshot) improve(cmd Command, r Improve) (Change, error) {
	b := begin(s, cmd.Actor, cmd.Now)
	p := &b.Project
	i := p.Improvement
	conflict := fmt.Errorf("%w: refresh the project before changing this improvement", ErrConflict)
	if r.Version != s.Project.Version {
		return Change{}, conflict
	}
	text := strings.TrimSpace(r.Text)
	if len(text) > 16000 {
		return Change{}, invalidImprovement("Use at most 16000 characters")
	}
	switch r.Operation {
	case "start", "publish":
		if i.Live() || p.Phase != PhaseCompleted || p.State != StateFinished || s.Accepted().EndSHA == "" {
			return Change{}, conflict
		}
		if r.Operation == "publish" {
			if i == nil || len(i.Unpublished) == 0 {
				return Change{}, conflict
			}
			i.Stage = "publish"
		} else {
			var validation InvalidError
			r.Settings.validate(&validation)
			if err := validation.orNil(); err != nil {
				return Change{}, err
			}
			p.startImprovement(r.Settings, s.Accepted().EndSHA, cmd.Now)
		}
		p.State = StateActive
	default:
		if !i.Live() {
			return Change{}, conflict
		}
		c := i.Current()
		if i.Stage == "promote" || i.Stage == "publish" {
			if r.Operation != "discard" || p.State != StateFailed || i.Stage == "promote" {
				return Change{}, conflict
			}
			i.Stage = "finished"
			p.State = StateFinished
			p.Error = ""
			p.Attempt = 0
			break
		}
		if r.Adjustment() {
			i.Adjustments++
		}
		switch r.Operation {
		case "select", "dismiss", "defer":
			if i.Stage != "select" || p.State != StateWaiting {
				return Change{}, conflict
			}
			idx := slices.IndexFunc(c.Proposals, func(v Proposal) bool { return v.ID == r.Proposal && (v.Status == "open" || v.Status == "deferred") })
			if idx < 0 {
				return Change{}, conflict
			}
			v := &c.Proposals[idx]
			switch r.Operation {
			case "select":
				b.selectProposal(v, text)
			case "dismiss":
				v.Status = "dismissed"
				v.Reason = text
				if !slices.ContainsFunc(c.Proposals, func(p Proposal) bool { return p.Status != "dismissed" }) {
					b.finishCycle("no_change", "All proposals dismissed", true)
				}
			case "defer":
				v.Status = "deferred"
				v.Reason = text
			}
		case "accept", "rerun", "reject":
			if i.Stage != "decision" || p.State != StateWaiting {
				return Change{}, conflict
			}
			switch r.Operation {
			case "accept":
				if c.Verdict == "fail" || c.After == nil || c.After.Exit != 0 {
					return Change{}, conflict
				}
				i.Stage = "promote"
				p.State = StateActive
			case "rerun":
				i.Stage = "measure"
				p.State = StateActive
			case "reject":
				b.finishCycle("rejected", text, false)
			}
		case "stop":
			i.StopAfter = true
		case "remove_budget":
			if p.State != StatePaused || i.StopReason != "Unknown turn cost" {
				return Change{}, conflict
			}
			c.Settings.Budget = 0
			i.StopReason = ""
		case "steer":
			if text == "" {
				return Change{}, invalidImprovement("Enter the next mission")
			}
			i.NextMission = text
		case "discard":
			b.finishCycle("discarded", "Stopped by owner", true)
		default:
			return Change{}, conflict
		}
	}
	b.event(EventImprovement, "Improvement session · %s", r.Operation)
	return b.Change, nil
}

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
	for n, v := range c.Proposals {
		if v.ID == c.Selected {
			c.Proposals[n].Status = decision
			c.Proposals[n].Reason = reason
		}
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
		if r.Limit == "Unknown turn cost" {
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
		rev, err := decide(s, p.CurrentRevision, DecisionApproved, Command{Actor: ActorSystem, Now: b.now})
		if err != nil {
			return err
		}
		rev.Hashes = r.Hashes
		b.Revisions = []DesignRevision{rev}
		p.Phase = PhaseBreakdown
		b.event(EventApproved, "Delegated approval of revision %d", rev.Number)
	case MeasureCandidate:
		c.After, c.Candidate, c.Diff = r.Measurement, r.Candidate, r.Diff
		i.Stage = "evaluate"
	case EvaluateCandidate:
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
	case PromoteCandidate:
		b.finishCycle("accepted", c.Reason, false)
	case PublishAccepted:
		p.PRURL, p.PRTitle, p.PRBody = r.Published.PRURL, r.Published.PRTitle, r.Published.PRBody
		i.Unpublished = nil
		i.Stage = "finished"
		p.State = StateFinished
	}
	return nil
}

func (i *Improvement) repeated(v Proposal) bool {
	for _, c := range i.Cycles {
		for _, old := range c.Proposals {
			if strings.EqualFold(strings.TrimSpace(old.Title), strings.TrimSpace(v.Title)) && old.Evidence == v.Evidence && old.Status != "deferred" && (old.Status != "open" || c.Session == i.Current().Session && c.Number == i.Current().Number) {
				return true
			}
		}
	}
	return false
}

// Spend includes interrupted and failed turns, which may have incurred costs.
func (i *Improvement) Spend(runs []Run) (spent float64, unknown bool) {
	if i == nil || len(i.Cycles) == 0 {
		return
	}
	for _, r := range runs {
		if r.Session != i.Current().Session || r.StartedAt.IsZero() {
			continue
		}
		if r.CostUSD == nil {
			unknown = true
		} else {
			spent += *r.CostUSD
		}
	}
	return
}

func (i *Improvement) Limit(now time.Time, runs []Run) string {
	if !now.Before(i.Deadline) {
		return "Deadline reached"
	}
	if cap := i.Current().Settings.Budget; cap > 0 {
		spent, unknown := i.Spend(runs)
		if spent >= cap {
			return "Spending threshold reached"
		}
		if unknown {
			return "Unknown turn cost"
		}
	}
	return ""
}
