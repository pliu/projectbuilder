# 013: HTTP API

## Goal

`internal/server` exposes the control service over HTTP with live updates, and the complete backend runs.

## Context

- [05-api.md](../docs/architecture/05-api.md): all of it
- Uses `control` from task 012. `main` connects it to the engine.

## Scope

Build:

- All endpoints, the error format and the live event stream
- Host, Origin and content type checks
- TypeScript types generated with `tygo`, with a test that they are current
- Final wiring and shutdown in `cmd/projectbuilder`

Leave alone:

- UI screens

## Expected behavior

- Responses match the documented shapes; lists are never `null`
- Request bodies have a size limit, and unknown fields are rejected
- Documents and logs are sent as plain text types with `nosniff`
- The event stream replays from `Last-Event-ID`, sends periodic keep-alives, and never lets a slow browser delay the engine
- Opening the stream without an id starts from now
- Internal errors are logged in full and returned without detail
- Open streams don't hold up shutdown

## Acceptance criteria

- Every endpoint has success and failure tests
- Foreign `Host`, foreign `Origin` and form-encoded requests are refused
- An HTTP-only test takes a simulated project from creation to completion, including comments and their responses
- Reconnecting to the stream misses no event

## Verification

```sh
make test
DATA_DIR=$(mktemp -d) SIMULATED_DELAY=200ms ./bin/projectbuilder &
curl -s http://127.0.0.1:8090/api/meta
```
