package project

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

// world plays the part of the store: it applies changes to a snapshot and
// keeps everything that was ever written.
type world struct {
	t         *testing.T
	s         Snapshot
	now       time.Time
	actions   []ActionKind
	runs      []Run
	events    []Event
	revisions map[int]DesignRevision
}

func newWorld(t *testing.T) *world {
	t.Helper()
	d := Draft{
		Details: Details{Name: "Todo app"}, Work: WorkSettings{Mission: "A todo list"}, Source: SourceNew,
		Agents: Agents{"claude", "claude", "codex"},
	}
	p, _, err := New(d, "local", t0)
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, s: Snapshot{Project: p}, now: t0, revisions: map[int]DesignRevision{}}
}

func (w *world) commit(c Change) {
	w.t.Helper()
	if c.BaseVersion != w.s.Project.Version || c.Project.Version != c.BaseVersion+1 {
		w.t.Fatalf("version: base %d, stored %d, new %d", c.BaseVersion, w.s.Project.Version, c.Project.Version)
	}
	if len(c.Events) == 0 {
		w.t.Fatal("change without an event")
	}
	w.s.Project = c.Project
	if b := c.Archive; b != nil {
		w.s.PreviousBuilds = append(w.s.PreviousBuilds, *b)
	}
	if b := c.Publication; b != nil {
		w.s.PreviousBuilds[b.Number-1] = *b
	}
	if c.Round != nil {
		w.s.Round = c.Round
	}
	for _, r := range c.Revisions {
		w.revisions[r.Number] = r
		if r.Number == c.Project.CurrentRevision {
			w.s.Revision = &r
		}
	}
	for _, t := range c.Tasks {
		list := &w.s.Tasks
		if t.IsBuildReview() {
			list = &w.s.BuildReviews
		}
		if i := slices.IndexFunc(*list, func(o Task) bool { return o.ID == t.ID }); i >= 0 {
			(*list)[i] = t
		} else {
			*list = append(*list, t)
		}
	}
	for _, f := range c.Findings {
		if i := slices.IndexFunc(w.s.Findings, func(o Finding) bool { return o.ID == f.ID }); i >= 0 {
			w.s.Findings[i] = f
		} else {
			w.s.Findings = append(w.s.Findings, f)
		}
	}
	if c.Run != nil {
		w.runs = append(w.runs, *c.Run)
	}
	w.events = append(w.events, c.Events...)
}

func (w *world) apply(r Request) error {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	c, err := Apply(w.s, Command{Actor: "local", Now: w.now, Request: r})
	if err == nil {
		w.commit(c)
	}
	return err
}

func (w *world) must(r Request) {
	w.t.Helper()
	if err := w.apply(r); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) advance(r Result) {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	a := Next(w.s)
	o := Outcome{Now: w.now, Result: r}
	if a.IsTurn() {
		o.Run = &Run{ID: NewID(), Status: RunRunning}
	}
	c, err := Advance(w.s, a, o)
	if err != nil {
		w.t.Fatalf("%s with %T: %v", a.Kind, r, err)
	}
	w.actions = append(w.actions, a.Kind)
	w.commit(c)
}

// prepare sets up the repo and takes the first build to its planner.
func (w *world) prepare(base string) {
	w.t.Helper()
	w.advance(RepoPrepared{BaseSHA: base})
	w.advance(WorkResult{Action: MeasureBaseline})
}

func (w *world) expect(p Phase, s RunState, a ActionKind) {
	w.t.Helper()
	if got := Next(w.s).Kind; w.s.Project.Phase != p || w.s.Project.State != s || got != a {
		w.t.Fatalf("got %s/%s next %s, want %s/%s next %s", w.s.Project.Phase, w.s.Project.State, got, p, s, a)
	}
}

// startFirstTask skips ahead to a project with n tasks, the first one started.
func (w *world) startFirstTask(n int) {
	w.t.Helper()
	w.prepare("base")
	w.advance(DesignWritten{Summary: "design", Documents: []Document{{"overview.md", "Overview"}}})
	w.must(Approve{Revision: 1})
	w.advance(DesignPublished{"d1"})
	var docs []Document
	for i := range n {
		docs = append(docs, Document{fmt.Sprintf("%03d.md", i+1), fmt.Sprintf("Task %d", i+1)})
	}
	w.advance(TasksWritten{Tasks: docs})
	w.advance(TaskStarted{})
}

