package project

import (
	"fmt"
	"strings"
)

func (b *builder) startBatch(next Batch) {
	i := b.Project.Improvement
	i.Batches = append(i.Batches, next)
	i.Stage, b.Project.State = ImprovementInspect, StateActive
}

// Owner order is authoritative. A new ranking never authorizes work.
func (b *builder) selectBatch(choices []Selection) error {
	i := b.Project.Improvement
	c := i.Current()
	if len(choices) == 0 || len(choices) > 10 {
		return invalidImprovement("Select one to ten proposals")
	}
	var brief strings.Builder
	fmt.Fprintf(&brief, "Mission: %s\nAllowed scope: %s\nPreserve unrelated behavior. Implement these improvements in order.\n", c.Settings.Mission, c.Settings.AllowedScope())
	for n, choice := range choices {
		v := c.proposal(choice.Proposal)
		if v == nil || (v.Status != "open" && v.Status != "deferred") {
			return errImprovementConflict
		}
		text := strings.TrimSpace(choice.Text)
		if text == "" {
			text = v.Title + "\n" + v.Benefit
		}
		if len(text) > 16000 {
			return invalidImprovement("Use at most 16000 bytes per brief")
		}
		v.Status = "selected"
		c.Items = append(c.Items, BatchItem{Proposal: v.ID, Brief: text, Status: "queued"})
		fmt.Fprintf(&brief, "\nItem %d. %s\nEvidence: %s\nSuggested prerequisites: %s\nRequired outcomes:\n- %s\n", n+1, text, v.Evidence, strings.Join(v.Dependencies, ", "), strings.Join(v.Criteria, "\n- "))
	}
	c.Brief = brief.String()
	i.Stage, b.Project.State = ImprovementPrepare, StateActive
	return nil
}

func (c *Batch) Item() *BatchItem {
	if c.Index >= len(c.Items) {
		return nil
	}
	return &c.Items[c.Index]
}

func (c *Batch) ItemProposal(item BatchItem) *Proposal { return c.proposal(item.Proposal) }

// A dependency must be another, earlier item in this frozen selection.
func (c *Batch) ValidateDependencies(graph [][]int) error {
	if len(graph) != len(c.Items) {
		return fmt.Errorf("supply dependencies for all %d items", len(c.Items))
	}
	for n, row := range graph {
		seen := map[int]bool{}
		for _, dep := range row {
			if dep < 1 || dep > n || seen[dep] {
				return fmt.Errorf("item %d needs distinct earlier prerequisites, ask the owner about conflicts", n+1)
			}
			seen[dep] = true
		}
	}
	return nil
}
