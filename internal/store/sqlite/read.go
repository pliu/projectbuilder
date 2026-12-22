package sqlite

import (
	"context"
	"math"

	"github.com/pliu/projectbuilder/internal/project"
)

func getProject(ctx context.Context, q querier, id string) (project.Project, error) {
	return one(ctx, q, scanProject, `SELECT `+projectColumns+` FROM projects WHERE id = ?`, id)
}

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
		for _, p := range projects {
			snapshots[p.ID] = &project.Snapshot{Project: p}
		}
		for _, v := range ends {
			s := snapshots[v.id]
			s.PreviousBuilds = append(s.PreviousBuilds, v.b)
		}
		// Only build ownership is needed here, never the archived diffs and logs.
		type attempt struct {
			id    string
			cycle project.Cycle
		}
		attempts, err := list(ctx, q, func(r scanner) (v attempt, err error) {
			err = r.Scan(&v.id, &v.cycle.Build, &v.cycle.Decision)
			return v, err
		}, "SELECT project_id, build, decision FROM improvement_history WHERE build>0 AND decision!='accepted' ORDER BY project_id,ordinal")
		if err != nil {
			return err
		}
		abandoned := map[string][]project.Cycle{}
		for _, v := range attempts {
			abandoned[v.id] = append(abandoned[v.id], v.cycle)
		}
		for id, cycles := range abandoned {
			i := *snapshots[id].Project.Improvement
			i.Cycles = append(cycles, i.Cycles...)
			snapshots[id].Project.Improvement = &i
		}
		tasks, err := list(ctx, q, scanTask, `SELECT `+taskColumns+` FROM tasks ORDER BY project_id, number`)
		if err != nil {
			return err
		}
		numbers := map[string]int{}
		for _, t := range tasks {
			numbers[t.ID] = t.Number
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
		runs, err := list(ctx, q, scanRun, `SELECT `+allRunColumns+` FROM runs ORDER BY seq`)
		if err != nil {
			return err
		}
		for _, r := range runs {
			sum := index[r.ProjectID]
			sum.Usage.Add(r)
			if r.PreferCurrent(sum.CurrentRun) {
				sum.CurrentRun = &r
				sum.CurrentTask = numbers[r.TaskID]
			}
		}
		return nil
	})
	return out, err
}

func workflow(ctx context.Context, q querier, id string, r *project.Records, worker bool) (err error) {
	if r.Project, err = getProject(ctx, q, id); err != nil {
		return err
	}
	if err = loadCycles(ctx, q, r.Project, worker); err != nil {
		return err
	}
	if r.PreviousBuilds, err = list(ctx, q, scanBuild, "SELECT "+buildColumns+" FROM previous_builds WHERE project_id=? ORDER BY number", id); err != nil {
		return err
	}
	// Keep the latest round and revision even across a build boundary.
	// They supply the next global sequence numbers.
	var round, revision int
	if worker && len(r.PreviousBuilds) > 0 {
		prev := r.PreviousBuilds[len(r.PreviousBuilds)-1]
		round, revision = prev.LastRound, prev.Revision
	}
	if r.Rounds, err = roundsOf(ctx, q, id, round); err != nil {
		return err
	}
	if r.Revisions, err = revisionsOf(ctx, q, id, revision); err != nil {
		return err
	}
	if err = loadTasks(ctx, q, id, r); err != nil {
		return err
	}
	r.Findings, err = findingsOf(ctx, q, id)
	return err
}

func (s *Store) Snapshot(ctx context.Context, id string) (project.Snapshot, error) {
	var r project.Records
	err := s.tx(ctx, func(q querier) error { return workflow(ctx, q, id, &r, false) })
	return r.Snapshot(), err
}

func (s *Store) Records(ctx context.Context, id string) (project.Records, error) {
	var r project.Records
	err := s.tx(ctx, func(q querier) (err error) {
		if err = workflow(ctx, q, id, &r, false); err != nil {
			return err
		}
		r.Runs, err = runsOf(ctx, q, id)
		return err
	})
	return r, err
}

func (s *Store) ActiveProjectIDs(ctx context.Context) ([]string, error) {
	return list(ctx, s.db, scanString, `SELECT id FROM projects WHERE run_state = 'active' ORDER BY created_at, id`)
}

func (s *Store) Run(ctx context.Context, id string) (project.Run, error) {
	return getRun(ctx, s.db, id)
}

func getRun(ctx context.Context, q querier, id string) (project.Run, error) {
	return one(ctx, q, scanRun, `SELECT `+allRunColumns+` FROM runs WHERE id = ?`, id)
}

func (s *Store) Runs(ctx context.Context, projectID string) ([]project.Run, error) {
	return runsOf(ctx, s.db, projectID)
}

func (s *Store) Rounds(ctx context.Context, projectID string) (out []project.QuestionRound, err error) {
	err = s.tx(ctx, func(q querier) error {
		out, err = roundsOf(ctx, q, projectID, 0)
		return err
	})
	return out, err
}

func (s *Store) Revisions(ctx context.Context, projectID string) (out []project.DesignRevision, err error) {
	err = s.tx(ctx, func(q querier) error {
		out, err = revisionsOf(ctx, q, projectID, 0)
		return err
	})
	return out, err
}

