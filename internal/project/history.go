package project

import "slices"

// Records is everything that a project's history is assembled from. Runs must
// be in the order they were created.
type Records struct {
	Rounds    []QuestionRound
	Revisions []DesignRevision
	Tasks     []Task
	Findings  []Finding
	Runs      []Run
	Events    []Event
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
	out = append(out, r.iterations()...)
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

// iterations groups the successful turns on tasks. Failed attempts are not part
// of the conversation; they are in the list of runs.
func (r Records) iterations() []HistoryEntry {
	tasks := map[string]Task{}
	for _, t := range r.Tasks {
		tasks[t.ID] = t
	}
	var out []HistoryEntry
	byKey := map[iterationKey]*TaskIteration{}
	for i := range r.Runs {
		run := &r.Runs[i]
		if run.TaskID == "" || run.Status != RunSucceeded {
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
			it.Reviewer = run
		}
	}
	for _, f := range r.Findings {
		if it := byKey[iterationKey{f.TaskID, f.Stage, f.Iteration}]; it != nil {
			it.Findings = append(it.Findings, f)
		}
	}
	return out
}