// implement responds to every finding.
func (w *world) implement() {
	w.t.Helper()
	t, _ := w.s.CurrentTask()
	r := Implemented{Summary: "did it", CheckpointSHA: "c"}
	for _, f := range w.s.FindingsToAddress(t) {
		r.Responses = append(r.Responses, Response{f.ID, ResponseFixed, ""})
	}
	w.advance(r)
}

func (w *world) count(a ActionKind) int {
	n := 0
	for _, k := range w.actions {
		if k == a {
			n++
		}
	}
	return n
}

var (
	defect  = Finding{Kind: KindDefect, Title: "bug", Body: "b"}
	cleanup = Finding{Kind: KindCleanup, Title: "dup", Body: "b"}
)

func TestWholeProject(t *testing.T) {
	w := newWorld(t)
	w.expect(PhaseSetup, StateActive, PrepareRepo)
	w.prepare("base")
	w.expect(PhasePlanning, StateActive, RunPlanner)

	for round := 1; round <= 2; round++ {
		w.advance(QuestionsAsked{Questions: []Question{{Text: "Who?"}, {Text: "Where?"}}})
		w.expect(PhasePlanning, StateWaiting, Wait)
		if w.s.Round.Number != round {
			t.Fatalf("round %d, want %d", w.s.Round.Number, round)
		}
		first := w.s.Round.Questions[0].ID
		w.must(SubmitAnswers{round, map[string]string{first: " me "}})
		if q := w.s.Round.Questions; q[0].Answer != "me" || q[1].Answer != "" {
			t.Fatalf("answers: %+v", w.s.Round)
		}
		w.expect(PhasePlanning, StateActive, RunPlanner)
	}

	docs := []Document{{"overview.md", "Overview"}, {"modules/a.md", "A"}}
	w.advance(DesignWritten{Summary: "one", Documents: docs})
	w.expect(PhaseApproval, StateWaiting, Wait)
	w.must(RequestChanges{1, []NewComment{{"modules/a.md", "smaller"}, {"", "simpler"}}})
	w.expect(PhasePlanning, StateActive, RunPlanner)

	// The planner may ask again before it answers the comments.
	w.advance(QuestionsAsked{Questions: []Question{{Text: "How small?"}}})
	w.must(SubmitAnswers{Round: 3})
	cs := w.s.Revision.Comments
	w.advance(DesignWritten{Summary: "two", Documents: docs, Responses: []Response{
		{cs[1].ID, ResponseNotChanged, "no"}, {cs[0].ID, ResponseChanged, "yes"},
	}})
	old := w.revisions[1]
	if old.Decision != DecisionChangesRequested || old.Comments[0].ResponseNote != "yes" ||
		old.Comments[1].ResponseAction != ResponseNotChanged || old.Comments[0].ResponseRevision != 2 {
		t.Fatalf("revision 1 after the response: %+v", old)
	}
	w.must(Approve{Revision: 2})
	w.expect(PhaseBreakdown, StateActive, PublishDesign)
	w.advance(DesignPublished{"d2"})
	w.expect(PhaseBreakdown, StateActive, DoBreakdown)
	w.advance(TasksWritten{Tasks: []Document{{"001.md", "One"}, {"002.md", "Two"}}})

	for n := 1; n <= 2; n++ {
		w.expect(PhaseImplementation, StateActive, StartTask)
		w.advance(TaskStarted{})
		if cur, _ := w.s.CurrentTask(); cur.BaseSHA != []string{"d2", "f"}[n-1] || cur.CheckpointSHA != cur.BaseSHA {
			t.Fatalf("task %d starts at %s", n, cur.BaseSHA)
		}
		w.expect(PhaseImplementation, StateActive, DoImplement)
		w.implement()
		w.expect(PhaseImplementation, StateActive, DoReview)
		w.advance(Reviewed{})
		w.expect(PhaseImplementation, StateActive, FinalizeTask)
		w.advance(TaskFinalized{"f"})
	}
	for _, stage := range []Stage{StageCorrectness, StageCleanup} {
		w.expect(PhaseImplementation, StateActive, DoReview)
		if cur, _ := w.s.CurrentTask(); cur.AfterTask != 2 || cur.Stage != stage || cur.Iteration != 1 || w.s.ReviewScope(cur) != (ReviewScope{Base: "d2", Whole: true}) {
			t.Fatalf("expected full %s review: %+v", stage, cur)
		}
		w.advance(Reviewed{})
	}
	w.advance(TaskFinalized{"f"})
	w.expect(PhaseImplementation, StateActive, MeasureCandidate)
	if got := w.s.Project.Work.Stage; got != WorkMeasure {
		t.Fatalf("the check runs in stage %s", got)
	}
	w.advance(WorkResult{Action: MeasureCandidate, Measurement: &Measurement{}, Candidate: "f", Diff: "product"})
	w.expect(PhaseImplementation, StateActive, EvaluateCandidate)
	w.advance(WorkResult{Action: EvaluateCandidate, Verdict: VerdictPass, Summary: "Ready", Evidence: []string{"Verified both tasks together"}})
	w.expect(PhaseImplementation, StateActive, PromoteCandidate)
	w.advance(WorkResult{Action: PromoteCandidate})
	w.expect(PhaseCompleted, StateFinished, Wait)
	if w.s.Project.FinishedAt.IsZero() || w.s.Tasks[0].Status != TaskDone {
		t.Fatalf("project %+v", w.s.Project)
	}
	for _, r := range w.runs {
		if r.Status != RunSucceeded || r.FinishedAt.IsZero() {
			t.Fatalf("run %+v", r)
		}
	}
}

