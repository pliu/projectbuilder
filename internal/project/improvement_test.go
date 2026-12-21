package project

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func newSession(t *testing.T) *world {
	w := newWorld(t)
	w.s.Project.Phase = PhaseCompleted
	w.s.Project.State = StateFinished
	w.s.Project.CurrentRevision = 1
	w.s.Tasks = []Task{{Number: 1, Status: TaskDone, CommitSHA: "good"}}
	w.must(Improve{Version: w.s.Project.Version, Operation: "start", Settings: ImprovementSettings{
		Mission: "Simplify entry", Scope: "Entry form only", Strategy: "simplify", MaxCycles: 3, Minutes: 90, Budget: 5,
	}})
	return w
}

func TestImprovementOwnershipAndStaleCommands(t *testing.T) {
	w := newSession(t)
	before := w.s.Project
	if err := w.apply(Continue{Revision: 1, Brief: "Other changes"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Improve{Operation: "steer", Text: "Accessibility", Version: before.Version})
	if !w.s.Project.OnlySteeredSince(before) || before.Improvement.NextMission != "" {
		t.Fatal("steering mutated the snapshot or invalidated active work")
	}
	if err := w.apply(Improve{Operation: "discard", Version: before.Version}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Pause{})
	w.must(Resume{})
	if w.s.Project.OnlySteeredSince(before) {
		t.Fatal("an interrupted result remains valid")
	}
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Continue{Revision: 1, Brief: "New work"})
	if w.s.Project.BaseSHA != "good" {
		t.Fatal("lost baseline")
	}
}

func TestExtendDeadline(t *testing.T) {
	w := newSession(t)
	w.must(Improve{Version: w.s.Project.Version, Operation: StopAfterCycle})
	before := w.s.Project
	deadline := before.Improvement.Deadline
	extend := Improve{Version: before.Version, Operation: ExtendDeadline, Minutes: 1440}
	w.must(extend)
	p := w.s.Project
	i := p.Improvement
	if !p.OnlySteeredSince(before) || !i.StopAfter || i.Current().Settings.Minutes != 1530 || before.Improvement.Current().Settings.Minutes != 90 {
		t.Fatal("extension invalidated work, lost the stop request or changed the original snapshot")
	}
	if !i.Deadline.Equal(deadline.Add(24*time.Hour)) || i.Limit(deadline, nil) != NoLimit {
		t.Fatal("extension must add time to the existing deadline")
	}
	if err := w.apply(extend); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate extension", err)
	}
	extend.Version = p.Version
	w.now = i.Deadline
	if slices.Contains(w.s.AllowedImprovements(w.now), ExtendDeadline) || !errors.Is(w.apply(extend), ErrConflict) {
		t.Fatal("expired session allowed an extension")
	}
}

func TestExtensionBounds(t *testing.T) {
	w := newSession(t)
	remaining := MaxImprovementMinutes - 90
	for _, minutes := range []int{-1, 0, remaining + 1} {
		invalid(t, w.apply(Improve{Version: w.s.Project.Version, Operation: ExtendDeadline, Minutes: minutes}), "improvement")
	}
	w.must(Pause{})
	w.must(Improve{Version: w.s.Project.Version, Operation: ExtendDeadline, Minutes: remaining})
	if w.s.Project.State != StatePaused || slices.Contains(w.s.AllowedImprovements(w.now), ExtendDeadline) {
		t.Fatal("extension resumed work or allowed exceeding the session cap")
	}
}

func TestImprovementActions(t *testing.T) {
	w := newSession(t)
	send := func(op ImprovementOperation) error {
		return w.apply(Improve{Operation: op, Version: w.s.Project.Version})
	}
	allowed := func(op ImprovementOperation) bool {
		return slices.Contains(w.s.AllowedImprovements(w.now), op)
	}
	if !allowed(SteerNextCycle) || !allowed(StopAfterCycle) || allowed(AcceptImprovement) {
		t.Fatal("unexpected assessment actions", w.s.AllowedImprovements(w.now))
	}
	if err := send(StopAfterCycle); err != nil || allowed(SteerNextCycle) || allowed(StopAfterCycle) {
		t.Fatal("still offering another cycle", err, w.s.AllowedImprovements(w.now))
	}
	i := w.s.Project.Improvement
	i.Stage, w.s.Project.State = "decision", StateWaiting
	c := i.Current()
	c.Verdict, c.After = "pass", &Measurement{Exit: 1}
	if allowed(AcceptImprovement) || !errors.Is(send(AcceptImprovement), ErrConflict) || !allowed(RerunEvaluation) {
		t.Fatal("failed verification must block acceptance")
	}
	c.After.Exit = 0
	if !allowed(AcceptImprovement) || send(AcceptImprovement) != nil || allowed(DiscardImprovement) {
		t.Fatal("promotion should lock the decision")
	}
}

