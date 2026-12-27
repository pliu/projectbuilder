package project

import (
	"errors"
	"slices"
	"testing"
)

func newSession(t *testing.T) *world {
	w := newWorld(t)
	w.s.Project.Phase = PhaseCompleted
	w.s.Project.State = StateFinished
	w.s.Project.CurrentRevision = 1
	w.s.Project.AcceptedBuild, w.s.Project.AcceptedSHA = 1, "good"
	w.s.Tasks = []Task{{Number: 1, Status: TaskDone, CommitSHA: "task"}}
	w.s.BuildReviews = []Task{{ID: "review", AfterTask: 1, Status: TaskDone, CommitSHA: "good"}}
	w.must(Improve{Version: w.s.Project.Version, Operation: "start", Settings: ImprovementSettings{
		Mission: "Simplify entry", Scope: "Entry form only",
	}})
	return w
}

// inspect finishes the planner's inspection and then the reviewer's with this result.
func (w *world) inspect(r ImprovementResult) {
	w.t.Helper()
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "First look"})
	w.advance(r)
}

func TestBothInspections(t *testing.T) {
	w := newSession(t)
	agent := func() string { return NewRun(w.s, Next(w.s), t0).Agent }
	if got := agent(); got != w.s.Project.Agents.Planner {
		t.Fatalf("first inspection by %s", got)
	}
	first := []Proposal{{Title: "From the planner"}}
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "First", Proposals: first})
	w.expect(PhaseCompleted, StateActive, InspectProduct)
	if c := w.s.Project.Improvement.Current(); len(c.Proposals) != 0 || c.Critique != "" || c.Inspection.Summary != "First" {
		t.Fatalf("the first inspection was offered to the owner: %+v", c)
	}
	if got := agent(); got != w.s.Project.Agents.Reviewer || got == w.s.Project.Agents.Planner {
		t.Fatalf("second inspection by %s", got)
	}
	w.advance(ImprovementResult{Action: InspectProduct, Summary: "Merged", Proposals: []Proposal{{Title: "Better"}}})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	c := w.s.Project.Improvement.Current()
	if c.Critique != "Merged" || len(c.Proposals) != 1 || c.Proposals[0].Title != "Better" || c.Inspection.Proposals[0].Title != first[0].Title {
		t.Fatalf("wrong merged result: %+v", c)
	}
	w.must(Improve{Operation: DiscardImprovement, Version: w.s.Project.Version})
	w.must(Improve{Operation: StartImprovement, Version: w.s.Project.Version, Settings: c.Settings})
	if got := agent(); got != w.s.Project.Agents.Planner {
		t.Fatalf("the next assessment started with %s", got)
	}
}

