package roles

import (
	"fmt"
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
	c.Items = []project.BatchItem{{Proposal: b.ID}}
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
