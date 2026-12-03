# 005: Project workspace

## Goal

`internal/workspace` owns the project folder and safely moves agent-written documents into place.

## Context

- [02-data-model.md](../docs/architecture/02-data-model.md): Project folder
- [03-backend.md](../docs/architecture/03-backend.md): workspace
- Uses types from task 002.

## Scope

Build:

- The `Workspace` interface and its local-disk implementation, using `os.Root`

Leave alone:

- Git commands, and checking document contents, which belongs to task 008

## Expected behavior

- The folder layout matches the document exactly
- Only regular `.md` files up to 1 MB are imported; links, absolute paths and `..` are refused
- All files are checked before any is copied
- Repeating an import replaces the earlier result completely, with no leftover files
- `PublishDesign` touches only `docs/architecture/<slug>/` in the repo
- Creating a folder that already exists succeeds, so setup can be repeated

## Acceptance criteria

- Tests cover each kind of unsafe path and link for both imports and reads
- A failed import leaves the previous files unchanged
- A repeated import with fewer files leaves no extras
- Publishing through a symlinked `docs` directory in a cloned repo cannot write outside the repo

## Verification

```sh
go test ./internal/workspace/... -race
```
