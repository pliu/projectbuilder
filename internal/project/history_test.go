package project

import (
	"slices"
	"testing"
)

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
}

func TestRepeatedReviewReplacesReport(t *testing.T) {
	task := Task{ID: "t", Stage: StageCleanup, Iteration: 2}
	review := func(id, agent string, change func(*Run)) Run {
		r := Run{ID: id, Kind: RunReview, TaskID: "t", Agent: agent, Stage: StageCleanup, Iteration: 2, Status: RunSucceeded}
		if change != nil {
			change(&r)
		}
		return r
	}
	runs := []Run{
		review("earlier round", "a", func(r *Run) { r.Iteration = 1 }),
		review("other stage", "a", func(r *Run) { r.Stage = StageCorrectness }),
		review("lost", "a", nil),
		review("b", "b", nil),
		review("a", "a", nil),
		review("failed", "b", func(r *Run) { r.Status = RunFailed }),
		review("fix", "a", func(r *Run) { r.Kind = RunImplement }),
	}
	ids := func(runs []Run) (out []string) {
		for _, r := range runs {
			out = append(out, r.ID)
		}
		return out
	}
	want := []string{"a", "b"}
	if got := ids(task.CurrentReviews(runs)); !slices.Equal(got, want) {
		t.Errorf("reports %v, want %v", got, want)
	}
	all := Records{BuildReviews: []Task{task}, Runs: runs}.TaskIterations("t")
	if got := ids(all[len(all)-1].Reviewers); !slices.Equal(got, want) {
		t.Errorf("history shows %v, want %v", got, want)
	}
}
