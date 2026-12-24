package sqlite

import (
	"cmp"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

type reviewValue struct{ review *project.ProductReview }

func (v reviewValue) Value() (driver.Value, error) {
	data, err := json.Marshal(v.review)
	return string(data), err
}

func (s *Store) CreateProject(ctx context.Context, p project.Project, ev project.Event) error {
	return s.tx(ctx, func(q querier) error {
		data, err := currentImprovement(p.Improvement)
		if err != nil {
			return err
		}
		_, err = q.ExecContext(ctx, insertSQL("projects", projectColumns),
			p.ID, p.Slug, p.DirName, p.Name, p.Notes, p.Brief, p.Source, p.RepoURL, p.BaseBranch, p.BaseSHA, p.WorkBranch, p.AcceptedBuild, p.AcceptedSHA,
			p.Agents.Planner, p.Agents.Implementer, p.Agents.Reviewer, p.Phase, p.State, p.Error, p.Guidance, p.Attempt, p.CurrentRevision,
			p.DesignCommit, p.Delivery, p.PRURL, p.PRTitle, p.PRBody, p.Version, p.CreatedBy, ts(p.CreatedAt), ts(p.UpdatedAt), ts(p.FinishedAt), string(data), reviewValue{p.ProductReview})
		if err != nil {
			return fmt.Errorf("insert project: %w", err)
		}
		if err := archiveBatches(ctx, q, p); err != nil {
			return err
		}
		return insertEvent(ctx, q, p.ID, ev)
	})
}

func (s *Store) Commit(ctx context.Context, id string, c project.Change) error {
	if err := store.CheckChange(id, c); err != nil {
		return err
	}
	return s.tx(ctx, func(q querier) error {
		if err := updateProject(ctx, q, id, c); err != nil {
			return err
		}
		if err := archiveBatches(ctx, q, c.Project); err != nil {
			return err
		}
		if b := c.Publication; b != nil {
			if err := execOne(ctx, q, "UPDATE previous_builds SET pr_url=?, pr_title=?, pr_body=? WHERE project_id=? AND number=?", b.PRURL, b.PRTitle, b.PRBody, id, b.Number); err != nil {
				return fmt.Errorf("publish build: %w", err)
			}
		}
		if b := c.Archive; b != nil {
			if _, err := q.ExecContext(ctx, insertSQL("previous_builds", "project_id, "+buildColumns), id, b.Number, b.Brief, b.StartSHA, b.EndSHA, b.LastRound, b.Revision, b.LastTask, b.PRURL, b.PRTitle, b.PRBody, ts(b.FinishedAt), reviewValue{b.ProductReview}); err != nil {
				return fmt.Errorf("archive build: %w", err)
			}
			// Task conversations have unique IDs. The planner is shared across
			// tasks, so a new brief must explicitly start a fresh session.
			if _, err := q.ExecContext(ctx, "DELETE FROM conversations WHERE project_id=? AND role=?", id, project.RolePlanner); err != nil {
				return err
			}
		}
		if c.Round != nil {
			if err := saveRound(ctx, q, *c.Round); err != nil {
				return fmt.Errorf("save question round: %w", err)
			}
		}
		for _, r := range c.Revisions {
			if err := saveRevision(ctx, q, r); err != nil {
				return fmt.Errorf("save design revision: %w", err)
			}
		}
		for _, t := range c.Tasks {
			if err := tasks.save(ctx, q, taskArgs(t)...); err != nil {
				return fmt.Errorf("save task: %w", err)
			}
		}
		if r := c.BuildReview; r != nil {
			if err := tasks.save(ctx, q, taskArgs(*r)...); err != nil {
				return fmt.Errorf("save build review: %w", err)
			}
		}
		if err := saveFindings(ctx, q, id, c.Findings); err != nil {
			return fmt.Errorf("save findings: %w", err)
		}
		if c.Run != nil {
			if err := updateRun(ctx, q, *c.Run); err != nil {
				return fmt.Errorf("save run: %w", err)
			}
		}
		for _, e := range c.Events {
			if err := insertEvent(ctx, q, id, e); err != nil {
				return fmt.Errorf("save event: %w", err)
			}
		}
		return nil
	})
}

// updateProject writes the columns that the workflow changes, if the stored
// version is the one the change is based on.
func updateProject(ctx context.Context, q querier, id string, c project.Change) error {
	p := c.Project
	data, err := currentImprovement(p.Improvement)
	if err != nil {
		return err
	}
	err = execOne(ctx, q, `UPDATE projects SET brief=?, improvement=?,product_review=?,base_sha = ?, accepted_build = ?, accepted_sha = ?, phase = ?, run_state = ?, error = ?, guidance = ?, attempt = ?,
			current_revision = ?, design_commit = ?, pr_url = ?, pr_title = ?, pr_body = ?, state_version = ?, updated_at = max(updated_at, ?), finished_at = ?
		WHERE id = ? AND state_version = ?`,
		p.Brief, string(data), reviewValue{p.ProductReview}, p.BaseSHA, p.AcceptedBuild, p.AcceptedSHA, p.Phase, p.State, p.Error, p.Guidance, p.Attempt,
		p.CurrentRevision, p.DesignCommit, p.PRURL, p.PRTitle, p.PRBody, p.Version, ts(p.UpdatedAt), ts(p.FinishedAt),
		id, c.BaseVersion)
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	// Nothing matched, so either the project or the version is wrong.
	if _, err := getProject(ctx, q, id); err != nil {
		return err
	}
	return store.ErrStale
}

func saveRound(ctx context.Context, q querier, r project.QuestionRound) error {
	err := rounds.save(ctx, q,
		r.ID, r.ProjectID, r.Number, ts(r.CreatedAt), ts(r.AnsweredAt), r.AnsweredBy)
	if err != nil {
		return err
	}
	for i, question := range r.Questions {
		options, err := json.Marshal(question.Options)
		if err != nil {
			return err
		}
		err = questions.save(ctx, q,
			r.ID, i, question.ID, question.Text, question.Why, string(options), question.Answer)
		if err != nil {
			return err
		}
	}
	return nil
}

func saveRevision(ctx context.Context, q querier, r project.DesignRevision) error {
	hashes, err := json.Marshal(r.Hashes)
	if err != nil {
		return err
	}
	err = revisions.save(ctx, q,
		r.ProjectID, r.Number, r.Summary, ts(r.CreatedAt), r.Decision, r.DecidedBy, ts(r.DecidedAt), string(hashes))
	if err != nil {
		return err
	}
	for i, d := range r.Documents {
		err := documents.save(ctx, q,
			r.ProjectID, r.Number, i, d.Path, d.Title)
		if err != nil {
			return err
		}
	}
	for i, c := range r.Comments {
		err := comments.save(ctx, q,
			r.ProjectID, r.Number, i, c.ID, c.Document, c.Body, c.Author, ts(c.CreatedAt), c.ResponseAction, c.ResponseNote, c.ResponseRevision)
		if err != nil {
			return err
		}
	}
	return nil
}

// saveFindings writes the findings of one review, or the responses to them. In
// both cases all findings of the review are present and in order, so the index
// is their position.
func saveFindings(ctx context.Context, q querier, projectID string, fs []project.Finding) error {
	for i, f := range fs {
		owner, err := one(ctx, q, scanString, `SELECT project_id FROM tasks WHERE id = ?`, f.TaskID)
		if err != nil {
			return fmt.Errorf("task %s: %w", f.TaskID, err)
		}
		if owner != projectID {
			return fmt.Errorf("task %s belongs to another project", f.TaskID)
		}
		err = findings.save(ctx, q,
			i, f.ID, f.TaskID, f.Stage, f.Iteration, f.Kind, f.Title, f.Body, f.File, f.Line, f.ResponseAction, f.ResponseNote)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) UpdateDetails(ctx context.Context, id string, d project.Details, ev project.Event) error {
	return s.tx(ctx, func(q querier) error {
		err := execOne(ctx, q, `UPDATE projects SET name = ?, notes = ?, updated_at = ? WHERE id = ?`, d.Name, d.Notes, ts(time.Now()), id)
		if err != nil {
			return err
		}
		return insertEvent(ctx, q, id, ev)
	})
}

func (s *Store) CreateRun(ctx context.Context, r project.Run, ev project.Event) error {
	return s.tx(ctx, func(q querier) error {
		_, err := q.ExecContext(ctx, insertSQL("runs", runColumns), runArgs(r)...)
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}
		return insertEvent(ctx, q, r.ProjectID, ev)
	})
}

func (s *Store) UpdateRun(ctx context.Context, r project.Run, ev project.Event) error {
	return s.tx(ctx, func(q querier) error {
		if err := updateRun(ctx, q, r); err != nil {
			return err
		}
		return insertEvent(ctx, q, r.ProjectID, ev)
	})
}

// updateRun writes what can change during a run's life, except its usage.
func updateRun(ctx context.Context, q querier, r project.Run) error {
	return execOne(ctx, q, `UPDATE runs SET status = ?, not_before = ?, summary = ?, error = ?, started_at = ?, finished_at = ? WHERE id = ? AND project_id = ?`,
		r.Status, ts(r.NotBefore), r.Summary, r.Error, ts(r.StartedAt), ts(r.FinishedAt), r.ID, r.ProjectID)
}

func (s *Store) RecordSession(ctx context.Context, runID string, c project.Conversation) error {
	return s.tx(ctx, func(q querier) error {
		r, err := getRun(ctx, q, runID)
		if err != nil {
			return err
		}
		if r.Status != project.RunRunning || c.Quota != (project.QuotaScope{}) {
			return fmt.Errorf("cannot start session for run %s", runID)
		}
		return saveSession(ctx, q, r, c)
	})
}

func saveSession(ctx context.Context, q querier, r project.Run, c project.Conversation) error {
	if c.SessionID == "" || c.ConversationKey != r.Conversation() || c.Agent != r.Agent {
		return fmt.Errorf("run %s is not part of the conversation %+v", r.ID, c.ConversationKey)
	}
	k := c.Quota
	_, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO run_sessions
		(run_id, role, independent, quota_action, checkpoint, revision, session_id, resume_state)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, c.Role, c.Independent, k.Action, k.Checkpoint, k.Revision, c.SessionID, c.ResumeState)
	return err
}

