package project

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func productReady(t *testing.T) *world {
	w := newWorld(t)
	w.s.Project.Phase = PhaseImplementation
	w.s.Tasks = []Task{{Number: 1, ID: "first", Status: TaskDone, CommitSHA: "task"}}
	w.s.BuildReviews = []Task{{ID: "review", AfterTask: 1, Status: TaskDone, CommitSHA: "saved"}}
	w.expect(PhaseImplementation, StateActive, EvaluateProduct)
	return w
}

func TestProductReviewRequiresFinishedBuildReview(t *testing.T) {
	w := productReady(t)
	w.s.BuildReviews = nil
	result := ProductReview{Verdict: VerdictPass, Summary: "OK", Evidence: []string{"Checked"}}
	if _, err := Advance(w.s, Next(w.s), Outcome{Result: result}); err == nil {
		t.Fatal("accepted a task commit without a build review")
	}
}

func TestProductReviewGate(t *testing.T) {
	w := productReady(t)
	p := &w.s.Project
	w.advance(ProductReview{Verdict: VerdictFail, Summary: "Data lost", Evidence: []string{"Saved then reloaded"}})
	w.expect(PhaseImplementation, StateWaiting, Wait)
	if p.ProductReview.Commit != "saved" || !slices.Contains(AllowedActions(w.s), ActionProductReview) {
		t.Fatal("missing decision")
	}
	if err := w.apply(DecideProductReview{Version: p.Version, Decision: ApproveDelivery}); !errors.Is(err, ErrConflict) {
		t.Fatalf("delivered failure: %v", err)
	}
	old := p.Version
	w.must(DecideProductReview{Version: old, Decision: RerunProductReview, Guidance: "Check the saved file"})
	w.expect(PhaseImplementation, StateActive, EvaluateProduct)
	if p.Guidance != "Check the saved file" {
		t.Fatal("guidance lost")
	}
	w.advance(ProductReview{Verdict: VerdictInconclusive, Summary: "No database", Evidence: []string{"Connection failed"}})
	if err := w.apply(DecideProductReview{Version: old, Decision: ApproveDelivery}); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted stale decision")
	}
	w.must(DecideProductReview{Version: p.Version, Decision: ApproveDelivery})
	w.expect(PhaseDelivery, StateActive, PromoteBuild)
	w.advance(BuildPromoted{})
	w.must(Continue{Version: w.s.Project.Version, Brief: "New brief"})
	if p.ProductReview != nil {
		t.Fatal("new build inherited an earlier verdict")
	}
}

func TestProductReviewFix(t *testing.T) {
	w := productReady(t)
	w.advance(ProductReview{Verdict: VerdictFail, Summary: "Lost data", Evidence: []string{"Missing after reload"}})
	w.must(DecideProductReview{Version: w.s.Project.Version, Decision: RequestProductFix, Guidance: "Keep the API"})
	w.expect(PhaseImplementation, StateActive, StartTask)
	task, _ := w.s.CurrentTask()
	if event := w.events[len(w.events)-1]; event.Task != task.Number {
		t.Fatalf("repair event refers to task %d", event.Task)
	}
	if task.Number != 2 || !strings.Contains(task.RepairBrief, "Missing after reload") || !strings.Contains(task.RepairBrief, "Keep the API") {
		t.Fatal(task)
	}
	saved := w.s.SavedCommit()
	w.advance(TaskStarted{})
	w.implement()
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: "task"})
	if review, _ := w.s.CurrentTask(); w.s.ReviewScope(review) != (ReviewScope{Base: saved}) {
		t.Errorf("the review of the repair covers %+v", w.s.ReviewScope(review))
	}
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: "repaired"})
	w.expect(PhaseImplementation, StateActive, EvaluateProduct)
	w.advance(ProductReview{Verdict: VerdictPass, Summary: "Saved", Evidence: []string{"Item persists across reload"}})
	if w.s.Project.ProductReview.Commit != "repaired" {
		t.Fatal("review associated with stale commit")
	}
	w.expect(PhaseDelivery, StateActive, PromoteBuild)
}

