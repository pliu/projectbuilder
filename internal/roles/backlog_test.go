package roles

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

func TestProposalLimit(t *testing.T) {
	in := planning()
	in.Action.Kind = project.InspectProduct
	in.Snapshot.Project.Improvement = &project.Improvement{Stage: project.ImprovementInspect, Batches: []project.Batch{{Base: "abc"}}}
	if text, _ := prompt(t, in); !strings.Contains(text, "Rank up to 10 distinct improvements") {
		t.Fatal("inspection prompt has the wrong proposal limit")
	}
	var proposals []string
	for i := range 11 {
		proposals = append(proposals, fmt.Sprintf(`{"title":"Idea %d","priority":"medium","rationale":"Affects every entry","evidence":"Extra step","benefit":"Faster","effort":"small","criteria":["One click"]}`, i))
	}
	for _, n := range []int{0, 10, 11} {
		raw := `{"summary":"ranked","proposals":[` + strings.Join(proposals[:n], ",") + `]}`
		r, problems := read(t, in, map[string]string{"result.json": raw})
		if n == 11 {
			expect(t, "over limit", problems, "zero to 10 proposals")
		} else if len(problems) != 0 || len(r.(project.ImprovementResult).Proposals) != n {
			t.Fatalf("expected %d proposals, got %v with problems %v", n, r, problems)
		}
	}
}

func TestInspectionRequiresProposalsAndRationale(t *testing.T) {
	in := planning()
	in.Action.Kind = project.InspectProduct
	in.Snapshot.Project.Improvement = &project.Improvement{Stage: project.ImprovementInspect, Batches: []project.Batch{{Base: "abc"}}}
	_, problems := read(t, in, map[string]string{"result.json": `{"summary":"observations only"}`})
	expect(t, "missing proposals", problems, "zero to 10 proposals")
	raw := `{"summary":"ranked","proposals":[{"priority":"medium","title":"Less input","evidence":"Extra step","benefit":"Faster","effort":"small","criteria":["One click"]}]}`
	_, problems = read(t, in, map[string]string{"result.json": raw})
	expect(t, "missing rationale", problems, "rationale")
}

func TestMergedInspection(t *testing.T) {
	in := planning()
	p := &in.Snapshot.Project
	p.Agents = project.Agents{Planner: "claude", Implementer: "claude", Reviewer: "codex"}
	in.Action.Kind = project.InspectProduct
	p.Improvement = &project.Improvement{Stage: project.ImprovementInspect, Batches: []project.Batch{{Base: "abc"}}}
	if text, _ := prompt(t, in); strings.Contains(text, "first_report") || strings.Contains(text, "Merge the first inspection") {
		t.Fatal("the first inspection was told to merge")
	}
	c := p.Improvement.Current()
	c.Inspection = &project.Inspection{Summary: "Tried the form", Proposals: []project.Proposal{{Title: "Fewer fields"}, {Title: "Dark mode"}}}
	if text, _ := prompt(t, in); strings.Count(text, "Dark mode") != 1 || !strings.Contains(text, "Tried the form") || !strings.Contains(text, `"dropped":[`) {
		t.Fatal("missing first inspection", text)
	}
	proposal := func(extra string) string {
		return `{"title":"T","priority":"low","rationale":"r","evidence":"e","benefit":"b","effort":"small","criteria":["c"]` + extra + `}`
	}
	result := func(proposals, dropped string) string {
		return `{"summary":"merged","proposals":[` + proposals + `],"dropped":[` + dropped + `]}`
	}
	raw := result(proposal(`,"first_report":[1],"own_finding":true`)+","+proposal(`,"first_report":[1]`)+","+proposal(""), `{"number":2,"reason":"Out of scope"}`)
	r, problems := read(t, in, map[string]string{"result.json": raw})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	got := r.(project.ImprovementResult)
	for i, want := range []string{"claude codex", "claude", "codex"} {
		if by := strings.Join(got.Proposals[i].SuggestedBy, " "); by != want {
			t.Errorf("proposal %d suggested by %q, want %q", i+1, by, want)
		}
	}
	if got.Summary != "merged\n\nLeft out from the first inspection:\n- Dark mode: Out of scope" {
		t.Errorf("summary %q", got.Summary)
	}
	for _, tc := range []struct{ raw, problem string }{
		{result(proposal(`,"first_report":[1]`), ""), "proposal 2 of the first report"},
		{result(proposal(`,"first_report":[1,2,3]`), ""), "no proposal 3"},
		{result(proposal(`,"first_report":[1,2]`), `{"number":2,"reason":"x"}`), "either in first_report or in dropped"},
		{result(proposal(`,"first_report":[1]`), `{"number":2,"reason":"x"},{"number":2,"reason":"x"}`), "dropped only once"},
		{result(proposal(`,"first_report":[1]`), `{"number":2}`), "the reason for dropping"},
	} {
		_, problems := read(t, in, map[string]string{"result.json": tc.raw})
		expect(t, tc.problem, problems, tc.problem)
	}
	raw = strings.Replace(result(proposal(`,"first_report":[1,2]`), ""), `"title":"T"`, `"title":5`, 1)
	if _, problems := read(t, in, map[string]string{"result.json": raw}); len(problems) == 0 || !strings.Contains(problems[0], `"proposals[0].title" in result.json must be a string`) {
		t.Errorf("wrong type in a proposal: %q", problems)
	}
}

