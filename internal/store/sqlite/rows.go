package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

type scanner interface{ Scan(dest ...any) error }

// timeLayout has a fixed width, so that stored times sort correctly as text.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

// ts converts a time for storage. The zero time becomes NULL.
func ts(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(timeLayout)
}

// timeInto scans what ts stored.
type timeInto struct{ t *time.Time }

func (d timeInto) Scan(v any) (err error) {
	if v == nil {
		*d.t = time.Time{}
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return fmt.Errorf("time stored as %T", v)
	}
	*d.t, err = time.Parse(timeLayout, s)
	return err
}

// optional stores the zero value as NULL.
func optional[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

// insertSQL builds a statement that inserts one row.
func insertSQL(table, columns string) string {
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (?%s)", table, columns, strings.Repeat(", ?", strings.Count(columns, ",")))
}

// table describes how to save records that belong to others. A record keeps its
// key and its owner forever.
type table struct {
	name, key, owner, columns string // lists are separated by ", "
}

// save inserts a row or, if one with the same key exists, replaces its other
// columns. It fails if the existing row has a different owner.
func (t table) save(ctx context.Context, q querier, args ...any) error {
	names := strings.Split(t.columns, ", ")
	fixed := strings.Split(t.key+", "+t.owner, ", ")
	var sets, owners []string
	for _, n := range names {
		if !slices.Contains(fixed, n) {
			sets = append(sets, n+" = excluded."+n)
		}
	}
	for _, n := range strings.Split(t.owner, ", ") {
		owners = append(owners, t.name+"."+n+" = excluded."+n)
	}
	err := execOne(ctx, q, fmt.Sprintf("%s ON CONFLICT (%s) DO UPDATE SET %s WHERE %s",
		insertSQL(t.name, t.columns), t.key, strings.Join(sets, ", "), strings.Join(owners, " AND ")), args...)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("the record in %s belongs to something else", t.name)
	}
	return err
}

var (
	rounds        = table{"question_rounds", "id", "project_id", roundColumns}
	questions     = table{"questions", "id", "round_id", "round_id, position, " + questionColumns}
	revisions     = table{"design_revisions", "project_id, number", "project_id", revisionColumns}
	documents     = table{"design_documents", "project_id, revision, position", "project_id", "project_id, revision, position, path, title"}
	comments      = table{"design_comments", "id", "project_id, revision", "project_id, revision, position, " + commentColumns}
	tasks         = table{"tasks", "id", "project_id", taskColumns}
	findings      = table{"findings", "id", "task_id", "position, " + findingColumns}
	conversations = table{"conversations", "project_id, role, task_id", "project_id", "project_id, role, task_id, agent, session_id, resume_state"}
)

const projectColumns = `id, slug, dir_name, name, notes, brief, source_kind, repo_url, base_branch, base_sha, work_branch,
	planner_agent, implementer_agent, reviewer_agent, phase, run_state, error, guidance, attempt, current_revision,
	design_commit, delivery_kind, pr_url, pr_title, pr_body, state_version, created_by, created_at, updated_at, finished_at, improvement, product_review`

func scanProject(r scanner) (p project.Project, err error) {
	var improvement, review string
	err = r.Scan(&p.ID, &p.Slug, &p.DirName, &p.Name, &p.Notes, &p.Brief, &p.Source, &p.RepoURL, &p.BaseBranch, &p.BaseSHA, &p.WorkBranch,
		&p.Agents.Planner, &p.Agents.Implementer, &p.Agents.Reviewer, &p.Phase, &p.State, &p.Error, &p.Guidance, &p.Attempt, &p.CurrentRevision,
		&p.DesignCommit, &p.Delivery, &p.PRURL, &p.PRTitle, &p.PRBody, &p.Version, &p.CreatedBy, timeInto{&p.CreatedAt}, timeInto{&p.UpdatedAt}, timeInto{&p.FinishedAt}, &improvement, &review)
	if err == nil && improvement != "null" {
		err = json.Unmarshal([]byte(improvement), &p.Improvement)
		// Older sessions could block on cost. Preserve paused and waiting
		// states for the owner, but allow their next action without a cap.
		if i := p.Improvement; err == nil && i != nil && (i.BlockedBy == "budget" || i.BlockedBy == "unknown_cost") {
			i.BlockedBy = project.NoLimit
			if i.Live() {
				i.StopReason = ""
			}
		}
	}
	if err == nil && review != "null" {
		err = json.Unmarshal([]byte(review), &p.ProductReview)
	}
	return p, err
}

const buildColumns = "number, brief, start_sha, end_sha, last_round, revision, last_task, pr_url, pr_title, pr_body, finished_at, product_review"

func scanBuild(r scanner) (v project.Build, err error) {
	var review string
	err = r.Scan(&v.Number, &v.Brief, &v.StartSHA, &v.EndSHA, &v.LastRound, &v.Revision, &v.LastTask, &v.PRURL, &v.PRTitle, &v.PRBody, timeInto{&v.FinishedAt}, &review)
	if err == nil && review != "null" {
		err = json.Unmarshal([]byte(review), &v.ProductReview)
	}
	return v, err
}

const roundColumns = "id, project_id, number, created_at, answered_at, answered_by"

func scanRound(r scanner) (v project.QuestionRound, err error) {
	err = r.Scan(&v.ID, &v.ProjectID, &v.Number, timeInto{&v.CreatedAt}, timeInto{&v.AnsweredAt}, &v.AnsweredBy)
	return v, err
}

const questionColumns = "id, text, why, options, answer"

