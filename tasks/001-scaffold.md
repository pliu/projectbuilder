# 001: Project scaffold

## Goal

A Go server that starts, reads its configuration and serves an embedded placeholder React app, with one command each for build, test and development.

## Context

- [03-backend.md](../docs/architecture/03-backend.md): Packages, Configuration
- [06-ui.md](../docs/architecture/06-ui.md): introduction and Structure
- This is the first task. The directory contains only documents and may not be a git repo yet.

## Scope

Build:

- Go module `github.com/pliu/projectbuilder` and `cmd/projectbuilder`
- `internal/config`: every variable in the Configuration table
- The data directory and its `lock` file
- `web/`: Vite, React, TypeScript, React Router, TanStack Query, Vitest, with a placeholder page
- Embedding the built UI in the Go binary, with a fallback to `index.html` for UI routes
- `Makefile` with `build`, `test`, `lint` and `dev`; `.gitignore`; `git init` if needed

Leave alone:

- API endpoints, the database and all domain logic

## Expected behavior

- The server listens on `127.0.0.1` only
- A bad value stops startup with a message naming the variable; all bad values are reported together
- `~` in `DATA_DIR` is expanded, and the directory is created if missing
- A second server on the same data directory exits with a clear message; a lock left by a killed process does not block startup
- `go build` and `go test` work on a fresh checkout before the UI has been built
- Ctrl+C shuts down cleanly

## Acceptance criteria

- Config tests cover defaults, every invalid value and several errors at once
- A test shows that the second lock attempt fails, and succeeds after release
- The built binary serves the placeholder page at `/` and at `/projects/x`
- `/api/anything` returns 404 and not the UI

## Verification

```sh
make build && make test && make lint
DATA_DIR=$(mktemp -d) ./bin/projectbuilder   # open http://127.0.0.1:8090
```
