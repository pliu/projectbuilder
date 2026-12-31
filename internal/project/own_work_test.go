package project

import (
	"slices"
	"strings"
	"testing"
)

func ownWork(version int, brief string) Operate {
	return Operate{Version: version, Operation: StartWork, Settings: WorkSettings{Mission: brief}}
}

// ownBuild returns a blank project whose first build awaits its final check.
func ownBuild(t *testing.T, delegated bool) *world {
	w := newWorld(t)
	w.s.Project.Work.Current().Settings.Delegated = delegated
	w.prepare("empty")
	w.s.Project.Phase = PhaseImplementation
	w.s.Tasks = []Task{{Number: 1, ID: "first", Status: TaskDone, CommitSHA: "task"}}
	w.s.BuildReviews = []Task{{ID: "review", AfterTask: 1, Status: TaskDone, CommitSHA: "saved"}}
	w.s.Project.Work.Stage = WorkMeasure
	w.s.Project.Work.Current().Items[0] = BatchItem{Status: ItemPassed, FirstTask: 1, LastTask: 1}
	w.expect(PhaseImplementation, StateActive, MeasureCandidate)
	return w
}

// evaluate takes the build through its final check.
func (w *world) evaluate(v Verdict) {
	w.t.Helper()
	w.advance(WorkResult{Action: MeasureCandidate, Measurement: &Measurement{}, Candidate: w.s.SavedCommit(), Diff: "product"})
	w.advance(WorkResult{Action: EvaluateCandidate, Verdict: v, Summary: "Missing after reload"})
}

func (w *world) operate(op WorkOperation, text string) error {
	w.t.Helper()
	return w.apply(Operate{Version: w.s.Project.Version, Operation: op, Text: text})
}

func (w *world) mustOperate(op WorkOperation) {
	w.t.Helper()
	if err := w.operate(op, ""); err != nil {
		w.t.Fatal(err)
	}
}

// An assisted build that passes is accepted, and nothing follows it.
func TestAssistedOwnBuild(t *testing.T) {
	w := ownBuild(t, false)
	w.s.Project.Delivery = DeliveryPullRequest
	if p := w.s.Project; p.Brief != "A todo list" || p.BaseSHA != "empty" || p.Work.Current().Build != 1 {
		t.Fatalf("first build: %+v", p)
	}
	w.evaluate(VerdictPass)
	w.expect(PhaseImplementation, StateActive, PromoteCandidate)
	w.advance(WorkResult{Action: PromoteCandidate})
	w.expect(PhaseCompleted, StateFinished, Wait)
	i := w.s.Project.Work
	if a := w.s.Accepted(); a.Number != 1 || a.EndSHA != "saved" || len(i.Batches) != 1 || i.Batches[0].Reason != "" || !slices.Equal(i.Unpublished, []int{1}) {
		t.Fatalf("accepted %+v, %+v", a, i)
	}
	if e := w.events[len(w.events)-1]; e.Message != "Build 1 accepted" {
		t.Errorf("event %q", e.Message)
	}

	// Publishing waits for the owner, also for the next builds.
	if g := w.s.RepoGuard(ownWork(0, "x")); g != (RepoGuard{Clean: "saved"}) {
		t.Errorf("guard %+v", g)
	}
	w.must(ownWork(w.s.Project.Version, "Add labels"))
	w.expect(PhaseCompleted, StateActive, MeasureBaseline)
	w.advance(WorkResult{Action: MeasureBaseline, Measurement: &Measurement{}})
	w.expect(PhasePlanning, StateActive, RunPlanner)
	if p := w.s.Project; p.Brief != "Add labels" || p.BaseSHA != "saved" || p.Work.Current().Build != 2 {
		t.Fatalf("second build: %+v", p)
	}
	w.mustOperate(DiscardBatch)
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.Accepted().EndSHA != "saved" {
		t.Fatal("discarding lost the accepted build")
	}
	w.mustOperate(PublishWork)
	w.expect(PhaseCompleted, StateActive, Deliver)
	w.advance(Failed{Kind: FailureFatal, Message: "Push failed"})
	w.must(Retry{Guidance: "Only retry the push"})
	w.advance(Delivered{PRURL: "https://example.com/pr", PRTitle: "title", PRBody: "body"})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if p := w.s.Project; len(p.Work.Unpublished) != 0 || p.Guidance != "" || w.s.PreviousBuilds[0].PRURL == "" {
		t.Fatalf("published: %+v", p)
	}
}

