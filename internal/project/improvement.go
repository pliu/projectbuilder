package project

import (
	"math"
	"slices"
	"strings"
	"time"
)

func (i *Improvement) Live() bool {
	return i != nil && i.Stage != ImprovementFinished && i.Stage != ImprovementSetup
}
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

func (i *Improvement) Publishing() bool { return i != nil && i.Stage == ImprovementPublish }

// Candidate reports whether the active build owns a separate checkout.
func (p Project) Candidate() bool {
	i := p.Improvement
	return i.Live() && !i.Publishing() && i.Current().Build != 0 && i.Current().Decision == ""
}

// PlanningBaseline returns the product revision shared by this cycle's
// planning turns. Breakdown also sees the newly committed design documents.
func (p Project) PlanningBaseline(kind ActionKind) *Cycle {
	if !p.Improvement.Live() {
		return nil
	}
	c := p.Improvement.Current()
	if c.Base == "" {
		return nil
	}
	switch kind {
	case InspectProduct, RankProposals:
		// These checkouts come directly from c.Base, even after a rejected build.
		return c
	case RunPlanner, CheckScope, DoBreakdown:
		if p.Candidate() && p.BaseSHA == c.Base {
			return c
		}
	}
	return nil
}

const MaxBaselineChecks = 12

func (p Project) recordChecks(kind ActionKind, checks []BaselineCheck) {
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

// PendingPublication returns accepted cycles in build order.
func (i *Improvement) PendingPublication() []Cycle {
	if i == nil || len(i.Unpublished) == 0 {
		return nil
	}
	var pending []Cycle
	for _, c := range i.Cycles {
		if c.Decision != CycleAccepted {
			continue
		}
		if _, ok := slices.BinarySearch(i.Unpublished, c.Build); ok {
			pending = append(pending, c)
		}
	}
	return pending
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
	if v.Minutes < 0 || v.Minutes > MaxImprovementMinutes {
		errs.add("improvement.minutes", "Choose 1–43200 minutes or 0 for no time limit")
	}
	if v.Budget < 0 {
		errs.add("improvement.budget", "Enter a nonnegative budget")
	}
}

func (p *Project) startImprovement(v ImprovementSettings, base string, now time.Time) {
	p.State = StateActive
	v.Check = strings.TrimSpace(v.Check)
	if p.Improvement == nil || p.Improvement.Stage == ImprovementSetup {
		p.Improvement = &Improvement{}
	}
	i := p.Improvement
	i.Stage = ImprovementInspect
	i.setLimit(NoLimit)
	i.StopAfter = false
	i.NextMission = ""
	i.Deadline = time.Time{}
	if v.Minutes > 0 {
		i.Deadline = now.Add(time.Duration(v.Minutes) * time.Minute)
	}
	i.Cycles = append(i.Cycles, Cycle{Session: derivedID(p.ID, "improvement", p.Version), Number: 1, Base: base, Settings: v})
}

func (c *Cycle) proposal(id string) *Proposal {
	for n := range c.Proposals {
		if c.Proposals[n].ID == id {
			return &c.Proposals[n]
		}
	}
	return nil
}

// SelectedProposal returns the proposal being built, if one has been selected.
func (c *Cycle) SelectedProposal() *Proposal {
	if c.Selected == "" {
		return nil
	}
	return c.proposal(c.Selected)
}

func (i *Improvement) repeated(v Proposal) bool {
	title := strings.TrimSpace(v.Title)
	for n, c := range i.Cycles {
		for _, old := range c.Proposals {
			// Deferred and unchosen suggestions may return in a later cycle.
			if old.Status == "deferred" || (old.Status == "discarded" && c.Build == 0) || (old.Status == "open" && n < len(i.Cycles)-1) {
				continue
			}
			if old.Evidence == v.Evidence && strings.EqualFold(strings.TrimSpace(old.Title), title) {
				return true
			}
		}
	}
	return false
}

// ImprovementLimit identifies why the next turn cannot start.
// StopReason holds the owner-facing explanation, including free-form summaries.
type ImprovementLimit string

const (
	NoLimit         ImprovementLimit = ""
	DeadlineReached ImprovementLimit = "deadline"
	SpendingReached ImprovementLimit = "budget"
	UnknownCost     ImprovementLimit = "unknown_cost"
)

func (limit ImprovementLimit) Message() string {
	switch limit {
	case DeadlineReached:
		return "Deadline reached"
	case SpendingReached:
		return "Spending threshold reached"
	case UnknownCost:
		return "Unknown turn cost"
	}
	return ""
}

func (i *Improvement) setLimit(limit ImprovementLimit) {
	i.BlockedBy, i.StopReason = limit, limit.Message()
}

// Sum prices in billionths of a dollar to keep sub-cent usage while
// comparing caps exactly. Saturate instead of overflowing on large inputs.
func nanos(usd float64) int64 {
	if usd >= float64(math.MaxInt64)/1e9 {
		return math.MaxInt64
	}
	return max(0, int64(math.Round(usd*1e9)))
}

// Spend includes interrupted and failed turns, which may have incurred costs.
func (i *Improvement) Spend(runs []Run) (spent float64, unknown bool) {
	total, unknown := i.spendNanos(runs)
	return float64(total) / 1e9, unknown
}

func (i *Improvement) spendNanos(runs []Run) (total int64, unknown bool) {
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
			total += min(nanos(*r.CostUSD), math.MaxInt64-total)
		}
	}
	return total, unknown
}

func (i *Improvement) Expired(now time.Time) bool {
	return !i.Deadline.IsZero() && !now.Before(i.Deadline)
}

func (i *Improvement) Limit(now time.Time, runs []Run) ImprovementLimit {
	if i.Expired(now) {
		return DeadlineReached
	}
	if cap := i.Current().Settings.Budget; cap > 0 {
		spent, unknown := i.spendNanos(runs)
		if spent >= nanos(cap) {
			return SpendingReached
		}
		if unknown {
			return UnknownCost
		}
	}
	return ""
}
