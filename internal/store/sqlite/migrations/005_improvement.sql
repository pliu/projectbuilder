-- The session and history change atomically with the project version.
ALTER TABLE projects ADD COLUMN improvement TEXT NOT NULL DEFAULT 'null';

CREATE TABLE new_runs (
    seq                 INTEGER PRIMARY KEY AUTOINCREMENT, -- order of creation
    id                  TEXT NOT NULL UNIQUE,
    project_id          TEXT NOT NULL REFERENCES projects (id),
    task_id             TEXT,
    stage               TEXT CHECK (stage IN ('correctness', 'cleanup')),
    iteration           INTEGER,
    kind                TEXT NOT NULL CHECK (kind IN ('plan', 'breakdown', 'implement', 'review', 'inspect', 'rank', 'scope', 'evaluate')),
    agent               TEXT NOT NULL,
    status              TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'limited', 'interrupted')),
    not_before          TEXT,
    summary             TEXT NOT NULL,
    error               TEXT NOT NULL,
    created_at          TEXT NOT NULL,
    started_at          TEXT,
    finished_at         TEXT,
    -- Usage. NULL means unknown, which is different from zero.
    duration_ms         INTEGER,
    model               TEXT NOT NULL DEFAULT '',
    input_tokens        INTEGER,
    cached_input_tokens INTEGER,
    cache_write_tokens  INTEGER,
    output_tokens       INTEGER,
    cost_usd            REAL,
    cost_source         TEXT NOT NULL DEFAULT 'unknown' CHECK (cost_source IN ('reported', 'calculated', 'simulated', 'unknown')),
    FOREIGN KEY (project_id, task_id) REFERENCES tasks (project_id, id)
);
INSERT INTO new_runs SELECT * FROM runs;
DROP TABLE runs;
ALTER TABLE new_runs RENAME TO runs;
ALTER TABLE runs ADD COLUMN session TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN cycle INTEGER NOT NULL DEFAULT 0;
CREATE INDEX runs_by_project ON runs (project_id, seq);
CREATE INDEX open_runs ON runs (status) WHERE status IN ('queued', 'running');

CREATE TABLE new_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT NOT NULL REFERENCES projects (id),
    type       TEXT NOT NULL CHECK (type IN ('created', 'repo_ready', 'questions_asked', 'answered', 'design_ready', 'changes_requested', 'approved', 'design_published', 'tasks_ready', 'task_started', 'task_implemented', 'task_reviewed', 'task_finished', 'delivery_started', 'completed', 'paused', 'resumed', 'attempt_failed', 'limited', 'failed', 'retried', 'cancelled', 'run_changed', 'details_changed', 'continued', 'improvement')),
    message    TEXT NOT NULL,
    actor      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    task       INTEGER NOT NULL DEFAULT 0
);
INSERT INTO new_events (id, project_id, type, message, actor, created_at, task) SELECT id, project_id, type, message, actor, created_at, task FROM events;
DROP TABLE events;
ALTER TABLE new_events RENAME TO events;
CREATE INDEX events_by_project ON events (project_id, id);