func TestImprovementOwnershipAndStaleCommands(t *testing.T) {
	w := newSession(t)
	before := w.s.Project
	if err := w.apply(Continue{Revision: 1, Brief: "Other changes"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Pause{})
	if err := w.apply(Improve{Operation: "discard", Version: before.Version}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	w.must(Resume{})
	w.must(Improve{Operation: "discard", Version: w.s.Project.Version})
	w.must(Continue{Revision: 1, Brief: "New work"})
	if w.s.Project.BaseSHA != "good" {
		t.Fatal("lost baseline")
	}
}

func TestImprovementActions(t *testing.T) {
	w := newSession(t)
	send := func(op ImprovementOperation) error {
		return w.apply(Improve{Operation: op, Version: w.s.Project.Version})
	}
	allowed := func(op ImprovementOperation) bool {
		return slices.Contains(w.s.AllowedImprovements(), op)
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
	settings := ImprovementSettings{Mission: "Improve accessibility", Scope: "Navigation"}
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
	if i.Current().Base != "release" || i.Current().Settings != settings {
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
	w.inspect(ImprovementResult{Action: InspectProduct, Summary: "No issue"})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.BuildNumber() != 1 || w.s.Accepted().EndSHA != "good" {
		t.Fatal("unexpected no-op state")
	}
}

func TestBaselineChecksFollowOneBatch(t *testing.T) {
	w := newSession(t)
	failed := BaselineCheck{Command: "lint", Toolchain: "Go 1.26", Status: "fail", Detail: "incompatible linter"}
	pinned := BaselineCheck{Command: "lint", Toolchain: "Go 1.23.8", Status: "pass", Detail: "clean"}
	w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "Simplify"}}, Checks: []BaselineCheck{failed, pinned}})
	first := w.s.Project.Improvement.Current()
	updated := failed
	updated.Detail = "version mismatch confirmed"
	w.must(Improve{Operation: SelectBatch, Version: w.s.Project.Version, Items: []Selection{{Proposal: first.Proposals[0].ID}}})
	w.advance(ImprovementResult{Action: PrepareCandidate, Measurement: &Measurement{}})
	w.advance(DesignWritten{Documents: []Document{{Path: "overview.md"}}, Checks: []BaselineCheck{updated}})
	i := w.s.Project.Improvement
	if !slices.Equal(first.Checks, []BaselineCheck{failed, pinned}) || !slices.Equal(i.Current().Checks, []BaselineCheck{pinned, updated}) {
		t.Fatal("previous snapshot changed or the toolchains were merged")
	}
	i.Stage, w.s.Project.State = ImprovementDecision, StateWaiting
	w.must(Improve{Operation: RejectImprovement, Version: w.s.Project.Version})
	next := w.s.Project.Improvement.Current()
	if next.Number != 2 || next.Base != first.Base || len(next.Checks) != 0 {
		t.Fatal("new batch inherited stale checks")
	}
}

func TestAbandonedRevision(t *testing.T) {
	w := newWorld(t)
	w.s.Project.Phase = PhasePlanning
	w.s.Project.CurrentRevision = 2
	w.s.Project.AcceptedBuild, w.s.Project.AcceptedSHA = 1, "good"
	w.s.Revision = &DesignRevision{Number: 2, Comments: []Comment{{ID: "abandoned"}}}
	w.s.PreviousBuilds = []Build{{Number: 1, Revision: 1, EndSHA: "good"}, {Number: 2, Revision: 2}}
	w.s.Project.Improvement = &Improvement{Stage: "finished", Batches: []Batch{{Build: 2, Decision: "discarded"}}}
	if w.s.Accepted().EndSHA != "good" {
		t.Fatal("lost accepted baseline")
	}
	w.advance(DesignWritten{Summary: "Fresh design", Documents: []Document{{Path: "overview.md"}}})
	w.expect(PhaseApproval, StateWaiting, Wait)
	if w.s.Project.CurrentRevision != 3 {
		t.Fatal("reused a revision")
	}
}

func TestProgressAfterRejectedBuild(t *testing.T) {
	s := Snapshot{Project: Project{Phase: PhaseCompleted, AcceptedBuild: 1},
		PreviousBuilds: []Build{{Number: 1, LastTask: 1}, {Number: 2, LastTask: 2}}, Tasks: []Task{{Number: 1, Status: TaskDone}, {Number: 2, Status: TaskDone}},
		BuildReviews: []Task{{AfterTask: 1, Status: TaskDone}, {AfterTask: 2, Status: TaskDoneWithIssues}}}
	if got := s.Progress(); got != (Progress{TasksTotal: 1, TasksFinished: 1}) {
		t.Fatal(got)
	}
	s.BuildReviews[0].Status = TaskDoneWithIssues
	if !s.Progress().HasIssues {
		t.Fatal("lost the accepted build's issues")
	}
	s.Project.AcceptedBuild = 0
	if s.Progress() != (Progress{}) {
		t.Fatal("imported baseline has tasks")
	}
}

func TestFailedPublicationCanBeAbandonedAndRetried(t *testing.T) {
	w := newSession(t)
	i := w.s.Project.Improvement
	i.Stage = ImprovementFinished
	i.Operation, i.Unpublished, w.s.Project.State = PublishImprovements, []int{1}, StateFailed
	w.must(Improve{Version: w.s.Project.Version, Operation: DiscardImprovement})
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.expect(PhaseCompleted, StateActive, Deliver)
	if !slices.Equal(w.s.Project.Improvement.Unpublished, []int{1}) {
		t.Fatal("abandoning publication lost accepted work")
	}
}

