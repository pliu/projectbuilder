package project

import (
	"fmt"
	"testing"
)

func rankedSession(t *testing.T, automatic bool, priorities ...string) *world {
	t.Helper()
	w := newSession(t)
	w.s.Project.Improvement.Current().Settings.Automatic = automatic
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "Original evidence", Checks: []BaselineCheck{{Command: "before"}}})
	var proposals []Proposal
	for n, priority := range priorities {
		proposals = append(proposals, Proposal{Title: fmt.Sprintf("Idea %d", n), Priority: priority, Evidence: "Original issue", Criteria: []string{"Verify"}})
	}
	w.advance(ImprovementResult{Action: RankProposals, Summary: "Original ranking", Proposals: proposals})
	return w
}

func TestAssistedBacklog(t *testing.T) {
	w := rankedSession(t, false, "high", "high", "medium", "medium", "low")
	p := &w.s.Project
	original := p.Improvement.Current()
	choose := func(op ImprovementOperation, n int) {
		w.must(Improve{Version: p.Version, Operation: op, Proposal: original.Proposals[n].ID})
	}
	choose(DismissProposal, 0)
	choose(DeferProposal, 1)
	choose(SelectProposal, 2)
	p.Improvement.Stage, p.State = ImprovementDecision, StateWaiting
	w.must(Improve{Operation: RejectImprovement, Version: p.Version})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	i := p.Improvement
	c := i.Current()
	if i.Stage != ImprovementSelect || c.BacklogAge != 1 || c.Base != original.Base || len(c.Proposals) != 3 ||
		c.Proposals[0].Status != "deferred" || c.Proposals[1].ID != original.Proposals[3].ID || c.Proposals[2].Priority != "low" ||
		c.Selected != "" || c.Critique != "" || c.Ranking != "" || len(c.Checks) != 0 {
		t.Fatalf("unexpected reuse: %+v", c)
	}
	choose(SelectProposal, 3)
	w.expect(PhaseCompleted, StateActive, PrepareCandidate)
	if p.Improvement.Cycles[0].Proposals[3].Status != "open" || original.Proposals[2].Status != "open" || c.Proposals[1].Status != "open" {
		t.Fatal("selection rewrote earlier choices")
	}
}

func TestTenProposalsRefreshAfterFiveCycles(t *testing.T) {
	var priorities [10]string
	for n := range priorities {
		priorities[n] = "high"
	}
	w := rankedSession(t, true, priorities[:]...)
	p := &w.s.Project
	first := p.Improvement.Current()
	first.Settings.MaxCycles = 10
	for n := range 5 {
		w.expect(PhaseCompleted, StateActive, PrepareCandidate)
		c := p.Improvement.Current()
		if len(c.Proposals) != 10-n || c.Selected != first.Proposals[n].ID || c.Proposals[len(c.Proposals)-1].ID != first.Proposals[9].ID {
			t.Fatalf("lost ranking in cycle %d: %+v", c.Number, c.Proposals)
		}
		c.Candidate = fmt.Sprintf("accepted-%d", n)
		p.Improvement.Stage = ImprovementPromote
		w.advance(ImprovementResult{Action: PromoteCandidate})
	}
	w.expect(PhaseCompleted, StateActive, InspectProduct)
}

func TestBacklogRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, mission, remaining string
		number, age              int
		reuse                    bool
	}{
		{"empty", "", "", 1, 0, false},
		{"minor", "", "low", 1, 0, false},
		{"mission changed", "Reliability", "high", 1, 0, false},
		{"same mission", "Simplify entry", "medium", 1, 0, true},
		{"fifth use", "", "high", 4, 3, true},
		{"sixth use", "", "high", 5, 4, false},
		{"fresh after early refresh", "", "medium", 5, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			priorities := []string{"high"}
			if tc.remaining != "" {
				priorities = append(priorities, tc.remaining)
			}
			w := rankedSession(t, true, priorities...)
			p := &w.s.Project
			i := p.Improvement
			previous := i.Current()
			previous.Settings.MaxCycles = 20
			previous.BacklogAge = tc.age
			previous.Number = tc.number
			if tc.mission != "" {
				w.must(Improve{Version: p.Version, Operation: SteerNextCycle, Text: tc.mission})
			}
			p.Improvement.Stage = ImprovementPromote
			p.Improvement.Current().Candidate = "accepted"
			w.advance(ImprovementResult{Action: PromoteCandidate})
			c := p.Improvement.Current()
			if c.Base != "accepted" || c.Number != previous.Number+1 || (tc.mission != "" && c.Settings.Mission != tc.mission) {
				t.Fatal(c)
			}
			if tc.reuse {
				w.expect(PhaseCompleted, StateActive, PrepareCandidate)
				if c.Selected != previous.Proposals[1].ID || c.BacklogAge != tc.age+1 || len(c.Proposals) != 1 {
					t.Fatal(c)
				}
			} else {
				w.expect(PhaseCompleted, StateActive, InspectProduct)
				if len(c.Proposals) != 0 || c.BacklogAge != 0 {
					t.Fatal(c)
				}
				w.advance(ImprovementResult{Action: InspectProduct})
				w.expect(PhaseCompleted, StateActive, RankProposals)
			}
		})
	}
}

func TestBacklogNewSession(t *testing.T) {
	for _, change := range []string{"none", "manual build", "strategy", "scope", "mission"} {
		t.Run(change, func(t *testing.T) {
			w := rankedSession(t, false, "high", "medium", "medium")
			p := &w.s.Project
			c := p.Improvement.Current()
			settings := c.Settings
			w.must(Improve{Version: p.Version, Operation: DeferProposal, Proposal: c.Proposals[1].ID})
			w.must(Improve{Version: p.Version, Operation: StopAfterCycle})
			w.must(Improve{Version: p.Version, Operation: SelectProposal, Proposal: c.Proposals[0].ID})
			p.Improvement.Stage, p.State = ImprovementDecision, StateWaiting
			w.must(Improve{Operation: RejectImprovement, Version: p.Version})
			w.expect(PhaseCompleted, StateFinished, Wait)
			settings.Automatic = true
			switch change {
			case "manual build":
				w.s.Tasks[0].CommitSHA = "different"
			case "strategy":
				settings.Strategy = "polish"
			case "scope":
				settings.Scope = "All forms"
			case "mission":
				settings.Mission = "Faster entry"
			}
			w.must(Improve{Version: p.Version, Operation: StartImprovement, Settings: settings})
			if change != "none" {
				w.expect(PhaseCompleted, StateActive, InspectProduct)
				return
			}
			w.expect(PhaseCompleted, StateActive, PrepareCandidate)
			next := p.Improvement.Current()
			if next.Selected != c.Proposals[2].ID || next.Session == c.Session || next.Number != 1 || next.BacklogAge != 1 {
				t.Fatal(next)
			}
		})
	}
}

func TestBacklogExhaustion(t *testing.T) {
	w := rankedSession(t, true, "low")
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.Project.Improvement.Current().Decision != CycleNoChange {
		t.Fatal("built a low-priority item")
	}
	w = rankedSession(t, false, "high")
	p := &w.s.Project
	v := p.Improvement.Current().Proposals[0]
	w.must(Improve{Version: p.Version, Operation: DismissProposal, Proposal: v.ID})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	w.advance(ImprovementResult{Action: InspectProduct})
	w.advance(ImprovementResult{Action: RankProposals, Proposals: []Proposal{v}})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if len(p.Improvement.Current().Proposals) != 0 {
		t.Fatal("resurrected a dismissed idea")
	}
}

func TestBacklogEligibility(t *testing.T) {
	c := Cycle{Proposals: []Proposal{
		{ID: "later", Status: "deferred", Priority: "high"},
		{ID: "minor", Status: "open", Priority: "low"},
	}}
	if c.nextProposal() != nil {
		t.Fatal("minor and deferred work kept a stale ranking alive")
	}
	c.Proposals = append(c.Proposals, Proposal{ID: "legacy", Status: "open"})
	if got := c.nextProposal(); got == nil || got.ID != "legacy" {
		t.Fatal("discarded a pre-upgrade proposal")
	}
}
