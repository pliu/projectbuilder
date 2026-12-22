package project

import "slices"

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

// Each successful planner turn commits exactly one output and its event in
// the same transaction. Use their sequence numbers before sorting for display.
// Incomplete legacy histories must not link to an unrelated turn.
func (r Records) linkPlanners(entries []HistoryEntry) {
	var plans []*Run
	for i, run := range r.Runs {
		if run.Kind == RunPlan && run.Status == RunSucceeded {
			plans = append(plans, &r.Runs[i])
		}
	}
	if len(plans) != len(entries) {
		return
	}
	var indices []int
	round, revision := 0, 0
	for _, e := range r.Events {
		switch e.Type {
		case EventQuestionsAsked:
			indices = append(indices, round)
			round++
		case EventDesignReady:
			indices = append(indices, len(r.Rounds)+revision)
			revision++
		}
	}
	if round != len(r.Rounds) || revision != len(r.Revisions) {
		return
	}
	for i, index := range indices {
		entries[index].Planner = plans[i]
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
		if run.TaskID == "" || run.Status != RunSucceeded || (taskID != "" && run.TaskID != taskID) {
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
		} else if it.Reviewer == nil {
			// A completed peer can be visible before the group commits its findings.
			t := it.Task
			it.ReviewComplete = !(t.IsBuildReview() && t.Status == TaskReviewing && t.Stage == k.stage && t.Iteration == k.iteration)
			it.Reviewer = run
		} else {
			it.AdditionalReviewers = append(it.AdditionalReviewers, *run)
		}
	}
	for _, f := range r.Findings {
		if it := byKey[iterationKey{f.TaskID, f.Stage, f.Iteration}]; it != nil {
			it.Findings = append(it.Findings, f)
		}
	}
	return out
}
