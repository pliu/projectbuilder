package main

import (
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/config"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

func TestEnabledAgents(t *testing.T) {
	defaults := project.Agents{Planner: "claude", Implementer: "claude", Reviewer: "codex"}
	for _, enabled := range []bool{false, true} {
		registry, err := newRegistry(config.Config{EnableSimulatedAgent: enabled}, defaults)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range append(routing.RealBuildReviewers(), simulated.Name) {
			ag, ok := registry.Get(name)
			if ok != (name != simulated.Name || enabled) {
				t.Fatalf("enabled=%v, registered %q=%v", enabled, name, ok)
			}
			_, prefix := ag.(roles.Prefixer)
			if prefix != (name == simulated.Name && enabled) || registry.TestOnly(name) != prefix {
				t.Fatalf("unexpected capabilities for %q", name)
			}
		}
	}
	defaults.Planner = simulated.Name
	if _, err := newRegistry(config.Config{AllowSimulatedDelivery: true}, defaults); err == nil || !strings.Contains(err.Error(), "ENABLE_SIMULATED_AGENT") {
		t.Fatalf("disabled simulator accepted as default: %v", err)
	}
	if _, err := newRegistry(config.Config{EnableSimulatedAgent: true}, defaults); err != nil {
		t.Fatal(err)
	}
}
