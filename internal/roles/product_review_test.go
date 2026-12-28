package roles

import (
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

func TestProductReviewPrompt(t *testing.T) {
	a := project.Action{Kind: project.EvaluateProduct}
	p := project.Project{Slug: "sample", Brief: "Allow export", Details: project.Details{Notes: "private note"}, ProductReview: &project.ProductReview{Summary: "prior verdict"}}
	p.AcceptedBuild = 1
	s := project.Snapshot{Project: p, PreviousBuilds: []project.Build{{Number: 1, LastRound: 1, Brief: "Make notes"}}}
	in := Input{Action: a, Snapshot: s, Rounds: []project.QuestionRound{
		{Number: 1, Questions: []project.Question{{Text: "Old question", Answer: "stale answer"}}},
		{Number: 2, Questions: []project.Question{{Text: "Format", Answer: "CSV"}}},
	}}
	prompt, err := promptOf(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Allow export", "docs/architecture/sample", "CSV", "end to end", "inconclusive", "Make notes"} {
		if !strings.Contains(prompt, part) {
			t.Errorf("missing %q in product prompt", part)
		}
	}
	for _, part := range []string{"stale answer", "private note", "prior verdict"} {
		if strings.Contains(prompt, part) {
			t.Errorf("leaked %q", part)
		}
	}
}

func TestProductReviewOutput(t *testing.T) {
	parse := func(raw string) (project.Result, error) {
		return ReadOutput(project.Action{Kind: project.EvaluateProduct}, project.Snapshot{}, func(string) ([]byte, error) { return []byte(raw), nil })
	}
	for _, raw := range []string{
		`{"verdict":"pass","summary":"ok"}`,
		`{"verdict":"fail","summary":" ","evidence":["ok"]}`,
		`{"verdict":"pass","summary":"ok","evidence":[" "]}`,
		`{"verdict":"maybe","summary":"ok","evidence":["ok"]}`,
		`{"verdict":"pass","summary":"ok","evidence":["` + strings.Repeat("x", 16000) + `"]}`,
	} {
		if _, err := parse(raw); err == nil {
			t.Error("accepted invalid review")
		}
	}
	r, err := parse(`{"verdict":"inconclusive","summary":"Cannot verify","evidence":["browser unavailable"]}`)
	if err != nil || r.(project.ProductReview).Verdict != project.VerdictInconclusive {
		t.Fatal(r, err)
	}
}

func TestProductRepairPrompts(t *testing.T) {
	for _, kind := range []project.ActionKind{project.DoImplement, project.DoReview} {
		stage := project.StageCorrectness
		in := onTask(kind, stage, 1)
		in.Snapshot.Project.Brief = "Retain all saved items"
		in.Snapshot.Tasks[1].RepairBrief = "Reproduce missing items on reload"
		prompt, err := promptOf(in, nil)
		if err != nil || !strings.Contains(prompt, in.Snapshot.Project.Brief) || !strings.Contains(prompt, in.Snapshot.Tasks[1].RepairBrief) || strings.Contains(prompt, in.TaskFile) {
			t.Errorf("%s/%s should use the inline repair task: %v", kind, stage, err)
		}
		if strings.Contains(prompt, "Apply the repair") {
			t.Errorf("%s is told to make the repair in words that a reviewer must not follow", kind)
		}
	}
}

func TestCandidateCombinesProductAndBaselineReview(t *testing.T) {
	in := Input{Action: project.Action{Kind: project.EvaluateCandidate}}
	in.Snapshot.Project.Improvement = &project.Improvement{
		Stage:   project.ImprovementEvaluate,
		Batches: []project.Batch{{Base: "baseline-commit", Verdict: project.VerdictPass, Evaluation: "previous verdict"}},
	}
	in.Snapshot.Tasks = []project.Task{{Number: 1, RepairBrief: "Restore keyboard focus"}}
	prompt, err := promptOf(in, nil)
	if err != nil || !strings.Contains(prompt, "Restore keyboard focus") || !strings.Contains(prompt, "end to end") || !strings.Contains(prompt, "baseline-commit") || !strings.Contains(prompt, "observation per selected item") || strings.Contains(prompt, "previous verdict") {
		t.Fatalf("expected an independent comparison and whole-product review: %v", err)
	}
}

func TestReviewersReceiveOnlyCurrentAnswers(t *testing.T) {
	for _, kind := range []project.ActionKind{project.CheckScope, project.EvaluateCandidate, project.EvaluateProduct} {
		in := Input{Action: project.Action{Kind: kind}, Rounds: []project.QuestionRound{{Number: 1, Questions: []project.Question{{Answer: "obsolete"}}}, {Number: 2, Questions: []project.Question{{Text: "Format", Answer: "CSV only"}}}}}
		in.Snapshot.PreviousBuilds = []project.Build{{Number: 1, LastRound: 1}}
		if kind != project.EvaluateProduct {
			in.Snapshot.Project.Improvement = &project.Improvement{Stage: project.ImprovementEvaluate, Batches: []project.Batch{{Build: 2, Session: "active"}}}
			if kind == project.CheckScope {
				in.Snapshot.Project.Improvement.Stage = project.ImprovementScope
			}
		}
		prompt, err := promptOf(in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(prompt, "obsolete") || !strings.Contains(prompt, "CSV only") {
			t.Errorf("%s lacks current owner answer", kind)
		}
	}
}

func TestRepairReviewContext(t *testing.T) {
	in := onTask(project.DoReview, project.StageCorrectness, 1)
	s := &in.Snapshot
	s.PreviousBuilds = []project.Build{{Number: 1, LastTask: 1}}
	s.Tasks[0].RepairBrief = "unrelated older guidance"
	for n := 1; n < 3; n++ {
		s.Tasks[n].Status = project.TaskDone
		s.Tasks[n].Iteration = 1
		s.Tasks[n].Stage = project.StageCorrectness
	}
	s.Tasks[2].RepairBrief = "Owner guidance: retain CSV"
	s.BuildReviews = []project.Task{
		{ID: "earlier", AfterTask: 2, Stage: project.StageCleanup, Status: project.TaskDoneWithIssues, Iteration: 3},
		{ID: "current", AfterTask: 3, Stage: project.StageCorrectness, Status: project.TaskReviewing, Iteration: 1},
	}
	in.Action.TaskID = "current"
	s.Findings = []project.Finding{
		{TaskID: "t2", Stage: project.StageCorrectness, Iteration: 1, Kind: project.KindDefect, Title: "settled issue"},
		{TaskID: "earlier", Stage: project.StageCleanup, Iteration: 3, Kind: project.KindDefect, Title: "previous build defect"},
		{TaskID: "earlier", Stage: project.StageCleanup, Iteration: 3, Kind: project.KindCleanup, Title: "optional refactor"},
	}
	check := func(want []string, excluded ...string) {
		t.Helper()
		prompt, err := promptOf(in, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range want {
			if !strings.Contains(prompt, v) {
				t.Errorf("%s missing %q", in.Action.Kind, v)
			}
		}
		for _, v := range append(excluded, "optional refactor", "settled issue", "unrelated older guidance") {
			if strings.Contains(prompt, v) {
				t.Errorf("%s leaked %q", in.Action.Kind, v)
			}
		}
	}
	check([]string{"retain CSV", "previous build defect"})
	r := &s.BuildReviews[1]
	r.Status, r.Iteration = project.TaskImplementing, 2
	in.Action.Kind = project.DoImplement
	check([]string{"retain CSV"})
	r.Status, r.Stage, r.Iteration = project.TaskDone, project.StageCleanup, 3
	s.Findings = append(s.Findings, project.Finding{TaskID: r.ID, Stage: r.Stage, Iteration: 3, Kind: project.KindCleanup, Title: "optional refactor"})
	in.Action = project.Action{Kind: project.EvaluateProduct}
	check([]string{"retain CSV"}, "previous build defect")
	if s.Progress().HasIssues {
		t.Fatal("superseded defects count after a clean review")
	}
	in.Action.Kind = project.EvaluateCandidate
	s.Project.Improvement = &project.Improvement{Stage: project.ImprovementEvaluate, Batches: []project.Batch{{Build: 2}}}
	check(nil, "previous build defect")
}
