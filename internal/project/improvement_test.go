package project

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func newSession(t *testing.T) *world {
	w := newWorld(t)
	w.s.Project.Phase = PhaseCompleted
	w.s.Project.State = StateFinished
	w.s.Project.CurrentRevision = 1
	w.s.Project.AcceptedBuild, w.s.Project.AcceptedSHA = 1, "good"
	w.s.Tasks = []Task{{Number: 1, Status: TaskDone, CommitSHA: "task"}}
	w.s.BuildReviews = []Task{{ID: "review", AfterTask: 1, Status: TaskDone, CommitSHA: "good"}}
	w.must(Improve{Version: w.s.Project.Version, Operation: "start", Settings: ImprovementSettings{
		Mission: "Simplify entry", Scope: "Entry form only",
	}})
	return w
}

// inspect finishes the planner's inspection and then the reviewer's with this result.
func (w *world) inspect(r ImprovementResult) {
	w.t.Helper()
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "First look"})
	w.advance(r)
}

func TestBothInspections(t *testing.T) {
	w := newSession(t)
	agent := func() string { return NewRun(w.s, Next(w.s), t0).Agent }
	if got := agent(); got != w.s.Project.Agents.Planner {
		t.Fatalf("first inspection by %s", got)
	}
	first := []Proposal{{Title: "From the planner"}}
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "First", Proposals: first})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	if c := w.s.Project.Improvement.Current(); len(c.Proposals) != 0 || c.Critique != "" || c.Inspection.Summary != "First" {
		t.Fatalf("the first inspection was offered to the owner: %+v", c)
	}
	if got := agent(); got != w.s.Project.Agents.Reviewer || got == w.s.Project.Agents.Planner {
		t.Fatalf("second inspection by %s", got)
	}
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "Merged", Proposals: []Proposal{{Title: "Better"}}})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	c := w.s.Project.Improvement.Current()
	if c.Critique != "Merged" || len(c.Proposals) != 1 || c.Proposals[0].Title != "Better" || c.Inspection != nil {
		t.Fatalf("wrong merged result: %+v", c)
	}
	w.must(Improve{Operation: DiscardImprovement, Version: w.s.Project.Version})
	w.must(Improve{Operation: StartImprovement, Version: w.s.Project.Version, Settings: c.Settings})
	if got := agent(); got != w.s.Project.Agents.Planner {
		t.Fatalf("the next assessment started with %s", got)
	}
}

func TestImprovementOwnershipAndStaleCommands(t *testing.T) {
	w := newSession(t)
	before := w.s.Project
	if err := w.apply(Continue{Version: w.s.Project.Version - 1, Brief: "Other changes"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Pause{})
	if err := w.apply(Improve{Operation: "discard", Version: before.Version}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Resume{})
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Continue{Version: w.s.Project.Version, Brief: "New work"})
	if w.s.Project.BaseSHA != "good" {
		t.Fatal("lost baseline")
	}
}

func TestImprovementActions(t *testing.T) {
	w := newSession(t)
	send := func(op ImprovementOperation) error {
		return w.apply(Improve{Operation: op, Version: w.s.Project.Version})
	}
	allowed := func(op ImprovementOperation) bool {
		return slices.Contains(w.s.AllowedImprovements(), op)
	}
	i := w.s.Project.Improvement
	i.Stage, w.s.Project.State = "decision", StateWaiting
	c := i.Current()
	c.Verdict, c.After = "pass", &Measurement{Exit: 1}
	if allowed(AcceptImprovement) || !errors.Is(send(AcceptImprovement), ErrConflict) || !allowed(RerunEvaluation) {
		t.Fatal("failed verification must block acceptance")
	}
	c.After.Exit = 0
	if !allowed(AcceptImprovement) || send(AcceptImprovement) != nil || allowed(DiscardImprovement) {
		t.Fatal("promotion should lock the decision")
	}
}

func TestImportNeedsGitAndOneMode(t *testing.T) {
	settings := ImprovementSettings{Mission: "Improve accessibility", Scope: "Navigation"}
	d := Draft{Details: Details{Name: "Website"}, Agents: Agents{"planner", "implementer", "reviewer"}, Source: SourceNew, Improvement: &settings}
	invalid(t, d.Validate(), "improvement")
	d.Source, d.RepoURL, d.Brief = SourceGit, "/repo", "Build from brief"
	invalid(t, d.Validate(), "improvement")
	d.Brief = ""
	settings.Mission = ""
	invalid(t, d.Validate(), "improvement.mission")
	settings.Mission = "Improve navigation"
	p, _, err := New(d, "owner", t0)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.s.Project = p
	w.expect(PhaseSetup, StateActive, PrepareRepo)
	w.must(Pause{})
	w.must(Resume{})
	w.advance(RepoPrepared{BaseSHA: "release"})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	i := w.s.Project.Improvement
	if i.Current().Base != "release" || i.Current().Settings != settings {
		t.Fatalf("lost import settings: %+v", i)
	}
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Improve{Operation: "start", Version: w.s.Project.Version, Settings: settings})
	if w.s.Project.Improvement.Current().Base != "release" || w.s.Accepted().Number != 0 {
		t.Fatal("new session lost imported baseline")
	}
}

