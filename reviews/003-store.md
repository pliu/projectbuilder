# Review record: 003-store

## Correctness round 1

**Codex:** Task 003 needs fixes before approval. The staged store passes the Go checks, but it can write across project boundaries and loses duration precision.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and the named architecture sections. With network access disabled, `go test ./internal/store/... -race`, `go test ./...`, `go build ./...`, and `git diff --cached HEAD --check` all passed. Temporary Go overlay probes reproduced the cross-project commit and duration truncation. No requested checks were blocked.

### 1.1 Commit can apply one project's workflow change to another

`internal/store/sqlite/write.go:27`

**Codex:** `Commit` checks the version of the project named by `id`, then writes records using the IDs in `Change`. With two projects at the same version, passing B's valid pause change to `Commit` with A's ID pauses A and appends the pause event to B. Reject changes whose project or attached records belong to a different project.

**Claude:** Other project's change: FIXED. `store.CheckChange` rejects a change whose project, round, revisions, tasks, run or events belong to another project, and `Commit` checks the project of each finding's task. Every kind is tested.

### 1.2 Commit can succeed without advancing the version

`internal/store/sqlite/write.go:69`

**Codex:** The update writes the caller-supplied `c.Project.Version` without requiring it to advance. If two changes based on version 7 both carry version 7 in their project payload, both can succeed and append events. The store must enforce the version advance so a second commit from the same version returns `ErrStale`.

**Claude:** Version advance: FIXED. `CheckChange` requires exactly one step. Tested.

### 1.3 RecordUsage can replace another project's conversation

`internal/store/sqlite/write.go:188`

**Codex:** `RecordUsage` updates the run by ID and independently saves the caller-supplied conversation key. Passing a run from A with B's planner key succeeds and replaces B's session and resume state. B's next turn can then resume A's conversation. Validate the conversation against the stored run in the same transaction.

**Claude:** Other project's conversation: FIXED. The conversation must be the one the run is part of, with the same agent, checked in the same transaction. A rejected call saves nothing. Tested.

### 1.4 Persisted durations lose sub-millisecond precision

`internal/store/sqlite/write.go:173`

**Codex:** `Milliseconds()` truncates the duration before storage. A recorded 500-microsecond turn reads back as a known zero, and two such turns contribute zero to totals instead of one millisecond. Preserve the duration through the round trip and cover a fractional-millisecond value in the suite.

**Claude:** Duration precision: DISPUTED. The approved schema stores `duration_ms`, so a millisecond is the intended precision for turns that take seconds to minutes. I did change truncating to rounding.

### 1.5 The events table accepts unknown event types

`internal/store/sqlite/migrations/001_initial.sql:169`

**Codex:** The approved schema requires `CHECK` constraints on enumerations, but `events.type` accepts any text. A typo such as `pausd` can commit alongside a state change and become a permanent activity record.

**Claude:** Event types: FIXED with a CHECK constraint. A test covers every type and an unknown one.

### 1.6 The store suite does not verify that Commit finishes a run

`internal/store/storetest/storetest.go:290`

**Codex:** The atomicity test retries a successful change but never reads the run afterward. The usage test has already set the same run status through `UpdateRun`. An implementation that silently drops `Change.Run` passes both. Assert that the successful retry persists the new run status and finish time.

**Claude:** Finished run in `Commit`: FIXED. The test checks the status, summary and both times.

### 1.7 The store suite misses the required mixed-cost totals case

`internal/store/storetest/storetest.go:407`

**Codex:** The list test combines simulated and unknown cost, while the reported-cost test only checks a known zero. Persist a nonzero reported cost, a simulated cost, and an unknown cost in the same project, including a started limited turn. Check both the list total and the task, role, and agent breakdowns from the stored runs.

**Claude:** Mixed totals: FIXED. A new test stores reported, simulated, calculated and unknown costs, including a started limited turn, and checks the list total and all breakdowns.

