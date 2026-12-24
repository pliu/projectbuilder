package project

import (
	"slices"
	"strings"
	"testing"
)

func TestFixedBatchSelection(t *testing.T) {
	for _, delegated := range []bool{false, true} {
		w := newSession(t)
		w.s.Project.Improvement.Current().Settings.Delegated = delegated
		w.s.Project.Improvement.Current().Settings.Scope = ""
		w.advance(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "First", Priority: "low"}, {Title: "Second"}}})
		w.expect(PhaseCompleted, StateWaiting, Wait)
		choices := w.s.Project.Improvement.Current().Proposals
		one, two := Selection{Proposal: choices[0].ID}, Selection{Proposal: choices[1].ID, Text: "custom"}
		request := func(items ...Selection) Improve {
			return Improve{Version: w.s.Project.Version, Operation: SelectBatch, Items: items}
		}
		for _, cmd := range []Improve{request(), request(one, one), request(Selection{Proposal: "unknown"})} {
			if err := w.apply(cmd); err == nil {
				t.Fatal("accepted invalid selection")
			}
		}
		w.must(request(two, one))
		c := w.s.Project.Improvement.Current()
		if !strings.Contains(c.Brief, "Any part of the project") {
			t.Fatal("missing project-wide scope")
		}
		if c.Items[0].Proposal != two.Proposal || !strings.Contains(c.Brief, "Item 1. custom") || choices[0].Status != "open" {
			t.Fatal(c)
		}
		if w.apply(request(one)) == nil {
			t.Fatal("selection was mutable")
		}
		if c.ValidateDependencies([][]int{{}, {1}}) != nil || c.ValidateDependencies([][]int{{2}, {}}) == nil {
			t.Fatal("dependency ordering")
		}
	}
}

func TestReassessmentRespectsEarlierDecisions(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Batches = append([]Batch{{Proposals: []Proposal{
		{ID: "old", Title: "Save", Status: "deferred"},
		{Title: "Load", Status: "dismissed"},
	}}}, i.Batches...)
	w.advance(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{
		{Title: "save "}, {Title: "Save"}, {Title: "Load"}, {Title: "Load", Evidence: "New finding"},
	}})
	got := w.s.Project.Improvement.Current().Proposals
	if len(got) != 2 || got[0].Status != "deferred" || got[0].ID == "old" || got[1].Evidence != "New finding" || got[1].Status != "open" {
		t.Fatal(got)
	}
}

func TestAssistedAndDelegatedAcceptance(t *testing.T) {
	for _, tc := range []struct {
		delegated bool
		exit      int
		verdict   Verdict
		stage     ImprovementStage
	}{
		{false, 0, VerdictPass, ImprovementPromote}, {true, 0, VerdictPass, ImprovementDecision}, {false, 7, VerdictPass, ImprovementDecision}, {false, 0, VerdictInconclusive, ImprovementDecision},
	} {
		w := newSession(t)
		i := w.s.Project.Improvement
		i.Stage = ImprovementEvaluate
		c := i.Current()
		c.Settings.Delegated = tc.delegated
		c.Repairs = 3
		c.After = &Measurement{Exit: tc.exit}
		c.Diff = "product"
		w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: tc.verdict})
		if w.s.Project.Improvement.Stage != tc.stage || tc.exit != 0 && slices.Contains(w.s.AllowedImprovements(), AcceptImprovement) {
			t.Fatal(tc)
		}
	}
}

func plannedBatch(t *testing.T) *world {
	w := newSession(t)
	w.advance(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "A"}, {Title: "B"}, {Title: "C"}, {Title: "D"}}})
	var choices []Selection
	for _, v := range w.s.Project.Improvement.Current().Proposals {
		choices = append(choices, Selection{Proposal: v.ID})
	}
	w.must(Improve{Version: w.s.Project.Version, Operation: SelectBatch, Items: choices})
	w.advance(ImprovementResult{Action: PrepareCandidate, Measurement: &Measurement{}})
	w.advance(DesignWritten{Dependencies: [][]int{{}, {1}, {2}, {}}, Documents: []Document{{Path: "overview.md"}}})
	w.must(Approve{Revision: w.s.Project.CurrentRevision})
	w.advance(DesignPublished{Commit: "design"})
	w.advance(TasksWritten{Tasks: make([]Document, 4), Counts: []int{1, 1, 1, 1}})
	w.expect(PhaseImplementation, StateActive, StartTask)
	return w
}