func TestImprovementNoOp(t *testing.T) {
	w := newSession(t)
	w.inspect(ImprovementResult{Action: InspectProduct, Summary: "No issue"})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.BuildNumber() != 1 || w.s.Accepted().EndSHA != "good" {
		t.Fatal("unexpected no-op state")
	}
}

func TestBaselineChecksFollowOneBatch(t *testing.T) {
	w := newSession(t)
	failed := BaselineCheck{Command: "lint", Toolchain: "Go 1.26", Status: "fail", Detail: "incompatible linter"}
	pinned := BaselineCheck{Command: "lint", Toolchain: "Go 1.23.8", Status: "pass", Detail: "clean"}
	w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "Simplify"}}, Checks: []BaselineCheck{failed, pinned}})
	first := w.s.Project.Improvement.Current()
	updated := failed
	updated.Detail = "version mismatch confirmed"
	w.must(Improve{Operation: SelectBatch, Version: w.s.Project.Version, Items: []Selection{{Proposal: first.Proposals[0].ID}}})
	w.advance(ImprovementResult{Action: MeasureBaseline, Measurement: &Measurement{}})
	w.advance(DesignWritten{Documents: []Document{{Path: "overview.md"}}, Checks: []BaselineCheck{updated}})
	i := w.s.Project.Improvement
	if !slices.Equal(first.Checks, []BaselineCheck{failed, pinned}) || !slices.Equal(i.Current().Checks, []BaselineCheck{pinned, updated}) {
		t.Fatal("previous snapshot changed or the toolchains were merged")
	}
	i.Stage, w.s.Project.State = ImprovementDecision, StateWaiting
	w.must(Improve{Operation: RejectImprovement, Version: w.s.Project.Version})
	next := w.s.Project.Improvement.Current()
	if next.Number != 2 || next.Base != first.Base || len(next.Checks) != 0 {
		t.Fatal("new batch inherited stale checks")
	}
}

func TestAbandonedRevision(t *testing.T) {
	w := newWorld(t)
	w.s.Project.Phase = PhasePlanning
	w.s.Project.CurrentRevision = 2
	w.s.Project.AcceptedBuild, w.s.Project.AcceptedSHA = 1, "good"
	w.s.Revision = &DesignRevision{Number: 2, Comments: []Comment{{ID: "abandoned"}}}
	w.s.PreviousBuilds = []Build{{Number: 1, Revision: 1, EndSHA: "good"}, {Number: 2, Revision: 2}}
	w.s.Project.Improvement = &Improvement{Stage: "finished", Batches: []Batch{{Build: 2, Decision: "discarded"}}}
	if w.s.Accepted().EndSHA != "good" {
		t.Fatal("lost accepted baseline")
	}
	w.advance(DesignWritten{Summary: "Fresh design", Documents: []Document{{Path: "overview.md"}}})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.CurrentRevision != 3 {
		t.Fatal("reused a revision")
	}
}

func TestProgressAfterRejectedBuild(t *testing.T) {
	s := Snapshot{Project: Project{Phase: PhaseCompleted, AcceptedBuild: 1},
		PreviousBuilds: []Build{{Number: 1, LastTask: 1}, {Number: 2, LastTask: 2}}, Tasks: []Task{{Number: 1, Status: TaskDone}, {Number: 2, Status: TaskDone}},
		BuildReviews: []Task{{AfterTask: 1, Status: TaskDone}, {AfterTask: 2, Status: TaskDoneWithIssues}}}
	if got := s.Progress(); got != (Progress{TasksTotal: 1, TasksFinished: 1}) {
		t.Fatal(got)
	}
	s.BuildReviews[0].Status = TaskDoneWithIssues
	if !s.Progress().HasIssues {
		t.Fatal("lost the accepted build's issues")
	}
	s.Project.AcceptedBuild = 0
	if s.Progress() != (Progress{}) {
		t.Fatal("imported baseline has tasks")
	}
}

func TestFailedPublicationCanBeAbandonedAndRetried(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage = ImprovementFinished
	i.Operation, i.Unpublished, w.s.Project.State = PublishImprovements, []int{1}, StateFailed
	w.must(Improve{Version: w.s.Project.Version, Operation: DiscardImprovement})
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.expect(PhaseCompleted, StateActive, Deliver)
	if !slices.Equal(w.s.Project.Improvement.Unpublished, []int{1}) {
		t.Fatal("abandoning publication lost accepted work")
	}
}

