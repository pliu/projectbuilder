package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

func (b *bench) improve(id string, op project.ImprovementOperation) project.Snapshot {
	s := b.snapshot(id)
	r := project.Improve{Version: s.Project.Version, Operation: op}
	if op == project.SelectBatch {
		r.Items = []project.Selection{{Proposal: s.Project.Improvement.Current().Proposals[0].ID}}
	}
	b.command(id, r)
	result := b.settle(id)
	if result.Project.State == project.StateFailed {
		b.Fatal(result.Project.Error)
	}
	return result
}

// Each assessment, including reassessment after a decision, has two inspections
// before the owner selects work and a build number is assigned.
func (b *bench) checkInspections(id string, count int) {
	b.Helper()
	var batches []int
	for _, r := range b.runs(id) {
		if r.Batch == 0 || r.Build != 0 {
			continue
		}
		if r.Kind != project.RunInspect || r.Status != project.RunSucceeded || r.Batch != len(batches)/2+1 {
			b.Fatalf("unexpected assessment turn: %+v", r)
		}
		batches = append(batches, r.Batch)
	}
	if len(batches) != 2*count {
		b.Fatalf("expected two inspections for each of %d batches, got batches %v", count, batches)
	}
}

func TestAssistedImprovement(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "Todo [sim:one-task]")
	dir := b.savedDir(id)
	b.command(id, project.Improve{Operation: "start", Version: s.Project.Version, Settings: project.ImprovementSettings{Mission: "Simplify [sim:one-task]", Scope: "User journeys"}})
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	b.stopAndRestart()
	design := b.improve(id, "select")
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	accepted := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	if accepted.Project.Improvement.Stage != "select" || runGit(t, dir, "rev-parse", "HEAD") == s.Build().EndSHA {
		t.Fatal("expected promotion then reassessment")
	}
	b.checkInspections(id, 2)
	if accepted.Accepted().Number != 2 || b.git(id, "rev-parse", "HEAD") != accepted.Build().EndSHA {
		t.Fatal("promotion failed")
	}
}

func TestImprovementPublication(t *testing.T) {
	b := newBench(t)
	remoteDir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	id, s := b.build(d, "Todo [sim:one-task]")
	head := func() string { return runGit(t, remoteDir, "rev-parse", s.Project.WorkBranch) }
	original := head()
	session := project.Improve{Operation: project.StartImprovement, Version: s.Project.Version, Settings: project.ImprovementSettings{
		Mission: "Improve input [sim:one-task]", Scope: "Input only",
		Delegated: true, Check: "test -f simulated/task-1.md",
	}}
	b.command(id, session)
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	b.improve(id, "select")
	b.improve(id, "accept")
	done := b.improve(id, "discard")
	if head() != original || len(b.hosting.open) != 1 || done.Accepted().Number != 2 {
		t.Fatal("unexpected publication or failed candidate")
	}
	session.Settings.Mission = "New check [sim:one-task]"
	session.Settings.Check = "test ! -f simulated/task-3.md"
	session.Version = done.Project.Version
	b.command(id, session)
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	failed := b.improve(id, "select")
	c := failed.Project.Improvement.Current()
	if c.Repairs != 3 || c.Verdict != "fail" {
		t.Fatal("expected three repair attempts and a veto")
	}
	b.improve(id, "reject")
	b.improve(id, "discard")
	if c.Before.Exit != 0 || c.After.Exit != 1 || head() != original {
		t.Fatalf("failed check: %+v", c)
	}
	b.stopAndRestart()
	addFile(t, d, "upstream.txt", "hello")
	synced := b.improve(id, "sync").Accepted()
	if synced.Number != 2 || synced.EndSHA == done.Build().EndSHA {
		t.Fatalf("synced %+v", synced)
	}
	published := b.improve(id, "publish")
	if len(b.hosting.open) != 1 || head() != synced.EndSHA || len(published.Project.Improvement.Unpublished) != 0 || b.hosting.open[0].PreviousBody != s.Project.PRBody {
		t.Fatal("did not publish just the accepted commit")
	}

	b.stopAndRestart()
	published = b.snapshot(id)
	if published.Accepted().PRURL == "" || published.Build().PRURL != "" {
		t.Fatal("publication was not saved on the accepted build")
	}
	// The latest attempt was rejected. Continuation must use the published
	// commit while still counting the rejected build in the history.
	b.command(id, project.Continue{Brief: "More changes"})
	next := b.untilDesign(id)
	if next.Project.BaseSHA != synced.EndSHA || next.BuildNumber() != 4 || next.LastPublication().Number != 2 || next.Previous().PRURL != "" {
		t.Fatal("continued the wrong build")
	}
}

