package routing

import (
	"slices"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestReviewAssignments(t *testing.T) {
	registry, err := agent.NewRegistry(nil, simulated.New(0))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		reviewer, implementer, task, fix string
		reviewers                        []string
	}{
		{"codex", "claude", "claude", "codex", []string{"claude", "codex", "agy"}},
		{"simulated", "claude", "simulated", "codex", []string{"simulated"}},
		{"agy", "simulated", "claude", "simulated", []string{"claude", "codex", "agy"}},
		{"simulated", "simulated", "simulated", "simulated", []string{"simulated"}},
	} {
		r := Resolve(registry, project.Agents{Reviewer: tc.reviewer, Implementer: tc.implementer})
		if !slices.Equal(r.BuildReviewers, tc.reviewers) || r.Agent(project.Run{Kind: project.RunReview}, false, "") != tc.task || r.Agent(project.Run{Kind: project.RunImplement}, true, "") != tc.fix {
			t.Errorf("routing for %+v: %+v", tc, r)
		}
	}
}
