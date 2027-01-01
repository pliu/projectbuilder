package server

import (
	"time"

	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/project"
)

// each converts a list. The result is never nil, so it is never null in JSON.
func each[T, U any](in []T, convert func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, convert(v))
	}
	return out
}

// maybe converts a value that can be missing.
func maybe[T, U any](v *T, convert func(T) U) *U {
	if v == nil {
		return nil
	}
	return new(convert(*v))
}

// optional returns nil for a time that has not come.
func optional(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func newMeta(m control.Meta) Meta {
	out := Meta{BuildReviewers: m.BuildReviewers, Agents: []AgentStatus{}, Defaults: Agents(m.Defaults), HasGitHubToken: m.HasGitHubToken}
	for _, a := range m.Agents {
		out.Agents = append(out.Agents, AgentStatus(a))
	}
	return out
}

func newSummary(p project.Summary) ProjectSummary {
	return ProjectSummary{
		ID: p.Project.ID, Name: p.Project.Name, Phase: p.Project.Phase, RunState: p.Project.State,
		TasksTotal: p.TasksTotal, TasksFinished: p.TasksFinished, HasIssues: p.HasIssues, Blank: p.Project.Blank(),
		CurrentRun: maybe(p.CurrentRun, func(r project.Run) CurrentRun {
			return CurrentRun{Agent: r.Agent, Status: r.Status, NotBefore: optional(r.NotBefore)}
		}), Usage: newUsage(p.Usage), UpdatedAt: p.Project.UpdatedAt,
	}
}

func newProject(p control.Project) Project {
	out := Project{BuildReviewers: p.BuildReviewers, Version: p.Version, Work: newWork(*p.Work), Spent: p.Spent, Unknown: p.Unknown, Accepted: p.Accepted,
		Stopping: p.Stopping, TasksTotal: p.TasksTotal, TasksFinished: p.TasksFinished, HasIssues: p.HasIssues, Blank: p.Blank(),
		Builds: each(p.Builds, func(b project.Build) Build {
			return Build{Number: b.Number, Brief: b.Brief, Revision: b.Revision,
				LastTask: b.LastTask, PRURL: b.PRURL, FinishedAt: optional(b.FinishedAt)}
		}),
		ID: p.ID, Name: p.Name, Notes: p.Notes, Folder: p.Folder,
		Source: Source{Kind: p.Source, URL: p.RepoURL, BaseBranch: p.BaseBranch, WorkBranch: p.WorkBranch},
		Agents: Agents(p.Agents), Phase: p.Phase, RunState: p.State, Error: p.Error,
		AllowedOperations: append([]project.WorkOperation{}, p.AllowedOperations...),
		AllowedActions:    append([]project.ActionName{}, p.AllowedActions...), CurrentRun: maybe(p.CurrentRun, newRun),
		CurrentRuns: each(p.CurrentRuns, newRun),
		Rounds:      each(p.Rounds, newRound), Revisions: each(p.Revisions, newRevision), Tasks: each(p.Tasks, newTask),
		BuildReviews: each(p.BuildReviews, newTask),
		Usage:        newUsage(p.Usage.Total), UsageByRole: map[project.Role]Usage{}, UsageByAgent: map[string]Usage{},
		Delivery:  Delivery{Kind: p.Delivery, PRURL: p.PRURL, PRTitle: p.PRTitle, PRBody: p.PRBody},
		UpdatedAt: p.UpdatedAt,
	}
	for role, u := range p.Usage.ByRole {
		out.UsageByRole[role] = newUsage(u)
	}
	for agent, u := range p.Usage.ByAgent {
		out.UsageByAgent[agent] = newUsage(u)
	}
	return out
}

func newUsage(u project.UsageTotals) Usage {
	return Usage{
		Turns: u.Turns, DurationMS: u.Duration.Milliseconds(), CostUSD: u.CostUSD,
		UnknownDuration: u.UnknownDuration, UnknownCost: u.UnknownCost, Simulated: u.Simulated, Estimated: u.Estimated,
	}
}

func newRound(r project.QuestionRound) Round {
	return Round{
		Number: r.Number, AnsweredAt: optional(r.AnsweredAt),
		Questions: each(r.Questions, func(q project.Question) Question {
			return Question{ID: q.ID, Text: q.Text, Why: q.Why, Options: append([]string{}, q.Options...), Answer: q.Answer}
		}),
	}
}

func newRevision(r project.DesignRevision) Revision {
	return Revision{
		Number: r.Number, Summary: r.Summary, CreatedAt: r.CreatedAt, Decision: r.Decision, DecidedAt: optional(r.DecidedAt), DecidedBy: r.DecidedBy,
		Hashes: append([]string{}, r.Hashes...), Documents: each(r.Documents, func(d project.Document) Document { return Document(d) }),
		Comments: each(r.Comments, func(c project.Comment) Comment { return Comment(c) }),
	}
}

func newTask(t control.Task) Task {
	return Task{
		Build: t.Build, Defects: each(t.Defects, func(f project.Finding) Defect { return Defect{ID: f.ID, Title: f.Title, File: f.File, Line: f.Line} }),
		AfterTask: t.AfterTask, Number: t.Number, Title: t.Title, Status: t.Status, Stage: t.Stage, Iteration: t.Iteration,
		OpenCleanups: t.OpenCleanups, Commit: t.CommitSHA, Usage: newUsage(t.Usage),
	}
}

func newTaskDetails(t control.TaskDetails) TaskDetails {
	return TaskDetails{Task: newTask(t.Task), Document: t.Document, Iterations: each(t.Iterations, newIteration)}
}

func newIteration(i project.TaskIteration) Iteration {
	run := func(r project.Run) Run { return newRun(control.Run{Run: r, TaskNumber: i.Task.Number}) }
	return Iteration{
		ReviewComplete: i.ReviewComplete,
		AfterTask:      i.Task.AfterTask, Task: i.Task.Number, TaskTitle: i.Task.Title, Stage: i.Stage, Iteration: i.Iteration,
		Implementer: maybe(i.Implementer, run), Reviewers: each(i.Reviewers, run),
		Findings: each(i.Findings, newFinding),
	}
}

func newFinding(f project.Finding) Finding {
	return Finding{
		ID: f.ID, Kind: f.Kind, Title: f.Title, Body: f.Body, File: f.File, Line: f.Line,
		ResponseAction: f.ResponseAction, ResponseNote: f.ResponseNote,
	}
}

func newRun(r control.Run) Run {
	out := Run{Build: r.Build, Batch: r.Batch,
		ID: r.ID, Kind: r.Kind, Agent: r.Agent, Status: r.Status, Task: r.TaskNumber, Stage: r.Stage, Iteration: r.Iteration,
		NotBefore: optional(r.NotBefore), Summary: r.Summary, Error: r.Error,
		StartedAt: optional(r.StartedAt), FinishedAt: optional(r.FinishedAt),
		Model: r.Model, CostUSD: r.CostUSD, CostSource: r.CostSource,
	}
	if r.Duration != nil {
		out.DurationMS = new(r.Duration.Milliseconds())
	}
	if t := r.Tokens; t != nil {
		out.InputTokens, out.CachedInputTokens, out.CacheWriteTokens, out.OutputTokens = &t.Input, &t.CachedInput, &t.CacheWrite, &t.Output
	}
	return out
}

func newHistoryEntry(h project.HistoryEntry) HistoryEntry {
	return HistoryEntry{
		Planner: maybe(h.Planner, func(r project.Run) Run { return newRun(control.Run{Run: r}) }),
		At:      h.At, Round: maybe(h.Round, newRound), Revision: maybe(h.Revision, newRevision),
		Iteration: maybe(h.Iteration, newIteration), Event: maybe(h.Event, newEvent),
	}
}

func newEvent(e project.Event) Event {
	return Event{ID: e.ID, Type: e.Type, Message: e.Message, Actor: e.Actor, CreatedAt: e.CreatedAt, Task: e.Task}
}

func newWork(i project.Work) Work {
	return Work{
		Operation: i.Operation, Stage: i.Stage,
		Batches: each(i.Batches, func(c project.Batch) Batch {
			return Batch{
				Corrections: each(c.Corrections, newCorrection),
				Session:     c.Session, Number: c.Number, Settings: WorkSettings(c.Settings), Base: c.Base, Build: c.Build,
				Candidate: c.Candidate, Critique: c.Critique,
				Before: (*Measurement)(c.Before), After: (*Measurement)(c.After), Diff: c.Diff, Verdict: c.Verdict,
				Evaluation: c.Evaluation, Evidence: append([]string{}, c.Evidence...), Decision: c.Decision, Reason: c.Reason, Escalation: c.Escalation,
				Verify: c.Verify, Feedback: append([]string{}, c.Feedback...),
				Items: each(c.Items, func(it project.BatchItem) BatchItem {
					return BatchItem{Proposal: it.Proposal, Brief: it.Brief, Status: it.Status, Removed: it.Removed}
				}),
				Proposals: each(c.Proposals, func(v project.Proposal) Proposal {
					return Proposal{ID: v.ID, Title: v.Title, Priority: v.Priority, Rationale: v.Rationale, Evidence: v.Evidence,
						Benefit: v.Benefit, Effort: v.Effort, Status: v.Status, SuggestedBy: append([]string{}, v.SuggestedBy...),
						Dependencies: append([]string{}, v.Dependencies...), Criteria: append([]string{}, v.Criteria...)}
				}),
			}
		}),
	}
}

func newCorrection(v project.Correction) Correction {
	return Correction{
		Revision: v.Revision, Task: v.Task, AfterTask: v.AfterTask, Stage: v.Stage, Iteration: v.Iteration,
		Base: v.Base, Checkpoint: v.Checkpoint, Commit: v.Commit, State: v.State,
		Proposer: v.Proposer, ProposedAt: v.ProposedAt, OwnerQuestion: v.OwnerQuestion,
		Reviewer: v.Reviewer, Review: v.Review, ReviewedAt: optional(v.ReviewedAt),
		Owner: v.Owner, Note: v.Note, DecidedAt: optional(v.DecidedAt),
		Files: each(v.Files, func(e project.DesignEdit) DesignEdit {
			return DesignEdit{File: e.File, Summary: e.Summary, Reason: e.Reason, Diff: e.Diff, Cumulative: e.Cumulative}
		}),
	}
}
