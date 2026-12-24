package project

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const MaxRepairRounds = 3

// assignTasks records which of the tasks about to be added belong to each item.
func (b *builder) assignTasks(s Snapshot, r TasksWritten) error {
	c := b.Project.Improvement.Current()
	if len(c.Items) != len(r.Counts) {
		return errors.New("missing task partition")
	}
	last := len(s.Tasks)
	for n, count := range r.Counts {
		if count < 1 {
			return fmt.Errorf("invalid task count for item %d", n+1)
		}
		c.Items[n].FirstTask, c.Items[n].LastTask = last+1, last+count
		last += count
	}
	if last != len(s.Tasks)+len(r.Tasks) {
		return errors.New("the counts do not match the tasks")
	}
	return nil
}

func (b *builder) appendTask(s Snapshot, doc Document, repair string) int {
	number := len(s.Tasks) + len(b.Tasks) + 1
	p := b.Project
	b.Tasks = append(b.Tasks, Task{ID: derivedID(p.ID, "task", number), ProjectID: p.ID, Number: number,
		Document: doc, RepairBrief: repair, Status: TaskPending, Stage: StageCorrectness})
	return number
}

// trackItem updates the status of the item that a task belongs to. The full
// build review and the candidate's evaluation check the outcomes of all items.
func (b *builder) trackItem(s Snapshot, t Task) {
	c := b.Project.Improvement.Current()
	n := slices.IndexFunc(c.Items, func(it BatchItem) bool { return it.FirstTask <= t.Number && t.Number <= it.LastTask })
	if n < 0 {
		return // a repair of the integrated batch
	}
	item := &c.Items[n]
	if !t.Finished() {
		item.Status = "building"
		return
	}
	if t.Number < item.LastTask {
		return
	}
	item.Status = "passed"
	if t.CommitSHA == s.Tasks[item.FirstTask-1].BaseSHA {
		item.Status = "satisfied"
	}
	c.ItemProposal(*item).Status = item.Status
	b.task = 0
	b.event(EventImprovement, "Item %d %s", n+1, item.Status)
}

// changed reports whether any item needed changes to the product.
func (c *Batch) changed() bool {
	return slices.ContainsFunc(c.Items, func(it BatchItem) bool { return it.Status == "passed" })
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

func (c *Batch) clearEvaluation() {
	c.Verdict, c.Evidence, c.Evaluation, c.Verify, c.Reason = "", nil, "", "", ""
}

func (b *builder) repairBatch(s Snapshot, title, brief string) {
	i := b.Project.Improvement
	c := i.Current()
	c.clearEvaluation()
	c.After, c.Diff = nil, ""
	i.Stage, b.Project.State, b.Project.Phase = ImprovementBuild, StateActive, PhaseImplementation
	number := b.appendTask(s, Document{Title: title}, "Apply the following changes to the integrated product. Preserve unrelated behavior, test the changes and check regressions.\n"+brief)
	b.event(EventImprovement, "Added task %d · %s", number, title)
}
