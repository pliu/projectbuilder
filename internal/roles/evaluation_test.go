package roles

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

// The evaluator of the owner's own build gets what it is judged against, in plain sections.
func TestOwnEvaluationPrompt(t *testing.T) {
	first, _ := prompt(t, evaluating())
	later, _ := prompt(t, evaluatingLater())
	for part, in := range map[string][2]bool{
		"docs/architecture/todo-app": {true, true}, "end to end": {true, true}, "numbered owner verification steps": {true, true},
		"Reject changes that neither the brief nor the approved design calls for": {true, true}, "1 to 20 observations": {true, true},
		"Sync?": {true, false}, "git diff empty result": {false, true}, "Make a todo list": {false, true}, "Sort by date": {false, true},
		"Keep every write": {false, true}, "Lost write": {false, true}, "Check the saved file": {false, true}, "exit code 2": {false, true}, "1 failed": {false, true},
		"No owner check configured": {false, false}, "batch.": {false, false}, "per selected item": {false, false}, notes: {false, false},
	} {
		if strings.Contains(first, part) != in[0] || strings.Contains(later, part) != in[1] {
			t.Errorf("%q: first %v, later %v, want %v", part, !in[0], !in[1], in)
		}
	}
}

func TestDelegatedPrompts(t *testing.T) {
	const routine = "Decide routine implementation details"
	assisted, _ := prompt(t, planning())
	got, _ := prompt(t, delegated(planning()))
	if strings.Contains(assisted, routine) || !strings.Contains(got, routine) || strings.Contains(got, "Design one integrated batch") {
		t.Errorf("planner of a delegated build: %s", got)
	}
	in := approving()
	if got, _ := prompt(t, in); !strings.Contains(got, in.DesignDir) || !strings.Contains(got, "the brief or the owner's answers call for everything") || !strings.Contains(got, "Sync?") || strings.Contains(got, "accepted design") {
		t.Errorf("approval: %s", got)
	}
}

func TestEvaluationOutput(t *testing.T) {
	in := evaluating()
	parse := func(verdict, summary string, evidence ...string) []string {
		data, err := json.Marshal(map[string]any{"verdict": verdict, "summary": summary, "evidence": evidence, "verify": "1. Open it"})
		if err != nil {
			t.Fatal(err)
		}
		_, problems := read(t, in, map[string]string{"result.json": string(data)})
		return problems
	}
	for name, problems := range map[string][]string{
		"no evidence":    parse("pass", "ok"),
		"blank summary":  parse("fail", " ", "ok"),
		"blank evidence": parse("pass", "ok", " "),
		"bad verdict":    parse("maybe", "ok", "ok"),
		"too much":       parse("pass", "ok", make([]string, 21)...),
	} {
		if len(problems) == 0 {
			t.Errorf("accepted %s", name)
		}
	}
	if problems := parse("inconclusive", "Cannot verify", "browser unavailable", "tests pass"); problems != nil {
		t.Error(problems)
	}
	in.Snapshot.Project.Work.Current().Settings.Discover = true
	if parse("pass", "ok", "one", "two") == nil {
		t.Error("accepted two observations for one item")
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
	in.Snapshot.Project.Work = &project.Work{
		Stage:   project.WorkEvaluate,
		Batches: []project.Batch{{Settings: discover, Base: "baseline-commit", Verdict: project.VerdictPass, Evaluation: "previous verdict"}},
	}
	in.Snapshot.Tasks = []project.Task{{Number: 1, RepairBrief: "Restore keyboard focus"}}
	prompt, err := promptOf(in, nil)
	if err != nil || !strings.Contains(prompt, "Restore keyboard focus") || !strings.Contains(prompt, "end to end") || !strings.Contains(prompt, "baseline-commit") || !strings.Contains(prompt, "observation per selected item") || strings.Contains(prompt, "previous verdict") {
		t.Fatalf("expected an independent comparison and whole-product review: %v", err)
	}
}

func TestReviewersReceiveOnlyCurrentAnswers(t *testing.T) {
	for _, kind := range []project.ActionKind{project.CheckScope, project.EvaluateCandidate, project.ReviewFeedback} {
		in := Input{Action: project.Action{Kind: kind}, Rounds: []project.QuestionRound{{Number: 1, Questions: []project.Question{{Answer: "obsolete"}}}, {Number: 2, Questions: []project.Question{{Text: "Format", Answer: "CSV only"}}}}}
		in.Snapshot.PreviousBuilds = []project.Build{{Number: 1, LastRound: 1}}
		in.Snapshot.Project.Work = &project.Work{Stage: project.WorkEvaluate, Batches: []project.Batch{{Build: 2, Session: "active"}}}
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
	in.Action = project.Action{Kind: project.EvaluateCandidate}
	check([]string{"retain CSV"}, "previous build defect")
	if s.Progress().HasIssues {
		t.Fatal("superseded defects count after a clean review")
	}
	s.Project.Work = &project.Work{Stage: project.WorkEvaluate, Batches: []project.Batch{{Build: 2, Settings: discover}}}
	check(nil, "previous build defect")
}