func (w *world) completeBatchTask(commit string) {
	w.t.Helper()
	w.advance(TaskStarted{BaseSHA: w.s.SavedCommit()})
	w.advance(Implemented{CheckpointSHA: commit})
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: commit})
}

func TestDependentItemsBlockedAfterRollback(t *testing.T) {
	w := plannedBatch(t)
	w.advance(TaskStarted{BaseSHA: "design"})
	w.advance(Implemented{CheckpointSHA: "rejected"})
	w.advance(Failed{Kind: FailureFatal, Blocked: true, Message: "blocked"})
	w.advance(ImprovementResult{Action: RollbackItem})
	c := w.s.Project.Improvement.Current()
	if c.Items[0].Status != "failed" || c.Items[1].Status != "blocked" || c.Items[2].Status != "blocked" || c.Index != 3 {
		t.Fatal(c.Items)
	}
	w.expect(PhaseImplementation, StateActive, StartTask)
	item := c.Item()
	if item.Checkpoint != "design" || item.FirstTask != 3 || item.LastTask != 3 || w.s.Tasks[2].Number != 3 {
		t.Fatal(item, w.s.Tasks)
	}
	w.completeBatchTask("design")
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	if w.s.Accepted().EndSHA != "good" {
		t.Fatal("promoted an empty batch")
	}
}

func TestSatisfiedItemAllowsDependentWork(t *testing.T) {
	w := plannedBatch(t)
	w.completeBatchTask("design")
	w.expect(PhaseImplementation, StateActive, StartTask)
	c := w.s.Project.Improvement.Current()
	if c.Items[0].Status != "satisfied" || c.Index != 1 || c.Item().Checkpoint != "design" {
		t.Fatal(c.Items)
	}
	w.completeBatchTask("changed")
	w.expect(PhaseImplementation, StateActive, StartTask)
	if item := w.s.Project.Improvement.Current().Item(); item.Checkpoint != "changed" {
		t.Fatal(item)
	}
	w.advance(TaskStarted{BaseSHA: "changed"})
	w.advance(Failed{Kind: FailureFatal, Blocked: true, Message: "blocked"})
	w.advance(ImprovementResult{Action: RollbackItem})
	w.expect(PhaseImplementation, StateActive, StartTask)
	w.completeBatchTask("changed")
	w.expect(PhaseImplementation, StateActive, DoReview)
	if r := w.s.FinalReview(); r.BaseSHA != "changed" {
		t.Fatal(r)
	}
}

func TestResumeLegacyItemWithoutAgent(t *testing.T) {
	w := plannedBatch(t)
	i := w.s.Project.Improvement
	i.Stage = "check_item"
	item := i.Current().Item()
	*item = BatchItem{Proposal: item.Proposal, Status: "queued", Documents: []Document{w.s.Tasks[1].Document}}
	w.s.Tasks = w.s.Tasks[:1]
	if a := Next(w.s); a.Kind != ResumeItem || a.IsTurn() {
		t.Fatal(a)
	}
	w.advance(ImprovementResult{Action: ResumeItem})
	w.expect(PhaseImplementation, StateActive, StartTask)
}

func TestResumeLegacyItemEvaluation(t *testing.T) {
	w := plannedBatch(t)
	w.completeBatchTask("changed")
	// Task 1 belongs to the accepted build and task 2 to the first item.
	// Restore the state saved by a version that evaluated each item.
	i := w.s.Project.Improvement
	i.Stage = legacyEvaluateItem
	c := i.Current()
	c.Index = 0
	c.Items[0].Status, c.Items[0].Summary = "building", "failed an earlier evaluation"
	c.Items[1] = BatchItem{Proposal: c.Items[1].Proposal, Requires: []int{1}, Status: "queued", Documents: []Document{w.s.Tasks[2].Document}}
	w.s.Tasks = w.s.Tasks[:2]
	if a := Next(w.s); a.Kind != ResumeItem || a.IsTurn() {
		t.Fatal(a)
	}
	w.advance(ImprovementResult{Action: ResumeItem})
	w.expect(PhaseImplementation, StateActive, StartTask)
	c = w.s.Project.Improvement.Current()
	if c.Index != 1 || c.Items[0].Status != "passed" || c.Items[0].Summary != "" || c.Item().Checkpoint != "changed" || len(w.s.Tasks) != 3 {
		t.Fatal(c.Items, w.s.Tasks)
	}
}
