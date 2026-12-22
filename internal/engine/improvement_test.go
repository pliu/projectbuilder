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
	"github.com/pliu/projectbuilder/internal/store"
)

func TestExtensionDuringRanking(t *testing.T) {
	b := newBench(t)
	id := b.create("Todo")
	ctx := t.Context()
	// Model a turn started before the extension, finishing after the old deadline.
	deadline := time.Now().Add(-time.Minute)
	p := b.snapshot(id).Project
	p.Phase = project.PhaseCompleted
	p.Improvement = &project.Improvement{
		Stage: project.ImprovementRank, Deadline: deadline,
		Cycles: []project.Cycle{{Session: project.NewID(), Number: 1, Settings: project.ImprovementSettings{Minutes: 30, MaxCycles: 1}}},
	}
	p.Version++
	if err := b.store.Commit(ctx, id, project.Change{Project: p, BaseVersion: p.Version - 1}); err != nil {
		t.Fatal(err)
	}
	s := b.snapshot(id)
	a := action{Engine: b.engine, Action: project.Next(s), snapshot: s}
	run := project.NewRun(s, a.Action, deadline.Add(-time.Minute))
	if err := b.store.CreateRun(ctx, run, runEvent(run)); err != nil {
		t.Fatal(err)
	}
	a.run = &run
	change, err := project.Apply(s, project.Command{Actor: "local", Now: run.CreatedAt,
		Request: project.Improve{Version: p.Version, Operation: project.ExtendDeadline, Minutes: 60}})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.Commit(ctx, id, change); err != nil {
		t.Fatal(err)
	}
	// A queued turn can retry. A completed turn should be saved without a retry.
	if err := a.save(ctx, project.ImprovementResult{Action: a.Kind, Limit: project.DeadlineReached}); !errors.Is(err, store.ErrStale) {
		t.Fatalf("queued turn at old deadline: %v", err)
	}
	run.StartedAt = run.CreatedAt
	if err := a.save(ctx, project.ImprovementResult{Action: a.Kind, Proposals: []project.Proposal{{Title: "Simplify"}}}); err != nil {
		t.Fatal(err)
	}
	i := b.snapshot(id).Project.Improvement
	if i.Stage != project.ImprovementSelect || !i.Deadline.Equal(deadline.Add(time.Hour)) || len(i.Current().Proposals) != 1 {
		t.Fatalf("lost ranking or extension: %+v", i)
	}
}

func (b *bench) improve(id string, op project.ImprovementOperation) project.Snapshot {
	s := b.snapshot(id)
	r := project.Improve{Version: s.Project.Version, Operation: op}
	if op == project.SelectProposal {
		r.Proposal = s.Project.Improvement.Current().Proposals[0].ID
	}
	b.command(id, r)
	result := b.settle(id)
	if result.Project.State == project.StateFailed {
		b.Fatal(result.Project.Error)
	}
	return result
}

func TestAssistedImprovement(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "Todo")
	dir := b.repo(id)
	b.command(id, project.Improve{Operation: "start", Version: s.Project.Version, Settings: project.ImprovementSettings{Mission: "Simplify", Scope: "User journeys", Strategy: "simplify", MaxCycles: 1, Minutes: 30}})
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	b.stopAndRestart()
	design := b.improve(id, "select")
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	candidate := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if candidate.Project.Improvement.Stage != "decision" || runGit(t, dir, "rev-parse", "HEAD") != s.Build().EndSHA {
		t.Fatal("baseline changed early")
	}
	b.stopAndRestart()
	accepted := b.improve(id, "accept")
	if accepted.Accepted().Number != 2 || b.git(id, "rev-parse", "HEAD") != accepted.Build().EndSHA {
		t.Fatal("promotion failed")
	}
}

func TestImprovementPublication(t *testing.T) {
	b := newBench(t)
	remoteDir, d := remote(t)
	d.GitHub = true
	id, s := b.build(d, "Todo")
	head := func() string { return runGit(t, remoteDir, "rev-parse", s.Project.WorkBranch) }
	original := head()
	session := project.Improve{Operation: project.StartImprovement, Version: s.Project.Version, Settings: project.ImprovementSettings{
		Mission: "Improve input", Scope: "Input only", Strategy: "polish",
		Automatic: true, MaxCycles: 1, Minutes: 30, Check: "test -f simulated/task-3.md",
	}}
	b.command(id, session)
	done := b.expect(id, project.PhaseCompleted, project.StateFinished)
	if head() != original || len(b.hosting.open) != 1 || done.Accepted().Number != 2 {
		t.Fatal("unexpected publication or failed candidate")
	}
	session.Settings.Mission = "New check"
	session.Settings.Check = "test ! -f simulated/task-7.md"
	session.Version = done.Project.Version
	b.command(id, session)
	rejected := b.expect(id, project.PhaseCompleted, project.StateFinished)
	c := rejected.Project.Improvement.Current()
	if c.Decision != "rejected" || c.Before.Exit != 0 || c.After.Exit != 1 || head() != original {
		t.Fatalf("failed check: %+v", c)
	}
	b.stopAndRestart()
	published := b.improve(id, "publish")
	if len(b.hosting.open) != 1 || head() != done.Build().EndSHA || len(published.Project.Improvement.Unpublished) != 0 || b.hosting.open[0].PreviousBody != s.Project.PRBody {
		t.Fatal("did not publish just the accepted commit")
	}

	b.stopAndRestart()
	published = b.snapshot(id)
	if published.Accepted().PRURL == "" || published.Build().PRURL != "" {
		t.Fatal("publication was not saved on the accepted build")
	}
	// The latest attempt was rejected. Continuation must use the published
	// commit while still counting the rejected build in the history.
	b.command(id, project.Continue{Revision: published.Project.CurrentRevision, Brief: "More changes"})
	next := b.untilDesign(id)
	if next.Project.BaseSHA != done.Build().EndSHA || next.BuildNumber() != 4 || next.LastPublication().Number != 2 || next.Previous().PRURL != "" {
		t.Fatal("continued the wrong build")
	}
}

