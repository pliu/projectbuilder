package project

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Outcome is what came of performing an action.
type Outcome struct {
	Now    time.Time
	Run    *Run // the turn that led to it; nil for actions without an agent
	Result Result
}

// Result is one of the types below. Any action can end in Failed. Every other
// result comes from one kind of action.
type Result any

type (
	RepoPrepared   struct{ BaseSHA string }
	QuestionsAsked struct {
		Questions []Question // ids are assigned by Advance
		Checks    []BaselineCheck
	}
	DesignWritten struct {
		Checks    []BaselineCheck
		Summary   string
		Documents []Document
		Responses []Response // one for each comment on the previous revision
	}
	DesignPublished struct{ Commit string }
	TasksWritten    struct {
		Tasks  []Document
		Counts []int
	}
	TaskStarted struct{ BaseSHA string }
	Implemented struct {
		Summary       string
		CheckpointSHA string
		Responses     []Response // one for each finding to address
	}
	// Reviewed carries every problem that is still open. Ids, the stage and
	// the iteration are assigned by Advance.
	Reviewed struct {
		Summary  string
		Findings []Finding
	}
	TaskFinalized struct{ Commit string }
	// BuildPromoted means that the owner's repo has the finished build.
	BuildPromoted struct{}
	// Delivered describes the pull request, if there is one. In a dry run only
	// the title and body are set.
	Delivered struct{ PRURL, PRTitle, PRBody string }
	Failed    struct {
		Kind    FailureKind
		Message string
		RetryAt time.Time // for FailureLimited
	}
)

// FailureKind decides what happens after a failure.
type FailureKind string

const (
	// FailureRetryable is tried again automatically, up to MaxAttempts.
	FailureRetryable FailureKind = "retryable"
	// FailureFatal needs a human: the agent is blocked or unavailable, or
	// credentials were rejected.
	FailureFatal FailureKind = "fatal"
	// FailureLimited is a usage limit. The action is repeated after RetryAt.
	FailureLimited FailureKind = "limited"
)

// origin returns the action a successful result comes from. Types that are not
// listed above give Wait, which no result can come from.
func origin(r Result) ActionKind {
	switch r.(type) {
	case ImprovementResult:
		return r.(ImprovementResult).Action
	case RepoPrepared:
		return PrepareRepo
	case QuestionsAsked, DesignWritten:
		return RunPlanner
	case DesignPublished:
		return PublishDesign
	case TasksWritten:
		return DoBreakdown
	case TaskStarted:
		return StartTask
	case Implemented:
		return DoImplement
	case Reviewed:
		return DoReview
	case TaskFinalized:
		return FinalizeTask
	case ProductReview:
		return EvaluateProduct
	case BuildPromoted:
		return PromoteBuild
	case Delivered:
		return Deliver
	}
	return Wait
}

// summary describes a turn's result for its run record.
func summary(r Result) string {
	switch r := r.(type) {
	case ProductReview:
		return r.Report()
	case ImprovementResult:
		return r.Summary
	case QuestionsAsked:
		return "Asked " + count(len(r.Questions), "question")
	case DesignWritten:
		return r.Summary
	case TasksWritten:
		return "Wrote " + count(len(r.Tasks), "task")
	case Implemented:
		return r.Summary
	case Reviewed:
		return r.Summary
	}
	return ""
}

// Advance returns the change that follows from an action's outcome. It returns
// ErrConflict if the action is no longer the next one, and another error if the
// result does not fit the action.
func Advance(s Snapshot, a Action, o Outcome) (Change, error) {
	if a != Next(s) || a.Kind == Wait {
		return Change{}, fmt.Errorf("%w: %s is not the next action", ErrConflict, a.Kind)
	}
	b := begin(s, ActorSystem, o.Now)
	f, failed := o.Result.(Failed)
	if failed {
		b.fail(f)
	} else {
		if origin(o.Result) != a.Kind {
			return Change{}, fmt.Errorf("%s cannot result in %T", a.Kind, o.Result)
		}
		if err := b.succeed(s, o.Result); err != nil {
			return Change{}, err
		}
		b.Project.Attempt, b.Project.Error = 0, ""
		if a.IsTurn() {
			// Guidance is meant for an agent, so other steps don't use it up.
			b.Project.Guidance = ""
		}
	}
	if o.Run != nil {
		run := *o.Run
		run.Finish(o.Result, o.Now)
		b.Run = &run
	}
	return b.Change, nil
}

