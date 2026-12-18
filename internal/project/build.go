package project

import "time"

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
	b := Build{Number: s.BuildNumber(), Brief: p.Brief, StartSHA: p.BaseSHA,
		Revision: p.CurrentRevision, PRURL: p.PRURL, PRTitle: p.PRTitle, PRBody: p.PRBody, FinishedAt: p.FinishedAt}
	if s.Round != nil {
		b.LastRound = s.Round.Number
	}
	if len(s.Tasks) > 0 {
		last := s.Tasks[len(s.Tasks)-1]
		b.LastTask = last.Number
		if p.Phase == PhaseCompleted && last.Finished() && last.Number > s.Previous().LastTask {
			b.EndSHA = last.CommitSHA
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
