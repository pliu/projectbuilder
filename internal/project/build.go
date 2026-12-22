package project

import (
	"slices"
	"time"
)

// Build records a brief and the work it produced. Round, revision and task
// numbers keep increasing so old links and decisions stay unambiguous.
type Build struct {
	ProductReview                 *ProductReview
	Number                        int
	Brief                         string
	StartSHA, EndSHA              string
	LastRound, Revision, LastTask int
	PRURL, PRTitle, PRBody        string
	FinishedAt                    time.Time
}

// Previous returns the last completed build, or zero for a first build.
func (s Snapshot) Previous() Build {
	if len(s.PreviousBuilds) == 0 {
		return Build{}
	}
	return s.PreviousBuilds[len(s.PreviousBuilds)-1]
}

// BuildNumber identifies the current brief, including before its first revision.
func (s Snapshot) BuildNumber() int { return len(s.PreviousBuilds) + 1 }

// A repository imported for assessment has no brief or build yet. Its
// checked-out commit can be used even if the first session finds no work.
func (p Project) ImportOnly() bool {
	return p.Source == SourceGit && p.Improvement != nil && p.Brief == ""
}

// Build returns the current build, or the unnumbered imported baseline.
func (s Snapshot) Build() Build {
	p := s.Project
	if p.ImportOnly() {
		return Build{EndSHA: p.BaseSHA}
	}
	b := Build{ProductReview: p.ProductReview, Number: s.BuildNumber(), Brief: p.Brief, StartSHA: p.BaseSHA,
		Revision: p.CurrentRevision, PRURL: p.PRURL, PRTitle: p.PRTitle, PRBody: p.PRBody, FinishedAt: p.FinishedAt}
	if s.Round != nil {
		b.LastRound = s.Round.Number
	}
	if len(s.Tasks) > 0 {
		last := s.Tasks[len(s.Tasks)-1]
		b.LastTask = last.Number
		if p.Phase == PhaseCompleted && last.Finished() && last.Number > s.Previous().LastTask {
			b.EndSHA = s.ReviewAfter(last.Number).CommitSHA
		}
	}
	return b
}

// BuildTasks returns only tasks belonging to this brief.
func (s Snapshot) BuildTasks() []Task {
	if len(s.PreviousBuilds) == 0 {
		return s.Tasks
	}
	last := s.Previous().LastTask
	for i, t := range s.Tasks {
		if t.Number > last {
			return s.Tasks[i:]
		}
	}
	return nil
}

// ProgressTasks shows the accepted result between builds, including an
// imported baseline with no tasks. While building, report current progress.
func (s Snapshot) ProgressTasks() []Task {
	if s.Project.Phase != PhaseCompleted {
		return s.BuildTasks()
	}
	b := s.Accepted()
	if b.Number == 0 {
		return nil
	}
	if b.Number == s.BuildNumber() {
		return s.BuildTasks()
	}
	first := 0
	if b.Number > 1 {
		first = s.PreviousBuilds[b.Number-2].LastTask
	}
	return s.Tasks[first:b.LastTask]
}

func (s Snapshot) TaskBuild(number int) int {
	for _, b := range s.PreviousBuilds {
		if number <= b.LastTask {
			return b.Number
		}
	}
	return s.BuildNumber()
}

func (s Snapshot) RevisionBuild(number int) int {
	for _, b := range s.PreviousBuilds {
		if number <= b.Revision {
			return b.Number
		}
	}
	return s.BuildNumber()
}

// Accepted skips all abandoned attempts, including those stopped before breakdown.
func (s Snapshot) Accepted() Build {
	return s.acceptedFrom(s.Build())
}

func (s Snapshot) AcceptedPrevious() Build {
	return s.acceptedFrom(s.Previous())
}

func (s Snapshot) acceptedFrom(b Build) Build {
	if i := s.Project.Improvement; i != nil {
		for _, c := range slices.Backward(i.Cycles) {
			if c.Build == b.Number && c.Decision != CycleAccepted && b.Number > 0 {
				if b.Number == 1 {
					return Build{EndSHA: c.Base}
				}
				b = s.PreviousBuilds[b.Number-2]
			}
		}
	}
	return b
}

// LastPublication supplies the previous PR text even when intervening builds
// were kept local or rejected. A publish can update the current build in place.
func (s Snapshot) LastPublication() Build {
	if s.Project.PRBody != "" {
		return s.Build()
	}
	for _, b := range slices.Backward(s.PreviousBuilds) {
		if b.PRBody != "" {
			return b
		}
	}
	return Build{}
}