func TestAssessmentStopsBeforeBuilding(t *testing.T) {
	b := newBench(t)
	id, baseline := b.build(scratch, "Todo")
	settings := project.ImprovementSettings{Scope: "Input", Strategy: "balanced", MaxCycles: 2, Minutes: 30}
	start := func(mission string) project.Snapshot {
		t.Helper()
		settings.Mission = mission
		b.command(id, project.Improve{Operation: project.StartImprovement, Version: b.snapshot(id).Project.Version, Settings: settings})
		return b.settle(id)
	}
	s := start("Inspect [sim:no-op]")
	i := s.Project.Improvement
	if s.Project.State != project.StateFinished || i.StopReason != "No useful change remains." || i.Current().Selected != "" || s.BuildNumber() != 1 || b.git(id, "rev-parse", "HEAD") != baseline.Build().EndSHA {
		t.Fatalf("unexpected stop: %+v", i)
	}
	if !slices.Contains(start("Simplify").AllowedImprovements(time.Now()), project.SelectProposal) {
		t.Fatal("unattempted proposal suppressed in a new session")
	}
}

func TestBaselineChecksAcrossPlanningTurns(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Simplify", Scope: "Input", Strategy: "simplify", MaxCycles: 1, Automatic: true, Check: "git rev-parse HEAD"}
	stages := []string{"inspect", "rank", "plan", "scope", "breakdown"}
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
	s := b.expect(id, project.PhaseCompleted, project.StateFinished)
	if len(s.Project.Improvement.Current().Checks) != 4 {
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
		for j, stage := range stages[:4] {
			want := 0
			if j < n {
				want = 1
			}
			if count := strings.Count(string(data), "check-"+stage); count != want {
				t.Errorf("%s received %d copies of %s evidence", run.Kind, count, stage)
			}
		}
	}
	if !slices.Equal(seen, stages) {
		t.Fatalf("planning stages: %v", seen)
	}
}

func TestImproveImportedRepository(t *testing.T) {
	b := newBench(t)
	origin, d := remote(t)
	const decision = "docs/architecture/todo-app/adr/storage.md"
	addFile(t, d, decision, "Keep existing storage")
	d.GitHub = true
	d.Improvement = &project.ImprovementSettings{Mission: "Improve usability [sim:backlog]", Scope: "Input only", Strategy: "polish", MaxCycles: 2, Minutes: 0, Check: "git rev-parse HEAD"}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateWaiting)
	base := runGit(t, origin, "rev-parse", "trunk")
	if !s.Project.Improvement.Deadline.IsZero() || !s.Project.ImportOnly() || s.Accepted().EndSHA != base || s.Accepted().Number != 0 || s.Project.Improvement.Stage != "select" || len(s.Tasks) != 0 || s.Revision != nil {
		t.Fatalf("not an imported baseline: %+v", s)
	}
	if runs := b.runs(id); len(runs) != 2 || runs[0].Kind != project.RunInspect || runs[1].Kind != project.RunRank {
		t.Fatal("unexpected assessment", runs)
	}
	b.stopAndRestart()
	design := b.improve(id, "select")
	if design.Project.Phase != project.PhaseApproval || design.Project.Brief == "" || len(design.PreviousBuilds) != 0 || design.Project.Improvement.Current().Build != 1 || design.Project.BaseSHA != base {
		t.Fatal("first proposal is not build one", design)
	}
	b.command(id, project.Approve{Revision: 1})
	first := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if first.Project.Improvement.Stage != "decision" || first.Tasks[0].Number != 1 || len(b.hosting.open) != 0 {
		t.Fatal("expected a decision before delivery")
	}
	second := b.improve(id, "reject")
	if second.Accepted().EndSHA != base || second.Project.Improvement.Current().Base != base || b.git(id, "rev-parse", "HEAD") != base {
		t.Fatal("rejected code became baseline")
	}
	b.stopAndRestart()
	cached := b.snapshot(id).Project.Improvement.Current()
	if cached.BacklogAge != 1 || len(cached.Proposals) != 1 || cached.Proposals[0].ID != first.Project.Improvement.Current().Proposals[1].ID || cached.Proposals[0].Priority != "medium" {
		t.Fatalf("lost ranked backlog after restart: %+v", cached)
	}
	for _, kind := range []project.RunKind{project.RunInspect, project.RunRank} {
		b.equal(string(kind), b.statuses(id, kind), []project.RunStatus{project.RunSucceeded})
	}
	next := b.improve(id, "select")
	if next.Project.BaseSHA != base || next.BuildNumber() != 2 || next.Project.CurrentRevision != 2 {
		t.Fatal("second attempt lost numbering or baseline")
	}
	b.command(id, project.Approve{Revision: 2})
	b.expect(id, project.PhaseImplementation, project.StateWaiting)
	accepted := b.improve(id, "accept")
	if accepted.Accepted().Number != 2 || len(b.hosting.open) != 0 || branches(t, origin) != "trunk Add a file" {
		t.Fatal("unexpected delivery")
	}
	if got := b.git(id, "show", "HEAD:"+decision); got != "Keep existing storage" {
		t.Fatalf("lost imported decision: %q", got)
	}
	published := b.improve(id, "publish")
	if len(b.hosting.open) != 1 || runGit(t, origin, "rev-parse", published.Project.WorkBranch) != accepted.Build().EndSHA || runGit(t, origin, "rev-parse", "trunk") != base {
		t.Fatal("wrong publication")
	}
}

