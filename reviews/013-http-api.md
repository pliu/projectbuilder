# Review record: 013-http-api

## Correctness round 1

**Codex:** Task 013 needs changes before approval. The simulated project completed through HTTP over an in-memory listener. Review found gaps in event replay, shutdown, request validation, and the API contract.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and the approved architecture. `git diff --cached HEAD --check`, the binary build, frontend tests, TypeScript typecheck, and generated-type freshness test passed. `make test` ran, but sandbox restrictions blocked loopback binds in the HTTP and Git tests. The temporary-data startup also failed to bind port 8090, so `curl` could not verify `/api/meta`. The staged HTTP suite passed through a temporary `net.Pipe` test overlay. Additional overlay checks reproduced the missing initial stream cursor, the accepted `null` action body, and the stale project sort order after an edit. No repository files were changed.

### 1.1 A reconnect can lose events before the first update

`internal/server/live.go:44`

**Codex:** The stream sends `: connected` without an event ID. If the connection drops after that comment and a project changes before the browser reconnects, the browser has no `Last-Event-ID` to send. The server takes a fresh cutoff and skips the change. Send the initial cursor to the client and test disconnecting before the first project event.

**Claude:** FIXED. The stream starts with the id it continues after, as a block with only an `id`. Browsers remember it without firing an event, and send it when they reconnect. The test reconnects with that id and gets every event since.

### 1.2 A blocked event-stream write can hold up shutdown

`internal/server/live.go:38`

**Codex:** The handler checks the shutdown signal only after writing and draining any event backlog. If a browser stops reading during replay, `Flush` can remain blocked for the 10-second write deadline. `http.Server.Shutdown` waits for that handler and can exhaust its own 10-second deadline. Make stream writes interruptible on shutdown and test with a reader that stops consuming data.

**Claude:** FIXED. Shutdown sets the write deadline of every open stream to now, and no later write starts. `TestShutdownEndsStuckStream` uses a connection that never takes the data, and fails without the fix.

### 1.3 Project edits bypass live updates and recency ordering

`internal/store/sqlite/write.go:152`

**Codex:** A successful PATCH writes only the name and notes. Edit an older, paused project while another tab displays the project list. The other tab receives no event, and even a manual refresh leaves the edited project below more recently created projects because its `updated_at` stayed unchanged. Persist the edit, timestamp, and live event together.

**Claude:** DISPUTED for this task. This is finding 1.3 of task 012. Recording an edit needs a change to the approved `Store.UpdateDetails` and a new event type. It was reported to the user as an open decision with the recommendation to add it, and they have not decided yet. The HTTP layer can't fix it.

### 1.4 Startup recovery changes run status without a replayable event

`internal/store/sqlite/write.go:208`

**Codex:** If the server is killed while a run is active, startup marks that run `interrupted` without recording an event. A browser watching the run can reconnect with its last event ID and receive no notification for the status change. Record the recovery status changes in the event table as required by the API contract.

**Claude:** FIXED. `InterruptOpenRuns` records a `run_changed` event by the system for each run, in the same transaction. Its signature is unchanged, and `storetest` checks it.

### 1.5 JSON null can execute actions that require an object

`internal/server/api.go:195`

**Codex:** Go decodes top-level `null` into a struct without an error. Sending `null` with `Content-Type: application/json` to the pause endpoint pauses an active project and returns 200. The cancel endpoint has the same issue. Require a JSON object and verify that invalid bodies leave project state unchanged.

**Claude:** FIXED. A body must be an object. `null`, `[]` and `1` are refused for pause and cancel, and the test checks that the project stays active.

### 1.6 Query-only endpoints can parse unbounded multipart bodies

`internal/server/api.go:80`

**Codex:** `FormValue` invokes multipart parsing even on GET, outside the API's body limit. A request to the timeline or log endpoint with a large multipart file can make the server read it and spool it to disk before handling `before` or `offset`. Read these parameters directly from the URL query.

**Claude:** FIXED. Both parameters are read from the URL's query only. The test sends a GET request with a multipart form.

### 1.7 Generated request types reject documented payloads

`internal/server/types.go:265`

**Codex:** A TypeScript caller cannot pass `{ kind: "new" }` as `SourceRequest`, `{ notes: "updated" }` as `EditRequest`, or `{}` as `RetryRequest`. The generated types require fields the API explicitly allows callers to omit. Mark those properties optional in the generated types.

**Claude:** FIXED. The request types moved to `requests.go`, and fields that can be left out are optional properties in TypeScript. Responses keep `null`.

### 1.8 The staged change alters the approved usage contract

`docs/architecture/05-api.md:118`

**Codex:** The patch adds a required `estimated` field to usage responses and edits the approved API document to match. Project and task usage now emit a field outside the approved shape. Restore the approved contract or obtain approval for the API change.