// The reviewer decides on a delegated design, and the owner on the result.
func TestDelegatedOwnBuild(t *testing.T) {
	w := newWorld(t)
	w.s.Project.Work.Current().Settings.Delegated = true
	w.prepare("empty")
	w.advance(DesignWritten{Documents: []Document{{"overview.md", "Overview"}}})
	w.expect(PhaseApproval, StateActive, CheckScope)
	w.advance(WorkResult{Action: CheckScope, Verdict: VerdictPass, Hashes: []string{"h"}})
	w.expect(PhaseBreakdown, StateActive, PublishDesign)
	w.advance(DesignPublished{"design"})
	w.advance(TasksWritten{Tasks: make([]Document, 2)}) // without counts
	if it := w.s.Project.Work.Current().Items; len(it) != 1 || it[0].FirstTask != 1 || it[0].LastTask != 2 {
		t.Fatalf("items %+v", it)
	}

	w = ownBuild(t, true)
	w.evaluate(VerdictPass)
	w.expect(PhaseImplementation, StateWaiting, Wait)
	w.mustOperate(AcceptBatch)
	if ops := w.s.AllowedOperations(); ops != nil {
		t.Errorf("%v while the accepted branch moves", ops)
	}
	w.advance(WorkResult{Action: PromoteCandidate})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.Project.AcceptedBuild != 1 {
		t.Fatal("not accepted")
	}
}

func TestOwnBuildIsRepaired(t *testing.T) {
	w := ownBuild(t, false)
	w.evaluate(VerdictFail)
	w.expect(PhaseImplementation, StateActive, StartTask)
	task, _ := w.s.CurrentTask()
	if event := w.events[len(w.events)-1]; event.Task != task.Number {
		t.Fatalf("repair event refers to task %d", event.Task)
	}
	if task.Number != 2 || !strings.Contains(task.RepairBrief, "Missing after reload") {
		t.Fatal(task)
	}
	saved := w.s.SavedCommit()
	w.completeBatchTask("task")
	if review, _ := w.s.CurrentTask(); w.s.ReviewScope(review) != (ReviewScope{Base: saved}) {
		t.Errorf("the review of the repair covers %+v", w.s.ReviewScope(review))
	}
	w.advance(Reviewed{})
	w.advance(TaskFinalized{Commit: "repaired"})
	w.evaluate(VerdictPass)
	if c := w.s.Project.Work.Current().Candidate; c != "repaired" {
		t.Fatal("evaluated a stale commit", c)
	}
	w.expect(PhaseImplementation, StateActive, PromoteCandidate)
}

// A repair task has the report once, with the open defects and the output of the owner's
// command if there is one.
func TestRepairBrief(t *testing.T) {
	repair := func(v Verdict, check string, defects ...Finding) string {
		w := ownBuild(t, false)
		w.s.Project.Work.Current().Settings.Check = check
		if w.s.Findings = defects; len(defects) > 0 {
			review := &w.s.BuildReviews[0]
			review.Status, review.Stage, review.Iteration = TaskDoneWithIssues, StageCorrectness, 3
		}
		w.advance(WorkResult{Action: MeasureCandidate, Measurement: &Measurement{Exit: 3, Log: "The log"}, Candidate: "saved", Diff: "product"})
		w.advance(WorkResult{Action: EvaluateCandidate, Verdict: v, Summary: "The report"})
		return w.s.Tasks[len(w.s.Tasks)-1].RepairBrief
	}
	if got := repair(VerdictFail, ""); strings.Count(got, "The report") != 1 || !strings.HasSuffix(got, "The report") {
		t.Errorf("without a command: %s", got)
	}
	if got := repair(VerdictFail, "make verify"); strings.Count(got, "The report") != 1 || !strings.HasSuffix(got, "\nmake verify\n\nIt returned exit code 3 with this output\nThe log") {
		t.Errorf("with a command: %s", got)
	}
	got := repair(VerdictPass, "", Finding{TaskID: "review", Kind: KindDefect, Stage: StageCorrectness, Iteration: 3, Title: "Loses data", Body: "Two saves collide.", File: "store.go", Line: 8})
	for _, want := range []string{"Loses data (store.go:8)", "Two saves collide.", "The report"} {
		if !strings.Contains(got, want) {
			t.Errorf("the repair lacks %q: %s", want, got)
		}
	}
}

