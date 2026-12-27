package project

import (
	"cmp"
	"fmt"
	"slices"
)

// Build reviews reuse the task review loop and its findings, but have their
// own identity, conversations and checkpoints. A repair extends the same
// build and gets a fresh review after its new last task.
func (t Task) IsBuildReview() bool { return t.AfterTask > 0 }

func (t Task) Label() string {
	if t.IsBuildReview() {
		return t.Title
	}
	return fmt.Sprintf("task %d", t.Number)
}

// ReviewBase selects the range to inspect, independently of the base used
// to squash fixes.
func (t Task) ReviewBase(p Project) string {
	if t.IsBuildReview() {
		return p.DesignCommit
	}
	if t.Incremental() {
		return t.PreviousCheckpointSHA
	}
	return t.BaseSHA
}

func (t Task) Incremental() bool {
	return !t.IsBuildReview() && t.Iteration > 1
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
		BaseSHA: last.CommitSHA, CheckpointSHA: last.CommitSHA, StartedAt: b.now,
	}
	b.Tasks = append(b.Tasks, r)
	b.task = 0
	b.event(EventTaskStarted, "Started full review of %s", r.Label())
}

// SavedCommit returns the commit that the project's next work starts from.
func (s Snapshot) SavedCommit() string {
	sha := cmp.Or(s.Project.DesignCommit, s.Project.BaseSHA)
	for _, t := range s.BuildTasks() {
		if !t.Finished() {
			return cmp.Or(t.CheckpointSHA, sha)
		}
		sha = t.CommitSHA
		if r := s.ReviewAfter(t.Number); r.IsBuildReview() {
			sha = cmp.Or(r.CommitSHA, r.CheckpointSHA)
		}
	}
	return sha
}