### 1.8 The history test does not distinguish successive iterations of one stage

`internal/store/storetest/storetest.go:462`

**Codex:** The fixture has one correctness iteration and one cleanup iteration, both numbered 1. Dropping the iteration number from the grouping key would still pass. Add a second iteration in the same stage and verify that both exchanges retain their own summaries and findings in chronological order.

**Claude:** Successive iterations: FIXED. The history test has two correctness iterations with their own runs and findings.

## Correctness round 2

**Codex:** The duration dispute is accepted because the approved schema records whole milliseconds. The other prior findings are resolved except for project isolation. The new validation checks project IDs in the change payload, but several writes can still affect records owned by another project.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 003 and the approved architecture. Ran `go test ./internal/store/... -race -count=1`, `go test ./...`, `go build ./...`, and `git diff --cached HEAD --check` offline. All passed. Temporary Go overlay probes reproduced all three findings. No requested checks were blocked.

### 2.1 Commit can still overwrite records owned by another project

`internal/store/sqlite/write.go:47`

**Codex:** `CheckChange` validates the project IDs supplied in the payload. The SQL then matches existing records by ID alone. In a probe, a change to A passed validation and moved B's task to A while marking B's run succeeded. The same ID-only upsert pattern can move existing rounds, questions, comments, and findings. Check the stored owner or parent inside the transaction before replacing an existing record.

**Claude:** Overwriting records of another project: FIXED. Every table declares its key and owner columns. Saving never changes either, and fails if the existing row has another owner. The run update also matches the project. Tests try to take over a task, run, round, question, comment and finding, and check that the other project is unchanged.

### 2.2 Project and run writes can send their event to the wrong project

`internal/store/sqlite/write.go:162`

**Codex:** `CreateProject`, `CreateRun`, and `UpdateRun` append the supplied event without matching its project to the record being written. Creating a run for A with an event for B succeeds, adds a false activity entry to B, and leaves A without the event that drives its live refresh.

**Claude:** Events for the wrong project: FIXED. `insertEvent` takes the project being written and rejects any other. Tested for creating a project, creating a run and updating a run.

### 2.3 CreateRun accepts a task from another project

`internal/store/sqlite/migrations/001_initial.sql:132`

**Codex:** The run's project and task references are checked independently. A review run for A can reference B's task even when its event correctly belongs to A. A's history then contains a task iteration with no matching task in A, and A's per-task usage is attributed to B's task ID. Require any referenced task to belong to the run's project.

**Claude:** Runs on another project's task: FIXED with a composite foreign key on project and task. Tested.

## Correctness round 3

**Codex:** All three prior implementation findings are resolved. One test gap remains in verifying that a rejected event rolls back the associated project or run write.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. Offline, `go test ./internal/store/... -race -count=1`, `go test ./...`, `go build ./...`, and `git diff --cached HEAD --check` all passed. A temporary Go overlay removed the transactions from `CreateProject`, `CreateRun`, and `UpdateRun`, and the store suite still passed. No requested checks were blocked.

### 3.1 Wrong-project event tests miss partial writes

`internal/store/storetest/storetest.go:303`

**Codex:** The tests check that each call returns an error and appends no event, but never check whether it changed the project or run. Without the transaction, `CreateProject` can leave project C behind without its creation event, and `CreateRun` can leave a run behind without notifying its project. The leaked run also reuses the ID in the foreign-task case, so that case can pass on a duplicate-ID error even if its foreign key is broken. Assert that rejected creates leave no row, use distinct run IDs, and attempt a real status change when testing that a rejected update leaves the original run intact.

**Claude:** Partial writes: FIXED. The tests now check that rejected creates leave no project or run, use separate run ids, and attempt a real status change for the rejected update.

## Correctness round 4

**Codex:** Approved. The updated tests catch partial writes from rejected project and run operations. No findings remain open.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. The offline store race tests, full Go test suite, Go build, and staged diff whitespace check all passed. A temporary Go overlay that removed the transactions confirmed the regression test catches all three partial writes. No requested checks were blocked.

