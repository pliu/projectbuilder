-- The current build is on projects until another brief takes its place.
CREATE TABLE previous_builds (
    project_id  TEXT NOT NULL REFERENCES projects (id),
    number      INTEGER NOT NULL,
    brief       TEXT NOT NULL,
    start_sha   TEXT NOT NULL,
    end_sha     TEXT NOT NULL,
    last_round  INTEGER NOT NULL,
    revision    INTEGER NOT NULL,
    last_task   INTEGER NOT NULL,
    pr_url      TEXT NOT NULL,
    pr_title    TEXT NOT NULL,
    pr_body     TEXT NOT NULL,
    finished_at TEXT NOT NULL,
    PRIMARY KEY (project_id, number)
);

-- Allow the continued event while preserving timeline IDs and task links.
CREATE TABLE new_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT NOT NULL REFERENCES projects (id),
    type       TEXT NOT NULL CHECK (type IN ('created', 'repo_ready', 'questions_asked', 'answered', 'design_ready', 'changes_requested', 'approved', 'design_published', 'tasks_ready', 'task_started', 'task_implemented', 'task_reviewed', 'task_finished', 'delivery_started', 'completed', 'paused', 'resumed', 'attempt_failed', 'limited', 'failed', 'retried', 'cancelled', 'run_changed', 'details_changed', 'continued')),
    message    TEXT NOT NULL,
    actor      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    task       INTEGER NOT NULL DEFAULT 0
);
INSERT INTO new_events (id, project_id, type, message, actor, created_at, task) SELECT id, project_id, type, message, actor, created_at, task FROM events;
DROP TABLE events;
ALTER TABLE new_events RENAME TO events;
CREATE INDEX events_by_project ON events (project_id, id);