func (s *Store) RecordUsage(ctx context.Context, runID string, u project.RunUsage, c project.Conversation) error {
	var ms, input, cached, written, output any
	if u.Duration != nil {
		ms = u.Duration.Round(time.Millisecond).Milliseconds()
	}
	if t := u.Tokens; t != nil {
		input, cached, written, output = t.Input, t.CachedInput, t.CacheWrite, t.Output
	}
	return s.tx(ctx, func(q querier) error {
		err := execOne(ctx, q, `UPDATE runs SET (`+usageColumns+`) = (?, ?, ?, ?, ?, ?, ?, ?), not_before = coalesce(?, not_before) WHERE id = ?`,
			ms, u.Model, input, cached, written, output, u.CostUSD, cmp.Or(u.CostSource, project.CostUnknown), ts(u.LimitedUntil), runID)
		if err != nil || c.SessionID == "" {
			return err
		}
		r, err := getRun(ctx, q, runID)
		if err != nil {
			return err
		}
		if k := c.Quota; k.Action != "" && (u.LimitedUntil.IsZero() || (project.Action{Kind: k.Action}).RunKind() != r.Kind) {
			return fmt.Errorf("invalid quota session for run %s", runID)
		}
		if err := saveSession(ctx, q, r, c); err != nil || c.Independent {
			return err
		}
		// Archive clears the planner conversation. A cancelled turn may
		// still report its cost after the next brief has started.
		if c.Role == project.RolePlanner {
			var current int
			if err := q.QueryRowContext(ctx, "SELECT coalesce(max(number),0)+1 FROM previous_builds WHERE project_id=?", r.ProjectID).Scan(&current); err != nil {
				return err
			}
			if current != r.Build {
				return nil
			}
		}
		return conversations.save(ctx, q,
			c.ProjectID, c.Role, c.TaskID, c.Agent, c.SessionID, c.ResumeState)
	})
}

func (s *Store) InterruptOpenRuns(ctx context.Context) error {
	return s.tx(ctx, func(q querier) error {
		runs, err := list(ctx, q, scanRun, `UPDATE runs SET status = 'interrupted' WHERE status IN ('queued', 'running') RETURNING `+allRunColumns)
		if err != nil {
			return err
		}
		for _, r := range runs {
			err := insertEvent(ctx, q, r.ProjectID, project.Event{
				ProjectID: r.ProjectID, Type: project.EventRunChanged, Actor: project.ActorSystem, CreatedAt: time.Now(),
				Message: fmt.Sprintf("The %s turn of %s was interrupted when the server stopped", r.Kind, r.Agent),
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}
