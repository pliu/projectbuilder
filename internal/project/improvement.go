package project

import (
	"math"
	"slices"
	"strings"
)

func (i *Improvement) Live() bool {
	return i != nil && i.Stage != ImprovementFinished && i.Stage != ImprovementSetup
}
func (i *Improvement) Current() *Batch { return &i.Batches[len(i.Batches)-1] }
func (i *Improvement) clone() *Improvement {
	if i == nil {
		return nil
	}
	v := *i
	v.Batches = slices.Clone(i.Batches)
	if len(i.Batches) > 0 {
		v.Current().Items = slices.Clone(i.Current().Items)
		v.Current().Feedback = slices.Clone(i.Current().Feedback)
		v.Current().Proposals = slices.Clone(i.Current().Proposals)
	}
	v.Unpublished = slices.Clone(i.Unpublished)
	return &v
}

func (i *Improvement) Publishing() bool { return i != nil && i.Stage == ImprovementPublish }

// Candidate reports whether the active build owns a separate checkout.
func (p Project) Candidate() bool {
	i := p.Improvement
	return i.Live() && i.Stage != ImprovementSync && !i.Publishing() && i.Current().Build != 0 && i.Current().Decision == ""
}

// PlanningBaseline returns the product revision shared by this batch's
// planning turns. Breakdown also sees the newly committed design documents.
func (p Project) PlanningBaseline(kind ActionKind) *Batch {
	if !p.Improvement.Live() || p.Improvement.Stage == ImprovementSync {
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
		if p.Candidate() && p.DesignBase() == c.Base {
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

func (v ImprovementSettings) AllowedScope() string {
	if strings.TrimSpace(v.Scope) == "" {
		return "Any part of the project needed for the selected improvements."
	}
	return v.Scope
}

func (v ImprovementSettings) validate(errs *InvalidError) {
	errs.require("improvement.mission", v.Mission)

	if len(v.Mission)+len(v.Scope)+len(v.Check) > 16000 {
		errs.add("improvement", "Use at most 16000 bytes for the mission, scope and check together")
	}
}

func (b *builder) startImprovement(v ImprovementSettings, base string) {
	p := &b.Project
	v.Mission, v.Scope, v.Check = strings.TrimSpace(v.Mission), strings.TrimSpace(v.Scope), strings.TrimSpace(v.Check)
	if p.Improvement == nil || p.Improvement.Stage == ImprovementSetup {
		p.Improvement = &Improvement{}
	}
	i := p.Improvement
	i.StopReason = ""
	b.startBatch(Batch{Session: derivedID(p.ID, "improvement", p.Version), Number: 1, Base: base, Settings: v})
}

func (c *Batch) proposal(id string) *Proposal {
	for n := range c.Proposals {
		if c.Proposals[n].ID == id {
			return &c.Proposals[n]
		}
	}
	return nil
}

func (p Project) DesignBase() string {
	if p.Candidate() && p.Improvement.Current().RevisionBase != "" {
		return p.Improvement.Current().RevisionBase
	}
	return p.BaseSHA
}

// Rankings assign fresh IDs. New evidence can justify revisiting the same title.
func (v Proposal) SameSuggestion(other Proposal) bool {
	return strings.TrimSpace(v.Evidence) == strings.TrimSpace(other.Evidence) &&
		strings.EqualFold(strings.TrimSpace(v.Title), strings.TrimSpace(other.Title))
}

func (i *Improvement) proposalStatus(v Proposal) string {
	for n, c := range slices.Backward(i.Batches) {
		for _, old := range c.Proposals {
			if !v.SameSuggestion(old) {
				continue
			}
			if n == len(i.Batches)-1 {
				return ""
			}
			switch old.Status {
			case "dismissed", "rejected", "accepted":
				return ""
			case "deferred":
				return "deferred"
			default:
				return "open"
			}
		}
	}
	return "open"
}

// Sum session prices in billionths of a dollar to keep sub-cent usage. Saturate instead of overflowing on large inputs.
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
	if i == nil || len(i.Batches) == 0 {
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