// After a repair, only the correctness stage of the build review runs. Its last
// round decides which defects remain.
func TestRepairSkipsCleanupReview(t *testing.T) {
	repaired := func(design string) *world {
		w := productReady(t)
		w.s.Project.DesignCommit = "design"
		w.advance(ProductReview{Verdict: VerdictFail, Summary: "Lost data", Evidence: []string{"Missing after reload"}})
		w.must(DecideProductReview{Version: w.s.Project.Version, Decision: RequestProductFix})
		w.s.Tasks[len(w.s.Tasks)-1].CheckpointSHA = design // of a revised design
		w.advance(TaskStarted{})
		w.implement()
		w.advance(Reviewed{})
		w.advance(TaskFinalized{Commit: "task"})
		return w
	}
	for action, want := range map[ResponseAction]TaskStatus{ResponseFixed: TaskDone, ResponseDisputed: TaskDoneWithIssues} {
		w := repaired("")
		for range MaxCorrectnessIterations {
			w.advance(Reviewed{Findings: []Finding{{Title: "Lost write"}}})
			review, _ := w.s.CurrentTask()
			f := w.s.FindingsToAddress(review)[0]
			w.advance(Implemented{CheckpointSHA: "fixed", Responses: []Response{{f.ID, action, "Why"}}})
		}
		w.expect(PhaseImplementation, StateActive, FinalizeTask)
		w.advance(TaskFinalized{Commit: "repaired"})
		w.expect(PhaseImplementation, StateActive, EvaluateProduct)
		if got := w.s.FinalReview(); got.Status != want || got.Stage != StageCorrectness || w.s.Progress().HasIssues != (want == TaskDoneWithIssues) {
			t.Errorf("%s: %+v", action, got)
		}
	}

	// A task that implements a revised design gets full reviews.
	w := repaired("design")
	for _, stage := range []Stage{StageCorrectness, StageCleanup} {
		review, _ := w.s.CurrentTask()
		if review.Stage != stage || !w.s.ReviewScope(review).Whole {
			t.Errorf("review of a revised design: %+v", review)
		}
		w.advance(Reviewed{})
	}
	w.expect(PhaseImplementation, StateActive, FinalizeTask)
}

