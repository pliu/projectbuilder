package project

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestFixedBatchSelection(t *testing.T) {
	for _, delegated := range []bool{false, true} {
		w := newSession(t)
		w.s.Project.Improvement.Current().Settings.Delegated = delegated
		w.s.Project.Improvement.Current().Settings.Scope = ""
		w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "First", Priority: "low"}, {Title: "Second"}}})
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
		if !strings.Contains(c.brief(), "Any part of the project") {
			t.Fatal("missing project-wide scope")
		}
		if c.Items[0].Proposal != two.Proposal || !strings.Contains(c.brief(), "Item 1. custom") || choices[0].Status != "open" {
			t.Fatal(c)
		}
		if w.apply(request(one)) == nil {
			t.Fatal("selection was mutable")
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
	w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{
		{Title: "save "}, {Title: "Save"}, {Title: "Load"}, {Title: "Load", Evidence: "New finding"},
	}})
	got := w.s.Project.Improvement.Current().Proposals
	if len(got) != 2 || got[0].Status != "deferred" || got[0].ID == "old" || got[1].Evidence != "New finding" || got[1].Status != "open" {
		t.Fatal(got)
	}
}

func TestFeedbackRemovesItems(t *testing.T) {
	w := plannedBatch(t, 1, 1, 1, 1)
	feedback := func(removed ...int) {
		i := w.s.Project.Improvement
		i.Current().Feedback, i.Stage = []string{"feedback"}, ImprovementFeedback
		w.advance(ImprovementResult{Action: ReviewFeedback, Disposition: "revise", Removed: removed})
	}
	feedback(1, 2)
	feedback(1)
	c := w.s.Project.Improvement.Current()
	if !c.Items[0].Removed || c.Items[1].Removed {
		t.Fatal(c.Items)
	}
	w.s.Project.Improvement.Stage = ImprovementPromote
	w.advance(ImprovementResult{Action: PromoteCandidate})
	done := w.s.Project.Improvement.Batches[0]
	if a, b := done.ItemProposal(done.Items[0]).Status, done.ItemProposal(done.Items[1]).Status; a != "dismissed" || b != "accepted" {
		t.Error(a, b)
	}
}

func TestMeasurementClearsOldEvaluation(t *testing.T) {
	w := newSession(t)
	w.s.Project.Phase, w.s.Project.State = PhaseImplementation, StateActive
	i := w.s.Project.Improvement
	i.Stage = ImprovementMeasure
	c := i.Current()
	c.Verdict, c.Evaluation, c.Evidence, c.Verify, c.Reason = VerdictPass, "old", []string{"old"}, "old", "old"
	w.advance(ImprovementResult{Action: MeasureCandidate, Measurement: &Measurement{Exit: 1}, Diff: "product"})
	if c := w.s.Project.Improvement.Current(); c.After.Exit != 1 || c.Verdict != "" || c.Evaluation+c.Verify+c.Reason != "" || c.Evidence != nil {
		t.Errorf("%+v", c)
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

func plannedBatch(t *testing.T, counts ...int) *world {
	w := batchDesign(t)
	tasks := 0
	for _, n := range counts {
		tasks += n
	}
	w.advance(TasksWritten{Tasks: make([]Document, tasks), Counts: counts})
	w.expect(PhaseImplementation, StateActive, StartTask)
	return w
}

func batchDesign(t *testing.T) *world {
	w := newSession(t)
	w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "A"}, {Title: "B"}, {Title: "C"}, {Title: "D"}}})
	var choices []Selection
	for _, v := range w.s.Project.Improvement.Current().Proposals {
		choices = append(choices, Selection{Proposal: v.ID})
	}
	w.must(Improve{Version: w.s.Project.Version, Operation: SelectBatch, Items: choices})
	w.advance(ImprovementResult{Action: PrepareCandidate, Measurement: &Measurement{}})
	w.advance(DesignWritten{Documents: []Document{{Path: "overview.md"}}})
	w.must(Approve{Revision: w.s.Project.CurrentRevision})
	w.advance(DesignPublished{Commit: "design"})
	return w
}

