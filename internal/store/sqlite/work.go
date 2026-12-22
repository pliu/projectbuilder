package sqlite

import (
	"context"

	"github.com/pliu/projectbuilder/internal/project"
)

// Work reads the state and turn inputs together, before recording the new run.
func (s *Store) Work(ctx context.Context, id string) (project.Records, error) {
	var r project.Records
	err := s.tx(ctx, func(q querier) error {
		if err := workflow(ctx, q, id, &r, true); err != nil {
			return err
		}
		snapshot := r.Snapshot()
		a := project.Next(snapshot)
		i := r.Project.Improvement
		budget := i.Live() && i.Current().Settings.Budget > 0
		if !a.IsTurn() && !(budget && a.ChecksLimits()) {
			return nil
		}
		var err error
		const query = "SELECT " + allRunColumns + " FROM runs WHERE project_id=? AND "
		if t, ok := snapshot.CurrentTask(); !budget && ok && t.IsBuildReview() && a.Kind == project.DoImplement {
			// The implementer needs all reviewer summaries from the previous round.
			r.Runs, err = list(ctx, q, scanRun, query+"task_id=? AND stage=? AND (kind='implement' OR (kind='review' AND iteration=? AND status='succeeded')) ORDER BY seq", id, t.ID, t.Stage, t.Iteration-1)
		} else if budget {
			// Spend includes failed and interrupted runs across all cycles of this session.
			r.Runs, err = list(ctx, q, scanRun, query+"session=? ORDER BY seq", id, i.Current().Session)
		} else if i.Live() {
			c := i.Current()
			r.Runs, err = list(ctx, q, scanRun, query+"session=? AND cycle=? AND kind=? AND task_id IS ? ORDER BY seq", id, c.Session, c.Number, a.RunKind(), optional(a.TaskID))
		} else {
			build := snapshot.BuildNumber()
			r.Runs, err = list(ctx, q, scanRun, query+"session='' AND build=? AND kind=? AND task_id IS ? ORDER BY seq", id, build, a.RunKind(), optional(a.TaskID))
		}
		return err
	})
	return r, err
}
