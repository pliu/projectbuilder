# 002: Domain types and workflow rules

## Goal

`internal/project` defines every domain type and decides the whole workflow as pure functions.

## Context

- [01-workflow.md](../docs/architecture/01-workflow.md): all of it; this task implements those rules
- [02-data-model.md](../docs/architecture/02-data-model.md): Entities and Schema
- [03-backend.md](../docs/architecture/03-backend.md): project

## Scope

Build:

- Types for all entities, `Snapshot`, `Change`, `Action`, `Command`, `Outcome`, `Summary`, `HistoryEntry`, `RunUsage` and usage totals
- `Next`, `Apply` and `Advance`
- `AllowedActions(Snapshot)`, sharing its rules with `Apply`
- Constants for five correctness iterations, three cleanup iterations and three attempts
- Slug, folder and branch name generation

Leave alone:

- I/O of any kind; this package imports only the standard library and `google/uuid`

## Expected behavior

- `Next` follows the action table exactly
- Commands not allowed in the current state return `ErrConflict`; invalid input returns an error with field names
- Approve, request changes and answers are rejected if their revision or round is not the current one
- A correctness review with no findings, or on iteration 5, starts the cleanup stage with a review; otherwise the next iteration starts
- A cleanup review with no findings, or on iteration 3, finalizes the task; otherwise the next iteration starts with the implementer
- The task ends as `done_with_issues` if any defect from either stage is open, and as `done` otherwise, even with open cleanup findings
- Retryable failures raise `attempt` and fail the project on the third; blocked, unavailable and rejected-credential outcomes fail it at once; usage limits change neither
- Success clears `attempt`, `error` and `guidance`; a retry resets `attempt` and records the guidance in its event
- The final outcome follows the Delivery table, including dry runs for any simulated role
- Names without usable characters still give a valid slug; folder and branch names are unique through their suffix

## Acceptance criteria

- Table tests cover every phase and run state for `Next`, and every command in every state for `Apply`
- A test drives a project from `setup` to `completed` using only these functions
- Tests show exactly five implementer and five reviewer turns in the correctness stage for a task that never passes, followed by the cleanup stage
- Tests show exactly three cleanup reviews and two implementer turns for a cleanup that is never finished
- Tests confirm that `AllowedActions` and `Apply` always agree

## Verification

```sh
go test ./internal/project/... -cover
go vet ./...
```
