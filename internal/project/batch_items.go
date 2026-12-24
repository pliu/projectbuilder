package project

import (
	"fmt"
	"slices"
	"strings"
)

const MaxRepairRounds = 3

// Store the ordered partition in the batch. Materialize numbered tasks only
// for the current item so repairs can append tasks without renumbering.
func (b *builder) partition(s Snapshot, r TasksWritten) error {
	c := b.Project.Improvement.Current()
	if len(c.Items) != len(r.Counts) {
		return fmt.Errorf("missing task partition")
	}
	docs := r.Tasks
	for n, count := range r.Counts {
		if count < 1 || count > len(docs) {
			return fmt.Errorf("invalid task count for item %d", n+1)
		}
		c.Items[n].Documents, docs = docs[:count], docs[count:]
	}
	if len(docs) > 0 {
		return fmt.Errorf("unassigned tasks")
	}
	b.Project.Phase = PhaseImplementation
	b.startItem(s, s.SavedCommit())
	b.event(EventTasksReady, "Planned %d tasks for %d improvements", len(r.Tasks), len(c.Items))
	return nil
}

func (b *builder) appendTask(s Snapshot, doc Document, repair string) int {
	number := len(s.Tasks) + 1
	if n := len(b.Tasks); n > 0 {
		// This change can also finish a task or add several.
		number = b.Tasks[n-1].Number + 1
	}
	p := b.Project
	b.Tasks = append(b.Tasks, Task{ID: derivedID(p.ID, "task", number), ProjectID: p.ID, Number: number,
		Document: doc, RepairBrief: repair, Status: TaskPending, Stage: StageCorrectness})
	return number
}

func (b *builder) startItem(s Snapshot, checkpoint string) {
	i := b.Project.Improvement
	item := i.Current().Item()
	item.Checkpoint = checkpoint
	item.Status = "building"
	item.FirstTask = len(s.Tasks) + 1
	for _, doc := range item.Documents {
		item.LastTask = b.appendTask(s, doc, "")
	}
	item.Documents = nil
	i.Stage = ImprovementBuild
}

// resumeItem continues a session saved by an older version.
func (b *builder) resumeItem(s Snapshot) {
	i := b.Project.Improvement
	if i.Stage == legacyCheckItem {
		b.startItem(s, s.SavedCommit())
	} else if _, unfinished := s.CurrentTask(); unfinished {
		item := i.Current().Item()
		item.Status, item.Summary = "building", ""
		i.Stage = ImprovementBuild
	} else {
		b.finishItem(s, s.SavedCommit())
	}
}

// finishItem moves on once the item's last task is saved. The full build review
// and the candidate's evaluation check the outcomes of all items together.
func (b *builder) finishItem(s Snapshot, commit string) {
	i := b.Project.Improvement
	c := i.Current()
	item := c.Item()
	item.Commit, item.Summary, item.Evidence, item.Status = commit, "", nil, "passed"
	if commit == item.Checkpoint {
		item.Status = "satisfied"
	}
	c.ItemProposal(*item).Status = item.Status
	b.task = 0
	b.event(EventImprovement, "Item %d %s", c.Index+1, item.Status)
	c.Index++
	if c.Item() != nil {
		b.startItem(s, commit)
		return
	}
	if !slices.ContainsFunc(c.Items, func(item BatchItem) bool { return item.Status == "passed" }) {
		b.finishBatch(BatchNoChange, "No product changes to apply", false)
		return
	}
	i.Stage = ImprovementBuild
	last := s.Tasks[len(s.Tasks)-1]
	last.CommitSHA = commit // the snapshot predates it
	b.startBuildReview(s, last)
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

func (b *builder) repairBatch(s Snapshot, title, brief string) {
	i := b.Project.Improvement
	c := i.Current()
	c.Verdict, c.Evidence, c.After, c.Diff, c.Evaluation, c.Verify, c.Reason = "", nil, nil, "", "", "", ""
	i.Stage, b.Project.State, b.Project.Phase = ImprovementBuild, StateActive, PhaseImplementation
	number := b.appendTask(s, Document{Title: title}, "Apply the following changes to the integrated product. Preserve unrelated behavior, test the changes and check regressions.\n"+brief)
	b.event(EventImprovement, "Added task %d · %s", number, title)
}