func (w *world) completeBatchTask(commit string) {
	w.t.Helper()
	w.advance(TaskStarted{BaseSHA: w.s.SavedCommit()})
	w.advance(Implemented{CheckpointSHA: commit})
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: commit})
}

func TestBatchWithoutChanges(t *testing.T) {
	w := plannedBatch(t, 1, 1, 1, 1)
	for range 4 {
		w.expect(PhaseImplementation, StateActive, StartTask)
		w.completeBatchTask("design")
	}
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	if w.s.Accepted().EndSHA != "good" {
		t.Fatal("promoted an empty batch")
	}
}

func TestBatchItemsFollowTheirTasks(t *testing.T) {
	w := plannedBatch(t, 1, 2, 1, 1)
	statuses := func(want ...string) {
		t.Helper()
		var got []string
		for _, item := range w.s.Project.Improvement.Current().Items {
			got = append(got, item.Status)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	// Task 1 belongs to the accepted build.
	if item := w.s.Project.Improvement.Current().Items[1]; len(w.s.Tasks) != 6 || item.FirstTask != 3 || item.LastTask != 4 {
		t.Fatal(item, w.s.Tasks)
	}
	w.completeBatchTask("design")
	statuses("satisfied", "queued", "queued", "queued")
	// An item passes if any of its tasks changed the product.
	w.completeBatchTask("changed")
	statuses("satisfied", "building", "queued", "queued")
	w.completeBatchTask("changed")
	statuses("satisfied", "passed", "queued", "queued")

	// A stuck item waits for the owner.
	w.advance(TaskStarted{BaseSHA: "changed"})
	w.advance(Failed{Kind: FailureFatal, Message: "blocked"})
	w.expect(PhaseImplementation, StateFailed, Wait)
	statuses("satisfied", "passed", "building", "queued")
	w.must(Retry{Guidance: "Use the existing API"})
	w.expect(PhaseImplementation, StateActive, DoImplement)
	w.advance(Implemented{CheckpointSHA: "resolved"})
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: "resolved"})
	w.completeBatchTask("resolved")
	statuses("satisfied", "passed", "passed", "satisfied")
	w.expect(PhaseImplementation, StateActive, DoReview)
	if r := w.s.FinalReview(); r.BaseSHA != "resolved" {
		t.Fatal(r)
	}
}

func TestBatchTaskCounts(t *testing.T) {
	for _, counts := range [][]int{{1, 1, 1}, {1, 1, 1, 0}, {1, 1, 1, 2}, {4, 0, 0, 0}} {
		w := batchDesign(t)
		if _, err := Advance(w.s, Next(w.s), Outcome{Now: t0, Result: TasksWritten{Tasks: make([]Document, 4), Counts: counts}}); err == nil {
			t.Errorf("accepted counts %v for four items and tasks", counts)
		}
	}
}

func TestEvaluationIsStoredOnce(t *testing.T) {
	const report = "The report"
	for _, verdict := range []Verdict{VerdictPass, VerdictFail} {
		w := plannedBatch(t, 1, 1, 1, 1)
		w.s.Project.Phase = PhaseImplementation
		i := w.s.Project.Improvement
		i.Stage = ImprovementEvaluate
		c := i.Current()
		c.After, c.Diff, c.Candidate = &Measurement{Log: "ok"}, "product", "candidate"
		for n := range c.Items {
			c.ItemProposal(c.Items[n]).Status = "passed"
		}
		tasks := len(w.s.Tasks)
		w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: verdict, Summary: report})
		if verdict == VerdictFail {
			if brief := w.s.Tasks[tasks].RepairBrief; strings.Count(brief, report) != 1 || !strings.HasSuffix(brief, "\nok") {
				t.Errorf("repair brief: %s", brief)
			}
			continue
		}
		w.advance(ImprovementResult{Action: PromoteCandidate})
		done := w.s.Project.Improvement.Batches[0]
		data, err := json.Marshal(done)
		if err != nil || strings.Count(string(data), report) != 1 || done.Decision != BatchAccepted || done.ItemProposal(done.Items[0]).Status != "accepted" {
			t.Errorf("accepted batch: %s, %v", data, err)
		}
	}
}