func TestRepairReviewScope(t *testing.T) {
	repair := func(n int) Task { return Task{Number: n, RepairBrief: "Fix it"} }
	first := Task{ID: "r1", AfterTask: 1, Status: TaskDone, Stage: StageCleanup, Iteration: 3, FinalCorrectnessRound: 3, BaseSHA: "tasks", CommitSHA: "fixed"}
	second := Task{ID: "r2", AfterTask: 2, Status: TaskDone, Stage: StageCleanup, Iteration: 1, BaseSHA: "repair", CommitSHA: "repaired"}
	unfinished := first
	unfinished.Status = TaskReviewing
	for name, c := range map[string]struct {
		tasks    []Task
		reviews  []Task
		findings []Finding
		review   Task
		want     ReviewScope
	}{
		"after a clean round":                  {[]Task{{Number: 1}, repair(2)}, []Task{first}, []Finding{{TaskID: "r1", Stage: StageCleanup, Iteration: 2}, {TaskID: "r1", Stage: StageCorrectness, Iteration: 2}}, Task{AfterTask: 2, Iteration: 2}, ReviewScope{Base: "fixed"}},
		"after unreviewed fixes":               {[]Task{{Number: 1}, repair(2)}, []Task{first}, []Finding{{TaskID: "r1", Stage: StageCleanup, Iteration: 3, ResponseAction: ResponseFixed}}, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "tasks"}},
		"unreviewed fixes, then clean cleanup": {[]Task{{Number: 1}, repair(2)}, []Task{first}, []Finding{{TaskID: "r1", Stage: StageCorrectness, Iteration: 3, ResponseAction: ResponseFixed}}, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "tasks"}},
		"second repair":                        {[]Task{{Number: 1}, repair(2), repair(3)}, []Task{first, second}, nil, Task{AfterTask: 3, Iteration: 1}, ReviewScope{Base: "repaired"}},
		"last round":                           {[]Task{{Number: 1}, repair(2)}, []Task{first}, nil, Task{AfterTask: 2, Iteration: 3, PreviousCheckpointSHA: "seen"}, ReviewScope{Base: "seen", Fixes: true}},
		"tasks of a new design":                {[]Task{{Number: 1}, {Number: 2}}, []Task{first}, nil, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "design", Whole: true}},
		"without earlier review":               {[]Task{{Number: 1}, repair(2)}, nil, nil, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "design", Whole: true}},
		"earlier review not done":              {[]Task{{Number: 1}, repair(2)}, []Task{unfinished}, nil, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "design", Whole: true}},
	} {
		s := Snapshot{Project: Project{DesignCommit: "design"}, Tasks: c.tasks, BuildReviews: c.reviews, Findings: c.findings}
		if got := s.ReviewScope(c.review); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestDeliveryGuidanceEndsWithDelivery(t *testing.T) {
	w := productReady(t)
	w.s.Project.Delivery = DeliveryPullRequest
	w.advance(ProductReview{Verdict: VerdictPass, Summary: "ok", Evidence: []string{"works"}})
	w.advance(BuildPromoted{})
	w.advance(Failed{Kind: FailureFatal, Message: "Push failed"})
	w.must(Retry{Guidance: "Only retry the push"})
	w.advance(Delivered{PRURL: "https://example.com/pr", PRTitle: "title", PRBody: "body"})
	if w.s.Project.Guidance != "" {
		t.Fatal("delivery retained retry guidance")
	}
	w.must(Improve{Version: w.s.Project.Version, Operation: StartImprovement, Settings: ImprovementSettings{Mission: "Navigation", Scope: "Menu"}})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	if w.s.Project.Guidance != "" {
		t.Errorf("new critic received stale guidance %q", w.s.Project.Guidance)
	}
}

func TestContinuationDoesNotImplicitlyPublishLocalBatches(t *testing.T) {
	w := productReady(t)
	w.s.Project.Improvement = &Improvement{Stage: ImprovementFinished, Unpublished: []int{1}, Batches: []Batch{{Build: 1, Decision: BatchAccepted}}}
	w.s.PreviousBuilds = []Build{{Number: 1}}
	w.s.Project.Delivery = DeliveryPullRequest
	w.advance(ProductReview{Verdict: VerdictPass, Summary: "OK", Evidence: []string{"Verified"}})
	w.expect(PhaseDelivery, StateActive, PromoteBuild)
	w.advance(BuildPromoted{})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if !slices.Equal(w.s.Project.Improvement.Unpublished, []int{1, 2}) || !slices.Contains(w.s.AllowedImprovements(), PublishImprovements) {
		t.Fatal("manual build did not preserve publication choice")
	}
}

// A build can be cancelled until the repo has it. After that, only its publication is left out.
func TestFinishWithoutPublishing(t *testing.T) {
	w := productReady(t)
	w.s.Project.Delivery = DeliveryPullRequest
	w.advance(ProductReview{Verdict: VerdictPass, Summary: "ok", Evidence: []string{"works"}})
	allowed := func() []ActionName { return AllowedActions(w.s) }
	if slices.Contains(allowed(), ActionCancel) || slices.Contains(allowed(), ActionFinishLocal) {
		t.Fatalf("while the repo is updated: %v", allowed())
	}
	w.advance(Failed{Kind: FailureFatal, Message: "Local changes"})
	if g := w.s.RepoGuard(Cancel{}); !slices.Contains(allowed(), ActionCancel) || slices.Contains(allowed(), ActionFinishLocal) || g != (RepoGuard{Before: "saved"}) {
		t.Fatalf("before the repo has the build: %v, %+v", allowed(), g)
	}
	w.must(Retry{})
	w.advance(BuildPromoted{})
	w.expect(PhaseDelivery, StateActive, Deliver)
	w.advance(Failed{Kind: FailureFatal, Message: "Bad token"})
	if slices.Contains(allowed(), ActionCancel) || w.s.Accepted().EndSHA != "saved" {
		t.Fatalf("after the repo has the build: %v, accepted %+v", allowed(), w.s.Accepted())
	}
	if err := w.apply(FinishLocal{Build: 2}); !errors.Is(err, ErrConflict) {
		t.Fatalf("another build: %v", err)
	}
	w.must(FinishLocal{Build: 1})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.Project.Error != "" || !slices.Contains(allowed(), ActionContinue) || !slices.Contains(w.s.AllowedImprovements(), PublishImprovements) {
		t.Fatalf("finished: %+v, %v", w.s.Project, w.s.AllowedImprovements())
	}
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.advance(Delivered{PRURL: "u", PRTitle: "t", PRBody: "b"})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.Project.PRURL != "u" || len(w.s.Project.Improvement.Unpublished) != 0 {
		t.Fatalf("published: %+v", w.s.Project)
	}
}