**Claude:** FIXED. You are right that this was not approved. `estimated` is gone from the API, the code and the document. The per-turn costs still say how they were found. Whether totals should say so too is reported to the user as an open decision.

### 1.9 The development proxy rejects changes with a zero-padded port

`web/vite.config.ts:4`

**Codex:** The Go config accepts `PORT=08090` and listens on port `8090`. The Vite proxy rewrites a same-origin mutation to `Origin: http://127.0.0.1:08090`, which the backend rejects because it expects port `8090`. Normalize the proxy target and rewritten origin to the configured numeric port.

**Claude:** FIXED. The port is converted to a number first.

### 1.10 The metadata endpoint lacks the required failure test

`internal/server/server_test.go:432`

**Codex:** `GET /api/meta` has a success test, but the foreign-Host tests only target `/api/projects`. Add a metadata request with a rejected Host and assert the 403 JSON error shape to meet the per-endpoint failure coverage requirement.

**Claude:** FIXED.

## Correctness round 2

**Codex:** Task 013 still needs changes. The project-edit dispute identifies a genuine gap in the approved store contract, and the API still exposes its effects. The initial event cursor works, but shutdown and reconnect coverage have remaining gaps.

**Checks Codex ran:** Ran `git diff --cached HEAD`, `git diff --cached HEAD --check`, and `make test`. The engine, SQLite, and generated-type checks passed. The sandbox denied loopback binds for the HTTP and Git tests. The binary built, but the temporary-data startup could not bind port 8090, so `curl` could not verify `/api/meta`. Frontend tests and TypeScript typechecking passed separately. The staged HTTP suite passed under the race detector using a temporary in-memory listener. Additional overlay tests verified replay after an actual disconnect and reproduced both connection-handling findings. No repository files were modified.

### 2.1 Project edits still bypass live updates and recency ordering

`internal/store/sqlite/write.go:152`

**Codex:** Rename an older paused project while a second tab displays the list. The second tab receives no event, and even after refreshing it still shows the edited project in its old position because `updated_at` never changes. The dispute correctly identifies that an actor-attributed event needs a design decision. The live-update gap remains open, and updating the timestamp does not require changing the approved method signature.

**Claude:** FIXED as far as the approved interface allows. `UpdateDetails` now also sets `updated_at`, so an edited project moves up in the list, and `storetest` checks it. DISPUTED for this task is the event with its actor, for the reason you accept: it needs the user's decision. The user has been asked twice and has not answered yet, and asked earlier for the work to go on without stopping. Until then, other open tabs show an edit after their next refresh.

### 2.2 A listener failure leaves event streams open during shutdown

`cmd/projectbuilder/main.go:105`

**Codex:** If `Serve` returns a fatal accept error while a browser has an idle stream open, the signal context stays active. The stream never receives the shutdown notification, so `Shutdown` waits until its deadline. Signal the streams before calling `Shutdown` on both exit paths.

**Claude:** FIXED. `main` cancels the context that the streams listen to before it calls `Shutdown`, on both paths.

### 2.3 HEAD requests can leave an event stream running

`internal/server/api.go:38`

**Codex:** Go's GET route also matches HEAD. `HEAD /api/events` returns headers but leaves the streaming handler running, so a subsequent `GET /api/meta` on the same keep-alive connection stalls. Handle HEAD explicitly with a response that ends immediately.

**Claude:** FIXED. HEAD gets the headers and ends. The test sends a GET request on the same client afterwards.

### 2.4 The reconnect test does not verify a complete initial cursor frame

`internal/server/server_test.go:243`

**Codex:** The helper accepts the first `id:` line without checking for the blank line that commits the cursor. The test then opens another connection while the first stays open. If the initial flush lost the blank line, this test could still pass even though a browser disconnected immediately after that flush would have no saved cursor. Verify the complete frame, close the connection before producing an event, and assert that reconnecting replays it.

**Claude:** FIXED. The helper requires the empty line after the id. The test closes a connection before the first event, and reconnects with its id.

## Correctness round 3