func TestInspectionPriorities(t *testing.T) {
	in := planning()
	in.Action.Kind = project.InspectProduct
	in.Snapshot.Project.Improvement = &project.Improvement{Stage: project.ImprovementInspect, Batches: []project.Batch{{Base: "abc"}}}
	for _, priority := range []string{"high", "medium", "low", "", "urgent"} {
		raw := fmt.Sprintf(`{"summary":"ranked","proposals":[{"priority":%q,"title":"Less input","rationale":"Affects every entry","evidence":"Extra step","benefit":"Faster","effort":"small","criteria":["One click"]}]}`, priority)
		r, problems := read(t, in, map[string]string{"result.json": raw})
		if priority == "" || priority == "urgent" {
			expect(t, priority, problems, "priority")
		} else if len(problems) != 0 || r.(project.ImprovementResult).Proposals[0].Priority != priority {
			t.Fatal(priority, problems)
		}
	}
}

func TestBacklogContext(t *testing.T) {
	in := planning()
	p := &in.Snapshot.Project
	p.BaseSHA = "base"
	a := project.Proposal{ID: "a", Title: "Previous idea", Status: "open"}
	b := project.Proposal{ID: "b", Title: "Other idea", Status: "deferred"}
	acted := a
	acted.ID = "new-id"
	acted.Status = "rejected"
	i := &project.Improvement{Stage: project.ImprovementInspect, Batches: []project.Batch{
		{Proposals: []project.Proposal{a, b}}, {Proposals: []project.Proposal{acted, b}}, {Base: p.BaseSHA},
	}}
	p.Improvement = i
	in.Action.Kind = project.InspectProduct
	text, _ := prompt(t, in)
	if strings.Count(text, a.Title) != 1 || strings.Count(text, b.Title) != 1 || strings.Contains(text, `"status":"open"`) || !strings.Contains(text, `"status":"rejected"`) {
		t.Fatal("stale backlog", text)
	}
	i.Stage = project.ImprovementBuild
	c := i.Current()
	c.Items = []project.BatchItem{{Proposal: b.ID, Brief: b.Title}}
	c.Build, c.Proposals = 1, []project.Proposal{a, b}
	in.Action.Kind = project.RunPlanner
	if text, _ := prompt(t, in); !strings.Contains(text, "Check the evidence and proposed dependencies") {
		t.Fatal("missing backlog verification")
	}
	for _, kind := range []project.ActionKind{project.CheckScope, project.EvaluateCandidate} {
		in.Action.Kind = kind
		text, _ := prompt(t, in)
		if strings.Contains(text, a.Title) || strings.Count(text, b.Title) != 1 {
			t.Fatalf("unrelated work in %s", kind)
		}
	}
}

func TestRecentBacklog(t *testing.T) {
	proposal := func(title string, status project.ProposalStatus) project.Proposal {
		return project.Proposal{Title: title, Status: status}
	}
	got := recentBacklog([]project.Batch{
		{Decision: project.BatchAccepted, Evaluation: "Works", Proposals: []project.Proposal{proposal("Save", "accepted"), proposal("Load", "accepted"), proposal("Sort", "open")}},
		{Decision: project.BatchNoChange, Reason: "Nothing left"},
		{Decision: project.BatchRejected, Evaluation: "Works too", Reason: "Too slow", Proposals: []project.Proposal{proposal("Sort", "rejected")}},
	})
	want := []earlierBatch{
		{Decision: project.BatchRejected, Explanation: "Too slow", Proposals: []idea{{Title: "Sort", Status: "rejected"}}},
		{Decision: project.BatchAccepted, Explanation: "Works", Proposals: []idea{{Title: "Save", Status: "accepted"}, {Title: "Load", Status: "accepted"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
