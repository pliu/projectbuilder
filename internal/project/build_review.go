package project

import (
	"cmp"
	"fmt"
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
// to squash fixes. A checkpoint from before the upgrade may lack a predecessor.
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
	return !t.IsBuildReview() && t.Stage == StageCorrectness && t.Iteration > 1 && t.PreviousCheckpointSHA != ""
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
	if len(tasks) > 0 {
		if r := s.ReviewAfter(tasks[len(tasks)-1].Number); r.Finished() {
			return []Task{r}
		}
	}
	return tasks
}

func (s Snapshot) Progress() Progress {
	var p Progress
	tasks := s.ProgressTasks()
	for _, t := range tasks {
		p.Add(t)
	}
	if len(tasks) > 0 {
		if r := s.ReviewAfter(tasks[len(tasks)-1].Number); r.Finished() {
			p.HasIssues = r.Status == TaskDoneWithIssues
		}
	}
	return p
}

func (s Snapshot) reviewedCommit(last Task) string {
	if r := s.ReviewAfter(last.Number); r.Finished() {
		return r.CommitSHA
	}
	return last.CommitSHA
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
		sha = t.CommitSHA
		if r := s.ReviewAfter(t.Number); r.IsBuildReview() {
			sha = cmp.Or(r.CommitSHA, r.CheckpointSHA)
		}
	}
	return sha
}