func TestAssessmentStopsBeforeBuilding(t *testing.T) {
	b := newBench(t)
	id, baseline := b.build(scratch, "Todo [sim:one-task]")
	settings := project.ImprovementSettings{Scope: "Input"}
	start := func(mission string) project.Snapshot {
		t.Helper()
		settings.Mission = mission
		b.command(id, project.Improve{Operation: project.StartImprovement, Version: b.snapshot(id).Project.Version, Settings: settings})
		return b.settle(id)
	}
	s := start("Inspect [sim:no-op]")
	i := s.Project.Improvement
	if s.Project.State != project.StateFinished || i.Current().Reason != "No useful change remains." || len(i.Current().Items) != 0 || s.BuildNumber() != 1 || b.git(id, "rev-parse", "HEAD") != baseline.Build().EndSHA {
		t.Fatalf("unexpected stop: %+v", i)
	}
	if !slices.Contains(start("Simplify").AllowedImprovements(), project.SelectBatch) {
		t.Fatal("unattempted proposal suppressed in a new session")
	}
}

func TestBaselineChecksAcrossPlanningTurns(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Simplify", Scope: "Input", Delegated: true, Check: "git rev-parse HEAD"}
	stages := []string{"inspect", "plan", "scope", "breakdown"}
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		result, err := run(ctx, turn)
		if n := slices.Index(stages, h.Kind); err != nil || n < 0 || n == len(stages)-1 {
			return result, err
		}
		// Simulate each role adding one new observation to its usual output.
		path := filepath.Join(turn.OutputDir, "result.json")
		data, err := os.ReadFile(path)
		if err != nil {
			return result, err
		}
		var output map[string]any
		if err := json.Unmarshal(data, &output); err != nil {
			return result, err
		}
		output["checks"] = []project.BaselineCheck{{Command: "check-" + h.Kind, Toolchain: "simulated", Status: "pass", Detail: "ok"}}
		data, err = json.Marshal(output)
		if err != nil {
			return result, err
		}
		return result, os.WriteFile(path, data, 0600)
	}
	b.start()
	id := b.createFrom(d, "")
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	s := b.improve(id, "select")
	if len(s.Project.Improvement.Current().Checks) != len(stages)-1 {
		t.Fatal("missing baseline checks")
	}
	var seen []string
	for _, run := range b.runs(id) {
		data, err := b.workspace.RunDir(s.Project, run.ID).Prompt()
		if err != nil {
			t.Fatal(err)
		}
		n := slices.Index(stages, string(run.Kind))
		if n >= 0 {
			seen = append(seen, string(run.Kind))
		}
		for j, stage := range stages[:len(stages)-1] {
			want := 0
			if j < n {
				want = 1
			}
			if count := strings.Count(string(data), "check-"+stage); count != want {
				t.Errorf("%s received %d copies of %s evidence", run.Kind, count, stage)
			}
		}
	}
	if !slices.Equal(slices.Compact(seen), stages) {
		t.Fatalf("planning stages: %v", seen)
	}
}

// A usage limit on the second inspection must not repeat the first one.
func TestInspectionsByBothAgents(t *testing.T) {
	b, programs := reviewBench(t)
	b.engine.LimitCooldown = time.Millisecond
	for name, program := range programs {
		program.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
			if h.Kind != "inspect" {
				return run(ctx, turn)
			}
			if turn.Effort != "xhigh" {
				t.Errorf("%s inspects with %s effort", name, turn.Effort)
			}
			if name == "claude" {
				if h.FirstReport != 0 || turn.SessionID != "" {
					t.Error("the first inspection isn't independent")
				}
				return run(ctx, turn)
			}
			if h.FirstReport != 2 {
				t.Errorf("%s got %d proposals to merge", name, h.FirstReport)
			}
			if turn.SessionID == "" {
				return &agent.Result{SessionID: "merge", ResumeState: "usage"}, &agent.LimitError{Agent: name}
			}
			if turn.SessionID != "merge" || turn.ResumeState != "usage" {
				t.Errorf("%s did not resume its inspection", name)
			}
			return run(ctx, turn)
		}
	}
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Simplify [sim:backlog]", Scope: "Input"}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	var turns []string
	for _, r := range b.runs(id) {
		turns = append(turns, r.Agent+" "+string(r.Status))
	}
	if want := []string{"claude succeeded", "codex limited", "codex succeeded"}; !slices.Equal(turns, want) {
		t.Fatalf("turns %v, want %v", turns, want)
	}
	proposals := s.Project.Improvement.Current().Proposals
	if len(proposals) != 2 || !slices.Equal(proposals[0].SuggestedBy, []string{"claude", "codex"}) || !slices.Equal(proposals[1].SuggestedBy, []string{"claude"}) {
		t.Fatalf("wrong origins: %+v", proposals)
	}
}

