package project

import "testing"

func TestPlannerLinksFollowCommitOrder(t *testing.T) {
	// Every clock reading is identical, with a failed retry and a new brief.
	r := Records{
		Rounds:    []QuestionRound{{Number: 1}, {Number: 2}},
		Revisions: []DesignRevision{{Number: 1}, {Number: 2}},
		Runs: []Run{
			{ID: "first", Kind: RunPlan, Status: RunSucceeded},
			{ID: "failed", Kind: RunPlan, Status: RunFailed},
			{ID: "design", Kind: RunPlan, Status: RunSucceeded},
			{ID: "revised", Kind: RunPlan, Status: RunSucceeded},
			{ID: "other", Kind: RunBreakdown, Status: RunSucceeded},
			{ID: "next", Kind: RunPlan, Status: RunSucceeded},
		},
		Events: []Event{{Type: EventQuestionsAsked}, {Type: EventDesignReady}, {Type: EventDesignReady}, {Type: EventContinued}, {Type: EventQuestionsAsked}},
	}
	for i, e := range r.History() {
		want := []string{"first", "next", "design", "revised"}[i]
		if e.Planner == nil || e.Planner.ID != want {
			t.Fatalf("entry %d linked to %+v, want %s", i, e.Planner, want)
		}
	}
	r.Events = r.Events[1:]
	for _, e := range r.History() {
		if e.Planner != nil {
			t.Fatal("guessed a link for incomplete records")
		}
	}
}

func TestFirstCleanupReviewCannotReportARegression(t *testing.T) {
	task := Task{Stage: StageCleanup, Iteration: 1}
	var b builder
	if err := b.review(&task, Reviewed{Findings: []Finding{{Kind: KindDefect}}}); err == nil {
		t.Fatal("accepted a defect before cleanup")
	}
}