func (b *builder) fail(f Failed) {
	p := &b.Project
	if f.Kind == FailureLimited {
		b.event(EventLimited, "Usage limit reached: %s", f.Message)
		return
	}
	p.Attempt++
	if f.Kind == FailureRetryable && p.Attempt < MaxAttempts {
		b.event(EventAttemptFailed, "Attempt %d of %d failed: %s", p.Attempt, MaxAttempts, f.Message)
		return
	}
	p.State, p.Error = StateFailed, f.Message
	b.event(EventFailed, "Failed during %s: %s", p.Phase, f.Message)
}

// Finish records a terminal result, whether the turn ran alone or in parallel.
func (run *Run) Finish(result Result, now time.Time) {
	run.FinishedAt = now
	f, _ := result.(Failed)
	run.Summary, run.Error = summary(result), f.Message
	switch f.Kind {
	case "":
		run.Status = RunSucceeded
	case FailureLimited:
		run.Status, run.NotBefore = RunLimited, f.RetryAt
	default:
		run.Status = RunFailed
	}
}

func (b *builder) succeed(s Snapshot, result Result) error {
	p := &b.Project
	switch r := result.(type) {
	case ImprovementResult:
		return b.advanceImprovement(s, r)
	case RepoPrepared:
		p.BaseSHA, p.AcceptedSHA, p.Phase = r.BaseSHA, r.BaseSHA, PhasePlanning
		b.event(EventRepoReady, "Repository ready")
		if i := p.Improvement; i != nil && i.Stage == ImprovementSetup {
			p.Phase = PhaseCompleted
			b.startImprovement(i.Current().Settings, r.BaseSHA)
			b.event(EventImprovement, "Assessing the imported repository at %s", r.BaseSHA)
		}
	case QuestionsAsked:
		p.recordChecks(RunPlanner, r.Checks)
		return b.ask(s, r)
	case DesignWritten:
		p.recordChecks(RunPlanner, r.Checks)
		return b.design(s, r)
	case DesignPublished:
		p.DesignCommit = r.Commit
		if p.BuildsBatch() && p.Improvement.Current().RevisionBase != "" {
			c := p.Improvement.Current()
			b.repairBatch(s, "Implement revised design", c.Feedback[len(c.Feedback)-1])
			b.Tasks[0].CheckpointSHA = r.Commit
		}
		b.event(EventDesignPublished, "Committed the approved design")
	case TasksWritten:
		if len(r.Tasks) == 0 {
			return errors.New("the breakdown has no tasks")
		}
		if p.BuildsBatch() {
			if err := b.assignTasks(s, r); err != nil {
				return err
			}
		}
		for _, d := range r.Tasks {
			b.appendTask(s, d, "")
		}
		p.Phase = PhaseImplementation
		b.event(EventTasksReady, "Planned %s", count(len(r.Tasks), "task"))
	case ProductReview:
		return b.reviewProduct(s, r)
	case BuildPromoted:
		p.AcceptedBuild, p.AcceptedSHA = s.BuildNumber(), s.SavedCommit()
		switch {
		case p.Improvement != nil && len(p.Improvement.Unpublished) > 0:
			p.hold(s.BuildNumber())
			b.finish(PhaseCompleted)
			b.event(EventCompleted, "Kept build %d local with pending improvements until explicit publication", s.BuildNumber())
		case !p.published():
			b.finish(PhaseCompleted)
			b.event(EventCompleted, "%s", completions[p.Delivery])
		default:
			b.event(EventDeliveryStarted, "Updated the project repo to build %d", s.BuildNumber())
		}
	case Delivered:
		if err := p.recordDelivery(r); err != nil {
			return err
		}
		if p.Improvement.Publishing() {
			if target := s.Accepted(); target.Number < s.BuildNumber() {
				target.PRURL, target.PRTitle, target.PRBody = p.PRURL, p.PRTitle, p.PRBody
				b.Publication = &target
				p.PRURL, p.PRTitle, p.PRBody = "", "", ""
			}
			p.endOperation()
			b.event(EventImprovement, "Delivered the accepted improvements")
			break
		}
		b.finish(PhaseCompleted)
		b.event(EventCompleted, "%s", completions[p.Delivery])
	case TaskStarted, Implemented, Reviewed, TaskFinalized:
		t, _ := s.CurrentTask() // it exists, since Next took the action from it
		if err := b.advanceTask(s, &t, r); err != nil {
			return err
		}
		b.Tasks = []Task{t}
		if t.IsBuildReview() {
			break
		}
		if p.BuildsBatch() {
			b.trackItem(s, t)
		}
		if t.Finished() && t.Number == s.Tasks[len(s.Tasks)-1].Number {
			if p.BuildsBatch() && !p.Improvement.Current().changed() {
				b.finishBatch(BatchNoChange, "No product changes to apply", false)
			} else {
				b.startBuildReview(s, t)
			}
		}
	}
	return nil
}