func TestImproveImportedRepository(t *testing.T) {
	b := newBench(t)
	origin, d := remote(t)
	const decision = "docs/architecture/todo-app/adr/storage.md"
	addFile(t, d, decision, "Keep existing storage")
	d.Delivery = project.DeliveryPullRequest
	d.Improvement = &project.ImprovementSettings{Delegated: true, Mission: "Improve usability [sim:backlog] [sim:one-task]", Scope: "Input only", Check: "git rev-parse HEAD"}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	base := runGit(t, origin, "rev-parse", "trunk")
	if !s.Project.ImportOnly() || s.Accepted().EndSHA != base || s.Accepted().Number != 0 || s.Project.Improvement.Stage != "select" || len(s.Tasks) != 0 || s.Revision != nil {
		t.Fatalf("not an imported baseline: %+v", s)
	}
	if runs := b.runs(id); len(runs) != 2 || runs[0].Kind != project.RunInspect || runs[1].Kind != project.RunInspect {
		t.Fatal("unexpected assessment", runs)
	}
	if proposals := s.Project.Improvement.Current().Proposals; len(proposals) != 2 || proposals[0].Priority != "high" || proposals[1].Priority != "medium" || proposals[0].Rationale == "" || proposals[1].Rationale == "" {
		t.Fatal("missing ranked proposals or reasons", proposals)
	}
	b.stopAndRestart()
	design := b.improve(id, "select")
	if design.Project.Phase != project.PhaseImplementation || design.Project.Brief == "" || len(design.PreviousBuilds) != 0 || design.Project.Improvement.Current().Build != 1 || design.Project.BaseSHA != base {
		t.Fatal("first proposal is not build one", design)
	}

	first := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if first.Project.Improvement.Stage != "decision" || first.Tasks[0].Number != 1 || len(b.hosting.open) != 0 {
		t.Fatal("expected a decision before delivery")
	}
	second := b.improve(id, "reject")
	if second.Accepted().EndSHA != base || second.Project.Improvement.Current().Base != base || b.git(id, "rev-parse", "HEAD") != base {
		t.Fatal("rejected code became baseline")
	}
	b.stopAndRestart()
	b.checkInspections(id, 2)
	next := b.improve(id, "select")
	if next.Project.BaseSHA != base || next.BuildNumber() != 2 || next.Project.CurrentRevision != 2 {
		t.Fatal("second attempt lost numbering or baseline")
	}

	b.expect(id, project.PhaseImplementation, project.StateWaiting)
	accepted := b.improve(id, "accept")
	b.checkInspections(id, 3)
	if accepted.Accepted().Number != 2 || len(b.hosting.open) != 0 || branches(t, origin) != "trunk Add a file" {
		t.Fatal("unexpected delivery")
	}
	if got := b.git(id, "show", "HEAD:"+decision); got != "Keep existing storage" {
		t.Fatalf("lost imported decision: %q", got)
	}
	b.improve(id, "discard")
	published := b.improve(id, "publish")
	if len(b.hosting.open) != 1 || runGit(t, origin, "rev-parse", published.Project.WorkBranch) != accepted.Build().EndSHA || runGit(t, origin, "rev-parse", "trunk") != base {
		t.Fatal("wrong publication")
	}
}

