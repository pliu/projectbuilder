# 003: SQLite store

## Goal

`internal/store` and `internal/store/sqlite` persist all state, with atomic workflow changes.

## Context

- [02-data-model.md](../docs/architecture/02-data-model.md): Schema, Concurrent changes, Crash safety, History view, Migrations
- [03-backend.md](../docs/architecture/03-backend.md): store
- Uses the types from task 002.

## Scope

Build:

- The `Store` interface and its SQLite implementation with `modernc.org/sqlite`
- Embedded, numbered migrations
- Usage totals for tasks, projects and the project list, and by role and agent
- A reusable test suite that takes any `Store`, so a later Postgres version can run it

Leave alone:

- Project files and any workflow decisions

## Expected behavior

- `Commit` writes everything in a `Change` or nothing, and returns `ErrStale` if the version differs
- `UpdateDetails` does not change `state_version`
- `RecordUsage` works whatever the project's version or state, and saves the conversation with it
- An empty cost, duration or token count stays distinct from zero
- Totals add known values and count unknown ones; they include failed, limited and interrupted turns
- `History` merges rounds, revisions with comments and responses, review iterations of both stages and retries, oldest first
- `InterruptOpenRuns` affects only queued and running turns

## Acceptance criteria

- Every type survives a round trip with all fields set
- Two concurrent commits from the same version: exactly one succeeds
- A failure in the middle of `Commit` leaves nothing behind
- Migrations work on an empty database and do nothing when repeated
- Totals are correct with a mix of reported, simulated and unknown costs

## Verification

```sh
go test ./internal/store/... -race
```
