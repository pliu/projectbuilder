package roles

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

func finished() project.Snapshot {
	task := func(id string, n int) project.Task {
		return project.Task{ID: id, Number: n, Document: project.Document{Title: "Task " + id}, Status: project.TaskDone, Stage: project.StageCorrectness, Iteration: 1}
	}
	finding := func(title string, stage project.Stage, kind project.FindingKind) project.Finding {
		return project.Finding{TaskID: "review", Title: title, Body: "Body.", Stage: stage, Iteration: 3, Kind: kind}
	}
	resolved := finding("Resolved", project.StageCorrectness, project.KindDefect)
	resolved.ResponseAction = project.ResponseFixed
	disputed := finding("Broken by cleanup", project.StageCleanup, project.KindDefect)
	disputed.File, disputed.Line, disputed.ResponseAction, disputed.ResponseNote = "a.go", 7, project.ResponseDisputed, "It is fine."
	p := newProject(project.PhaseDelivery)
	p.CurrentRevision = 1
	return project.Snapshot{
		Project:      p,
		Revision:     &project.DesignRevision{Number: 1, Summary: "A CLI and a store."},
		Tasks:        []project.Task{task("a", 1), task("b", 2)},
		BuildReviews: []project.Task{{ID: "review", AfterTask: 2, Status: project.TaskDoneWithIssues, Stage: project.StageCleanup, Iteration: 3, FinalCorrectnessRound: 3}},
		Findings: []project.Finding{
			finding("Could be shorter", project.StageCleanup, project.KindCleanup),
			resolved,
			finding("Loses data", project.StageCorrectness, project.KindDefect),
			disputed,
		},
	}
}

func describe(s project.Snapshot) PullRequest {
	return DescribePullRequest(s, []project.DesignRevision{*s.Revision})
}

func TestPullRequest(t *testing.T) {
	pr := describe(finished())
	want := `> A CLI and a store.

The design is in ` + "`docs/architecture/todo-app`" + `.

## Tasks

1. Task a (done)
2. Task b (done)

## Unresolved defects

The reviews ended with these problems still open.

- Build 1: Loses data

  > Body.

- Build 1: Broken by cleanup

  ` + "`a.go:7`" + `

  > Body.

  The implementer disagreed:

  > It is fine.

`
	tricky := finished()
	tricky.Tasks[0].Title, tricky.Findings[2].Title = "<!-- Note", "*a* [b](c) `d"
	body := describe(tricky).Body
	for _, line := range []string{"1. \\<\\!-- Note (done)\n", "- Build 1: \\*a\\* \\[b\\](c) \\`d\n"} {
		if !strings.Contains(body, line) {
			t.Errorf("no line %q in %s", line, body)
		}
	}
	if pr.Title != "Todo app" || !pr.HasDefects || pr.Body != want {
		t.Errorf("got %+v", pr)
	}
	s := finished()
	s.Findings, s.BuildReviews[0].Status = s.Findings[:2], project.TaskDone
	if pr := describe(s); pr.HasDefects || strings.Contains(pr.Body, "defect") || strings.Contains(pr.Body, "shorter") {
		t.Errorf("without defects: %+v", pr)
	}
}

func TestLongPullRequest(t *testing.T) {
	s := finished()
	s.Project.Name = strings.Repeat("ä", 300) + "\nx"
	s.Revision.Summary = strings.Repeat("s\n", 100000)
	s.Tasks[0].Title = strings.Repeat("t", 100000)
	s.Findings[3].File = strings.Repeat("`", 60000)
	for range 100 {
		f := s.Findings[2]
		f.Body = "```go\n" + strings.Repeat("ö\n", 3000)
		s.Findings = append(s.Findings, f)
	}
	pr := describe(s)
	if n := len([]rune(pr.Title)); n != maxTitle || strings.Contains(pr.Title, "\n") {
		t.Errorf("title of %d characters", n)
	}
	if n := len([]rune(pr.Body)); n > maxBody || n < maxBody/4 {
		t.Errorf("body of %d characters", n)
	}
	if n := strings.Count(pr.Body, "\n- "); n != 102 || !strings.Contains(pr.Body, "2. Task b (done)") {
		t.Errorf("%d defects are listed", n)
	}
	if found := headings([]byte(pr.Body)); !found["unresolved defects"] {
		t.Error("a text affects what follows it")
	}
}

func TestManyDefects(t *testing.T) {
	s := finished()
	for range 2000 {
		s.Findings = append(s.Findings, s.Findings[2])
	}
	pr := describe(s)
	if n := strings.Count(pr.Body, "\n- Build 1: Loses"); n != 2001 || len([]rune(pr.Body)) > maxBody {
		t.Errorf("%d defects in %d characters", n, len([]rune(pr.Body)))
	}
}