// Stopping a publication must not close or restart a waiting assessment.
func TestPublicationReturnsToSelection(t *testing.T) {
	w := newSession(t)
	w.s.Project.Improvement.Unpublished, w.s.Project.Delivery = []int{1}, DeliveryDryRun
	w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "Simplify"}}})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.advance(Failed{Kind: FailureFatal, Message: "bad token"})
	w.expect(PhaseCompleted, StateFailed, Wait)
	w.must(Improve{Version: w.s.Project.Version, Operation: DiscardImprovement})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	if ops := w.s.AllowedImprovements(); w.s.Project.Error != "" || !slices.Contains(ops, SelectBatch) || slices.Contains(ops, SyncUpstream) {
		t.Fatalf("lost the selection: %v", ops)
	}
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.advance(Delivered{PRTitle: "t", PRBody: "b"})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	if i := w.s.Project.Improvement; i.Stage != ImprovementSelect || len(i.Unpublished) != 0 {
		t.Fatalf("after publishing: %+v", i)
	}
}

func TestUndoneBatchOffersItsSatisfiedProposals(t *testing.T) {
	for decision, want := range map[BatchDecision]ProposalStatus{BatchAccepted: "satisfied", BatchDiscarded: "discarded", BatchRejected: "rejected"} {
		b := &builder{}
		b.Project.Improvement = &Improvement{Batches: []Batch{{Proposals: []Proposal{{Status: "passed"}, {Status: "satisfied"}}}}}
		b.finishBatch(decision, "", true)
		if got := b.Project.Improvement.Current().Proposals[1].Status; got != want {
			t.Errorf("after %s, the proposal is %s, want %s", decision, got, want)
		}
	}
}

func TestBuildStartsWithDefectsOfAcceptedOne(t *testing.T) {
	s := Snapshot{
		Project:        Project{AcceptedBuild: 1, AcceptedSHA: "a"},
		PreviousBuilds: []Build{{Number: 1, LastTask: 1}, {Number: 2, LastTask: 2}}, // the second was rejected
		Tasks:          []Task{{ID: "a", Number: 1}, {ID: "b", Number: 2}, {ID: "c", Number: 3}},
		BuildReviews: []Task{{ID: "r1", AfterTask: 1, Stage: StageCleanup, Iteration: 1, FinalCorrectnessRound: 3, Status: TaskDoneWithIssues},
			{ID: "r2", AfterTask: 2, Stage: StageCleanup, Iteration: 1, FinalCorrectnessRound: 3, Status: TaskDoneWithIssues}, {ID: "r3", AfterTask: 3, Stage: StageCorrectness, Iteration: 1}},
		Findings: []Finding{{TaskID: "r1", Title: "Open", Kind: KindDefect, Stage: StageCorrectness, Iteration: 3}, {TaskID: "r2", Title: "Rejected", Kind: KindDefect, Stage: StageCorrectness, Iteration: 3}},
	}
	if got := s.BuildDefects(); len(got) != 1 || got[0].Title != "Open" {
		t.Errorf("got %+v", got)
	}
	s.BuildReviews[2].Status = TaskDone
	if got := s.BuildDefects(); len(got) != 0 {
		t.Errorf("after its own review: %+v", got)
	}
}

func TestDecidedProposalsAreNotOfferedAgain(t *testing.T) {
	v := Proposal{Title: "A", Evidence: "e"}
	for status, want := range map[ProposalStatus]ProposalStatus{"accepted": "", "rejected": "", "dismissed": "", "satisfied": "", "deferred": "deferred", "open": "open"} {
		old := v
		old.Status = status
		i := &Improvement{Batches: []Batch{{Proposals: []Proposal{old}}, {}}}
		if got := i.proposalStatus(v); got != want {
			t.Errorf("a repeat of a proposal that was %s is %q, want %q", status, got, want)
		}
	}
}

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

