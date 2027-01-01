package project

import (
	"slices"
	"time"
)

// Records is everything that a project's history is assembled from. Runs must
// be in creation order and events in ID order.
type Records struct {
	Project        Project
	PreviousBuilds []Build
	Rounds         []QuestionRound
	Revisions      []DesignRevision
	Tasks          []Task
	BuildReviews   []Task
	Findings       []Finding
	Runs           []Run
	Events         []Event
}

// HistoryEntry contains one exchange and, for planning, the turn that produced it.
type HistoryEntry struct {
	Planner   *Run
	At        time.Time
	Round     *QuestionRound
	Revision  *DesignRevision
	Iteration *TaskIteration
	Event     *Event // a failure, or a retry with its guidance
}

// TaskIteration groups a task implementation with its review, or a build
// review with the implementation responding to it. Clean build rounds have
// no implementer.
type TaskIteration struct {
	ReviewComplete bool
	Task           Task
	Stage          Stage
	Iteration      int
	Implementer    *Run
	Reviewers      []Run
	Findings       []Finding
}

// Snapshot selects the current workflow state from a single read.
func (r Records) Snapshot() Snapshot {
	s := Snapshot{Project: r.Project, PreviousBuilds: r.PreviousBuilds, Tasks: r.Tasks, BuildReviews: r.BuildReviews, Findings: r.Findings}
	if n := len(r.Rounds); n > 0 {
		s.Round = &r.Rounds[n-1]
	}
	if n := len(r.Revisions); n > 0 {
		s.Revision = &r.Revisions[n-1]
	}
	return s
}

// Suspended returns the IDs of the attempts that the project's current turn continues, one for
// each agent. It is also meant for a paused project.
func (r Records) Suspended() []string {
	s := r.Snapshot()
	s.Project.State = StateActive
	a := Next(s)
	if !a.Resumable() {
		return nil
	}
	next := NewRun(s, a, time.Time{})
	var out []string
	seen := map[string]bool{}
	for _, run := range r.Runs {
		if seen[run.Agent] {
			continue
		}
		seen[run.Agent] = true
		next.Agent = run.Agent // a full build review has several
		if last, _, ok := Suspension(r.Runs, next); ok {
			out = append(out, last.ID)
		}
	}
	return out
}

// linkPlanners sets the turn behind each round and revision, which entries lists
// in that order. Each successful planner turn commits exactly one of them and its
// event in the same transaction, so the runs and events are in the same order.
func (r Records) linkPlanners(entries []HistoryEntry) {
	var plans []*Run
	for i, run := range r.Runs {
		if run.Kind == RunPlan && run.Status == RunSucceeded {
			plans = append(plans, &r.Runs[i])
		}
	}
	round, revision := 0, len(r.Rounds)
	link := func(next *int) {
		entries[*next].Planner, plans = plans[0], plans[1:]
		*next++
	}
	for _, e := range r.Events {
		switch e.Type {
		case EventQuestionsAsked:
			link(&round)
		case EventDesignReady:
			link(&revision)
		}
	}
}

// History returns the project's exchanges, oldest first.
func (r Records) History() []HistoryEntry {
	var out []HistoryEntry
	for i := range r.Rounds {
		out = append(out, HistoryEntry{At: r.Rounds[i].CreatedAt, Round: &r.Rounds[i]})
	}
	for i := range r.Revisions {
		out = append(out, HistoryEntry{At: r.Revisions[i].CreatedAt, Revision: &r.Revisions[i]})
	}
	r.linkPlanners(out)
	out = append(out, r.iterations("")...)
	for i, e := range r.Events {
		if e.Type == EventFailed || e.Type == EventRetried {
			out = append(out, HistoryEntry{At: e.CreatedAt, Event: &r.Events[i]})
		}
	}
	slices.SortStableFunc(out, func(a, b HistoryEntry) int { return a.At.Compare(b.At) })
	return out
}

// addReview keeps one report per agent. An agent reviews a round again if the
// output of its first report was lost, and then only the newest one counts.
func addReview(reports []Run, r Run) []Run {
	if i := slices.IndexFunc(reports, func(old Run) bool { return old.Agent == r.Agent }); i >= 0 {
		reports[i] = r
		return reports
	}
	return append(reports, r)
}

// CurrentReviews returns the reports that count for the task's current round, out
// of runs in creation order.
func (t Task) CurrentReviews(runs []Run) []Run {
	var out []Run
	for _, r := range runs {
		if r.TaskID == t.ID && r.Kind == RunReview && r.Stage == t.Stage && r.Iteration == t.Iteration && r.Status == RunSucceeded {
			out = addReview(out, r)
		}
	}
	return out
}

type iterationKey struct {
	task      string
	stage     Stage
	iteration int
}

// TaskIterations returns only the review history for the given task.
func (r Records) TaskIterations(id string) []TaskIteration {
	var out []TaskIteration
	for _, h := range r.iterations(id) {
		out = append(out, *h.Iteration)
	}
	return out
}

// iterations groups the successful turns on tasks. Failed attempts are not part
// of the conversation; they are in the list of runs.
func (r Records) iterations(taskID string) []HistoryEntry {
	tasks := map[string]Task{}
	for _, t := range r.Tasks {
		tasks[t.ID] = t
	}
	for _, t := range r.BuildReviews {
		tasks[t.ID] = t
	}
	var out []HistoryEntry
	byKey := map[iterationKey]*TaskIteration{}
	for i := range r.Runs {
		run := &r.Runs[i]
		if run.Kind == RunScope || run.TaskID == "" || run.Status != RunSucceeded || (taskID != "" && run.TaskID != taskID) {
			continue
		}
		k := iterationKey{run.TaskID, run.Stage, run.Iteration}
		it := byKey[k]
		if it == nil {
			it = &TaskIteration{Task: tasks[run.TaskID], Stage: run.Stage, Iteration: run.Iteration}
			byKey[k] = it
			out = append(out, HistoryEntry{At: run.FinishedAt, Iteration: it})
		}
		if run.Kind == RunImplement {
			it.Implementer = run
		} else {
			// A completed peer can be visible before the group commits its findings.
			t := it.Task
			it.ReviewComplete = !(t.IsBuildReview() && t.Status == TaskReviewing && t.Stage == k.stage && t.Iteration == k.iteration)
			it.Reviewers = addReview(it.Reviewers, *run)
		}
	}
	for _, f := range r.Findings {
		if it := byKey[iterationKey{f.TaskID, f.Stage, f.Iteration}]; it != nil {
			it.Findings = append(it.Findings, f)
		}
	}
	return out
}
