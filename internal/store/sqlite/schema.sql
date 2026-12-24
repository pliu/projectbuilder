CREATE TABLE projects (
    id                TEXT PRIMARY KEY,
    slug              TEXT NOT NULL,
    dir_name          TEXT NOT NULL UNIQUE,
    name              TEXT NOT NULL,
    notes             TEXT NOT NULL,
    brief             TEXT NOT NULL,
    source_kind       TEXT NOT NULL CHECK (source_kind IN ('new', 'git')),
    repo_url          TEXT NOT NULL,
    base_branch       TEXT NOT NULL,
    base_sha          TEXT NOT NULL,
    work_branch       TEXT NOT NULL,
    planner_agent     TEXT NOT NULL,
    implementer_agent TEXT NOT NULL,
    reviewer_agent    TEXT NOT NULL,
    phase             TEXT NOT NULL CHECK (phase IN ('setup', 'planning', 'approval', 'breakdown', 'implementation', 'delivery', 'completed', 'cancelled')),
    run_state         TEXT NOT NULL CHECK (run_state IN ('active', 'waiting', 'paused', 'failed', 'finished')),
    error             TEXT NOT NULL,
    guidance          TEXT NOT NULL,
    attempt           INTEGER NOT NULL,
    current_revision  INTEGER NOT NULL,
    design_commit     TEXT NOT NULL,
    delivery_kind     TEXT NOT NULL CHECK (delivery_kind IN ('none', 'local_branch', 'dry_run', 'pull_request')),
    pr_url            TEXT NOT NULL,
    pr_title          TEXT NOT NULL,
    pr_body           TEXT NOT NULL,
    state_version     INTEGER NOT NULL,
    created_by        TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    finished_at       TEXT,
    improvement       TEXT NOT NULL,
    product_review    TEXT NOT NULL
);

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
    product_review TEXT NOT NULL,
    PRIMARY KEY (project_id, number)
);

-- Only the last batch can change. Keep older evidence out of the project
-- row and index abandoned attempts for progress summaries.
CREATE TABLE improvement_history (
    project_id TEXT NOT NULL REFERENCES projects(id),
    ordinal INTEGER NOT NULL,
    build INTEGER NOT NULL,
    decision TEXT NOT NULL,
    batch TEXT NOT NULL,
    PRIMARY KEY(project_id, ordinal)
);
CREATE INDEX improvement_builds ON improvement_history(project_id, ordinal, build, decision);

CREATE TABLE question_rounds (
    id          TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects (id),
    number      INTEGER NOT NULL,
    created_at  TEXT NOT NULL,
    answered_at TEXT,
    answered_by TEXT NOT NULL,
    UNIQUE (project_id, number)
);

CREATE TABLE questions (
    id       TEXT PRIMARY KEY,
    round_id TEXT NOT NULL REFERENCES question_rounds (id),
    position INTEGER NOT NULL,
    text     TEXT NOT NULL,
    why      TEXT NOT NULL,
    options  TEXT NOT NULL, -- JSON list
    answer   TEXT NOT NULL,
    UNIQUE (round_id, position)
);

CREATE TABLE design_revisions (
    project_id TEXT NOT NULL REFERENCES projects (id),
    number     INTEGER NOT NULL,
    summary    TEXT NOT NULL,
    created_at TEXT NOT NULL,
    decision   TEXT NOT NULL CHECK (decision IN ('pending', 'approved', 'changes_requested')),
    decided_by TEXT NOT NULL,
    decided_at TEXT,
    approved_hashes TEXT NOT NULL,
    PRIMARY KEY (project_id, number)
);

CREATE TABLE design_documents (
    project_id TEXT NOT NULL,
    revision   INTEGER NOT NULL,
    position   INTEGER NOT NULL,
    path       TEXT NOT NULL,
    title      TEXT NOT NULL,
    PRIMARY KEY (project_id, revision, position),
    UNIQUE (project_id, revision, path),
    FOREIGN KEY (project_id, revision) REFERENCES design_revisions (project_id, number)
);

CREATE TABLE design_comments (
    id                TEXT PRIMARY KEY,
    project_id        TEXT NOT NULL,
    revision          INTEGER NOT NULL,
    position          INTEGER NOT NULL,
    document_path     TEXT NOT NULL, -- empty means the whole design
    body              TEXT NOT NULL,
    author            TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    response_action   TEXT NOT NULL CHECK (response_action IN ('', 'changed', 'not_changed')),
    response_note     TEXT NOT NULL,
    response_revision INTEGER NOT NULL,
    UNIQUE (project_id, revision, position),
    FOREIGN KEY (project_id, revision) REFERENCES design_revisions (project_id, number)
);

