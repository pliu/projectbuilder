package simulated

import (
	"encoding/json"
	"testing"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

func TestAuditMultipleCriteria(t *testing.T) {
	c := project.Cycle{Selected: "p", Proposals: []project.Proposal{{ID: "p", Criteria: []string{"Save once", "Preserve validation"}}}}
	s := project.Snapshot{Project: project.Project{Improvement: &project.Improvement{Stage: "evaluate", Cycles: []project.Cycle{c}}}}
	header, err := ParseHeader(New(0).PromptPrefix(roles.Context{Kind: project.RunEvaluate, Project: s.Project}))
	if err != nil {
		t.Fatal(err)
	}
	output := assessment(header)
	_, err = roles.ReadOutput(project.Action{Kind: project.EvaluateCandidate}, s, func(string) ([]byte, error) { return json.Marshal(output.result) })
	if err != nil {
		t.Error(err)
	}
}