func (p *Project) recordDelivery(r Delivered) error {
	if err := r.check(p.Delivery); err != nil {
		return err
	}
	p.clearAttempt()
	p.PRURL, p.PRTitle, p.PRBody = r.PRURL, r.PRTitle, r.PRBody
	if p.Improvement != nil {
		p.Improvement.Unpublished = nil
	}
	return nil
}

// check makes sure that the pull request is described as far as the kind of
// delivery requires, and not at all if there is none.
func (r Delivered) check(d DeliveryKind) error {
	hasText := d == DeliveryDryRun || d == DeliveryPullRequest
	hasURL := d == DeliveryPullRequest
	fits := func(value string, required bool) bool {
		if required {
			return strings.TrimSpace(value) != ""
		}
		return value == ""
	}
	if !fits(r.PRTitle, hasText) || !fits(r.PRBody, hasText) || !fits(r.PRURL, hasURL) {
		return fmt.Errorf("the pull request details do not fit the delivery kind %s", d)
	}
	return nil
}

var completions = map[DeliveryKind]string{
	DeliveryNone:        "Completed; the work is on the main branch",
	DeliveryLocalBranch: "Completed; the work is on its local branch",
	DeliveryDryRun:      "Completed; a pull request was prepared but not opened",
	DeliveryPullRequest: "Completed; opened a pull request",
}

func (b *builder) ask(s Snapshot, r QuestionsAsked) error {
	if len(r.Questions) == 0 {
		return errors.New("the question round is empty")
	}
	round := QuestionRound{ProjectID: b.Project.ID, Number: 1, CreatedAt: b.now}
	if s.Round != nil {
		round.Number = s.Round.Number + 1
	}
	round.ID = derivedID(round.ProjectID, "round", round.Number)
	for i, q := range r.Questions {
		q.ID, q.Answer = derivedID(round.ID, "question", i), ""
		round.Questions = append(round.Questions, q)
	}
	b.Round = &round
	b.Project.State = StateWaiting
	b.event(EventQuestionsAsked, "Question round %d has %s", round.Number, count(len(round.Questions), "question"))
	return nil
}

func (b *builder) design(s Snapshot, r DesignWritten) error {
	p := &b.Project
	p.CurrentRevision++
	if current := s.BuildRevision(); current != nil && len(current.Comments) > 0 {
		previous := *current
		answers, err := byID(r.Responses)
		if err != nil {
			return err
		}
		previous.Comments = slices.Clone(previous.Comments)
		for i := range previous.Comments {
			c := &previous.Comments[i]
			a, ok := answers[c.ID]
			if !ok {
				return fmt.Errorf("comment %s has no response", c.ID)
			}
			delete(answers, c.ID)
			c.ResponseAction, c.ResponseNote, c.ResponseRevision = a.Action, a.Note, p.CurrentRevision
		}
		if len(answers) > 0 {
			return errors.New("there are responses to unknown comments")
		}
		b.Revisions = append(b.Revisions, previous)
	} else if len(r.Responses) > 0 {
		return errors.New("there are responses to unknown comments")
	}
	b.Revisions = append(b.Revisions, DesignRevision{
		ProjectID: p.ID, Number: p.CurrentRevision, Summary: r.Summary, Documents: r.Documents,
		CreatedAt: b.now, Decision: DecisionPending,
	})
	p.Phase, p.State = PhaseApproval, StateWaiting
	if p.BuildsBatch() && p.Improvement.Current().Settings.Delegated {
		p.Improvement.Stage, p.State = ImprovementScope, StateActive
	}
	b.event(EventDesignReady, "Design revision %d is ready for review", p.CurrentRevision)
	return nil
}