// building is the work of a first build.
func building() *Work { return &Work{Stage: WorkBuild, Batches: []Batch{{Build: 1}}} }

func TestNextCoversEveryState(t *testing.T) {
	active := map[Phase]ActionKind{
		PhaseSetup: PrepareRepo, PhasePlanning: RunPlanner, PhaseApproval: Wait, PhaseBreakdown: PublishDesign,
		PhaseImplementation: Wait, PhaseCompleted: Wait, PhaseCancelled: Wait,
	}
	for _, p := range phases {
		for _, st := range states {
			want := Wait
			if st == StateActive {
				want = active[p]
			}
			if got := Next(Snapshot{Project: Project{Phase: p, State: st, Work: building()}}).Kind; got != want {
				t.Errorf("%s/%s: got %s, want %s", p, st, got, want)
			}
		}
	}
	for status, want := range map[TaskStatus]ActionKind{
		TaskPending: StartTask, TaskImplementing: DoImplement, TaskReviewing: DoReview, TaskFinalizing: FinalizeTask,
	} {
		s := Snapshot{
			Project: Project{Phase: PhaseImplementation, State: StateActive, Work: building()},
			Tasks:   []Task{{ID: "1", Status: TaskDone}, {ID: "2", Status: TaskDone}, {ID: "3", Status: status}, {ID: "4", Status: TaskPending}},
		}
		if got := Next(s); got != (Action{want, "3"}) {
			t.Errorf("%s: got %+v", status, got)
		}
	}
}

var (
	phases = []Phase{PhaseSetup, PhasePlanning, PhaseApproval, PhaseBreakdown, PhaseImplementation, PhaseCompleted, PhaseCancelled}
	states = []RunState{StateActive, StateWaiting, StatePaused, StateFailed, StateFinished}
)

func TestApplyInEveryState(t *testing.T) {
	requests := []Request{
		SubmitAnswers{Round: 1}, Approve{Revision: 1}, RequestChanges{1, []NewComment{{"", "x"}}}, Pause{}, Resume{}, DiscardWork{Runs: []string{"r"}}, Retry{}, Cancel{},
	}
	want := func(a ActionName, p Phase, s RunState) bool {
		switch a {
		case ActionAnswers:
			return p == PhasePlanning && s == StateWaiting
		case ActionApprove, ActionFeedback:
			return p == PhaseApproval && s == StateWaiting
		case ActionPause:
			return s == StateActive
		case ActionResume, ActionDiscardWork:
			return s == StatePaused
		case ActionRetry:
			return s == StateFailed
		case ActionCancel:
			return p == PhaseSetup
		default:
			return s != StateFinished
		}
	}
	for _, p := range phases {
		for _, st := range states {
			s := Snapshot{
				Project:      Project{Phase: p, State: st, CurrentRevision: 1, AcceptedBuild: 1, AcceptedSHA: "done", BaseSHA: "done", Work: building()},
				Tasks:        []Task{{Number: 1, Status: TaskDone, CommitSHA: "task"}},
				BuildReviews: []Task{{AfterTask: 1, Status: TaskDone, CommitSHA: "done"}},
				Round:        &QuestionRound{Number: 1},
				Revision:     &DesignRevision{Number: 1},
			}
			offered := AllowedActions(s)
			for _, r := range requests {
				_, err := Apply(s, Command{Request: r})
				if ok := want(r.name(), p, st); (err == nil) != ok || (!ok && !errors.Is(err, ErrConflict)) {
					t.Errorf("%s in %s/%s: got %v, want allowed=%v", r.name(), p, st, err, ok)
				}
				if slices.Contains(offered, r.name()) != (err == nil) {
					t.Errorf("%s in %s/%s: AllowedActions disagrees with Apply", r.name(), p, st)
				}
			}
		}
	}
}