func TestImportedAssessmentWithoutChanges(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Inspect [sim:no-op]", Scope: "Input"}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateFinished)
	if s.Accepted().Number != 0 || s.Accepted().EndSHA == "" || len(s.Tasks) > 0 || s.Revision != nil || s.Project.FinishedAt.IsZero() {
		t.Fatal("assessment created a build", s)
	}
	b.stopAndRestart()
	b.command(id, project.Continue{Brief: "Manual first build"})
	first := b.untilDesign(id)
	if first.Project.BaseSHA != s.Accepted().EndSHA || first.Project.Brief != "Manual first build" || first.BuildNumber() != 1 || first.Project.CurrentRevision != 1 {
		t.Fatal("lost imported baseline", first)
	}
}

func TestPromotionRecovery(t *testing.T) {
	for _, moved := range []bool{false, true} {
		name := "baseline"
		if moved {
			name = "already promoted"
		}
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			_, d := remote(t)
			d.Improvement = &project.ImprovementSettings{Mission: "Polish", Scope: "Input", Delegated: true}
			b.start()
			id := b.createFrom(d, "")
			b.expect(id, project.PhaseCompleted, project.StateWaiting)
			dir := b.savedDir(id)
			b.improve(id, "select")
			s := b.expect(id, project.PhaseImplementation, project.StateWaiting)
			note := filepath.Join(dir, "owner-note")
			if err := os.WriteFile(note, []byte("local work"), 0600); err != nil {
				t.Fatal(err)
			}
			b.command(id, project.Improve{Operation: "accept", Version: s.Project.Version})
			failed := b.expect(id, project.PhaseImplementation, project.StateFailed)
			if !slices.Contains(project.AllowedActions(failed), project.ActionRetry) ||
				!slices.Contains(failed.AllowedImprovements(), project.DiscardImprovement) {
				t.Fatal("failed promotion must offer retry and discard")
			}
			b.stopAndRestart()
			svc := b.control()
			p := failed.Project
			c := p.Improvement.Current()
			if moved {
				if err := os.Remove(note); err != nil {
					t.Fatal(err)
				}
				if err := gitops.Promote(t.Context(), dir, b.savedDir(id), p.WorkBranch, c.Base, c.Candidate, p.DocsDir()); err != nil {
					t.Fatal(err)
				}
			}
			err := svc.Do(t.Context(), id, project.Improve{Operation: project.DiscardImprovement, Version: p.Version})
			if moved {
				if !errors.Is(err, project.ErrConflict) {
					t.Fatalf("discard after promotion: %v", err)
				}
				b.command(id, project.Retry{})
				if got := b.expect(id, project.PhaseCompleted, project.StateWaiting).Accepted(); got.EndSHA != c.Candidate {
					t.Fatal("lost promotion")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if got := b.snapshot(id).Accepted(); got.EndSHA != c.Base {
					t.Fatal("lost baseline")
				}
				if data, err := os.ReadFile(note); err != nil || string(data) != "local work" {
					t.Fatal("lost owner changes")
				}
			}
		})
	}
}

func TestLatePlannerCannotResumeInManualBuild(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Polish", Scope: "Input"}
	started, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "plan" && first.CompareAndSwap(false, true) {
			close(started)
			<-ctx.Done()
			<-release
			return &agent.Result{SessionID: "discarded", Model: "late-planner"}, ctx.Err()
		}
		if turn.SessionID == "discarded" {
			t.Error("resumed discarded planner")
		}
		return run(ctx, turn)
	}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	b.command(id, project.Improve{Operation: "select", Version: s.Project.Version, Items: []project.Selection{{Proposal: s.Project.Improvement.Current().Proposals[0].ID}}})
	b.eventually("candidate planner", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	b.command(id, project.Improve{Operation: "discard", Version: b.snapshot(id).Project.Version})
	b.command(id, project.Continue{Brief: "Manual build"})
	close(release)
	b.untilDesign(id)
	for _, r := range b.runs(id) {
		if r.Model == "late-planner" && r.Build == 1 && r.Status == project.RunInterrupted {
			return
		}
	}
	t.Fatal("lost usage of the interrupted planner")
}