// The owner decides after the last automatic repair. They can accept known defects, but not
// what their own command rejects, or nothing at all.
func TestAcceptWithKnownDefects(t *testing.T) {
	for name, tc := range map[string]struct {
		exit       int
		diff       string
		verdict    Verdict
		defects    bool
		acceptable bool
		failed     string // evaluation for the pull request
	}{
		"failed check": {verdict: VerdictFail, diff: "d", acceptable: true, failed: "Report"},
		"open defects": {verdict: VerdictPass, diff: "d", defects: true, acceptable: true},
		"both":         {verdict: VerdictFail, diff: "d", defects: true, acceptable: true, failed: "Report"},
		"inconclusive": {verdict: VerdictInconclusive, diff: "d", acceptable: true},
		"own command":  {verdict: VerdictPass, diff: "d", exit: 1},
		"no changes":   {verdict: VerdictPass},
	} {
		w := ownBuild(t, false)
		if tc.defects {
			w.s.BuildReviews[0].Status = TaskDoneWithIssues
		}
		if tc.verdict != VerdictInconclusive { // nothing to repair
			w.s.Project.Work.Current().Repairs = MaxRepairRounds
		}
		w.advance(WorkResult{Action: MeasureCandidate, Measurement: &Measurement{Exit: tc.exit}, Candidate: "saved", Diff: tc.diff})
		w.advance(WorkResult{Action: EvaluateCandidate, Verdict: tc.verdict, Summary: "Report"})
		w.expect(PhaseImplementation, StateWaiting, Wait)
		err := w.operate(AcceptBatch, "")
		if (err == nil) != tc.acceptable {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil {
			continue
		}
		w.advance(WorkResult{Action: PromoteCandidate})
		if b := w.s.Project.AcceptedBatch(1); b == nil || b.FailedEvaluation() != tc.failed {
			t.Errorf("%s: accepted %+v", name, b)
		}
		issues := func() bool { return w.s.Progress().HasIssues }
		if want := tc.failed != "" || tc.defects; issues() != want {
			t.Errorf("%s: open issues %v", name, issues())
		}
		if tc.failed == "" || tc.defects {
			continue
		}
		w.must(ownWork(w.s.Project.Version, "Fix it"))
		w.advance(WorkResult{Action: MeasureBaseline, Measurement: &Measurement{}})
		if issues() {
			t.Errorf("%s: the next build already has its issues", name)
		}
		w.mustOperate(DiscardBatch)
		if !issues() {
			t.Errorf("%s: lost after a discarded build", name)
		}
	}
}

func TestOwnBuildFeedback(t *testing.T) {
	w := ownBuild(t, true)
	w.evaluate(VerdictPass)
	if err := w.operate(RerunEvaluation, "Check the saved file"); err != nil {
		t.Fatal(err)
	}
	w.advance(Failed{Kind: FailureFatal, Message: "No disk space"})
	w.must(Retry{})
	w.advance(WorkResult{Action: MeasureCandidate, Measurement: &Measurement{}, Candidate: "saved", Diff: "product"})
	if w.s.Project.Guidance != "Check the saved file" {
		t.Fatal("the evaluator doesn't get the guidance")
	}
	w.advance(Failed{Kind: FailureFatal, Message: "Logged out"})
	w.must(Retry{Guidance: "Skip the login"})
	if w.s.Project.Guidance != "Skip the login" {
		t.Fatal("new guidance doesn't replace the old")
	}
	w.advance(WorkResult{Action: EvaluateCandidate, Verdict: VerdictPass, Summary: "ok"})
	items := Operate{Version: w.s.Project.Version, Operation: RequestBatchChanges, Items: []Selection{{Text: "x"}}}
	invalid(t, w.apply(items), "work")
	if err := w.operate(RequestBatchChanges, "Sort by date"); err != nil {
		t.Fatal(err)
	}
	w.expect(PhaseImplementation, StateActive, ReviewFeedback)
	w.advance(WorkResult{Action: ReviewFeedback, Disposition: "revise", Removed: []int{1}})
	if task, _ := w.s.CurrentTask(); !strings.Contains(task.RepairBrief, "Sort by date") || w.s.Project.Work.Current().Items[0].Removed {
		t.Fatalf("task %+v", task)
	}
}

// Without an accepted build, the owner describes what to build again.
func TestDiscardedFirstBuild(t *testing.T) {
	w := ownBuild(t, false)
	w.mustOperate(DiscardBatch)
	w.expect(PhaseCompleted, StateFinished, Wait)
	if !w.s.Project.Blank() || !slices.Equal(w.s.AllowedOperations(), []WorkOperation{StartWork}) {
		t.Fatalf("%+v", w.s.Project)
	}
	discover := ownWork(w.s.Project.Version, "Operate it")
	discover.Settings.Discover = true
	invalid(t, w.apply(discover), "work")
	w.must(ownWork(w.s.Project.Version, "Another idea"))
	w.advance(WorkResult{Action: MeasureBaseline})
	if p := w.s.Project; p.BaseSHA != "empty" || p.Work.Current().Build != 2 {
		t.Fatalf("%+v", p)
	}
}

func TestLongBrief(t *testing.T) {
	long := strings.Repeat("x", 20000)
	for _, v := range []WorkSettings{{Mission: long}, {Mission: long, Discover: true}, {Mission: "m", Check: long}} {
		var errs InvalidError
		v.validate(&errs, false)
		if ok := errs.orNil() == nil; ok != (len(v.Mission) > 1 && !v.Discover) {
			t.Errorf("%d bytes, discover %v: allowed %v", len(v.Mission), v.Discover, ok)
		}
	}
}

// After a repair, only the correctness stage of the build review runs. Its last
// round decides which defects remain.
func TestRepairSkipsCleanupReview(t *testing.T) {
	repaired := func(design string) *world {
		w := ownBuild(t, false)
		w.s.Project.DesignCommit = "design"
		w.evaluate(VerdictFail)
		w.s.Tasks[len(w.s.Tasks)-1].CheckpointSHA = design // of a revised design
		w.advance(TaskStarted{})
		w.implement()
		w.advance(Reviewed{})
		w.advance(TaskFinalized{Commit: "task"})
		return w
	}
	for action, want := range map[ResponseAction]TaskStatus{ResponseFixed: TaskDone, ResponseDisputed: TaskDoneWithIssues} {
		w := repaired("")
		for range MaxCorrectnessIterations {
			w.advance(Reviewed{Findings: []Finding{{Title: "Lost write"}}})
			review, _ := w.s.CurrentTask()
			f := w.s.FindingsToAddress(review)[0]
			w.advance(Implemented{CheckpointSHA: "fixed", Responses: []Response{{f.ID, action, "Why"}}})
		}
		w.expect(PhaseImplementation, StateActive, FinalizeTask)
		w.advance(TaskFinalized{Commit: "repaired"})
		w.expect(PhaseImplementation, StateActive, MeasureCandidate)
		if got := w.s.FinalReview(); got.Status != want || got.Stage != StageCorrectness || w.s.Progress().HasIssues != (want == TaskDoneWithIssues) {
			t.Errorf("%s: %+v", action, got)
		}
	}

	// A task that implements a revised design gets full reviews.
	w := repaired("design")
	for _, stage := range []Stage{StageCorrectness, StageCleanup} {
		review, _ := w.s.CurrentTask()
		if review.Stage != stage || !w.s.ReviewScope(review).Whole {
			t.Errorf("review of a revised design: %+v", review)
		}
		w.advance(Reviewed{})
	}
	w.expect(PhaseImplementation, StateActive, FinalizeTask)
}

func TestRepairReviewScope(t *testing.T) {
	repair := func(n int) Task { return Task{Number: n, RepairBrief: "Fix it"} }
	first := Task{ID: "r1", AfterTask: 1, Status: TaskDone, Stage: StageCleanup, Iteration: 3, FinalCorrectnessRound: 3, BaseSHA: "tasks", CommitSHA: "fixed"}
	second := Task{ID: "r2", AfterTask: 2, Status: TaskDone, Stage: StageCleanup, Iteration: 1, BaseSHA: "repair", CommitSHA: "repaired"}
	unfinished := first
	unfinished.Status = TaskReviewing
	for name, c := range map[string]struct {
		tasks    []Task
		reviews  []Task
		findings []Finding
		review   Task
		want     ReviewScope
	}{
		"after a clean round":                  {[]Task{{Number: 1}, repair(2)}, []Task{first}, []Finding{{TaskID: "r1", Stage: StageCleanup, Iteration: 2}, {TaskID: "r1", Stage: StageCorrectness, Iteration: 2}}, Task{AfterTask: 2, Iteration: 2}, ReviewScope{Base: "fixed"}},
		"after unreviewed fixes":               {[]Task{{Number: 1}, repair(2)}, []Task{first}, []Finding{{TaskID: "r1", Stage: StageCleanup, Iteration: 3, ResponseAction: ResponseFixed}}, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "tasks"}},
		"unreviewed fixes, then clean cleanup": {[]Task{{Number: 1}, repair(2)}, []Task{first}, []Finding{{TaskID: "r1", Stage: StageCorrectness, Iteration: 3, ResponseAction: ResponseFixed}}, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "tasks"}},
		"second repair":                        {[]Task{{Number: 1}, repair(2), repair(3)}, []Task{first, second}, nil, Task{AfterTask: 3, Iteration: 1}, ReviewScope{Base: "repaired"}},
		"last round":                           {[]Task{{Number: 1}, repair(2)}, []Task{first}, nil, Task{AfterTask: 2, Iteration: 3, PreviousCheckpointSHA: "seen"}, ReviewScope{Base: "seen", Fixes: true}},
		"tasks of a new design":                {[]Task{{Number: 1}, {Number: 2}}, []Task{first}, nil, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "design", Whole: true}},
		"without earlier review":               {[]Task{{Number: 1}, repair(2)}, nil, nil, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "design", Whole: true}},
		"earlier review not done":              {[]Task{{Number: 1}, repair(2)}, []Task{unfinished}, nil, Task{AfterTask: 2, Iteration: 1}, ReviewScope{Base: "design", Whole: true}},
	} {
		s := Snapshot{Project: Project{DesignCommit: "design"}, Tasks: c.tasks, BuildReviews: c.reviews, Findings: c.findings}
		if got := s.ReviewScope(c.review); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}
