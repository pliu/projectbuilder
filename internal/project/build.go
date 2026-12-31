package project

import (
	"cmp"
	"slices"
	"time"
)

// Build records a brief and the work it produced. Round, revision and task
// numbers keep increasing so old links and decisions stay unambiguous.
type Build struct {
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

// HasBuild reports whether any build has begun. An assessment can end without one.
func (p Project) HasBuild() bool { return p.Brief != "" }

// Blank reports whether the project has nothing yet that agents could inspect.
func (p Project) Blank() bool { return p.Source == SourceNew && p.AcceptedBuild == 0 }

// Build returns the current build, or unnumbered what the project started from.
func (s Snapshot) Build() Build {
	p := s.Project
	if !p.HasBuild() {
		return Build{EndSHA: p.BaseSHA}
	}
	b := Build{Number: s.BuildNumber(), Brief: p.Brief, StartSHA: p.BaseSHA,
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

// DesignBase returns the commit that the design is added to.
func (p Project) DesignBase() string {
	if p.BuildsBatch() && p.Work.Current().RevisionBase != "" {
		return p.Work.Current().RevisionBase
	}
	return p.BaseSHA
}

// InCandidate reports whether the project's saved commit is only in the candidate. A build
// moves there when its design is committed, and its result is promoted when it is accepted.
func (p Project) InCandidate() bool {
	return p.Phase != PhaseCompleted && (p.DesignCommit != "" || p.DesignBase() != p.BaseSHA)
}

// published reports whether accepted builds can go out as a pull request, if only as a dry run.
func (p Project) published() bool {
	return p.Delivery == DeliveryPullRequest || p.Delivery == DeliveryDryRun
}

// hold keeps an accepted build local until the owner publishes it.
func (p *Project) hold(build int) {
	p.Work.Unpublished = append(p.Work.Unpublished, build)
}