func scanQuestion(r scanner) (q project.Question, err error) {
	var options string
	if err = r.Scan(&q.ID, &q.Text, &q.Why, &options, &q.Answer); err != nil {
		return q, err
	}
	return q, json.Unmarshal([]byte(options), &q.Options)
}

const revisionColumns = "project_id, number, summary, created_at, decision, decided_by, decided_at, approved_hashes"

func scanRevision(r scanner) (v project.DesignRevision, err error) {
	var hashes string
	if err = r.Scan(&v.ProjectID, &v.Number, &v.Summary, timeInto{&v.CreatedAt}, &v.Decision, &v.DecidedBy, timeInto{&v.DecidedAt}, &hashes); err != nil {
		return v, err
	}
	return v, json.Unmarshal([]byte(hashes), &v.Hashes)
}

func scanDocument(r scanner) (d project.Document, err error) {
	err = r.Scan(&d.Path, &d.Title)
	return d, err
}

const commentColumns = "id, document_path, body, author, created_at, response_action, response_note, response_revision"

func scanComment(r scanner) (c project.Comment, err error) {
	err = r.Scan(&c.ID, &c.Document, &c.Body, &c.Author, timeInto{&c.CreatedAt},
		&c.ResponseAction, &c.ResponseNote, &c.ResponseRevision)
	return c, err
}

const taskColumns = "id, project_id, number, title, path, status, stage, iteration, base_sha, checkpoint_sha, commit_sha, implementer_summary, started_at, finished_at, repair_brief, previous_checkpoint_sha, final_correctness_round"

func taskArgs(t project.Task) []any {
	// Build reviews share the relationships to findings, turns and sessions.
	// Reserve the negative of the last covered task number for their storage
	// key, so adding a review never consumes a public task number.
	number := t.Number
	if t.IsBuildReview() {
		number = -t.AfterTask
	}
	return []any{t.ID, t.ProjectID, number, t.Title, t.Path, t.Status, t.Stage, t.Iteration, t.BaseSHA, t.CheckpointSHA, t.CommitSHA,
		t.ImplementerSummary, ts(t.StartedAt), ts(t.FinishedAt), t.RepairBrief, t.PreviousCheckpointSHA, t.FinalCorrectnessRound}
}

func scanTask(r scanner) (t project.Task, err error) {
	err = r.Scan(&t.ID, &t.ProjectID, &t.Number, &t.Title, &t.Path, &t.Status, &t.Stage, &t.Iteration, &t.BaseSHA, &t.CheckpointSHA, &t.CommitSHA,
		&t.ImplementerSummary, timeInto{&t.StartedAt}, timeInto{&t.FinishedAt}, &t.RepairBrief, &t.PreviousCheckpointSHA, &t.FinalCorrectnessRound)
	return decodeTaskNumber(t), err
}

func decodeTaskNumber(t project.Task) project.Task {
	if t.Number < 0 {
		t.AfterTask, t.Number = -t.Number, 0
	}
	return t
}

const findingColumns = "id, task_id, stage, iteration, kind, title, body, file, line, response_action, response_note"

func scanFinding(r scanner) (f project.Finding, err error) {
	err = r.Scan(&f.ID, &f.TaskID, &f.Stage, &f.Iteration, &f.Kind, &f.Title, &f.Body, &f.File, &f.Line, &f.ResponseAction, &f.ResponseNote)
	return f, err
}

// runColumns are written by CreateRun, UpdateRun and Commit. usageColumns are
// written only by RecordUsage, so that nothing else can overwrite them.
const (
	runColumns   = "id, project_id, task_id, stage, iteration, kind, agent, status, not_before, summary, error, created_at, started_at, finished_at, session, cycle, build"
	usageColumns = "duration_ms, model, input_tokens, cached_input_tokens, cache_write_tokens, output_tokens, cost_usd, cost_source"

	allRunColumns = runColumns + ", " + usageColumns
)

func runArgs(r project.Run) []any {
	return []any{r.ID, r.ProjectID, optional(r.TaskID), optional(r.Stage), optional(r.Iteration), r.Kind, r.Agent, r.Status, ts(r.NotBefore),
		r.Summary, r.Error, ts(r.CreatedAt), ts(r.StartedAt), ts(r.FinishedAt), r.Session, r.Cycle, r.Build}
}

func scanRun(s scanner) (r project.Run, err error) {
	var taskID, stage *string
	var iteration *int
	var ms, input, cached, written, output *int64
	err = s.Scan(&r.ID, &r.ProjectID, &taskID, &stage, &iteration, &r.Kind, &r.Agent, &r.Status, timeInto{&r.NotBefore},
		&r.Summary, &r.Error, timeInto{&r.CreatedAt}, timeInto{&r.StartedAt}, timeInto{&r.FinishedAt}, &r.Session, &r.Cycle, &r.Build,
		&ms, &r.Model, &input, &cached, &written, &output, &r.CostUSD, &r.CostSource)
	if err != nil {
		return r, err
	}
	r.TaskID, r.Stage, r.Iteration = deref(taskID), project.Stage(deref(stage)), deref(iteration)
	if ms != nil {
		r.Duration = new(time.Duration(*ms) * time.Millisecond)
	}
	if input != nil {
		r.Tokens = &project.Tokens{Input: *input, CachedInput: deref(cached), CacheWrite: deref(written), Output: deref(output)}
	}
	return r, nil
}

func scanString(r scanner) (s string, err error) {
	err = r.Scan(&s)
	return s, err
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func scanEvent(r scanner) (e project.Event, err error) {
	err = r.Scan(&e.ID, &e.ProjectID, &e.Type, &e.Message, &e.Actor, timeInto{&e.CreatedAt}, &e.Task)
	return e, err
}
