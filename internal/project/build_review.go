package project

import (
	"fmt"
	"slices"
)

// Build reviews reuse the task review loop and its findings, but have their
// own identity, conversations and checkpoints. A repair extends the same
// build and gets a review of its own after its new last task.
func (t Task) IsBuildReview() bool { return t.AfterTask > 0 }

func (t Task) Label() string {
	if t.IsBuildReview() {
		return t.Title
	}
	return fmt.Sprintf("task %d", t.Number)
}

// ReviewScope says what a review covers. Without either flag, that is one
// change: a task or a repair.
type ReviewScope struct {
	Base  string // start of the diff, independent of the base used to squash fixes
	Whole bool   // the entire repository, with the diff as context
	Fixes bool   // only what changed since the last review
}

// maxAuditRounds limits how often each stage of a build review repeats its full
// scope. The second time can still find what the first one missed.
const maxAuditRounds = 2

func (s Snapshot) ReviewScope(t Task) ReviewScope {
	full := 1
	if t.IsBuildReview() {
		full = maxAuditRounds
	}
	if t.Iteration > full {
		return ReviewScope{Base: t.PreviousCheckpointSHA, Fixes: true}
	}
	if !t.IsBuildReview() {
		return ReviewScope{Base: t.BaseSHA}
	}
	if base := s.repairBase(t); base != "" {
		return ReviewScope{Base: base}
	}
	return ReviewScope{Base: s.Project.DesignCommit, Whole: true}
}

// correctsBuild reports whether a task only repairs what the build reviews have
// covered. A repair that starts from the approved design implements it instead,
// for example after a revision.
func (s Snapshot) correctsBuild(t Task) bool {
	return t.IsRepair() && t.BaseSHA != s.Project.DesignCommit
}

// repairBase returns the commit up to which an earlier review has covered the
// build, if only a repair was added since.
func (s Snapshot) repairBase(review Task) string {
	tasks := s.BuildTasks()
	i := slices.IndexFunc(tasks, func(t Task) bool { return t.Number == review.AfterTask })
	if i < 0 || !s.correctsBuild(tasks[i]) {
		return ""
	}
	last := s.LastReview(tasks[:i])
	hasFindings := func(stage Stage, iteration int) bool {
		return slices.ContainsFunc(s.Findings, func(f Finding) bool {
			return f.TaskID == last.ID && f.Stage == stage && f.Iteration == iteration
		})
	}
	// No reviewer has seen the response to the last round of the review, and none has
	// checked the response to the last correctness round for defects.
	if hasFindings(last.Stage, last.Iteration) || hasFindings(StageCorrectness, last.FinalCorrectnessRound) {
		return last.BaseSHA
	}
	return last.CommitSHA
}

// FinalResponse reports whether the implementer's turn ends the stage, with no
// review after it. A build round ends with its response. A numbered task starts
// each round with one, so its last response comes after the last round.
func (t Task) FinalResponse() bool {
	if t.IsBuildReview() {
		return t.Iteration >= t.Stage.MaxIterations()
	}
	return t.Iteration > t.Stage.MaxIterations()
}

func (s Snapshot) ReviewAfter(number int) Task {
	for _, r := range s.BuildReviews {
		if r.AfterTask == number {
			return r
		}
	}
	return Task{}
}

// LastReview returns the newest finished review of these tasks, or a zero Task.
// Numbered tasks settle their own findings, so only a build review can leave
// some open. A repair appends tasks, which the next review then covers.
func (s Snapshot) LastReview(tasks []Task) Task {
	for _, t := range slices.Backward(tasks) {
		if r := s.ReviewAfter(t.Number); r.Finished() {
			return r
		}
	}
	return Task{}
}

// OpenDefects excludes optional cleanup work from release decisions.
func (s Snapshot) OpenDefects(t Task) []Finding {
	return slices.DeleteFunc(s.OpenFindings(t), func(f Finding) bool { return f.Kind != KindDefect })
}

// BuildDefects returns what the last full review left open. Until a build has one,
// that is the review of the accepted build that it started from.
func (s Snapshot) BuildDefects() []Finding {
	review := s.LastReview(s.BuildTasks())
	if review.ID == "" {
		review = s.ReviewAfter(s.Accepted().LastTask)
	}
	return s.OpenDefects(review)
}

func (s Snapshot) Progress() Progress {
	tasks := s.ProgressTasks()
	p := Progress{TasksTotal: len(tasks)}
	for _, t := range tasks {
		if t.Finished() {
			p.TasksFinished++
		}
	}
	p.HasIssues = s.LastReview(tasks).Status == TaskDoneWithIssues
	if s.Project.Phase == PhaseCompleted {
		accepted := s.Project.AcceptedBatch(s.Project.AcceptedBuild)
		p.HasIssues = p.HasIssues || accepted != nil && accepted.FailedEvaluation() != ""
	}
	return p
}

// FinalReview returns the review covering all tasks of the current build.
func (s Snapshot) FinalReview() Task {
	tasks := s.BuildTasks()
	if len(tasks) == 0 {
		return Task{}
	}
	return s.ReviewAfter(tasks[len(tasks)-1].Number)
}

func (b *builder) startBuildReview(s Snapshot, last Task) {
	r := Task{
		ID: derivedID(last.ID, "build-review", s.BuildNumber()), ProjectID: last.ProjectID,
		AfterTask: last.Number, Document: Document{Title: fmt.Sprintf("build %d", s.BuildNumber())},
		Status: TaskReviewing, Stage: StageCorrectness, Iteration: 1,
		BaseSHA: last.CommitSHA, CheckpointSHA: last.CommitSHA,
	}
	b.Tasks = append(b.Tasks, r)
	b.task = 0
	scope := "full review"
	if s.correctsBuild(last) {
		scope = "review of the repair"
	}
	b.event(EventTaskStarted, "Started %s of %s", scope, r.Label())
}
