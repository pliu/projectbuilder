package routing

import (
	"slices"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestBuildReviewers(t *testing.T) {
	registry, err := agent.NewRegistry(nil, simulated.New(0))
	if err != nil {
		t.Fatal(err)
	}
	for reviewer, want := range map[string][]string{
		"codex":     {"claude", "codex", "agy"},
		"agy":       {"claude", "codex", "agy"},
		"simulated": {"simulated"},
	} {
		if got := BuildReviewers(registry, reviewer); !slices.Equal(got, want) {
			t.Errorf("reviewer %s: build reviewers %v, want %v", reviewer, got, want)
		}
	}
}

func TestEffort(t *testing.T) {
	for kind, want := range map[project.RunKind]string{
		project.RunInspect: "xhigh", project.RunPlan: "xhigh", project.RunBreakdown: "xhigh",
		project.RunScope: "high", project.RunImplement: "high", project.RunReview: "high",
		project.RunFeedback: "high", project.RunEvaluate: "high", project.RunProduct: "high",
	} {
		if got := Effort(kind); got != want {
			t.Errorf("%s: effort %q, want %q", kind, got, want)
		}
	}
}