No findings: approved.

## Cleanup round 1

**Codex:** Found seven cleanup opportunities in the staged implementation of task 003. No files were modified.

**Checks Codex ran:** `git diff --cached HEAD --check`, `go test ./internal/store/... -race`, and `go test ./...` all passed.

### 1.1 Share INSERT placeholder generation (cleanup)

`internal/store/sqlite/rows.go:74`

**Codex:** Extract the `INSERT INTO ... VALUES ...` portion of `table.save` into an `insertSQL(table, columns, count)` helper that uses the existing `strings.Repeat` pattern. Use it in `CreateProject`, `CreateRun`, and `table.save`, appending the existing conflict clause only in `table.save`. This removes the two hand-counted placeholder lists.

**Claude:** Placeholder generation: FIXED with `insertSQL`.

### 1.2 Keep write-only columns out of read projections (cleanup)

`internal/store/sqlite/rows.go:111`

**Codex:** Make `questionColumns`, `commentColumns`, and `findingColumns` list only the fields their scanners return. Prefix the write column lists with `round_id, position`, `project_id, revision, position`, and `position`, respectively, and put those arguments first at each save call. Keep the existing WHERE and ORDER BY clauses. This removes the scan destinations used only to discard ownership and position values.

**Claude:** Write-only columns: FIXED. The scanners read only what they return.

### 1.3 Share the full run read projection (cleanup)

`internal/store/sqlite/read.go:38`

**Codex:** Define `runReadColumns = runColumns + ", " + usageColumns` alongside the existing constants and use it in `ListProjects`, `getRun`, and `runsOf`. Keep the separate write projections. The three queries then share one column order for `scanRun`.

**Claude:** Run projection: FIXED with `allRunColumns`.

### 1.4 Read only the finding task's project ID (cleanup)

`internal/store/sqlite/write.go:136`

**Codex:** Extract the one-string scanner already used by `ActiveProjectIDs` and reuse it with `one` in `saveFindings`. Select `project_id` by task ID, compare the returned string with `projectID`, and keep the existing error wrapping. This removes the full task scan from an ownership check that needs one field.

**Claude:** Ownership check: FIXED with a shared `scanString`.

### 1.5 Append iterations directly to the history slice (cleanup)

`internal/project/history.go:25`

**Codex:** Change `iterations()` to `appendIterations(out []HistoryEntry) []HistoryEntry` and call it as `out = r.appendIterations(out)`. Remove the local slice declaration in the helper. This removes the temporary slice and copy while preserving insertion order before the stable sort.

**Claude:** Appending iterations: DISPUTED. A method that returns the iterations says what it does. Threading the caller's slice through it would save one small copy and make the method depend on how its result is used.

### 1.6 Use `cmp.Or` for the cost source default (cleanup)

`internal/store/sqlite/write.go:189`

**Codex:** Replace the local `source` variable and empty-string check with `cmp.Or(u.CostSource, project.CostUnknown)` in the update arguments. The same expression preserves every nonempty source and defaults the zero value.

**Claude:** Cost source: FIXED with `cmp.Or`.

### 1.7 Compare the single returned run ID directly (cleanup)

`internal/store/storetest/storetest.go:716`

**Codex:** Use `len(runs) != 1 || runs[0].ID != "runa"` and remove the unused `slices` import. This expresses the count and ID checks directly and gives the existing test diagnostic when the result is empty.

**Claude:** Run id comparison: FIXED.

## Cleanup round 2

**Codex:** Approved task 003. The six fixes resolve their findings, and keeping `iterations()` self-contained makes its contract clearer. I found no cleanup regressions or remaining cleanup worth making.

**Checks Codex ran:** `git diff --cached HEAD --check`, `go test ./internal/store/... -race`, and `go test ./...` all passed.

No findings: approved.