// The task that repairs a batch names the defects that made it fail.
func TestBatchRepairListsOpenDefects(t *testing.T) {
	w := plannedBatch(t, 1, 1, 1, 1)
	i := w.s.Project.Improvement
	i.Stage = ImprovementEvaluate
	c := i.Current()
	c.After, c.Diff = &Measurement{}, "product"
	for n := range w.s.Tasks {
		w.s.Tasks[n].Status = TaskDone
	}
	last := w.s.Tasks[len(w.s.Tasks)-1]
	review := Task{ID: "review", ProjectID: w.s.Project.ID, AfterTask: last.Number, Stage: StageCorrectness, Iteration: 3, FinalCorrectnessRound: 3, Status: TaskDoneWithIssues}
	w.s.BuildReviews = []Task{review}
	w.s.Findings = []Finding{{ID: "f", TaskID: review.ID, Kind: KindDefect, Stage: StageCorrectness, Iteration: 3, Title: "Loses data", Body: "Two saves collide.", File: "store.go", Line: 8}}
	if len(w.s.OpenDefects(w.s.FinalReview())) != 1 {
		t.Fatal("the fixture has no open defect")
	}
	w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: VerdictPass, Summary: "Search works"})
	repair := w.s.Tasks[len(w.s.Tasks)-1].RepairBrief
	for _, want := range []string{"Loses data (store.go:8)", "Two saves collide.", "Search works"} {
		if !strings.Contains(repair, want) {
			t.Errorf("the repair lacks %q: %s", want, repair)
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
	w.advance(ImprovementResult{Action: MeasureBaseline, Measurement: &Measurement{}})
	w.advance(DesignWritten{Documents: []Document{{Path: "overview.md"}}})
	w.must(Approve{Revision: w.s.Project.CurrentRevision})
	w.advance(DesignPublished{Commit: "design"})
	return w
}

func (w *world) completeBatchTask(commit string) {
	w.t.Helper()
	w.advance(TaskStarted{})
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
			got = append(got, string(item.Status))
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
	w.advance(TaskStarted{})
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

	// A repair may provide what they lacked, but not what the owner has removed.
	w.s.Project.Improvement.Current().Items[3].Removed = true
	repaired := func(commit string) {
		b := begin(w.s, "", time.Time{})
		b.trackItem(w.s, Task{Number: 7, Status: TaskDone, BaseSHA: "resolved", CommitSHA: commit})
		w.s.Project = b.Project
	}
	repaired("resolved")
	statuses("satisfied", "passed", "passed", "satisfied")
	repaired("repaired")
	statuses("passed", "passed", "passed", "satisfied")
}

func TestBatchTaskCounts(t *testing.T) {
	for _, counts := range [][]int{{1, 1, 1}, {1, 1, 1, 0}, {1, 1, 1, 2}, {4, 0, 0, 0}} {
		w := batchDesign(t)
		if _, err := Advance(w.s, Next(w.s), Outcome{Now: t0, Result: TasksWritten{Tasks: make([]Document, 4), Counts: counts}}); err == nil {
			t.Errorf("accepted counts %v for four items and tasks", counts)
		}
	}
}

// A repair task leaves out what says nothing.
func TestBatchBriefs(t *testing.T) {
	w := plannedBatch(t, 1, 1, 1, 1)
	c := w.s.Project.Improvement.Current()
	c.ItemProposal(c.Items[0]).Dependencies = []string{"Storage"}
	c.ItemProposal(c.Items[1]).Dependencies = nil
	if got := c.brief(); strings.Count(got, "Suggested prerequisites: Storage\n") != 1 || strings.Contains(got, "prerequisites: \n") || strings.Count(got, "Required outcomes:\n- ") != 4 {
		t.Errorf("brief: %s", got)
	}
	w.s.Project.Phase, w.s.Project.Improvement.Stage = PhaseImplementation, ImprovementEvaluate
	c.After, c.Diff = &Measurement{Log: "No owner check configured"}, "product"
	n := len(w.s.Tasks)
	w.advance(ImprovementResult{Action: EvaluateCandidate, Verdict: VerdictFail, Summary: "Search is slow"})
	if got := w.s.Tasks[n].RepairBrief; !strings.HasSuffix(got, "Search is slow") {
		t.Errorf("repair brief: %s", got)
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
		c.Settings.Check, c.After, c.Diff, c.Candidate = "make verify", &Measurement{Log: "ok"}, "product", "candidate"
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

func TestSessionCostIncludesInterruptedAndUnpricedTurns(t *testing.T) {
	i := newSession(t).s.Project.Improvement
	r := Run{Session: i.Current().Session, StartedAt: t0, Status: RunInterrupted, RunUsage: RunUsage{CostUSD: new(0.25)}}
	failed := r
	failed.Status, failed.CostUSD = RunFailed, nil
	if spent, unknown := i.Spend([]Run{r, failed}); spent != 0.25 || !unknown {
		t.Fatal(spent, unknown)
	}
	running, other := failed, failed
	running.Status, other.Session = RunRunning, "other"
	if spent, unknown := i.Spend([]Run{r, running, other}); spent != 0.25 || unknown {
		t.Fatal("counted a running turn or another session", spent, unknown)
	}
}

func TestUnclearScopeNeedsOwner(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage = "scope"
	i.Current().Settings.Delegated = true
	w.s.Project.Phase = PhaseApproval
	w.advance(ImprovementResult{Action: CheckScope, Verdict: "inconclusive"})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.Improvement.Stage != "build" {
		t.Fatal("did not escalate to owner")
	}
}
