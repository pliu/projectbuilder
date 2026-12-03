# 012: Control service

## Goal

`internal/control` offers every human command and query as one Go API.

## Context

- [03-backend.md](../docs/architecture/03-backend.md): control
- [01-workflow.md](../docs/architecture/01-workflow.md): Setup checks, Human actions
- [05-api.md](../docs/architecture/05-api.md): what each endpoint must return
- Uses `project`, `store`, `workspace`, `gitops`, `hosting` and `agent`. It must not import `engine`.

## Scope

Build:

- Project creation with all its checks
- All human actions, detail edits and queries
- The actor read from the request context, `local` by default

Leave alone:

- HTTP and JSON

## Expected behavior

- Creation reports all field errors together, and stores nothing if any check fails
- A GitHub token is required only when a real pull request will be opened
- Unavailable agents are rejected at creation, by name
- The engine is woken or interrupted only after the change is saved
- If the engine changes the project at the same time, a command still allowed is retried on the new state, and otherwise returns a conflict
- Comments must name a document in that revision or the whole design

## Acceptance criteria

- Every command is tested for success, conflict and invalid input
- Creation is tested for new, GitHub, other URL and local path sources, and for each failure
- Each change records the right actor

## Verification

```sh
go test ./internal/control/... -race
```
