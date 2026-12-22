package project

import "strings"

// The inspection cycle counts as the first use of the ranking.
const rankingLifetime = 5

// The current cycle owns a snapshot of the remaining ranked proposals.
// Carry only unconsumed choices. Measurements, checks and agent conclusions
// describe a particular checkout and stay in the cycle that produced them.
func (b *builder) startCycle(next Cycle) {
	p := &b.Project
	i := p.Improvement
	p.State, i.Stage = StateActive, ImprovementInspect
	if len(i.Cycles) > 0 {
		previous := i.Current()
		if previous.canReuseRanking(next) {
			next.BacklogAge = previous.BacklogAge + 1
			for _, v := range previous.Proposals {
				if v.Status == "open" || v.Status == "deferred" {
					next.Proposals = append(next.Proposals, v)
				}
			}
		}
	}
	i.Cycles = append(i.Cycles, next)
	if next.BacklogAge > 0 {
		b.event(EventImprovement, "Cycle %d · Reusing the ranked backlog", next.Number)
		b.offerProposals()
	}
}

func (c *Cycle) canReuseRanking(next Cycle) bool {
	if c.BacklogAge+1 >= rankingLifetime || strings.TrimSpace(c.Settings.Mission) != strings.TrimSpace(next.Settings.Mission) ||
		c.Settings.Scope != next.Settings.Scope || c.Settings.Strategy != next.Settings.Strategy {
		return false
	}
	// A new session can continue the same line of work, but a manual build
	// or an abandoned assessment requires a new inspection.
	switch c.Decision {
	case CycleAccepted:
		if c.Candidate != next.Base {
			return false
		}
	case CycleRejected:
		if c.Base != next.Base {
			return false
		}
	default:
		return false
	}
	return c.nextProposal() != nil
}

func (c *Cycle) nextProposal() *Proposal {
	for n := range c.Proposals {
		v := &c.Proposals[n]
		// Rankings saved before priority labels contained only worthwhile choices.
		if v.Status == "open" && v.Priority != "low" {
			return v
		}
	}
	return nil
}

func (b *builder) offerProposals() {
	i := b.Project.Improvement
	c := i.Current()
	if !c.Settings.Automatic {
		i.Stage, b.Project.State = ImprovementSelect, StateWaiting
		return
	}
	if v := c.nextProposal(); v != nil {
		b.selectProposal(v, "")
		return
	}
	// A fresh ranking with only minor suggestions must not cause an
	// immediate inspection loop or start low-priority work automatically.
	b.finishCycle(CycleNoChange, "Only low-priority improvements remain", true)
}
