package roles

import (
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

func TestProductReviewPrompt(t *testing.T) {
	a := project.Action{Kind: project.EvaluateProduct}
	p := project.Project{Slug: "sample", Brief: "Allow export", Details: project.Details{Notes: "private note"}, ProductReview: &project.ProductReview{Summary: "prior verdict"}}
	s := project.Snapshot{Project: p, PreviousBuilds: []project.Build{{Number: 1, LastRound: 1, Brief: "Make notes"}}}
	in := Input{Action: a, Snapshot: s, Rounds: []project.QuestionRound{
		{Number: 1, Questions: []project.Question{{Text: "Old question", Answer: "stale answer"}}},
		{Number: 2, Questions: []project.Question{{Text: "Format", Answer: "CSV"}}},
	}}
	prompt, err := Prompt(in, nil)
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
		for _, stage := range []project.Stage{project.StageCorrectness, project.StageCleanup} {
			in := onTask(kind, stage, 1)
			in.Snapshot.Project.Brief = "Retain all saved items"
			in.Snapshot.Tasks[1].RepairBrief = "Reproduce missing items on reload"
			prompt, err := Prompt(in, nil)
			if err != nil || !strings.Contains(prompt, in.Snapshot.Project.Brief) || !strings.Contains(prompt, in.Snapshot.Tasks[1].RepairBrief) || strings.Contains(prompt, in.TaskFile) {
				t.Errorf("%s/%s should use the inline repair task: %v", kind, stage, err)
			}
		}
	}
}

func TestCandidateCombinesProductAndBaselineReview(t *testing.T) {
	in := Input{Action: project.Action{Kind: project.EvaluateCandidate}}
	in.Snapshot.Project.Improvement = &project.Improvement{
		Stage:  project.ImprovementEvaluate,
		Cycles: []project.Cycle{{Base: "baseline-commit", Verdict: project.VerdictPass, Evaluation: "previous verdict"}},
	}
	prompt, err := Prompt(in, nil)
	if err != nil || !strings.Contains(prompt, "end to end") || !strings.Contains(prompt, "baseline-commit") || !strings.Contains(prompt, "observation for each criterion") || strings.Contains(prompt, "previous verdict") {
		t.Fatalf("expected an independent comparison and whole-product review: %v", err)
	}
}

func TestReviewersReceiveOnlyCurrentAnswers(t *testing.T) {
	for _, kind := range []project.ActionKind{project.CheckScope, project.EvaluateCandidate, project.EvaluateProduct} {
		in := Input{Action: project.Action{Kind: kind}, Rounds: []project.QuestionRound{{Number: 1, Questions: []project.Question{{Answer: "obsolete"}}}, {Number: 2, Questions: []project.Question{{Text: "Format", Answer: "CSV only"}}}}}
		in.Snapshot.PreviousBuilds = []project.Build{{Number: 1, LastRound: 1}}
		if kind != project.EvaluateProduct {
			in.Snapshot.Project.Improvement = &project.Improvement{Stage: project.ImprovementEvaluate, Cycles: []project.Cycle{{Build: 2, Session: "active"}}}
			if kind == project.CheckScope {
				in.Snapshot.Project.Improvement.Stage = project.ImprovementScope
			}
		}
		prompt, err := Prompt(in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(prompt, "obsolete") || !strings.Contains(prompt, "CSV only") {
			t.Errorf("%s lacks current owner answer", kind)
		}
	}
}
