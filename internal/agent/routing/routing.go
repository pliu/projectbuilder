// Package routing resolves project roles into the agents used for a turn.
package routing

import (
	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/agent/codex"
	"github.com/pliu/projectbuilder/internal/project"
)

// Reviews also determines the stable order of reports and findings.
type Reviews struct {
	TaskReviewer     string
	BuildReviewers   []string
	BuildImplementer string
}

func Real() Reviews {
	return Reviews{TaskReviewer: claude.Name, BuildReviewers: []string{claude.Name, codex.Name, agy.Name}, BuildImplementer: codex.Name}
}

// Resolve keeps simulated review and implementation choices independent.
func Resolve(registry *agent.Registry, selected project.Agents) Reviews {
	roles := Real()
	if registry != nil && registry.TestOnly(selected.Reviewer) {
		roles.TaskReviewer = selected.Reviewer
		roles.BuildReviewers = []string{selected.Reviewer}
	}
	if registry != nil && registry.TestOnly(selected.Implementer) {
		roles.BuildImplementer = selected.Implementer
	}
	return roles
}

// Agent returns the configured choice except for roles with a fixed assignment.
func (r Reviews) Agent(run project.Run, build bool, peer string) string {
	switch {
	case peer != "":
		return peer
	case run.Kind == project.RunReview && build:
		return r.BuildReviewers[0]
	case run.Kind == project.RunReview:
		return r.TaskReviewer
	case run.Kind == project.RunImplement && build:
		return r.BuildImplementer
	default:
		return run.Agent
	}
}

func Effort(run project.Run, build bool) string {
	if (run.Role() == project.RoleImplementer && !build) || (run.Agent == claude.Name && run.Role() == project.RoleEvaluator) {
		return "high"
	}
	return "xhigh"
}
