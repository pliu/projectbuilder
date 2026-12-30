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
	return s.AcceptedTasks()
}

// AcceptedTasks returns the tasks of the accepted build. An imported baseline has none.
func (s Snapshot) AcceptedTasks() []Task {
	b := s.Accepted()
	if b.Number == s.BuildNumber() {
		return s.BuildTasks()
	}
	first := 0
	if b.Number > 1 {
		first = s.PreviousBuilds[b.Number-2].LastTask
	}
	return s.Tasks[first:b.LastTask]
}

// BuildRevision returns the latest design revision of the current brief, or nil if it has
// none yet. The last one of the project can belong to an earlier build.
func (s Snapshot) BuildRevision() *DesignRevision {
	if r := s.Revision; r != nil && r.Number > s.Previous().Revision {
		return r
	}
	return nil
}

func (s Snapshot) TaskBuild(number int) int {
	for _, b := range s.PreviousBuilds {
		if number <= b.LastTask {
			return b.Number
		}
	}
	return s.BuildNumber()
}

// Accepted is the result the next build starts from. It skips abandoned builds.
func (s Snapshot) Accepted() Build {
	var b Build
	if n := s.Project.AcceptedBuild; n == s.BuildNumber() {
		b = s.Build()
	} else if n > 0 {
		b = s.PreviousBuilds[n-1]
	}
	b.EndSHA = s.Project.AcceptedSHA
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