func TestImportNeedsGitAndOneMode(t *testing.T) {
	settings := ImprovementSettings{Mission: "Improve accessibility", Scope: "Navigation", Strategy: "polish", MaxCycles: 1, Minutes: 30}
	d := Draft{Details: Details{Name: "Website"}, Agents: Agents{"planner", "implementer", "reviewer"}, Source: SourceNew, Improvement: &settings}
	invalid(t, d.Validate(), "improvement")
	d.Source, d.RepoURL, d.Brief = SourceGit, "/repo", "Build from brief"
	invalid(t, d.Validate(), "improvement")
	d.Brief = ""
	settings.Mission = ""
	invalid(t, d.Validate(), "improvement.mission")
	settings.Mission = "Improve navigation"
	p, _, err := New(d, "owner", t0)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.s.Project = p
	w.expect(PhaseSetup, StateActive, PrepareRepo)
	w.must(Pause{})
	w.must(Resume{})
	w.advance(RepoPrepared{BaseSHA: "release"})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	i := w.s.Project.Improvement
	if !i.Deadline.Equal(w.now.Add(30*time.Minute)) || i.Current().Base != "release" || i.Current().Settings != settings {
		t.Fatalf("lost import settings: %+v", i)
	}
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Improve{Operation: "start", Version: w.s.Project.Version, Settings: settings})
	if w.s.Project.Improvement.Current().Base != "release" || w.s.Accepted().Number != 0 {
		t.Fatal("new session lost imported baseline")
	}
}

func TestImprovementNoOp(t *testing.T) {
	w := newSession(t)
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "No issue"})
	w.advance(ImprovementResult{Action: RankProposals, Summary: "No opportunities"})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.BuildNumber() != 1 || w.s.Accepted().EndSHA != "good" || !w.s.Project.Improvement.Deadline.Equal(t0.Add(91*time.Minute)) {
		t.Fatal("unexpected no-op state")
	}
}

func TestBaselineChecksFollowOneCycle(t *testing.T) {
	w := newSession(t)
	failed := BaselineCheck{Command: "lint", Toolchain: "Go 1.26", Status: "fail", Detail: "incompatible linter"}
	pinned := BaselineCheck{Command: "lint", Toolchain: "Go 1.23.8", Status: "pass", Detail: "clean"}
	w.advance(ImprovementResult{Action: InspectProduct, Checks: []BaselineCheck{failed, pinned}})
	first := w.s.Project.Improvement.Current()
	updated := failed
	updated.Detail = "version mismatch confirmed"
	w.advance(ImprovementResult{Action: RankProposals, Proposals: []Proposal{{Title: "Simplify"}}, Checks: []BaselineCheck{updated}})
	i := w.s.Project.Improvement
	if !slices.Equal(first.Checks, []BaselineCheck{failed, pinned}) || !slices.Equal(i.Current().Checks, []BaselineCheck{pinned, updated}) {
		t.Fatal("previous snapshot changed or the toolchains were merged")
	}
	i.Stage, w.s.Project.State = ImprovementDecision, StateWaiting
	w.must(Improve{Operation: RejectImprovement, Version: w.s.Project.Version})
	next := w.s.Project.Improvement.Current()
	if next.Number != 2 || next.Base != first.Base || len(next.Checks) != 0 {
		t.Fatal("new cycle inherited stale checks")
	}
}