func (b *builder) advanceTask(s Snapshot, t *Task, result Result) error {
	switch r := result.(type) {
	case TaskStarted:
		t.Status, t.Iteration = TaskImplementing, 1
		t.BaseSHA, t.CheckpointSHA = r.BaseSHA, r.BaseSHA
		b.event(EventTaskStarted, "Started task %d: %s", t.Number, t.Title)
	case Implemented:
		answers, err := byID(r.Responses)
		if err != nil {
			return err
		}
		for _, f := range s.FindingsToAddress(*t) {
			a, ok := answers[f.ID]
			if !ok {
				return fmt.Errorf("finding %s has no response", f.ID)
			}
			delete(answers, f.ID)
			f.ResponseAction, f.ResponseNote = a.Action, a.Note
			b.Findings = append(b.Findings, f)
		}
		if len(answers) > 0 {
			return errors.New("there are responses to unknown findings")
		}
		t.PreviousCheckpointSHA = t.CheckpointSHA
		t.Status, t.CheckpointSHA, t.ImplementerSummary = TaskReviewing, r.CheckpointSHA, r.Summary
		final := t.FinalResponse()
		if final && !t.IsBuildReview() {
			t.Iteration = t.Stage.MaxIterations() // the round whose findings it answered
			b.event(EventTaskImplemented, "Responded to the last %s review of %s", t.Stage, t.Label())
		} else {
			b.event(EventTaskImplemented, "Implemented changes for %s, %s iteration %d", t.Label(), t.Stage, t.Iteration)
		}
		if final {
			t.finishStage(s)
		} else if t.IsBuildReview() {
			t.Iteration++
		}
	case Reviewed:
		return b.review(s, t, r)
	case TaskFinalized:
		t.Status, t.CommitSHA = TaskDone, r.Commit
		// The task is finished either way, so its open findings don't change.
		for _, f := range s.OpenFindings(*t) {
			if f.Kind == KindDefect {
				t.Status = TaskDoneWithIssues
			}
		}
		if t.Status == TaskDone {
			b.event(EventTaskFinished, "Finished %s", t.Label())
		} else {
			b.event(EventTaskFinished, "Finished %s with open issues", t.Label())
		}
	}
	return nil
}

// FindingKind normalizes correctness reviews and permits cleanup regressions
// only after the implementer has made a cleanup pass.
func (t Task) FindingKind(kind FindingKind) (FindingKind, bool) {
	if t.Stage == StageCorrectness {
		return KindDefect, true
	}
	return kind, t.Stage == StageCleanup && (kind == KindCleanup || (kind == KindDefect && t.Iteration > 1))
}

func (b *builder) review(s Snapshot, t *Task, r Reviewed) error {
	for i, f := range r.Findings {
		kind, valid := t.FindingKind(f.Kind)
		if !valid {
			return fmt.Errorf("finding %q has invalid kind %q for %s iteration %d", f.Title, f.Kind, t.Stage, t.Iteration)
		}
		f.Kind = kind
		f.ID = derivedID(t.ID, "finding/"+string(t.Stage), t.Iteration, i)
		f.TaskID, f.Stage, f.Iteration = t.ID, t.Stage, t.Iteration
		f.ResponseAction, f.ResponseNote = "", ""
		b.Findings = append(b.Findings, f)
	}
	b.event(EventTaskReviewed, "Reviewed %s, %s iteration %d: %s",
		t.Label(), t.Stage, t.Iteration, count(len(r.Findings), "finding"))

	switch {
	case len(r.Findings) == 0:
		t.finishStage(s)
	case t.IsBuildReview():
		// Build rounds start with review and end with the response.
		t.Status = TaskImplementing
	default:
		// Numbered tasks start the next round with implementation. After the
		// last review, it only responds to the findings.
		t.Status, t.Iteration = TaskImplementing, t.Iteration+1
	}
	return nil
}

// finishStage moves a build review on to cleanup, except after a repair.
func (t *Task) finishStage(s Snapshot) {
	if t.IsBuildReview() && t.Stage == StageCorrectness && s.repairBase(*t) == "" {
		t.FinalCorrectnessRound = t.Iteration
		t.Stage, t.Iteration, t.Status = StageCleanup, 1, TaskReviewing
		return
	}
	t.Status = TaskFinalizing
}

func byID(rs []Response) (map[string]Response, error) {
	m := make(map[string]Response, len(rs))
	for _, r := range rs {
		if _, dup := m[r.ID]; dup {
			return nil, fmt.Errorf("%s has two responses", r.ID)
		}
		m[r.ID] = r
	}
	return m, nil
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (b *builder) appendTask(s Snapshot, doc Document, repair string) int {
	number := len(s.Tasks) + len(b.Tasks) + 1
	p := b.Project
	b.Tasks = append(b.Tasks, Task{ID: derivedID(p.ID, "task", number), ProjectID: p.ID, Number: number,
		Document: doc, RepairBrief: repair, Status: TaskPending, Stage: StageCorrectness})
	return number
}
