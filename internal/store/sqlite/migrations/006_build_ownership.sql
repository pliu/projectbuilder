-- Preserve usage for late turns without allowing them to resume a new build.
ALTER TABLE runs ADD COLUMN build INTEGER NOT NULL DEFAULT 0;

-- Preserve recovery for sessions paused by a previous version.
UPDATE projects SET improvement = json_set(improvement, '$.blocked_by', 'unknown_cost')
WHERE run_state = 'paused' AND json_extract(improvement, '$.stop_reason') = 'Unknown turn cost';

-- Only the last cycle can change. Keep older evidence out of the project
-- row and index abandoned attempts for progress summaries.
CREATE TABLE improvement_history (
    project_id TEXT NOT NULL REFERENCES projects(id),
    ordinal INTEGER NOT NULL,
    build INTEGER NOT NULL,
    decision TEXT NOT NULL,
    cycle TEXT NOT NULL,
    PRIMARY KEY(project_id, ordinal)
);
CREATE INDEX improvement_builds ON improvement_history(project_id, ordinal, build, decision);