func TestManyTasks(t *testing.T) {
	s := finished()
	s.Tasks, s.Findings = nil, nil
	s.BuildReviews[0].AfterTask = 1000
	for n := range 1000 {
		id := strconv.Itoa(n)
		s.Tasks = append(s.Tasks, project.Task{ID: id, Number: n + 1, Document: project.Document{Title: "A task"}, Status: project.TaskDone, Stage: project.StageCorrectness, Iteration: 1})
		s.Findings = append(s.Findings, project.Finding{TaskID: "review", Title: "A defect", Body: "B", Stage: project.StageCorrectness, Iteration: project.MaxCorrectnessIterations, Kind: project.KindDefect})
	}
	body := describe(s).Body
	if n := strings.Count(body, ": A defect\n"); n != 1000 || strings.Count(body, ". A task (") != 1000 || len([]rune(body)) > maxBody {
		t.Errorf("%d defects in %d characters", n, len([]rune(body)))
	}
}

func TestPullRequestForLaterBuild(t *testing.T) {
	s := finished()
	s.PreviousBuilds = []project.Build{{Number: 1, LastTask: 2}}
	s.Tasks = append(s.Tasks, project.Task{ID: "c", Number: 3, Status: project.TaskDone, Document: project.Document{Title: "New work"}})
	s.BuildReviews = append(s.BuildReviews, project.Task{ID: "next", AfterTask: 3, Status: project.TaskDone})
	pr := describe(s)
	if pr.HasDefects || strings.Contains(pr.Body, "Task a") || strings.Contains(pr.Body, "Task b") || !strings.Contains(pr.Body, "3. New work") {
		t.Fatalf("stale work in PR: %+v", pr)
	}
}

func TestPullRequestWithLocalImprovements(t *testing.T) {
	s := finished()
	s.Project.Improvement = &project.Improvement{Operation: project.PublishImprovements, Unpublished: []int{2}, Batches: []project.Batch{
		{Build: 1, Decision: "accepted", Candidate: "already-published", Items: []project.BatchItem{{Proposal: "a", Status: "passed"}}, Proposals: []project.Proposal{{ID: "a", Title: "Old change"}}},
		{Build: 2, Decision: "accepted", Candidate: "local", Items: []project.BatchItem{{Proposal: "b", Status: "passed"}, {Proposal: "d", Status: "passed", Removed: true}}, Proposals: []project.Proposal{{ID: "b", Title: "New change"}, {ID: "d", Title: "Removed change"}}},
		{Build: 3, Decision: "rejected", Candidate: "rejected", Items: []project.BatchItem{{Proposal: "c", Status: "passed"}}, Proposals: []project.Proposal{{ID: "c", Title: "Bad change"}}},
	}}
	accepted := "## Accepted changes\n\n- Build 2 · New change (local)\n\n"
	if pr := describe(s); pr.HasDefects || pr.Body != accepted {
		t.Fatalf("explicit publish included unrelated work: %+v", pr)
	}
	// The owner's own build keeps the text that it would have had.
	manual := s
	manual.Project.Brief = "Private note to the planner"
	manual.Project.Improvement = &project.Improvement{Operation: project.PublishImprovements, Unpublished: []int{1}}
	if pr := describe(manual); pr != (PullRequest{pr.Title, describe(finished()).Body, true, pr.Body}) {
		t.Fatalf("published another text: %+v", pr)
	}
	// A later build has fixed them.
	manual.Project.Improvement.Unpublished = []int{1, 2}
	manual.PreviousBuilds = []project.Build{{Number: 1, LastTask: 2, Brief: "First", Revision: 1}}
	manual.Tasks = append(slices.Clone(s.Tasks), project.Task{ID: "c", Number: 3, Status: project.TaskDone})
	manual.BuildReviews = append(slices.Clone(s.BuildReviews), project.Task{ID: "next", AfterTask: 3, Status: project.TaskDone})
	if pr := describe(manual); pr.HasDefects || strings.Contains(pr.Body, "Loses data") || strings.Contains(pr.Body, "First") ||
		!strings.Contains(pr.Body, "- Build 1 · A CLI and a store. (") || !strings.Contains(pr.Body, "  - Task b\n- Build 2 · ") || !strings.HasPrefix(pr.Attempted, "> A CLI") {
		t.Fatalf("published defects that are fixed: %+v", pr)
	}
	s.Project.Improvement.Operation = ""
	if pr := describe(s); !pr.HasDefects || !strings.HasPrefix(pr.Body, "> A CLI") || !strings.Contains(pr.Body, "Loses data") {
		t.Fatalf("manual delivery lost task details: %+v", pr)
	}
}