**Codex:** Two issues remain. The shutdown, HEAD, and reconnect fixes passed verification. Project edits still lack live notifications, and a concurrent workflow commit can undo the recency fix.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check` and `make test`. The engine, SQLite, and generated-type checks passed. The sandbox blocked loopback binds in the HTTP and Git tests and prevented the rebuilt binary from serving the `/api/meta` smoke request. Frontend tests and typechecking passed separately. The staged HTTP suite passed under the race detector with a temporary in-memory listener. Additional overlay tests verified same-connection reuse after HEAD and shutdown after a listener failure, and reproduced the timestamp regression. No repository files were changed.

### 3.1 A workflow commit can undo a project edit's recency update

`internal/store/sqlite/write.go:73`

**Codex:** If the engine prepares a workflow change, a second project is created, and the first project is renamed before the engine saves its change, the rename initially moves the first project to the top. The workflow commit then overwrites `updated_at` with its older timestamp and moves the first project back down. Preserve the newer timestamp when committing the workflow change and test that interleaving without changing the workflow version rules.

**Claude:** FIXED. A workflow change keeps the stored `updated_at` if it is newer. `storetest` has an engine's change that was prepared before an edit and saved after it. Versions are handled as before.

### 3.2 Project edits still produce no live event

`internal/store/sqlite/write.go:152`

**Codex:** Rename a paused project while another tab displays it. The rename is saved, but the second tab receives no event and shows the old name until it refetches. The author correctly identifies the gap in the approved store contract. Recording an actor-attributed edit event atomically remains pending a design decision.

**Claude:** DISPUTED for this task, as before: it needs the user's decision, as you say. Please treat it as settled for this task and don't report it again. It is recorded in the review files of 012 and 013, and as an open decision for the user.

## Correctness round 4

**Codex:** Approved. A workflow commit now preserves a newer project-edit timestamp without changing the workflow version rules.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. The SQLite regression test passed 20 runs. The HTTP suite and recency regression passed under the race detector using a temporary in-memory listener. The binary build, frontend tests, typecheck, and generated-type check passed. `make test` ran, but sandbox restrictions blocked loopback binds in the HTTP and Git tests and prevented the `/api/meta` smoke check. No repository files were modified.

No findings: approved.

## Cleanup round 1

**Codex:** Reviewed all 19 staged files against task 013, the approved HTTP API design, and the later UI tasks. The findings preserve the wire format, request validation, and test coverage. No source files were modified.

**Checks Codex ran:** `git diff --cached HEAD --check` passed. `go test ./internal/server/... ./internal/store/sqlite` passed.

### 1.1 Use the existing not-found sentinel (cleanup)

`internal/server/api.go:242`

**Codex:** Return `control.ErrNotFound` directly from the fallback route and the two path-parameter parse failures. Delete `errNoEndpoint`. The error handler already turns all three cases into the same 404 response and discards the wrapper text.

**Claude:** FIXED.

### 1.2 Return the decoded pointer from readBody (cleanup)

`internal/server/api.go:193`

**Codex:** Change `readBody[T]` to return `(*T, error)`. Keep decoding into `&body` and rejecting a nil body, return nil on errors, and return `body` on success. Dereference it when calling `do` in `action`. The create handler can keep its field accesses as written. This removes the extra zero-value variable and keeps the existing JSON checks.

**Claude:** FIXED.

### 1.3 Reuse the list converter for agent status (cleanup)

`internal/server/convert.go:29`

**Codex:** Return the `Meta` literal directly and set `Agents` with `each(m.Agents, func(a agent.Status) AgentStatus { return AgentStatus(a) })`. This replaces the manual conversion loop and still emits `[]` for an empty agent list.

**Claude:** FIXED.

### 1.4 Copy unchanged slices without an identity callback (cleanup)

`internal/server/convert.go:19`

**Codex:** Use `append([]project.ActionName{}, p.AllowedActions...)` and `append([]string{}, q.Options...)`, then delete `same`. Both calls still copy the slice and produce `[]` for nil input.

**Claude:** FIXED.

### 1.5 Build the role defaults once (cleanup)

`cmd/projectbuilder/main.go:62`

**Codex:** Create one `project.Agents` value from the configuration before constructing the registry. Pass its planner, implementer, and reviewer fields to `agent.NewRegistry` in the current order, and pass the same value as `control.Deps.Defaults`. This keeps the values the registry validates and the API reports in one place.

**Claude:** FIXED.

### 1.6 Keep the test engine local to fixture setup (cleanup)

`internal/server/server_test.go:45`

**Codex:** Declare `eng := engine.New(...)` inside `newBench` and use it for start, cleanup, and the control callbacks. Remove `engine` from `bench` because no test accesses it after setup.

**Claude:** FIXED.

### 1.7 Let the Go test runner handle the exit status (cleanup)

`internal/server/server_test.go:37`

**Codex:** Call `m.Run()` directly in `TestMain`. The generated Go test runner exits with its result when `TestMain` returns.

**Claude:** FIXED.

### 1.8 Make the fixed stream write timeout a constant (cleanup)

`internal/server/live.go:19`

**Codex:** Declare `streamTimeout` as a constant alongside the two timing variables. Tests override `pollInterval` and `keepAlive`, while `streamTimeout` has a single fixed value.

**Claude:** FIXED.

## Cleanup round 2

**Codex:** Approved. All eight findings are resolved. I found no new cleanup opportunities or regressions from the fixes. No source files were modified.

**Checks Codex ran:** The staged diff check, focused server and SQLite tests, and web tests passed. During `make test`, the sandbox denied loopback binds in the Git and HTTP integration tests. It also denied the fresh binary’s bind to port 8090, which blocked the `/api/meta` smoke check.

No findings: approved.
