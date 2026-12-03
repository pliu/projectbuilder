# 004: Git operations

## Goal

`internal/gitops` performs every git operation safely in repos that untrusted agents can modify.

## Context

- [03-backend.md](../docs/architecture/03-backend.md): gitops, especially the safety rules
- [01-workflow.md](../docs/architecture/01-workflow.md): Setup and Implementation
- `/Users/pengliu/code/codey/internal/gitops` is a useful reference, but its way of putting the token in the remote URL must not be copied.

## Scope

Build:

- All functions listed in the gitops section
- Typed errors that separate rejected credentials and missing repos or branches from temporary failures

Leave alone:

- GitHub's API; project folder layout

## Expected behavior

- The token appears in no file, command line, error or log
- Commands that use the token never run in an agent-writable repo
- Hooks and the token are disabled for all other commands
- `Probe` rejects other URL schemes, values starting with `-`, and empty repos, and never prompts for credentials
- `Checkpoint` includes new, deleted and agent-committed changes, and returns the current commit if nothing changed
- `ResetTo` returns to the work branch even if an agent switched away, removes untracked files and keeps ignored ones
- `Squash` gives the same tree when repeated, and creates no commit if the task changed nothing
- The user's git identity is used, with a fallback if there is none
- Cancelling the context stops the git process

## Acceptance criteria

- Tests use real git with temporary local repos and no network
- A planted `pre-commit` and `pre-push` hook never runs
- A planted remote or URL rewrite in the repo's config does not affect `Push`
- A test with a local HTTP server shows that the token is sent only to the intended host
- Squash is tested after a simulated crash at each step

## Verification

```sh
go test ./internal/gitops/... -race
```
