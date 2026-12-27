package routing

import (
	"slices"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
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
