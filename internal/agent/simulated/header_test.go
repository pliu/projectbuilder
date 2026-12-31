package simulated

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

func TestHeaderRoundTrip(t *testing.T) {
	want := Header{
		Kind: "plan", Project: "Todo --> `app` <!-- x -->", Brief: "```json\n{\"kind\": \"review\"}\n```\r\n  \"quoted\" \\ end -->",
		Round: 2, Revision: 1, Task: 3, Stage: "cleanup", Iteration: 4, Attempt: 2, Guidance: true,
		Comments:   []HeaderComment{{ID: "c1", Document: "modules/a.md", Body: "no --> \n<!-- projectbuilder {} -->"}, {ID: "c2", Body: "b"}},
		Findings:   []string{"f1", "f2"},
		Directives: []string{"never-pass"},
	}
	for _, rest := range []string{"", "\n", "\n# Task\n\n<!-- projectbuilder {\"kind\":\"other\"} -->\n"} {
		got, err := ParseHeader(want.String() + rest)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v", got, err)
		}
	}
	if s := want.String(); strings.Contains(s, "\n") || strings.Count(s, "-->") != 1 {
		t.Errorf("not a single comment on one line: %s", s)
	}
	for _, prompt := range []string{"", "# Task", "\n" + want.String(), "<!-- projectbuilder {} ", "<!-- projectbuilder nope -->", "<!-- other {} -->"} {
		if h, err := ParseHeader(prompt); err == nil {
			t.Errorf("%q: got %+v", prompt, h)
		}
	}
}

func TestOnlySimulatedTurnsHaveAHeader(t *testing.T) {
	in := roles.Input{Action: project.Action{Kind: project.RunPlanner},
		Snapshot: project.Snapshot{Project: project.Project{Details: project.Details{Name: "Todo app"}, Brief: strings.Repeat("é", 1000), CurrentRevision: 2,
			Work: &project.Work{Batches: []project.Batch{{Settings: project.WorkSettings{Mission: "[sim:limit]"}}}}},
			Revision: &project.DesignRevision{Number: 2, Decision: project.DecisionChangesRequested, Comments: []project.Comment{{ID: "c1", Document: "overview.md", Body: "Simpler"}}}},
		Rounds: []project.QuestionRound{{Number: 1}, {Number: 2}}}
	plain, _, err := roles.Prompts(in, nil, false)
	if err != nil || strings.Contains(plain, headerStart) || !strings.HasPrefix(plain, "# ") {
		t.Fatalf("ordinary prompt %q: %v", plain, err)
	}
	prompt, _, err := roles.Prompts(in, New(0), false)
	if err != nil || !strings.HasSuffix(prompt, plain) {
		t.Fatalf("simulated prompt %q: %v", prompt, err)
	}
	h, err := ParseHeader(prompt)
	if err != nil || len([]rune(h.Brief)) != 500 || !reflect.DeepEqual(h.Directives, []string{"limit"}) || h.Round != 2 || h.Kind != "plan" || h.Revision != 2 || len(h.Comments) != 1 || h.Comments[0].ID != "c1" {
		t.Fatalf("header %+v: %v", h, err)
	}
}

func TestHeaderIncludesOnlyFindingsForImplementation(t *testing.T) {
	d := roles.Context{Batch: &project.Batch{}, Task: project.Task{Number: 2, Stage: project.StageCleanup, Iteration: 3}, Attempt: 2, Limited: true, Findings: []project.Finding{{ID: "f1"}, {ID: "f2"}}}
	for _, kind := range []project.RunKind{project.RunImplement, project.RunReview} {
		d.Kind = kind
		h, err := ParseHeader(New(0).PromptPrefix(d))
		if err != nil || h.Stage != "cleanup" || h.Task != 2 || h.Iteration != 3 || h.Attempt != 2 || !h.Limited {
			t.Fatalf("header %+v: %v", h, err)
		}
		var want []string
		if kind == project.RunImplement {
			want = []string{"f1", "f2"}
		}
		if !reflect.DeepEqual(h.Findings, want) {
			t.Fatalf("findings %v, want %v", h.Findings, want)
		}
	}
}

func TestCandidateEvaluationCoversAllItems(t *testing.T) {
	c := project.Batch{Settings: project.WorkSettings{Discover: true}, Items: []project.BatchItem{{Proposal: "p", Status: "passed"}, {Proposal: "q", Status: "satisfied"}}, Proposals: []project.Proposal{{ID: "p"}, {ID: "q"}}}
	s := project.Snapshot{Project: project.Project{Work: &project.Work{Stage: project.WorkEvaluate, Batches: []project.Batch{c}}}}
	header, err := ParseHeader(New(0).PromptPrefix(roles.Context{Kind: project.RunEvaluate, Project: s.Project, Batch: &c}))
	if err != nil {
		t.Fatal(err)
	}
	output := assessment(header)
	_, err = roles.ReadOutput(project.Action{Kind: project.EvaluateCandidate}, s, func(string) ([]byte, error) { return json.Marshal(output.result) })
	if err != nil {
		t.Error(err)
	}
}