func TestDesignOnlyCandidateCannotPass(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		result, err := run(ctx, turn)
		if err == nil && h.Kind == "implement" {
			err = os.Remove(filepath.Join(turn.WorkDir, "simulated", fmt.Sprintf("task-%d.md", h.Task)))
		}
		return result, err
	}
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Polish", Scope: "Input", Delegated: true, Check: "true"}
	b.start()
	id := b.createFrom(d, "")
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	s := b.improve(id, "select")
	c := s.Project.Improvement.Batches[0]
	if c.Decision != project.BatchNoChange || s.Accepted().Number != 0 || c.Items[0].Status != "satisfied" {
		t.Fatalf("design-only result: %+v", c)
	}
	var evaluations int
	for _, r := range b.runs(id) {
		if r.Kind == project.RunEvaluate || r.Kind == project.RunProduct {
			evaluations++
		}
	}
	if evaluations != 0 {
		t.Fatalf("expected no evaluation without product changes, got %d", evaluations)
	}
	svc := control.New(control.Deps{Store: b.store, Workspace: b.workspace, Agents: b.engine.Agents})
	detail, err := svc.Project(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := svc.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Tasks) == 0 || detail.TasksTotal != 0 || summary[0].TasksTotal != 0 {
		t.Fatal("rejected attempt leaked into baseline progress")
	}
}

func TestBlockedBatchWaitsForOwner(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Improve input [sim:backlog] [sim:blocked]", Scope: "Input"}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	choices := s.Project.Improvement.Current().Proposals
	b.command(id, project.Improve{Version: s.Project.Version, Operation: project.SelectBatch, Items: []project.Selection{{Proposal: choices[1].ID}, {Proposal: choices[0].ID}}})
	design := b.untilDesign(id)
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	stuck := b.expect(id, project.PhaseImplementation, project.StateFailed)
	if c := stuck.Project.Improvement.Current(); c.Items[0].Status != "building" || c.Items[1].Status != "queued" || len(stuck.Tasks) < 2 || !strings.Contains(stuck.Project.Error, "blocked") {
		t.Fatalf("stuck batch: %+v", c)
	}
	b.stopAndRestart()
	b.command(id, project.Retry{Guidance: "Go on"})
	done := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	batch := done.Project.Improvement.Batches[0]
	if batch.Decision != "accepted" || batch.Items[0].Status != "passed" || batch.Items[1].Status != "passed" || len(done.BuildReviews) != 1 {
		t.Fatalf("resumed batch: %+v", batch)
	}
	if b.git(id, "ls-files", "simulated/task-1.md") == "" || b.git(id, "ls-files", "simulated/task-2.md") == "" {
		t.Fatal("wrong files after promotion")
	}
}

func TestManualSync(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Inspect [sim:no-op]", Scope: "Input"}
	b.start()
	id := b.createFrom(d, "")
	initial := b.expect(id, project.PhaseCompleted, project.StateFinished)
	addFile(t, d, "upstream.txt", "hello")
	synced := b.improve(id, project.SyncUpstream)
	if got := synced.Accepted().EndSHA; got == initial.Accepted().EndSHA || got != b.git(id, "rev-parse", "HEAD") {
		t.Fatal("wrong sync baseline", got)
	}
	b.stopAndRestart()
	b.command(id, project.Continue{Brief: "Add search"})
	if next := b.untilDesign(id); next.Project.BaseSHA != synced.Accepted().EndSHA {
		t.Fatal("lost synced baseline")
	}
}

func TestDelegatedBatchFeedback(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Review [sim:backlog]", Scope: "UI", Delegated: true}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	choices := s.Project.Improvement.Current().Proposals
	b.command(id, project.Improve{Version: s.Project.Version, Operation: project.SelectBatch, Items: []project.Selection{{Proposal: choices[0].ID}, {Proposal: choices[1].ID}}})
	first := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if len(first.BuildReviews) != 1 || len(first.Project.Improvement.Current().Evidence) != 2 {
		t.Fatal("expected one integrated evaluation with two items")
	}
	b.stopAndRestart()
	b.command(id, project.Improve{Version: first.Project.Version, Operation: project.RequestBatchChanges, Items: []project.Selection{{Proposal: choices[0].ID, Text: "Improve contrast"}}})
	second := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if second.Project.Improvement.Stage != project.ImprovementDecision || len(second.BuildReviews) != 2 || first.Project.Improvement.Current().Candidate == second.Project.Improvement.Current().Candidate {
		t.Fatal("did not re-evaluate revision")
	}
}

