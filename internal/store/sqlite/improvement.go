package sqlite

import (
	"context"
	"encoding/json"

	"github.com/pliu/projectbuilder/internal/project"
)

// The last batch stays mutable for owner decisions and publication.
func currentImprovement(i *project.Improvement) ([]byte, error) {
	if i == nil || len(i.Batches) < 2 {
		return json.Marshal(i)
	}
	current := *i
	current.Batches = i.Batches[len(i.Batches)-1:]
	return json.Marshal(current)
}

func archiveBatches(ctx context.Context, q querier, p project.Project) error {
	i := p.Improvement
	if i == nil || len(i.Batches) < 2 {
		return nil
	}
	var saved int
	if err := q.QueryRowContext(ctx, "SELECT coalesce(max(ordinal),0) FROM improvement_history WHERE project_id=?", p.ID).Scan(&saved); err != nil {
		return err
	}
	for n := saved; n < len(i.Batches)-1; n++ {
		c := i.Batches[n]
		data, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err = q.ExecContext(ctx, "INSERT INTO improvement_history (project_id,ordinal,build,decision,batch) VALUES (?,?,?,?,?)", p.ID, n+1, c.Build, c.Decision, string(data)); err != nil {
			return err
		}
	}
	return nil
}

func loadBatches(ctx context.Context, q querier, p project.Project, worker bool) error {
	if p.Improvement == nil {
		return nil
	}
	// The engine needs lineage, earlier proposals and pending publication.
	// Only the current batch is mutable. archiveBatches never rewrites earlier rows.
	columns := "batch"
	if worker {
		columns = `json_object('build',build,'decision',decision,
   'base',json_extract(batch,'$.base'),'candidate',json_extract(batch,'$.candidate'),
   'items',json_extract(batch,'$.items'),'proposals',json_extract(batch,'$.proposals'))`
	}
	history, err := list(ctx, q, func(r scanner) (c project.Batch, err error) {
		var data string
		if err = r.Scan(&data); err == nil {
			err = json.Unmarshal([]byte(data), &c)
		}
		return c, err
	}, "SELECT "+columns+" FROM improvement_history WHERE project_id=? ORDER BY ordinal", p.ID)
	if err == nil && len(history) > 0 {
		p.Improvement.Batches = append(history, p.Improvement.Batches...)
	}
	return err
}
