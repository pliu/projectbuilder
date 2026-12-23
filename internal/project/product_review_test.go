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
	w.expect(PhaseDelivery, StateActive, Deliver)
	w.advance(Delivered{})
	w.must(Continue{Revision: p.CurrentRevision, Brief: "New brief"})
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
	w.advance(TaskStarted{BaseSHA: "saved"})
	w.implement()
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: "task"})
	w.advance(Reviewed{})
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: "repaired"})
	w.expect(PhaseImplementation, StateActive, EvaluateProduct)
	w.advance(ProductReview{Verdict: VerdictPass, Summary: "Saved", Evidence: []string{"Item persists across reload"}})
	if w.s.Project.ProductReview.Commit != "repaired" {
		t.Fatal("review associated with stale commit")
	}
	w.expect(PhaseDelivery, StateActive, Deliver)
}

func TestDeliveryGuidanceEndsWithDelivery(t *testing.T) {
	w := productReady(t)
	w.s.Project.Delivery = DeliveryPullRequest
	w.advance(ProductReview{Verdict: VerdictPass, Summary: "ok", Evidence: []string{"works"}})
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
	w.expect(PhaseCompleted, StateFinished, Wait)
	if !slices.Equal(w.s.Project.Improvement.Unpublished, []int{1, 2}) || !slices.Contains(w.s.AllowedImprovements(), PublishImprovements) {
		t.Fatal("manual build did not preserve publication choice")
	}
}
