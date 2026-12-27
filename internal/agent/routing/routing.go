// Package routing holds the policy on agents that goes beyond a project's
// choice for each role.
package routing

import (
	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/agent/codex"
	"github.com/pliu/projectbuilder/internal/project"
)

// RealBuildReviewers lists the agents that check a whole build together, in the
// order of their reports and findings.
func RealBuildReviewers() []string {
	return []string{claude.Name, codex.Name, agy.Name}
}

// BuildReviewers returns who checks the builds of a project with this reviewer.
// A simulated reviewer also stands in for the real ones.
func BuildReviewers(registry *agent.Registry, reviewer string) []string {
	if registry != nil && registry.TestOnly(reviewer) {
		return []string{reviewer}
	}
	return RealBuildReviewers()
}

// Effort returns the reasoning effort for a kind of turn. Later work depends on
// the design and its tasks, so they get the most. Agy's model sets its own.
func Effort(kind project.RunKind) string {
	if kind == project.RunPlan || kind == project.RunBreakdown {
		return "xhigh"
	}
	return "high"
}
