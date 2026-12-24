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

// ReviewedWork is authoritative for outstanding findings. Historical task
// findings remain visible on their original iterations after reassessment.
func (s Snapshot) ReviewedWork(tasks []Task) []Task {
	// A repair appends tasks to the same build. The previous full review
	// supersedes only the work it covered.
	for i := len(tasks) - 1; i >= 0; i-- {
		if r := s.ReviewAfter(tasks[i].Number); r.Finished() {
			return append([]Task{r}, tasks[i+1:]...)
		}
	}
	return tasks
}

// OpenDefects excludes optional cleanup work from release decisions.
func (s Snapshot) OpenDefects(t Task) []Finding {
	return slices.DeleteFunc(s.OpenFindings(t), func(f Finding) bool { return f.Kind != KindDefect })
}

func (s Snapshot) BuildDefects() []Finding {
	var defects []Finding
	for _, t := range s.ReviewedWork(s.BuildTasks()) {
		if t.Status != TaskRolledBack {
			defects = append(defects, s.OpenDefects(t)...)
		}
	}
	return defects
}

func (s Snapshot) Progress() Progress {
	tasks := s.ProgressTasks()
	p := Progress{TasksTotal: len(tasks)}
	for _, t := range tasks {
		if t.Finished() {
			p.TasksFinished++
		}
	}
	p.HasIssues = slices.ContainsFunc(s.ReviewedWork(tasks), func(t Task) bool { return t.Status == TaskDoneWithIssues })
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
	b.BuildReview = &r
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
		if t.Status != TaskRolledBack {
			sha = t.CommitSHA
		}
		if r := s.ReviewAfter(t.Number); r.IsBuildReview() {
			sha = cmp.Or(r.CommitSHA, r.CheckpointSHA)
		}
	}
	return sha
}
