// Package sqlite implements store.Store with SQLite.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // driver

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

//go:embed schema.sql
var schema string

const schemaVersion = 9

// Store keeps everything in one database file.
type Store struct{ db *sql.DB }

var _ store.Store = (*Store)(nil)

// Open opens the database at path, initializing an empty database.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := url.URL{
		Scheme: "file", OmitHost: true, Path: path,
		RawQuery: "_pragma=foreign_keys(1)&_pragma=journal_mode(wal)&_pragma=busy_timeout(5000)",
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite allows one writer at a time. With a single connection,
	// transactions simply wait for each other.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.initialize(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) initialize(ctx context.Context) error {
	return s.tx(ctx, func(q querier) error {
		var version int
		if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version == schemaVersion {
			return nil
		}
		if version == 7 {
			// Existing follow-ups use the full task diff until the next checkpoint.
			if _, err := q.ExecContext(ctx, "ALTER TABLE tasks ADD COLUMN previous_checkpoint_sha TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
			version = 8
		}
		if version == 8 {
			// Build fixes used to carry the number of the next review.
			// Shift all attempts with their active turn so retries still match.
			_, err := q.ExecContext(ctx, `
				ALTER TABLE tasks ADD COLUMN final_correctness_round INTEGER NOT NULL DEFAULT 0;
				UPDATE runs SET iteration = iteration - 1
					WHERE kind = 'implement' AND iteration > 1 AND task_id IN (SELECT id FROM tasks WHERE number < 0);
				UPDATE tasks SET iteration = iteration - 1
					WHERE number < 0 AND status = 'implementing' AND iteration > 1;
				PRAGMA user_version = 9;`)
			return err
		}
		var empty bool
		if err := q.QueryRowContext(ctx, "SELECT NOT EXISTS (SELECT 1 FROM sqlite_schema)").Scan(&empty); err != nil {
			return err
		}
		if version != 0 || !empty {
			return fmt.Errorf("unsupported database version %d (expected %d). Choose a fresh data directory", version, schemaVersion)
		}
		if _, err := q.ExecContext(ctx, schema); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
		return err
	})
}

// querier is the database or a transaction.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// tx runs f in a transaction and commits it if f succeeds.
func (s *Store) tx(ctx context.Context, f func(q querier) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // no effect after a commit
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// execOne runs a statement, and returns store.ErrNotFound if it affects no row.
func execOne(ctx context.Context, q querier, query string, args ...any) error {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// list collects all rows of a query.
func list[T any](ctx context.Context, q querier, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// one returns the single row of a query, or ErrNotFound.
func one[T any](ctx context.Context, q querier, scan func(scanner) (T, error), query string, args ...any) (T, error) {
	v, err := scan(q.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		err = store.ErrNotFound
	}
	return v, err
}

// insertEvent adds an event about the given project.
func insertEvent(ctx context.Context, q querier, projectID string, e project.Event) error {
	if e.ProjectID != projectID {
		return fmt.Errorf("the event of a change to project %s is about project %q", projectID, e.ProjectID)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO events (project_id, type, message, actor, created_at, task) VALUES (?, ?, ?, ?, ?, ?)`,
		e.ProjectID, e.Type, e.Message, e.Actor, ts(e.CreatedAt), e.Task)
	return err
}