func TestImportedAssessmentWithoutChanges(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	d.Improvement = &project.ImprovementSettings{Mission: "Inspect [sim:no-op]", Scope: "Input", Strategy: "balanced", MaxCycles: 1, Minutes: 30}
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
			d.Improvement = &project.ImprovementSettings{Mission: "Polish", Scope: "Input", Strategy: "polish", MaxCycles: 1, Minutes: 30}
			b.start()
			id := b.createFrom(d, "")
			b.expect(id, project.PhaseCompleted, project.StateWaiting)
			dir := b.repo(id)
			design := b.improve(id, "select")
			b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
			s := b.expect(id, project.PhaseImplementation, project.StateWaiting)
			note := filepath.Join(dir, "owner-note")
			if err := os.WriteFile(note, []byte("local work"), 0600); err != nil {
				t.Fatal(err)
			}
			b.command(id, project.Improve{Operation: "accept", Version: s.Project.Version})
			failed := b.expect(id, project.PhaseImplementation, project.StateFailed)
			if !slices.Contains(project.AllowedActions(failed), project.ActionRetry) ||
				!slices.Contains(failed.AllowedImprovements(time.Now()), project.DiscardImprovement) {
				t.Fatal("failed promotion must offer retry and discard")
			}
			b.stopAndRestart()
			svc := control.New(control.Deps{Store: b.store, Workspace: b.workspace, Wake: b.engine.Wake, Interrupt: b.engine.Interrupt})
			p := failed.Project
			c := p.Improvement.Current()
			if moved {
				if err := os.Remove(note); err != nil {
					t.Fatal(err)
				}
				if err := gitops.Promote(t.Context(), dir, b.repo(id), p.WorkBranch, c.Base, c.Candidate, p.DocsDir()); err != nil {
					t.Fatal(err)
				}
			}
			err := svc.Improve(t.Context(), id, project.Improve{Operation: project.DiscardImprovement, Version: p.Version})
			if moved {
				if !errors.Is(err, project.ErrConflict) {
					t.Fatalf("discard after promotion: %v", err)
				}
				b.command(id, project.Retry{})
				if got := b.expect(id, project.PhaseCompleted, project.StateFinished).Accepted(); got.EndSHA != c.Candidate {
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
	d.Improvement = &project.ImprovementSettings{Mission: "Polish", Scope: "Input", Strategy: "polish", MaxCycles: 1, Minutes: 30}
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
	b.command(id, project.Improve{Operation: "select", Version: s.Project.Version, Proposal: s.Project.Improvement.Current().Proposals[0].ID})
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
	d.Improvement = &project.ImprovementSettings{Mission: "Polish", Scope: "Input", Strategy: "polish", Automatic: true, Check: "true", MaxCycles: 1, Minutes: 30}
	b.start()
	id := b.createFrom(d, "")
	s := b.expect(id, project.PhaseCompleted, project.StateFinished)
	c := s.Project.Improvement.Current()
	if c.Decision != project.CycleRejected || c.Reason != "No product changes" || s.Accepted().Number != 0 {
		t.Fatalf("design-only result: %+v", c)
	}
	svc := control.New(control.Deps{Store: b.store, Workspace: b.workspace})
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
