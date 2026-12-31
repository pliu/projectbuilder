package sqlite

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

// This file converts a database of version 5, where only the agents' own proposals came in
// batches and the owner's briefs had a workflow of their own. Delete it, with its test and
// testdata, once no such database is left.
const convertible = 5

// How a value of version 5 is written now, if it changed.
var changedColumns = map[string]string{
	"runs.kind":     `CASE kind WHEN 'product' THEN 'evaluate' ELSE kind END`,
	"events.type":   `CASE WHEN type IN ('improvement', 'product_review', 'delivery_started', 'completed') THEN 'work' ELSE type END`,
	"projects.work": `'null'`, // written once its history is there
}

var renamedTables = map[string]string{"work_history": "improvement_history"}

// convert replaces the tables in one transaction. A backup of the old database stays beside it.
func (s *Store) convert(ctx context.Context, path string) (err error) {
	unfinished, err := list(ctx, s.db, scanString, `SELECT name FROM projects WHERE run_state != 'finished' ORDER BY name`)
	if err != nil {
		return err
	}
	if len(unfinished) > 0 {
		return fmt.Errorf("this version can't continue projects that an earlier one began. Finish or cancel them there first: %s", strings.Join(unfinished, ", "))
	}
	backup := fmt.Sprintf("%s.v%d-%s", path, convertible, time.Now().Format("20060102-150405"))
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
		return fmt.Errorf("back up the database: %w", err)
	}
	// Neither can be changed in a transaction. There is only one connection.
	if _, err := s.db.ExecContext(ctx, "PRAGMA foreign_keys = 0"); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "ATTACH ? AS old", backup); err != nil {
		return err
	}
	defer func() {
		_, detachErr := s.db.ExecContext(ctx, "DETACH old")
		_, keysErr := s.db.ExecContext(ctx, "PRAGMA foreign_keys = 1")
		err = errors.Join(err, detachErr, keysErr)
	}()
	if err := s.tx(ctx, func(q querier) error { return convertTables(ctx, q) }); err != nil {
		return err
	}
	slog.Info("converted the database", "backup", backup)
	return nil
}

const tableNames = `SELECT name FROM main.sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`

func convertTables(ctx context.Context, q querier) error {
	replaced, err := list(ctx, q, scanString, tableNames)
	if err != nil {
		return err
	}
	for _, name := range replaced {
		if _, err := q.ExecContext(ctx, "DROP TABLE main."+name); err != nil {
			return err
		}
	}
	if _, err := q.ExecContext(ctx, schema); err != nil {
		return err
	}
	tables, err := list(ctx, q, scanString, tableNames)
	if err != nil {
		return err
	}
	for _, name := range tables {
		columns, err := list(ctx, q, scanString, `SELECT name FROM pragma_table_info(?, 'main') ORDER BY cid`, name)
		if err != nil {
			return err
		}
		values := slices.Clone(columns)
		for i, column := range columns {
			values[i] = cmp.Or(changedColumns[name+"."+column], column)
		}
		statement := fmt.Sprintf("INSERT INTO main.%s (%s) SELECT %s FROM old.%s", name,
			strings.Join(columns, ", "), strings.Join(values, ", "), cmp.Or(renamedTables[name], name))
		if _, err := q.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("convert %s: %w", name, err)
		}
	}
	projects, err := list(ctx, q, scanProject, "SELECT "+projectColumns+" FROM projects")
	if err != nil {
		return err
	}
	for _, p := range projects {
		if err := convertWork(ctx, q, p); err != nil {
			return fmt.Errorf("convert %s: %w", p.Name, err)
		}
	}
	broken, err := list(ctx, q, scanString, "SELECT DISTINCT \"table\" FROM pragma_foreign_key_check")
	if err == nil && len(broken) > 0 {
		err = fmt.Errorf("rows without what they belong to in %s", strings.Join(broken, ", "))
	}
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
	return err
}

// oldBuild is a build with the review that a brief's build had at its end.
type oldBuild struct {
	project.Build
	review *struct {
		Verdict  project.Verdict
		Summary  string
		Evidence []string
	}
}

