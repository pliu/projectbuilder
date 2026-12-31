package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

func (s *Store) ListProjects(ctx context.Context) (out []project.Summary, err error) {
	err = s.tx(ctx, func(q querier) error {
		projects, err := list(ctx, q, scanProject, `SELECT `+projectColumns+` FROM projects ORDER BY updated_at DESC, id`)
		if err != nil {
			return err
		}
		index := map[string]*project.Summary{}
		out = make([]project.Summary, len(projects))
		for i, p := range projects {
			out[i].Project = p
			index[p.ID] = &out[i]
		}
		runs, err := list(ctx, q, scanRun, `SELECT `+allRunColumns+` FROM runs WHERE status IN ('queued','running') ORDER BY seq`)
		if err != nil {
			return err
		}
		for _, r := range runs {
			sum := index[r.ProjectID]
			if r.PreferCurrent(sum.CurrentRun) {
				sum.CurrentRun = &r
			}
		}
		if err := loadProgress(ctx, q, index); err != nil {
			return err
		}
		return loadUsage(ctx, q, index)
	})
	return out, err
}

// Reconstruct only what Snapshot.Progress uses.
func loadProgress(ctx context.Context, q querier, index map[string]*project.Summary) error {
	type boundary struct {
		id string
		b  project.Build
	}
	ends, err := list(ctx, q, func(r scanner) (v boundary, err error) {
		err = r.Scan(&v.id, &v.b.Number, &v.b.LastTask)
		return v, err
	}, "SELECT project_id, number, last_task FROM previous_builds ORDER BY project_id, number")
	if err != nil {
		return err
	}
	snapshots := map[string]*project.Snapshot{}
	for id, sum := range index {
		snapshots[id] = &project.Snapshot{Project: sum.Project}
	}
	if err := loadAccepted(ctx, q, snapshots); err != nil {
		return err
	}
	for _, v := range ends {
		s := snapshots[v.id]
		s.PreviousBuilds = append(s.PreviousBuilds, v.b)
	}
	tasks, err := list(ctx, q, scanTaskSummary, `SELECT id, project_id, number, after_task, status FROM tasks ORDER BY project_id, number, after_task`)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		s := snapshots[t.ProjectID]
		if t.IsBuildReview() {
			s.BuildReviews = append(s.BuildReviews, t)
		} else {
			s.Tasks = append(s.Tasks, t)
		}
	}
	for id, s := range snapshots {
		index[id].Progress = s.Progress()
	}
	return nil
}

// loadAccepted adds the batches of accepted builds that are no longer the project's last one.
func loadAccepted(ctx context.Context, q querier, snapshots map[string]*project.Snapshot) error {
	type archived struct {
		id string
		b  project.Batch
	}
	found, err := list(ctx, q, func(r scanner) (v archived, err error) {
		var data string
		if err = r.Scan(&v.id, &data); err == nil {
			err = json.Unmarshal([]byte(data), &v.b)
		}
		return v, err
	}, `SELECT p.id, h.batch FROM projects p JOIN work_history h ON h.project_id = p.id
  WHERE h.batch ->> 'build' = p.accepted_build AND h.batch ->> 'decision' = 'accepted'`)
	for _, v := range found {
		s := snapshots[v.id]
		work := *s.Project.Work
		work.Batches = append([]project.Batch{v.b}, work.Batches...)
		s.Project.Work = &work
	}
	return err
}

func scanTaskSummary(r scanner) (t project.Task, err error) {
	err = r.Scan(&t.ID, &t.ProjectID, &t.Number, &t.AfterTask, &t.Status)
	return t, err
}

// Use the same order and arithmetic as NewUsageReport. SQLite's sum can
// round floating-point costs differently from the project detail view.
func loadUsage(ctx context.Context, q querier, index map[string]*project.Summary) error {
	rows, err := q.QueryContext(ctx, `SELECT project_id, duration_ms, cost_usd, cost_source
  FROM runs WHERE started_at IS NOT NULL AND status NOT IN ('queued','running') ORDER BY seq`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var id, source string
	var ms sql.NullInt64
	var cost sql.NullFloat64
	for rows.Next() {
		if err := rows.Scan(&id, &ms, &cost, &source); err != nil {
			return err
		}
		usage := project.RunUsage{CostSource: project.CostSource(source)}
		if ms.Valid {
			usage.Duration = new(time.Duration(ms.Int64) * time.Millisecond)
		}
		if cost.Valid {
			usage.CostUSD = &cost.Float64
		}
		index[id].Usage.AddTurn(usage)
	}
	return rows.Err()
}

// Recovery includes completed projects, since the server can stop before it has tidied up after
// a discard. A run that only waited for a hold says nothing new about it, and may not know that
// the owner has lifted it.
func (s *Store) Recovery(ctx context.Context) (ids []string, holds map[string]time.Time, err error) {
	err = s.tx(ctx, func(q querier) error {
		var err error
		ids, err = list(ctx, q, scanString, `SELECT id FROM projects ORDER BY id`)
		if err != nil {
			return err
		}
		rows, err := q.QueryContext(ctx, `SELECT agent,max(not_before) FROM runs WHERE not_before IS NOT NULL AND started_at IS NOT NULL GROUP BY agent`)
		if err != nil {
			return err
		}
		defer rows.Close()
		holds = make(map[string]time.Time)
		for rows.Next() {
			var agent string
			var until time.Time
			if err := rows.Scan(&agent, timeInto{&until}); err != nil {
				return err
			}
			holds[agent] = until
		}
		return rows.Err()
	})
	return ids, holds, err
}
