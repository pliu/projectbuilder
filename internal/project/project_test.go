package project

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Todo app": "todo-app", "  A -- b!! ": "a-b", "Café 2": "caf-2", "日本語": "project", "": "project",
		"../../etc": "etc", strings.Repeat("a", 39) + " b": strings.Repeat("a", 39), strings.Repeat("x", 99): strings.Repeat("x", 40),
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewProject(t *testing.T) {
	d := Draft{
		Details: Details{Name: " Todo app ", Notes: "n"}, Brief: "b", Source: SourceGit, RepoURL: " https://x/y ",
		BaseBranch: "dev", Agents: Agents{"a", "b", "c"},
	}
	dirs := map[string]bool{}
	for range 100 {
		p, ev, err := New(d, "me", t0)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^todo-app-[0-9a-f]{8}$`).MatchString(p.DirName) || p.WorkBranch != "projectbuilder/"+p.DirName {
			t.Fatalf("dir %q, branch %q", p.DirName, p.WorkBranch)
		}
		if p.Name != "Todo app" || p.RepoURL != "https://x/y" || p.Phase != PhaseSetup || p.State != StateActive ||
			p.CreatedBy != "me" || ev.Actor != "me" || ev.ProjectID != p.ID || p.DocsDir() != "docs/architecture/todo-app" {
			t.Fatalf("%+v %+v", p, ev)
		}
		dirs[p.DirName] = true
	}
	if len(dirs) != 100 {
		t.Errorf("only %d different folders", len(dirs))
	}
	d.Source, d.RepoURL = SourceNew, "ignored"
	if p, _, _ := New(d, "me", t0); p.WorkBranch != "main" || p.RepoURL != "" || p.BaseBranch != "" {
		t.Errorf("new project: %+v", p)
	}
}

func TestDraftValidation(t *testing.T) {
	invalid(t, Draft{}.Validate(), "name", "brief", "source.kind", "agents.planner", "agents.implementer", "agents.reviewer")
	invalid(t, Draft{Details: Details{Name: "n"}, Brief: "b", Source: SourceGit, Agents: Agents{"a", "a", "a"}}.Validate(), "source.url")
}

func TestDelivery(t *testing.T) {
	real, sim := Agents{"claude", "claude", "codex"}, SimulatedAgent
	for _, tc := range []struct {
		name string
		d    Draft
		want DeliveryKind
	}{
		{"new", Draft{Source: SourceNew, Agents: real}, DeliveryNone},
		{"other git", Draft{Source: SourceGit, Agents: real}, DeliveryLocalBranch},
		{"github", Draft{Source: SourceGit, GitHub: true, Agents: real}, DeliveryPullRequest},
		{"simulated planner", Draft{Source: SourceGit, GitHub: true, Agents: Agents{sim, "a", "a"}}, DeliveryDryRun},
		{"simulated implementer", Draft{Source: SourceGit, GitHub: true, Agents: Agents{"a", sim, "a"}}, DeliveryDryRun},
		{"simulated reviewer", Draft{Source: SourceGit, GitHub: true, Agents: Agents{"a", "a", sim}}, DeliveryDryRun},
		{"allowed", Draft{Source: SourceGit, GitHub: true, Agents: Agents{sim, sim, sim}, DeliverSimulated: true}, DeliveryPullRequest},
	} {
		if got := tc.d.Delivery(); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestUsageReport(t *testing.T) {
	run := func(k RunKind, st Stage, task, agent string, status RunStatus, d time.Duration, cost float64, src CostSource) Run {
		r := Run{Kind: k, Stage: st, TaskID: task, Agent: agent, Status: status, StartedAt: t0}
		if d > 0 {
			r.Duration = &d
		}
		r.CostSource = src
		if src != CostUnknown {
			r.CostUSD = &cost
		}
		return r
	}
	never := run(RunReview, StageCorrectness, "1", "codex", RunInterrupted, time.Second, 9, CostReported)
	never.StartedAt = time.Time{}
	rep := NewUsageReport([]Run{
		run(RunPlan, "", "", "claude", RunSucceeded, time.Minute, 1, CostReported),
		run(RunImplement, StageCorrectness, "1", "claude", RunFailed, time.Minute, 0.5, CostReported),
		run(RunReview, StageCorrectness, "1", "codex", RunInterrupted, 0, 0, CostUnknown),
		run(RunReview, StageCleanup, "1", "codex", RunSucceeded, time.Minute, 0, CostCalculated),
		run(RunReview, StageCleanup, "1", "codex", RunRunning, time.Minute, 9, CostReported),
		never,
	})
	if want := (UsageTotals{Turns: 4, Duration: 3 * time.Minute, CostUSD: 1.5, UnknownDuration: 1, UnknownCost: 1, Estimated: true}); rep.Total != want {
		t.Errorf("total %+v, want %+v", rep.Total, want)
	}
	if rep.ByRole[RoleCleanupReviewer].Turns != 1 || rep.ByRole[RoleReviewer].UnknownCost != 1 || rep.ByRole[RolePlanner].CostUSD != 1 ||
		rep.ByAgent["codex"].Turns != 2 || rep.ByTask["1"].Turns != 3 || len(rep.ByTask) != 1 {
		t.Errorf("breakdown %+v", rep)
	}
	var u UsageTotals
	u.Add(run(RunPlan, "", "", SimulatedAgent, RunSucceeded, 1, 1, CostSimulated))
	if !u.Simulated || u.Estimated {
		t.Error("simulated cost is not marked")
	}
}

func TestAgentsFor(t *testing.T) {
	a := Agents{"p", "i", "r"}
	for role, want := range map[Role]string{RolePlanner: "p", RoleImplementer: "i", RoleReviewer: "r", RoleCleanupReviewer: "r"} {
		if got := a.For(role); got != want {
			t.Errorf("%s: %s", role, got)
		}
	}
}
