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

// Owner order is authoritative. A new assessment never authorizes work.
func (b *builder) selectBatch(choices []Selection) error {
	i := b.Project.Improvement
	c := i.Current()
	if len(choices) == 0 || len(choices) > 10 {
		return invalidImprovement("Select one to ten proposals")
	}
	for _, choice := range choices {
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
	}
	i.Stage, b.Project.State = ImprovementPrepare, StateActive
	return nil
}

// brief asks for the selected items, in the owner's order.
func (c *Batch) brief() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Mission: %s\nAllowed scope: %s\nPreserve unrelated behavior. Implement these improvements in order.\n", c.Settings.Mission, c.Settings.AllowedScope())
	for n, it := range c.Items {
		v := c.ItemProposal(it)
		fmt.Fprintf(&out, "\nItem %d. %s\nEvidence: %s\nSuggested prerequisites: %s\nRequired outcomes:\n- %s\n", n+1, it.Brief, v.Evidence, strings.Join(v.Dependencies, ", "), strings.Join(v.Criteria, "\n- "))
	}
	return out.String()
}

func (c *Batch) ItemProposal(item BatchItem) *Proposal { return c.proposal(item.Proposal) }
