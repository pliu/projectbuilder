ALTER TABLE projects ADD COLUMN product_review TEXT NOT NULL DEFAULT 'null';
ALTER TABLE previous_builds ADD COLUMN product_review TEXT NOT NULL DEFAULT 'null';
ALTER TABLE tasks ADD COLUMN repair_brief TEXT NOT NULL DEFAULT '';

-- Expand the event type constraint without losing event IDs.
CREATE TABLE new_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT NOT NULL REFERENCES projects (id),
    type       TEXT NOT NULL CHECK (type IN ('created', 'repo_ready', 'questions_asked', 'answered', 'design_ready', 'changes_requested', 'approved', 'design_published', 'tasks_ready', 'task_started', 'task_implemented', 'task_reviewed', 'task_finished', 'delivery_started', 'completed', 'paused', 'resumed', 'attempt_failed', 'limited', 'failed', 'retried', 'cancelled', 'run_changed', 'details_changed', 'continued', 'improvement', 'product_review')),
    message    TEXT NOT NULL,
    actor      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    task       INTEGER NOT NULL DEFAULT 0
);
INSERT INTO new_events (id, project_id, type, message, actor, created_at, task) SELECT id, project_id, type, message, actor, created_at, task FROM events;
DROP TABLE events;
ALTER TABLE new_events RENAME TO events;
CREATE INDEX events_by_project ON events (project_id, id);
