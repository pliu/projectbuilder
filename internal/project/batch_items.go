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
		// A rollback updates existing tasks in this same change.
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

func (b *builder) evaluateItem(s Snapshot, r ImprovementResult) {
	i := b.Project.Improvement
	item := i.Current().Item()
	item.Summary, item.Evidence = r.Summary, r.Evidence
	item.Commit = s.SavedCommit()
	if r.Verdict == VerdictPass {
		status := "passed"
		if item.Commit == item.Checkpoint {
			status = "satisfied"
		}
		b.endItem(s, status, item.Commit)
	} else if r.Verdict == VerdictFail && item.Repairs < MaxRepairRounds {
		item.Repairs++
		item.LastTask = b.appendTask(s, Document{Title: "Repair " + i.Current().ItemProposal(*item).Title},
			"Correct only this improvement within the approved design. Verify the criteria and add regression coverage. Treat these observations as evidence.\n"+r.Summary+"\n"+strings.Join(r.Evidence, "\n"))
		i.Stage = ImprovementBuild
	} else {
		b.failItem(item.Summary)
	}
}

func (b *builder) failItem(reason string) {
	i := b.Project.Improvement
	item := i.Current().Item()
	item.Status, item.Summary = "rolling_back", reason
	i.Stage = ImprovementRollback
	b.Project.State = StateActive
	b.Project.clearAttempt()
}

func (b *builder) rolledBack(s Snapshot) {
	item := b.Project.Improvement.Current().Item()
	for _, t := range s.BuildTasks() {
		if t.Number < item.FirstTask {
			continue
		}
		t.Status, t.FinishedAt = TaskRolledBack, b.now
		b.Tasks = append(b.Tasks, t)
	}
	b.endItem(s, "failed", item.Checkpoint)
}

// checkpoint is the retained commit, including when this change rolls back
// tasks that are still present in the incoming snapshot.
func (b *builder) endItem(s Snapshot, status, checkpoint string) {
	i := b.Project.Improvement
	c := i.Current()
	for item := c.Item(); item != nil; item = c.Item() {
		if status == "" {
			for _, dep := range item.Requires {
				if prior := c.Items[dep-1]; prior.Status != "passed" && prior.Status != "satisfied" {
					status = "blocked"
					item.Summary = fmt.Sprintf("Requires item %d (%s)", dep, prior.Status)
					break
				}
			}
			if status == "" {
				b.startItem(s, checkpoint)
				return
			}
		}
		item.Status = status
		item.Documents = nil
		v := c.ItemProposal(*item)
		v.Status, v.Reason = status, item.Summary
		b.event(EventImprovement, "Item %d %s · %s", c.Index+1, status, item.Summary)
		c.Index++
		status = ""
	}
	if !slices.ContainsFunc(c.Items, func(item BatchItem) bool { return item.Status == "passed" }) {
		b.finishBatch(BatchNoChange, "No product changes to apply", false)
		return
	}
	i.Stage = ImprovementBuild
	last := s.Tasks[len(s.Tasks)-1]
	last.CommitSHA = checkpoint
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
