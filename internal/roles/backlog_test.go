package roles

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
)

func inspecting() Input {
	in := planning()
	in.Action.Kind = project.InspectProduct
	in.Snapshot.Project.Work = &project.Work{Stage: project.WorkInspect, Batches: []project.Batch{{Base: "abc", Settings: discover}}}
	return in
}

func TestInspectionOutput(t *testing.T) {
	in := inspecting()
	if text, _ := prompt(t, in); !strings.Contains(text, "Rank up to 10 distinct improvements") {
		t.Fatal("inspection prompt has the wrong proposal limit")
	}
	proposal := func(priority, rationale string) string {
		return fmt.Sprintf(`{"title":"Less input","priority":%q,"rationale":%q,"evidence":"Extra step","benefit":"Faster","effort":"small","criteria":["One click"]}`, priority, rationale)
	}
	good := []string{proposal("high", "r"), proposal("medium", "r"), proposal("low", "r")}
	for _, c := range []struct {
		proposals []string
		problem   string
	}{
		{nil, ""}, {good, ""}, {slices.Repeat(good[:1], 10), ""}, {slices.Repeat(good[:1], 11), "zero to 10 proposals"},
		{[]string{proposal("", "r")}, "priority"}, {[]string{proposal("urgent", "r")}, "priority"}, {[]string{proposal("low", "")}, "rationale"},
	} {
		r, problems := read(t, in, map[string]string{"result.json": `{"summary":"ranked","proposals":[` + strings.Join(c.proposals, ",") + `]}`})
		if c.problem != "" {
			expect(t, c.problem, problems, c.problem)
		} else if len(problems) != 0 || len(r.(project.WorkResult).Proposals) != len(c.proposals) {
			t.Errorf("%d proposals: %v with problems %v", len(c.proposals), r, problems)
		}
	}
	_, problems := read(t, in, map[string]string{"result.json": `{"summary":"observations only"}`})
	expect(t, "missing proposals", problems, "zero to 10 proposals")
}

func TestMergedInspection(t *testing.T) {
	in := inspecting()
	p := &in.Snapshot.Project
	p.Agents = project.Agents{Planner: "claude", Implementer: "claude", Reviewer: "codex"}
	if text, _ := prompt(t, in); strings.Contains(text, "first_report") || strings.Contains(text, "Merge the first inspection") {
		t.Fatal("the first inspection was told to merge")
	}
	c := p.Work.Current()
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
	got := r.(project.WorkResult)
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

func TestBacklogContext(t *testing.T) {
	in := planning()
	p := &in.Snapshot.Project
	p.BaseSHA = "base"
	a := project.Proposal{ID: "a", Title: "Previous idea", Status: "open"}
	b := project.Proposal{ID: "b", Title: "Other idea", Status: "deferred"}
	acted := a
	acted.ID = "new-id"
	acted.Status = "rejected"
	i := &project.Work{Stage: project.WorkInspect, Batches: []project.Batch{
		{Proposals: []project.Proposal{a, b}}, {Proposals: []project.Proposal{acted, b}}, {Base: p.BaseSHA, Settings: discover},
	}}
	p.Work = i
	in.Action.Kind = project.InspectProduct
	text, _ := prompt(t, in)
	if strings.Count(text, a.Title) != 1 || strings.Count(text, b.Title) != 1 || strings.Contains(text, `"status":"open"`) || !strings.Contains(text, `"status":"rejected"`) {
		t.Fatal("stale backlog", text)
	}
	i.Stage = project.WorkBuild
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