func TestStaleAndInvalidInput(t *testing.T) {
	w := newWorld(t)
	w.prepare("base")
	w.advance(QuestionsAsked{Questions: []Question{{Text: "?"}}})
	if err := w.apply(SubmitAnswers{Round: 2}); !errors.Is(err, ErrConflict) {
		t.Errorf("wrong round: %v", err)
	}
	invalid(t, w.apply(SubmitAnswers{1, map[string]string{"nope": "x"}}), "answers.nope")
	w.must(SubmitAnswers{Round: 1})
	w.advance(DesignWritten{Documents: []Document{{"overview.md", "O"}}})
	for _, r := range []Request{Approve{Revision: 2}, Approve{Revision: 0}, RequestChanges{2, []NewComment{{"", "x"}}}} {
		if err := w.apply(r); !errors.Is(err, ErrConflict) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	invalid(t, w.apply(RequestChanges{Revision: 1}), "comments")
	invalid(t, w.apply(RequestChanges{1, []NewComment{{"", " "}, {"gone.md", "x"}}}), "comments.0.body", "comments.1.document")
	w.expect(PhaseApproval, StateWaiting, Wait)
}

func invalid(t *testing.T, err error, fields ...string) {
	t.Helper()
	var ie *InvalidError
	if !errors.As(err, &ie) {
		t.Fatalf("got %v, want an InvalidError", err)
	}
	if len(ie.Fields) != len(fields) {
		t.Errorf("fields %v, want %v", ie.Fields, fields)
	}
	for _, f := range fields {
		if ie.Fields[f] == "" || !strings.Contains(err.Error(), f) {
			t.Errorf("no message for %s in %v", f, err)
		}
	}
}

func TestNeverPassingTask(t *testing.T) {
	for _, action := range []ResponseAction{ResponseFixed, ResponseDisputed} {
		t.Run(string(action), func(t *testing.T) { neverPassingTask(t, action) })
	}
}

func neverPassingTask(t *testing.T, action ResponseAction) {
	w := newWorld(t)
	w.startFirstTask(2)
	for i := 1; i <= MaxCorrectnessIterations; i++ {
		cur, _ := w.s.CurrentTask()
		if cur.Iteration != i || len(w.s.FindingsToAddress(cur)) != min(1, i-1) {
			t.Fatalf("iteration %d: %+v", i, cur)
		}
		w.implement()
		w.advance(Reviewed{Findings: []Finding{defect}})
	}
	// The implementer still answers the last review.
	cur, _ := w.s.CurrentTask()
	findings := w.s.FindingsToAddress(cur)
	if cur.Status != TaskImplementing || !cur.FinalResponse() || len(findings) != 1 || findings[0].Iteration != MaxCorrectnessIterations {
		t.Fatalf("no final response: %+v, findings %+v", cur, findings)
	}
	w.advance(Implemented{CheckpointSHA: "final", Responses: []Response{{findings[0].ID, action, "Why"}}})
	if w.count(DoImplement) != 4 || w.count(DoReview) != 3 {
		t.Fatalf("%d implementer and %d reviewer turns", w.count(DoImplement), w.count(DoReview))
	}
	cur, _ = w.s.CurrentTask()
	if cur.Status != TaskFinalizing || cur.Iteration != MaxCorrectnessIterations || cur.CheckpointSHA != "final" || len(w.s.OpenFindings(cur)) != 0 {
		t.Fatalf("task should finish after its last response: %+v", cur)
	}
	w.advance(TaskFinalized{"f"})
	if w.s.Tasks[0].Status != TaskDone || len(w.s.BuildDefects()) != 0 {
		t.Errorf("task: %+v", w.s.Tasks[0])
	}
	w.expect(PhaseImplementation, StateActive, StartTask)
}

func TestPassingClosesEarlierFindings(t *testing.T) {
	w := newWorld(t)
	w.startFirstTask(1)
	w.implement()
	w.advance(Reviewed{Findings: []Finding{defect}})
	w.implement()
	if f := w.s.Findings[0]; f.ResponseAction != ResponseFixed {
		t.Errorf("response not saved: %+v", f)
	}
	w.advance(Reviewed{})
	w.advance(TaskFinalized{"f"})
	if task := w.s.Tasks[0]; task.Status != TaskDone || len(w.s.OpenFindings(task)) != 0 || task.Iteration != 2 {
		t.Errorf("task: %+v, open %+v", task, w.s.OpenFindings(task))
	}
}

func TestBuildReviewRounds(t *testing.T) {
	for _, disputed := range []bool{false, true} {
		w := newWorld(t)
		w.startFirstTask(1)
		w.implement()
		w.advance(Reviewed{})
		w.advance(TaskFinalized{"task"})
		w.actions = nil
		for _, stage := range []Stage{StageCorrectness, StageCleanup} {
			for round := 1; round <= 3; round++ {
				r := w.s.ReviewAfter(1)
				if r.Stage != stage || r.Status != TaskReviewing || r.Iteration != round {
					t.Fatalf("want %s review %d, got %+v", stage, round, r)
				}
				if got := w.s.ReviewScope(r); got.Whole != (round < 3) || got.Fixes != (round == 3) || round == 3 && got.Base != r.PreviousCheckpointSHA {
					t.Errorf("%s review %d covers %+v", stage, round, got)
				}
				f := defect
				if stage == StageCleanup && round == 1 {
					f = cleanup
				}
				if stage == StageCleanup && round == 1 {
					if _, err := Advance(w.s, Next(w.s), Outcome{Now: w.now, Result: Reviewed{Findings: []Finding{defect}}}); err == nil {
						t.Fatal("accepted a regression before any cleanup")
					}
				}
				w.advance(Reviewed{Findings: []Finding{f}})
				r = w.s.ReviewAfter(1)
				findings := w.s.FindingsToAddress(r)
				if r.Status != TaskImplementing || r.Iteration != round || len(findings) != 1 || findings[0].Iteration != round {
					t.Fatalf("want %s response %d, got %+v, findings %+v", stage, round, r, findings)
				}
				if round < 3 || disputed {
					w.advance(Implemented{CheckpointSHA: "checked", Responses: []Response{{findings[0].ID, ResponseDisputed, "No repro"}}})
				} else {
					w.implement()
				}
			}
		}
		w.expect(PhaseImplementation, StateActive, FinalizeTask)
		w.advance(TaskFinalized{"reviewed"})
		got := w.s.ReviewAfter(1)
		want, n := TaskDone, 0
		if disputed {
			want, n = TaskDoneWithIssues, 2
		}
		if got.Status != want || len(w.s.BuildDefects()) != n || w.count(DoReview) != 6 || w.count(DoImplement) != 6 {
			t.Fatalf("review %+v, defects %+v, actions %v", got, w.s.BuildDefects(), w.actions)
		}
	}
}

func TestFailures(t *testing.T) {
	w := newWorld(t)
	w.startFirstTask(1)
	before := w.s.Tasks[0]

	fail := func(k FailureKind) { w.advance(Failed{Kind: k, Message: "boom", RetryAt: t0}) }
	for i := 1; i < MaxAttempts; i++ {
		fail(FailureRetryable)
		w.expect(PhaseImplementation, StateActive, DoImplement)
		if w.s.Project.Attempt != i {
			t.Fatalf("attempt %d, want %d", w.s.Project.Attempt, i)
		}
	}
	fail(FailureLimited)
	if r := w.runs[len(w.runs)-1]; r.Status != RunLimited || !r.NotBefore.Equal(t0) || w.s.Project.Attempt != 2 {
		t.Errorf("a limit must not count as an attempt: %+v", r)
	}
	w.expect(PhaseImplementation, StateActive, DoImplement)
	fail(FailureRetryable)
	w.expect(PhaseImplementation, StateFailed, Wait)
	if r := w.runs[len(w.runs)-1]; w.s.Project.Error != "boom" || r.Error != "boom" || r.Status != RunFailed {
		t.Errorf("project error %q, run %+v", w.s.Project.Error, r)
	}

	w.must(Retry{"  use the other library "})
	if p := w.s.Project; p.Attempt != 0 || p.Error != "" || p.Guidance != "use the other library" {
		t.Errorf("after retry: %+v", p)
	}
	if e := w.events[len(w.events)-1]; e.Type != EventRetried || e.Task != 1 || !strings.Contains(e.Message, "use the other library") {
		t.Errorf("event %+v", e)
	}
	fail(FailureFatal)
	w.expect(PhaseImplementation, StateFailed, Wait)
	if w.s.Project.Guidance == "" {
		t.Error("guidance lost by a failure")
	}
	w.must(Retry{"again"})
	if before != w.s.Tasks[0] {
		t.Errorf("failures changed the task: %+v", w.s.Tasks[0])
	}
	w.implement()
	if p := w.s.Project; p.Attempt != 0 || p.Guidance != "" {
		t.Errorf("after success: %+v", p)
	}
}

func TestGuidanceWaitsForAnAgent(t *testing.T) {
	w := newWorld(t)
	w.advance(Failed{Kind: FailureFatal, Message: "no access"})
	w.must(Retry{"fixed the token"})
	w.prepare("base")
	if w.s.Project.Guidance == "" {
		t.Error("a step without an agent used up the guidance")
	}
	w.advance(QuestionsAsked{Questions: []Question{{Text: "?"}}})
	if w.s.Project.Guidance != "" {
		t.Error("guidance should be cleared by a turn")
	}
}

func TestPause(t *testing.T) {
	w := newWorld(t)
	w.prepare("base")
	stale, action := w.s, Next(w.s)
	w.must(Pause{})
	w.expect(PhasePlanning, StatePaused, Wait)
	if _, err := Advance(w.s, action, Outcome{Result: DesignWritten{}}); !errors.Is(err, ErrConflict) {
		t.Errorf("a result after a pause: %v", err)
	}
	if c, err := Advance(stale, action, Outcome{Result: DesignWritten{}}); err != nil || c.BaseVersion == w.s.Project.Version {
		t.Errorf("a stale result must carry the old version: %d, %v", c.BaseVersion, err)
	}
	if err := w.apply(DiscardWork{Version: w.s.Project.Version}); !errors.Is(err, ErrConflict) {
		t.Errorf("discarding nothing: %v", err)
	}
	w.must(Resume{})
	w.expect(PhasePlanning, StateActive, RunPlanner)
	if err := w.apply(Cancel{}); !errors.Is(err, ErrConflict) {
		t.Errorf("cancelled after the setup: %v", err)
	}
}

func TestAdvanceRejectsWrongResults(t *testing.T) {
	w := newWorld(t)
	w.startFirstTask(1)
	w.implement()
	w.advance(Reviewed{Findings: []Finding{defect}})
	id := w.s.Findings[0].ID
	for name, r := range map[string]Result{
		"other action": RepoPrepared{}, "other task step": Reviewed{}, "no result": nil,
		"missing response": Implemented{},
		"unknown response": Implemented{Responses: []Response{{ID: id}, {ID: "x"}}},
		"double response":  Implemented{Responses: []Response{{ID: id}, {ID: id}}},
	} {
		if _, err := Advance(w.s, Next(w.s), Outcome{Result: r}); err == nil || errors.Is(err, ErrConflict) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	w = newWorld(t)
	for _, r := range []Result{Reviewed{}, &RepoPrepared{}, (*RepoPrepared)(nil)} {
		if _, err := Advance(w.s, Next(w.s), Outcome{Result: r}); err == nil {
			t.Errorf("setup accepted %T", r)
		}
	}
	w.prepare("b")
	if _, err := Advance(w.s, Next(w.s), Outcome{Result: QuestionsAsked{}}); err == nil {
		t.Error("an empty question round was accepted")
	}
	w.advance(DesignWritten{})
	w.must(RequestChanges{1, []NewComment{{"", "x"}}})
	if _, err := Advance(w.s, Next(w.s), Outcome{Result: DesignWritten{}}); err == nil {
		t.Error("a comment without a response was accepted")
	}
}

// Changes must not share memory with the snapshot they came from, since the
// engine may still discard them.
func TestInputIsNotModified(t *testing.T) {
	w := newWorld(t)
	w.prepare("b")
	w.advance(QuestionsAsked{Questions: []Question{{Text: "?"}}})
	if _, err := Apply(w.s, Command{Request: SubmitAnswers{1, map[string]string{w.s.Round.Questions[0].ID: "a"}}}); err != nil {
		t.Fatal(err)
	}
	if w.s.Round.Questions[0].Answer != "" || !w.s.Round.AnsweredAt.IsZero() {
		t.Error("Apply changed the round")
	}
	w.must(SubmitAnswers{Round: 1})
	w.advance(DesignWritten{})
	w.must(RequestChanges{1, []NewComment{{"", "x"}}})
	c := w.s.Revision.Comments[0]
	if _, err := Advance(w.s, Next(w.s), Outcome{Result: DesignWritten{Responses: []Response{{ID: c.ID, Note: "n"}}}}); err != nil {
		t.Fatal(err)
	}
	if w.s.Revision.Comments[0].ResponseNote != "" {
		t.Error("Advance changed the comments")
	}
}

func TestTransitionsAreRepeatable(t *testing.T) {
	w := newWorld(t)
	same := func(f func() (Change, error)) {
		t.Helper()
		a, err := f()
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := f(); !reflect.DeepEqual(a, b) {
			t.Errorf("got two different changes:\n%+v\n%+v", a, b)
		}
		w.commit(a)
	}
	advance := func(r Result) {
		t.Helper()
		same(func() (Change, error) { return Advance(w.s, Next(w.s), Outcome{Now: t0, Result: r}) })
	}
	advance(RepoPrepared{"b"})
	advance(WorkResult{Action: MeasureBaseline})
	advance(QuestionsAsked{Questions: []Question{{Text: "a"}, {Text: "b"}}})
	w.must(SubmitAnswers{Round: 1})
	advance(QuestionsAsked{Questions: []Question{{Text: "a"}}})
	w.must(SubmitAnswers{Round: 2})
	advance(DesignWritten{})
	same(func() (Change, error) {
		return Apply(w.s, Command{Now: t0, Request: RequestChanges{1, []NewComment{{"", "x"}, {"", "x"}}}})
	})
	cs := w.s.Revision.Comments
	if cs[0].ID == cs[1].ID {
		t.Error("two comments share an id")
	}
	advance(DesignWritten{Responses: []Response{{ID: cs[0].ID}, {ID: cs[1].ID}}})
	w.must(Approve{Revision: 2})
	advance(DesignPublished{"d"})
	advance(TasksWritten{Tasks: make([]Document, 2)})
	advance(TaskStarted{})
	w.implement()
	advance(Reviewed{Findings: []Finding{defect, defect}})
	w.implement()
	advance(Reviewed{Findings: []Finding{defect}})
	ids := map[string]bool{}
	for _, f := range w.s.Findings {
		ids[f.ID] = true
	}
	if len(ids) != 3 || w.s.Tasks[0].ID == w.s.Tasks[1].ID {
		t.Errorf("ids are not unique: %v", ids)
	}
}

func TestCancellingClearsTheError(t *testing.T) {
	w := newWorld(t)
	w.advance(Failed{Kind: FailureFatal, Message: "no access"})
	w.must(Cancel{})
	if w.s.Project.Error != "" {
		t.Errorf("error left: %q", w.s.Project.Error)
	}
}

func TestDeliveredMustFitTheKind(t *testing.T) {
	none, text, full, blank, blankURL := Delivered{}, Delivered{PRTitle: "t", PRBody: "b"}, Delivered{"u", "t", "b"}, Delivered{" ", " ", "\n"}, Delivered{" ", "t", "b"}
	for kind, want := range map[DeliveryKind]Delivered{DeliveryDryRun: text, DeliveryPullRequest: full} {
		for _, r := range []Delivered{none, text, full, blank, blankURL} {
			s := Snapshot{Project: Project{Phase: PhaseCompleted, State: StateActive, Delivery: kind, Brief: "b", AcceptedBuild: 1, AcceptedSHA: "promoted",
				Work: &Work{Stage: WorkFinished, Operation: PublishWork, Unpublished: []int{1}, Batches: []Batch{{Build: 1, Decision: BatchAccepted}}}}}
			c, err := Advance(s, Next(s), Outcome{Result: r})
			if (err == nil) != (r == want) {
				t.Errorf("%s with %+v: %v", kind, r, err)
			}
			if err == nil && (c.Project.PRURL != r.PRURL || c.Project.PRBody != r.PRBody) {
				t.Errorf("%s: not saved", kind)
			}
		}
	}
}

func TestCorrectionOnFinalResponse(t *testing.T) {
	for _, scope := range []string{"task", "correctness", "cleanup"} {
		t.Run(scope, func(t *testing.T) {
			w := newWorld(t)
			w.startFirstTask(1)
			if scope != "task" {
				w.implement()
				w.advance(Reviewed{})
				w.advance(TaskFinalized{Commit: "task"})
				if scope == "cleanup" {
					w.advance(Reviewed{})
				}
			}
			for {
				task, _ := w.s.CurrentTask()
				if task.Status == TaskImplementing {
					if task.FinalResponse() {
						break
					}
					w.implement()
				}
				issue := defect
				if scope == "cleanup" {
					issue = cleanup
				}
				w.advance(Reviewed{Findings: []Finding{issue}})
			}
			task, _ := w.s.CurrentTask()
			finding := w.s.FindingsToAddress(task)[0]
			proposal := Implemented{Summary: "fixed", CheckpointSHA: "proposed", Corrections: []DesignEdit{{File: "overview.md", Summary: "Hint", Reason: "Playtest", Diff: "+hint"}}, Responses: []Response{{ID: finding.ID, Action: ResponseFixed}}}
			w.advance(proposal)
			w.expect(PhaseImplementation, StateActive, ReviewCorrection)
			w.advance(Failed{Kind: FailureRetryable, Message: "missing decision"})
			w.expect(PhaseImplementation, StateActive, ReviewCorrection)
			w.advance(CorrectionReview{Decision: CorrectionRejected, Reason: "insufficient evidence"})
			w.expect(PhaseImplementation, StateActive, DoImplement)
			if w.s.SavedCommit() != task.CheckpointSHA || w.s.FindingsToAddress(task)[0].ResponseAction != "" {
				t.Fatal("rejection advanced the checkpoint or answered the finding")
			}
			proposal.CheckpointSHA = "approved"
			w.advance(proposal)
			w.expect(PhaseImplementation, StateActive, ReviewCorrection)
			w.advance(CorrectionReview{Decision: CorrectionApproved, Reason: "verified"})
			if scope == "correctness" {
				w.expect(PhaseImplementation, StateActive, DoReview)
			} else {
				w.expect(PhaseImplementation, StateActive, FinalizeTask)
			}
			if w.s.SavedCommit() != "approved" || w.s.Findings[len(w.s.Findings)-1].ResponseAction != ResponseFixed {
				t.Fatalf("approved response lost: %+v", w.s)
			}
		})
	}
}

func TestCorrectionRequiresOwner(t *testing.T) {
	w := newWorld(t)
	w.startFirstTask(1)
	w.advance(Implemented{CheckpointSHA: "new", OwnerQuestion: "Change a requirement?", Corrections: []DesignEdit{{File: "overview.md"}}})
	w.advance(CorrectionReview{Decision: CorrectionApproved, Reason: "Reviewer is satisfied"})
	w.expect(PhaseImplementation, StateWaiting, Wait)
	if !slices.Contains(w.s.AllowedOperations(), ApproveCorrection) {
		t.Fatal("no owner decision")
	}
	req := Operate{Operation: ApproveCorrection, Proposal: "new", Version: w.s.Project.Version - 1}
	if err := w.apply(req); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale decision: %v", err)
	}
	w.must(Operate{Operation: DiscardBatch, Version: w.s.Project.Version})
	c := w.s.Project.Work.Current()
	if c.PendingImplementation != nil || c.LastCorrection().State != CorrectionDiscarded {
		t.Fatal("discard left a pending correction")
	}
}

func TestRepeatedCorrectionRejection(t *testing.T) {
	w := newWorld(t)
	w.startFirstTask(1)
	for range MaxAttempts {
		w.advance(Implemented{CheckpointSHA: "new", Corrections: []DesignEdit{{File: "overview.md"}}})
		w.advance(CorrectionReview{Decision: CorrectionRejected, Reason: "Not justified"})
	}
	w.expect(PhaseImplementation, StateFailed, Wait)
	w.must(Retry{Guidance: "Withdraw the edit."})
	w.expect(PhaseImplementation, StateActive, DoImplement)
	w.implement()
	w.expect(PhaseImplementation, StateActive, DoReview)
}
