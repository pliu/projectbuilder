package server

import (
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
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
	return Meta{Reviews: Reviews(m.Reviews),
		Agents:   each(m.Agents, func(a agent.Status) AgentStatus { return AgentStatus(a) }),
		Defaults: Agents(m.Defaults), HasGitHubToken: m.HasGitHubToken,
	}
}

func newSummary(p control.Summary) ProjectSummary {
	return ProjectSummary{
		ID: p.Project.ID, Name: p.Project.Name, Phase: p.Project.Phase, RunState: p.Project.State, Error: p.Project.Error,
		TasksTotal: p.TasksTotal, TasksFinished: p.TasksFinished, HasIssues: p.HasIssues,
		CurrentRun: maybe(p.CurrentRun, newRun), Usage: newUsage(p.Usage), CreatedAt: p.Project.CreatedAt, UpdatedAt: p.Project.UpdatedAt,
	}
}

func newProject(p control.Project) Project {
	out := Project{Reviews: Reviews(p.Reviews), Version: p.Version, Improvement: maybe(p.Improvement, newImprovement), Spent: p.Spent, Unknown: p.Unknown, Accepted: p.Accepted,
		RecoveryPending: p.RecoveryPending, TasksTotal: p.TasksTotal, TasksFinished: p.TasksFinished, HasIssues: p.HasIssues,
		Builds: each(p.Builds, func(b project.Build) Build {
			return Build{ProductReview: (*ProductReview)(b.ProductReview), Number: b.Number, Brief: b.Brief, StartSHA: b.StartSHA, EndSHA: b.EndSHA,
				LastRound: b.LastRound, Revision: b.Revision, LastTask: b.LastTask, PRURL: b.PRURL, PRTitle: b.PRTitle, PRBody: b.PRBody, FinishedAt: optional(b.FinishedAt)}
		}),
		ID: p.ID, Name: p.Name, Brief: p.Brief, Notes: p.Notes, Folder: p.Folder,
		Source: Source{Kind: p.Source, URL: p.RepoURL, BaseBranch: p.BaseBranch, WorkBranch: p.WorkBranch},
		Agents: Agents(p.Agents), Phase: p.Phase, RunState: p.State, Error: p.Error,
		AllowedImprovements: append([]project.ImprovementOperation{}, p.AllowedImprovements...),
		AllowedActions:      append([]project.ActionName{}, p.AllowedActions...), CurrentRun: maybe(p.CurrentRun, newRun),
		CurrentRuns: each(p.CurrentRuns, newRun),
		Rounds:      each(p.Rounds, newRound), Revisions: each(p.Revisions, newRevision), Tasks: each(p.Tasks, newTask),
		BuildReviews: each(p.BuildReviews, newTask),
		Usage:        newUsage(p.Usage.Total), UsageByRole: map[string]Usage{}, UsageByAgent: map[string]Usage{},
		Delivery:  Delivery{Kind: p.Delivery, PRURL: p.PRURL, PRTitle: p.PRTitle, PRBody: p.PRBody},
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, FinishedAt: optional(p.FinishedAt),
	}
	for role, u := range p.Usage.ByRole {
		out.UsageByRole[string(role)] = newUsage(u)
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
		Number: r.Number, CreatedAt: r.CreatedAt, AnsweredAt: optional(r.AnsweredAt), AnsweredBy: r.AnsweredBy,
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
		OpenDefects: t.OpenDefects, OpenCleanups: t.OpenCleanups, Commit: t.CommitSHA, Usage: newUsage(t.Usage),
		StartedAt: optional(t.StartedAt), FinishedAt: optional(t.FinishedAt),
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
		Implementer: maybe(i.Implementer, run), Reviewer: maybe(i.Reviewer, run),
		AdditionalReviewers: each(i.AdditionalReviewers, run), Findings: each(i.Findings, newFinding),
	}
}

func newFinding(f project.Finding) Finding {
	return Finding{
		ID: f.ID, Kind: f.Kind, Title: f.Title, Body: f.Body, File: f.File, Line: f.Line,
		ResponseAction: f.ResponseAction, ResponseNote: f.ResponseNote,
	}
}

func newRun(r control.Run) Run {
	out := Run{Build: r.Build, Batch: r.Batch, Session: r.Session,
		ID: r.ID, Kind: r.Kind, Agent: r.Agent, Status: r.Status, Task: r.TaskNumber, Stage: r.Stage, Iteration: r.Iteration,
		NotBefore: optional(r.NotBefore), Summary: r.Summary, Error: r.Error,
		CreatedAt: r.CreatedAt, StartedAt: optional(r.StartedAt), FinishedAt: optional(r.FinishedAt),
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

func newImprovement(i project.Improvement) Improvement {
	return Improvement{
		Stage: i.Stage, StopReason: i.StopReason, Unpublished: append([]int{}, i.Unpublished...),
		Batches: each(i.Batches, func(c project.Batch) Batch {
			return Batch{
				Session: c.Session, Number: c.Number, Settings: ImprovementSettings(c.Settings), Base: c.Base, Build: c.Build,
				Candidate: c.Candidate, Critique: c.Critique, Ranking: c.Ranking, Brief: c.Brief,
				Before: (*Measurement)(c.Before), After: (*Measurement)(c.After), Diff: c.Diff, Verdict: c.Verdict,
				Evaluation: c.Evaluation, Evidence: append([]string{}, c.Evidence...), Decision: c.Decision, Reason: c.Reason,
				Index: c.Index, Repairs: c.Repairs, Verify: c.Verify, Feedback: append([]string{}, c.Feedback...),
				Items: each(c.Items, func(it project.BatchItem) BatchItem {
					return BatchItem{Proposal: it.Proposal, Brief: it.Brief, Requires: append([]int{}, it.Requires...), Status: it.Status, Checkpoint: it.Checkpoint, Commit: it.Commit, Summary: it.Summary, Evidence: append([]string{}, it.Evidence...), FirstTask: it.FirstTask, LastTask: it.LastTask, Repairs: it.Repairs}
				}),
				Proposals: each(c.Proposals, func(v project.Proposal) Proposal {
					v.Dependencies = append([]string{}, v.Dependencies...)
					v.Criteria = append([]string{}, v.Criteria...)
					return Proposal(v)
				}),
			}
		}),
	}
}
