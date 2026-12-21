package sqlite

import (
	"context"
	"encoding/json"

	"github.com/pliu/projectbuilder/internal/project"
)

// Older databases keep all cycles inline until the next workflow commit.
// The last cycle stays mutable for owner decisions and publication.
func currentImprovement(i *project.Improvement) ([]byte, error) {
	if i == nil || len(i.Cycles) < 2 {
		return json.Marshal(i)
	}
	current := *i
	current.Cycles = i.Cycles[len(i.Cycles)-1:]
	return json.Marshal(current)
}

func archiveCycles(ctx context.Context, q querier, p project.Project) error {
	i := p.Improvement
	if i == nil || len(i.Cycles) < 2 {
		return nil
	}
	var saved int
	if err := q.QueryRowContext(ctx, "SELECT coalesce(max(ordinal),0) FROM improvement_history WHERE project_id=?", p.ID).Scan(&saved); err != nil {
		return err
	}
	for n := saved; n < len(i.Cycles)-1; n++ {
		c := i.Cycles[n]
		data, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err = q.ExecContext(ctx, "INSERT INTO improvement_history (project_id,ordinal,build,decision,cycle) VALUES (?,?,?,?,?)", p.ID, n+1, c.Build, c.Decision, string(data)); err != nil {
			return err
		}
	}
	return nil
}

func loadCycles(ctx context.Context, q querier, p project.Project, worker bool) error {
	if p.Improvement == nil {
		return nil
	}
	// The engine needs lineage, ranking history and pending publication.
	// Only the current cycle is mutable. archiveCycles never rewrites earlier rows.
	columns := "cycle"
	if worker {
		columns = `json_object('build',build,'decision',decision,
   'base',json_extract(cycle,'$.base'),'candidate',json_extract(cycle,'$.candidate'),
   'selected',json_extract(cycle,'$.selected'),'proposals',json_extract(cycle,'$.proposals'))`
	}
	history, err := list(ctx, q, func(r scanner) (c project.Cycle, err error) {
		var data string
		if err = r.Scan(&data); err == nil {
			err = json.Unmarshal([]byte(data), &c)
		}
		return c, err
	}, "SELECT "+columns+" FROM improvement_history WHERE project_id=? ORDER BY ordinal", p.ID)
	if err == nil && len(history) > 0 {
		p.Improvement.Cycles = append(history, p.Improvement.Cycles...)
	}
	return err
}
