package sqlite

import (
	"context"
	"encoding/json"

	"github.com/pliu/projectbuilder/internal/project"
)

// The last batch stays mutable for owner decisions and publication.
func currentWork(i *project.Work) ([]byte, error) {
	if i == nil || len(i.Batches) < 2 {
		return json.Marshal(i)
	}
	current := *i
	current.Batches = i.Batches[len(i.Batches)-1:]
	return json.Marshal(current)
}

func archiveBatches(ctx context.Context, q querier, p project.Project) error {
	i := p.Work
	if i == nil || len(i.Batches) < 2 {
		return nil
	}
	var saved int
	if err := q.QueryRowContext(ctx, "SELECT coalesce(max(ordinal),0) FROM work_history WHERE project_id=?", p.ID).Scan(&saved); err != nil {
		return err
	}
	for n := saved; n < len(i.Batches)-1; n++ {
		data, err := json.Marshal(i.Batches[n])
		if err != nil {
			return err
		}
		if _, err = q.ExecContext(ctx, "INSERT INTO work_history (project_id,ordinal,batch) VALUES (?,?,?)", p.ID, n+1, string(data)); err != nil {
			return err
		}
	}
	return nil
}

func loadBatches(ctx context.Context, q querier, p project.Project) error {
	if p.Work == nil {
		return nil
	}
	history, err := list(ctx, q, func(r scanner) (c project.Batch, err error) {
		var data string
		if err = r.Scan(&data); err == nil {
			err = json.Unmarshal([]byte(data), &c)
		}
		return c, err
	}, "SELECT batch FROM work_history WHERE project_id=? ORDER BY ordinal", p.ID)
	if err == nil && len(history) > 0 {
		p.Work.Batches = append(history, p.Work.Batches...)
	}
	return err
}