CREATE TABLE tasks (
    id                  TEXT PRIMARY KEY,
    project_id          TEXT NOT NULL REFERENCES projects (id),
    number              INTEGER NOT NULL,
    title               TEXT NOT NULL,
    path                TEXT NOT NULL,
    status              TEXT NOT NULL CHECK (status IN ('pending', 'implementing', 'reviewing', 'finalizing', 'done', 'done_with_issues')),
    stage               TEXT NOT NULL CHECK (stage IN ('correctness', 'cleanup')),
    iteration           INTEGER NOT NULL,
    base_sha            TEXT NOT NULL,
    checkpoint_sha      TEXT NOT NULL,
    commit_sha          TEXT NOT NULL,
    implementer_summary TEXT NOT NULL,
    started_at          TEXT,
    finished_at         TEXT,
    repair_brief        TEXT NOT NULL,
    previous_checkpoint_sha TEXT NOT NULL,
    final_correctness_round INTEGER NOT NULL,
    UNIQUE (project_id, number),
    UNIQUE (project_id, id) -- for the foreign key in runs
);

CREATE TABLE findings (
    id              TEXT PRIMARY KEY,
    task_id         TEXT NOT NULL REFERENCES tasks (id),
    stage           TEXT NOT NULL CHECK (stage IN ('correctness', 'cleanup')),
    iteration       INTEGER NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('defect', 'cleanup')),
    position        INTEGER NOT NULL,
    title           TEXT NOT NULL,
    body            TEXT NOT NULL,
    file            TEXT NOT NULL,
    line            INTEGER NOT NULL, -- 0 if not given
    response_action TEXT NOT NULL CHECK (response_action IN ('', 'fixed', 'disputed')),
    response_note   TEXT NOT NULL,
    UNIQUE (task_id, stage, iteration, position)
);

CREATE TABLE runs (
    seq                 INTEGER PRIMARY KEY AUTOINCREMENT, -- order of creation
    id                  TEXT NOT NULL UNIQUE,
    project_id          TEXT NOT NULL REFERENCES projects (id),
    task_id             TEXT,
    stage               TEXT CHECK (stage IN ('correctness', 'cleanup')),
    iteration           INTEGER,
    kind                TEXT NOT NULL CHECK (kind IN ('plan', 'breakdown', 'implement', 'review', 'inspect', 'scope', 'evaluate')),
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
    session             TEXT NOT NULL,
    batch               INTEGER NOT NULL,
    build               INTEGER NOT NULL,
    output_run_id       TEXT NOT NULL,
    FOREIGN KEY (project_id, task_id) REFERENCES tasks (project_id, id)
);
CREATE INDEX runs_by_project ON runs (project_id, seq);
CREATE INDEX open_runs ON runs (status) WHERE status IN ('queued', 'running');

-- The session of each attempt. The quota columns are only set if a usage
-- limit interrupted it.
CREATE TABLE run_sessions (
    run_id       TEXT PRIMARY KEY REFERENCES runs (id),
    role         TEXT NOT NULL,
    independent  INTEGER NOT NULL,
    quota_action TEXT NOT NULL,
    checkpoint   TEXT NOT NULL,
    revision     INTEGER NOT NULL,
    session_id   TEXT NOT NULL,
    resume_state TEXT NOT NULL
);

CREATE TABLE conversations (
    project_id   TEXT NOT NULL REFERENCES projects (id),
    role         TEXT NOT NULL CHECK (role IN ('planner', 'implementer', 'reviewer', 'cleanup_reviewer')),
    task_id      TEXT NOT NULL, -- empty for the planner
    agent        TEXT NOT NULL,
    session_id   TEXT NOT NULL,
    resume_state TEXT NOT NULL,
    PRIMARY KEY (project_id, role, task_id)
);

CREATE TABLE events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT NOT NULL REFERENCES projects (id),
    type       TEXT NOT NULL CHECK (type IN ('created', 'repo_ready', 'questions_asked', 'answered', 'design_ready', 'changes_requested', 'approved', 'design_published', 'tasks_ready', 'task_started', 'task_implemented', 'task_reviewed', 'task_finished', 'delivery_started', 'completed', 'paused', 'resumed', 'attempt_failed', 'limited', 'failed', 'retried', 'cancelled', 'run_changed', 'details_changed', 'continued', 'improvement', 'product_review')),
    message    TEXT NOT NULL,
    actor      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    task       INTEGER NOT NULL
);
CREATE INDEX events_by_project ON events (project_id, id);