func (s *Store) History(ctx context.Context, projectID string) ([]project.HistoryEntry, error) {
	var r project.Records
	err := s.tx(ctx, func(q querier) (err error) {
		if r.Rounds, err = roundsOf(ctx, q, projectID, 0); err != nil {
			return err
		}
		if r.Revisions, err = revisionsOf(ctx, q, projectID, 0); err != nil {
			return err
		}
		if err = loadTasks(ctx, q, projectID, &r); err != nil {
			return err
		}
		if r.Findings, err = findingsOf(ctx, q, projectID); err != nil {
			return err
		}
		if r.Runs, err = runsOf(ctx, q, projectID); err != nil {
			return err
		}
		r.Events, err = list(ctx, q, scanEvent, `SELECT * FROM events WHERE project_id = ? ORDER BY id`, projectID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return r.History(), nil
}

func (s *Store) Conversation(ctx context.Context, k project.ConversationKey) (project.Conversation, error) {
	scan := func(r scanner) (project.Conversation, error) {
		c := project.Conversation{ConversationKey: k}
		err := r.Scan(&c.Agent, &c.SessionID, &c.ResumeState)
		return c, err
	}
	return one(ctx, s.db, scan, `SELECT agent, session_id, resume_state FROM conversations WHERE project_id = ? AND role = ? AND task_id = ?`,
		k.ProjectID, k.Role, k.TaskID)
}

func (s *Store) LastEventID(ctx context.Context) (int64, error) {
	var last int64
	err := s.db.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM events").Scan(&last)
	return last, err
}

func (s *Store) RunFolder(ctx context.Context, runID string) (string, error) {
	return one(ctx, s.db, scanString, "SELECT p.dir_name FROM runs r JOIN projects p ON p.id=r.project_id WHERE r.id=?", runID)
}

func (s *Store) EventsAfter(ctx context.Context, afterID int64, limit int) ([]project.Event, error) {
	return list(ctx, s.db, scanEvent, `SELECT * FROM events WHERE id > ? ORDER BY id LIMIT ?`, afterID, limit)
}

func (s *Store) ProjectEvents(ctx context.Context, projectID string, beforeID int64, limit int) ([]project.Event, error) {
	if beforeID == 0 {
		beforeID = math.MaxInt64
	}
	return list(ctx, s.db, scanEvent, `SELECT * FROM events WHERE project_id = ? AND id < ? ORDER BY id DESC LIMIT ?`, projectID, beforeID, limit)
}

func roundsOf(ctx context.Context, q querier, projectID string, first int) ([]project.QuestionRound, error) {
	rounds, err := list(ctx, q, scanRound, `SELECT `+roundColumns+` FROM question_rounds WHERE project_id = ? AND number >= ? ORDER BY number`, projectID, first)
	if err != nil {
		return nil, err
	}
	for i := range rounds {
		rounds[i].Questions, err = list(ctx, q, scanQuestion, `SELECT `+questionColumns+` FROM questions WHERE round_id = ? ORDER BY position`, rounds[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return rounds, nil
}

func revisionsOf(ctx context.Context, q querier, projectID string, first int) ([]project.DesignRevision, error) {
	revisions, err := list(ctx, q, scanRevision, `SELECT `+revisionColumns+` FROM design_revisions WHERE project_id = ? AND number >= ? ORDER BY number`, projectID, first)
	if err != nil {
		return nil, err
	}
	for i := range revisions {
		r := &revisions[i]
		r.Documents, err = list(ctx, q, scanDocument, `SELECT path, title FROM design_documents WHERE project_id = ? AND revision = ? ORDER BY position`, projectID, r.Number)
		if err != nil {
			return nil, err
		}
		r.Comments, err = list(ctx, q, scanComment, `SELECT `+commentColumns+` FROM design_comments WHERE project_id = ? AND revision = ? ORDER BY position`, projectID, r.Number)
		if err != nil {
			return nil, err
		}
	}
	return revisions, nil
}

func loadTasks(ctx context.Context, q querier, projectID string, r *project.Records) error {
	all, err := list(ctx, q, scanTask, `SELECT `+taskColumns+` FROM tasks WHERE project_id = ? ORDER BY abs(number)`, projectID)
	if err != nil {
		return err
	}
	for _, t := range all {
		if t.IsBuildReview() {
			r.BuildReviews = append(r.BuildReviews, t)
		} else {
			r.Tasks = append(r.Tasks, t)
		}
	}
	return nil
}

// findingOrder puts the correctness stage before cleanup.
const findingOrder = ` ORDER BY task_id, stage DESC, iteration, position`

func findingsOf(ctx context.Context, q querier, projectID string) ([]project.Finding, error) {
	return list(ctx, q, scanFinding, `SELECT `+findingColumns+` FROM findings
		WHERE task_id IN (SELECT id FROM tasks WHERE project_id = ?)`+findingOrder, projectID)
}

func runsOf(ctx context.Context, q querier, projectID string) ([]project.Run, error) {
	return list(ctx, q, scanRun, `SELECT `+allRunColumns+` FROM runs WHERE project_id = ? ORDER BY seq`, projectID)
}