// convertWork makes a batch of each build from a brief, among those that had one.
func convertWork(ctx context.Context, q querier, p project.Project) error {
	var saved, review string
	if err := q.QueryRowContext(ctx, "SELECT improvement, product_review FROM old.projects WHERE id = ?", p.ID).Scan(&saved, &review); err != nil {
		return err
	}
	work := &project.Work{}
	if err := json.Unmarshal([]byte(saved), &work); err != nil {
		return err
	}
	if work == nil {
		work = &project.Work{}
	}
	p.Work = work
	if err := loadBatches(ctx, q, p); err != nil {
		return err
	}
	builds, err := list(ctx, q, func(r scanner) (b oldBuild, err error) {
		var review string
		if err = r.Scan(&b.Number, &b.Brief, &b.StartSHA, &b.EndSHA, &b.LastTask, &review); err == nil {
			err = json.Unmarshal([]byte(review), &b.review)
		}
		return b, err
	}, "SELECT number, brief, start_sha, end_sha, last_task, product_review FROM old.previous_builds WHERE project_id = ? ORDER BY number", p.ID)
	if err != nil {
		return err
	}
	if p.HasBuild() {
		last := oldBuild{Build: project.Build{Number: len(builds) + 1, Brief: p.Brief, StartSHA: p.BaseSHA}}
		if err := errors.Join(json.Unmarshal([]byte(review), &last.review),
			q.QueryRowContext(ctx, "SELECT coalesce(max(number), 0) FROM tasks WHERE project_id = ?", p.ID).Scan(&last.LastTask)); err != nil {
			return err
		}
		if p.AcceptedBuild == last.Number {
			last.EndSHA = p.AcceptedSHA
		}
		builds = append(builds, last)
	}

	discovered := work.Batches
	work.Batches = nil
	next := 0
	// addUntil adds the builds from briefs up to a number.
	addUntil := func(number int) {
		for ; next < len(builds) && builds[next].Number <= number; next++ {
			b := builds[next]
			if slices.ContainsFunc(discovered, func(c project.Batch) bool { return c.Build == b.Number }) {
				continue
			}
			firstTask := 1
			if next > 0 {
				firstTask = builds[next-1].LastTask + 1
			}
			work.Batches = append(work.Batches, ownBatch(p, b, firstTask))
		}
	}
	for _, c := range discovered {
		c.Settings.Discover = true
		addUntil(c.Build)
		if c.Build == 0 { // it came after the build that it inspected
			for _, b := range builds {
				if b.EndSHA == c.Base {
					addUntil(b.Number)
				}
			}
		}
		work.Batches = append(work.Batches, c)
	}
	addUntil(len(builds))
	if len(work.Batches) == 0 { // cancelled before its first build
		work.Batches = []project.Batch{{Session: p.ID, Decision: project.BatchDiscarded}}
	}
	work.Operation, work.Stage = "", project.WorkFinished

	if err := archiveConverted(ctx, q, p); err != nil {
		return err
	}
	data, err := currentWork(work)
	if err != nil {
		return err
	}
	return execOne(ctx, q, "UPDATE projects SET work = ? WHERE id = ?", string(data), p.ID)
}

// archiveConverted writes the earlier batches again, since their order has changed.
func archiveConverted(ctx context.Context, q querier, p project.Project) error {
	if _, err := q.ExecContext(ctx, "DELETE FROM work_history WHERE project_id = ?", p.ID); err != nil {
		return err
	}
	return archiveBatches(ctx, q, p)
}

func ownBatch(p project.Project, b oldBuild, firstTask int) project.Batch {
	c := project.Batch{
		Session: fmt.Sprintf("%s-build-%d", p.ID, b.Number), Settings: project.WorkSettings{Mission: b.Brief},
		Base: b.StartSHA, Build: b.Number, Candidate: b.EndSHA, Decision: project.BatchAccepted,
		Items: []project.BatchItem{{Status: project.ItemPassed, FirstTask: firstTask, LastTask: b.LastTask}},
	}
	if p.Phase == project.PhaseCancelled && b.EndSHA == "" {
		c.Decision, c.Items[0].Status = project.BatchDiscarded, project.ItemBuilding
	}
	if r := b.review; r != nil {
		c.Verdict, c.Evaluation, c.Evidence = r.Verdict, r.Summary, r.Evidence
	}
	return c
}