// Stopping a publication must not close or restart a waiting assessment.
func TestPublicationReturnsToSelection(t *testing.T) {
	w := newSession(t)
	w.s.Project.Improvement.Unpublished = []int{1}
	w.inspect(ImprovementResult{Action: InspectProduct, Proposals: []Proposal{{Title: "Simplify"}}})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.advance(Failed{Kind: FailureFatal, Message: "bad token"})
	w.expect(PhaseCompleted, StateFailed, Wait)
	w.must(Improve{Version: w.s.Project.Version, Operation: DiscardImprovement})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	if ops := w.s.AllowedImprovements(); w.s.Project.Error != "" || !slices.Contains(ops, SelectBatch) || slices.Contains(ops, SyncUpstream) {
		t.Fatalf("lost the selection: %v", ops)
	}
	w.must(Improve{Version: w.s.Project.Version, Operation: PublishImprovements})
	w.advance(Delivered{})
	w.expect(PhaseCompleted, StateWaiting, Wait)
	if i := w.s.Project.Improvement; i.Stage != ImprovementSelect || len(i.Unpublished) != 0 {
		t.Fatalf("after publishing: %+v", i)
	}
}

func TestUndoneBatchOffersItsSatisfiedProposals(t *testing.T) {
	for decision, want := range map[BatchDecision]string{BatchAccepted: "satisfied", BatchNoChange: "satisfied", BatchDiscarded: "discarded", BatchRejected: "rejected"} {
		b := &builder{}
		b.Project.Improvement = &Improvement{Batches: []Batch{{Proposals: []Proposal{{Status: "passed"}, {Status: "satisfied"}}}}}
		b.finishBatch(decision, "", true)
		if got := b.Project.Improvement.Current().Proposals[1].Status; got != want {
			t.Errorf("after %s, the proposal is %s, want %s", decision, got, want)
		}
	}
}

func TestBuildStartsWithDefectsOfAcceptedOne(t *testing.T) {
	s := Snapshot{
		Project:        Project{AcceptedBuild: 1, AcceptedSHA: "a"},
		PreviousBuilds: []Build{{Number: 1, LastTask: 1}, {Number: 2, LastTask: 2}}, // the second was rejected
		Tasks:          []Task{{ID: "a", Number: 1}, {ID: "b", Number: 2}, {ID: "c", Number: 3}},
		BuildReviews: []Task{{ID: "r1", AfterTask: 1, Stage: StageCleanup, Iteration: 1, FinalCorrectnessRound: 3, Status: TaskDoneWithIssues},
			{ID: "r2", AfterTask: 2, Stage: StageCleanup, Iteration: 1, FinalCorrectnessRound: 3, Status: TaskDoneWithIssues}, {ID: "r3", AfterTask: 3, Stage: StageCorrectness, Iteration: 1}},
		Findings: []Finding{{TaskID: "r1", Title: "Open", Kind: KindDefect, Stage: StageCorrectness, Iteration: 3}, {TaskID: "r2", Title: "Rejected", Kind: KindDefect, Stage: StageCorrectness, Iteration: 3}},
	}
	if got := s.BuildDefects(); len(got) != 1 || got[0].Title != "Open" {
		t.Errorf("got %+v", got)
	}
	s.BuildReviews[2].Status = TaskDone
	if got := s.BuildDefects(); len(got) != 0 {
		t.Errorf("after its own review: %+v", got)
	}
}

func TestDecidedProposalsAreNotOfferedAgain(t *testing.T) {
	v := Proposal{Title: "A", Evidence: "e"}
	for status, want := range map[string]string{"accepted": "", "rejected": "", "dismissed": "", "satisfied": "", "deferred": "deferred", "open": "open"} {
		old := v
		old.Status = status
		i := &Improvement{Batches: []Batch{{Proposals: []Proposal{old}}, {}}}
		if got := i.proposalStatus(v); got != want {
			t.Errorf("a repeat of a proposal that was %s is %q, want %q", status, got, want)
		}
	}
}