func TestImprovementWithoutDeadline(t *testing.T) {
	w := newSession(t)
	p := &w.s.Project
	settings := p.Improvement.Current().Settings
	w.must(Improve{Version: p.Version, Operation: DiscardImprovement})
	for _, minutes := range []int{-1, 43201} {
		settings.Minutes = minutes
		invalid(t, w.apply(Improve{Version: p.Version, Operation: StartImprovement, Settings: settings}), "improvement.minutes")
	}
	settings.Minutes = 0
	w.must(Improve{Version: p.Version, Operation: StartImprovement, Settings: settings})
	w.now = w.now.AddDate(1, 0, 0)
	i := p.Improvement
	if !i.Deadline.IsZero() || i.Limit(w.now, nil) != NoLimit {
		t.Fatal("new session inherited the previous deadline")
	}
	if slices.Contains(w.s.AllowedImprovements(w.now), ExtendDeadline) {
		t.Fatal("cannot extend an unlimited session")
	}
	r := Run{Session: i.Current().Session, StartedAt: w.now, RunUsage: RunUsage{CostUSD: &settings.Budget}}
	if i.Limit(w.now, []Run{r}) != SpendingReached {
		t.Fatal("no deadline bypassed the spending limit")
	}
	w.advance(ImprovementResult{Action: InspectProduct})
	w.advance(ImprovementResult{Action: RankProposals, Proposals: []Proposal{{Title: "A"}}, LimitAfter: UnknownCost})
	w.must(Improve{Version: p.Version, Operation: RemoveBudget})
	w.must(Improve{Version: p.Version, Operation: StopAfterCycle})
	w.must(Improve{Version: p.Version, Operation: SelectProposal, Proposal: p.Improvement.Current().Proposals[0].ID})
	w.expect(PhaseCompleted, StateActive, PrepareCandidate)
	w.must(Improve{Version: p.Version, Operation: DiscardImprovement})
	w.expect(PhaseCompleted, StateFinished, Wait)
}

func TestAbandonedRevision(t *testing.T) {
	w := newWorld(t)
	w.s.Project.Phase = PhasePlanning
	w.s.Project.CurrentRevision = 2
	w.s.Revision = &DesignRevision{Number: 2, Comments: []Comment{{ID: "abandoned"}}}
	w.s.PreviousBuilds = []Build{{Number: 1, Revision: 1, EndSHA: "good"}, {Number: 2, Revision: 2}}
	w.s.Project.Improvement = &Improvement{Stage: "finished", Cycles: []Cycle{{Build: 2, Decision: "discarded"}}}
	if w.s.AcceptedPrevious().EndSHA != "good" {
		t.Fatal("lost accepted baseline")
	}
	w.advance(DesignWritten{Summary: "Fresh design", Documents: []Document{{Path: "overview.md"}}})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.CurrentRevision != 3 {
		t.Fatal("reused a revision")
	}
}

func TestProgressAfterRejectedBuild(t *testing.T) {
	for _, status := range []TaskStatus{TaskDone, TaskDoneWithIssues} {
		s := Snapshot{Project: Project{Phase: PhaseCompleted, Improvement: &Improvement{Cycles: []Cycle{{Build: 2, Decision: CycleRejected}, {Build: 3, Decision: CycleDiscarded}}}},
			PreviousBuilds: []Build{{Number: 1, LastTask: 1}, {Number: 2, LastTask: 2}}, Tasks: []Task{{Number: 1, Status: status}, {Number: 2, Status: TaskDoneWithIssues}}}
		if tasks := s.ProgressTasks(); len(tasks) != 1 || tasks[0].Number != 1 || tasks[0].Status != status {
			t.Fatal(tasks)
		}
		s.Project.Improvement.Cycles = append([]Cycle{{Build: 1, Decision: CycleRejected}}, s.Project.Improvement.Cycles...)
		if len(s.ProgressTasks()) != 0 {
			t.Fatal("imported baseline has tasks")
		}
	}
}

func TestImprovementStopsAfterTwoRejections(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Current().Decision = "rejected"
	i.Cycles = append(i.Cycles, Cycle{Settings: i.Current().Settings, Number: 2})
	i.Stage = "decision"
	w.s.Project.State = StateWaiting
	w.must(Improve{Operation: "reject", Version: w.s.Project.Version})
	if w.s.Project.Improvement.Live() {
		t.Fatal("rejections did not end session")
	}
}

func TestFailedPublicationCanBeAbandonedAndRetried(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage, i.Unpublished, w.s.Project.State = "publish", []int{1}, StateFailed
	w.must(Improve{Version: w.s.Project.Version, Operation: DiscardImprovement})
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.expect(PhaseCompleted, StateActive, PublishAccepted)
	if !slices.Equal(w.s.Project.Improvement.Unpublished, []int{1}) {
		t.Fatal("abandoning publication lost accepted work")
	}
}