// The owner can edit the draft while the reviewer waits for its limit.
func TestLimitedScopeReviewStartsOver(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Improve input", Delegated: true}
	var outputs []string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "scope" {
			return run(ctx, turn)
		}
		outputs = append(outputs, turn.OutputDir)
		if turn.SessionID != "" || strings.HasSuffix(turn.Prompt, "Continue.") {
			t.Error("continued the review of an earlier draft")
		}
		if len(outputs) == 1 {
			if _, err := run(ctx, turn); err != nil {
				return nil, err
			}
			return &agent.Result{SessionID: "scope"}, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Millisecond)}
		}
		return run(ctx, turn)
	}
	b.start()
	id := b.createFrom(d, "")
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	b.improve(id, "select")
	if len(outputs) != 2 || outputs[0] == outputs[1] {
		t.Errorf("reviews wrote to %v", outputs)
	}
}

func TestReplacedDocuments(t *testing.T) {
	approved := func(n int, file string) project.DesignRevision {
		return project.DesignRevision{Number: n, Decision: project.DecisionApproved, Documents: []project.Document{{Path: file}}}
	}
	draft := approved(4, "draft.md")
	draft.Decision = project.DecisionChangesRequested
	a := action{snapshot: project.Snapshot{
		Project:        project.Project{AcceptedBuild: 2, CurrentRevision: 5},
		PreviousBuilds: []project.Build{{Number: 1, Revision: 1}, {Number: 2, Revision: 2}, {Number: 3, Revision: 3}},
	}, revisions: []project.DesignRevision{approved(1, "older.md"), approved(2, "accepted.md"), approved(3, "rejected.md"), draft, approved(5, "current.md")}}
	if got := a.replacedDocuments(); !slices.Equal(got, []string{"accepted.md", "current.md"}) {
		t.Error(got)
	}
}

func TestBatchDesignRevisionPreservesOriginalApproval(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Improve input", Delegated: true}
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		r, err := run(ctx, turn)
		if err == nil && h.Kind == "feedback" {
			err = os.WriteFile(filepath.Join(turn.OutputDir, "result.json"), []byte(`{"summary":"Requires a revised design","disposition":"replan","removed":[1]}`), 0600)
		}
		if h.Kind == "plan" && strings.Contains(turn.Prompt, "Change the flow") && (len(turn.ReadDirs) > 0 || strings.Contains(turn.Prompt, "Feedback on the last design")) {
			t.Errorf("the planner got the draft of the approved design: %v", turn.ReadDirs)
		}
		return r, err
	}
	b.start()
	id := b.createFrom(d, "")
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	first := b.improve(id, "select")
	rev := *first.Revision
	if err := os.WriteFile(filepath.Join(b.savedDir(id), "left.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b.command(id, project.Improve{Version: first.Project.Version, Operation: project.RequestBatchChanges, Text: "Change the flow and update the design"})
	second := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if second.Project.CurrentRevision != 2 || second.Project.Improvement.Stage != project.ImprovementDecision || len(second.BuildReviews) != 2 {
		t.Fatalf("expected reapproval and fresh review, got %v", second.Project)
	}
	if !second.Project.Improvement.Current().Items[0].Removed {
		t.Error("did not record the removed item")
	}
	if _, err := b.workspace.ReadDesign(first.Project, rev, "overview.md"); err != nil {
		t.Fatal("lost first approval", err)
	}
	if got := b.git(id, "merge-base", first.SavedCommit(), second.SavedCommit()); got != first.SavedCommit() {
		t.Fatal("revision discarded prior work")
	}
	if b.git(id, "ls-files", "left.txt") != "" {
		t.Error("committed what the owner left in the candidate")
	}
}

func TestManualSyncConflictPreservesAcceptedWork(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	id, s := b.build(d, "Tasks [sim:one-task]")
	addFile(t, d, "simulated/task-1.md", "Conflicting upstream addition")
	b.command(id, project.Improve{Version: s.Project.Version, Operation: project.SyncUpstream})
	failed := b.expect(id, project.PhaseCompleted, project.StateFailed)
	if failed.Project.Attempt != 1 || !strings.Contains(failed.Project.Error, "merge failed") || b.git(id, "rev-parse", "HEAD") != s.Accepted().EndSHA || b.git(id, "status", "--porcelain") != "" {
		t.Fatal("expected isolated conflict", failed.Project.Error)
	}
	b.improve(id, project.DiscardImprovement)
}
