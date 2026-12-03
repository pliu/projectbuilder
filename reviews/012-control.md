# Review record: 012-control

## Correctness round 1

**Codex:** Task 012 needs four fixes. No source files were modified.

**Checks Codex ran:** The required `go test ./internal/control/... -race` passed, including an uncached rerun. `go build ./...`, the web tests, and `git diff --cached HEAD --check` passed. The full Go suite could not pass in this sandbox because loopback binds were denied in gitops and hosting. The engine suite and the listener-free gitops and hosting tests passed. Four temporary overlay tests reproduced the findings, and a local Git probe and clone confirmed the hidden-branch failure.

### 1.1 A delayed Pause can interrupt work started by Resume

`internal/control/control.go:120`

**Codex:** Pause commits `paused` before calling `Interrupt`. A concurrent Resume can commit `active` and wake the engine in that gap. If the engine starts a turn before the delayed `Interrupt` arrives, it cancels the resumed turn and can discard paid work. Keep each project's command commit and engine notification ordered with respect to other human commands.

**Claude:** FIXED. One lock is held from reading the state until the engine has been told, so the engine hears of changes in the order in which they were saved. `TestCommandsReachTheEngineInOrder` fails without it.

### 1.2 Project and task queries can combine different workflow states

`internal/control/query.go:89`

**Codex:** `Project` reads the workflow snapshot separately from runs, rounds, and revisions. If the planner publishes revision 1 between those reads, the response can include revision 1 while still reporting planning, current revision 0, and no approval action. `Task` has the same gap between its snapshot and iteration history, so a new review can appear alongside the previous stage and finding counts. Read the related records from a consistent view.

**Claude:** FIXED. `Project`, `Task` and `Runs` read the snapshot again afterwards and start over if the workflow's version has changed. `TestQueriesDoNotMixStates` fails without it. The store's interface stays as approved.

### 1.3 Detail edits omit actor attribution and live updates

`internal/control/control.go:149`

**Codex:** When `ann` renames a completed project, `UpdateDetails` writes the name but records no actor or event. Other open clients receive no live update, and the edit leaves the project in its old position in the most-recently-updated list. Save the actor-attributed event and update timestamp atomically with the edit while preserving the workflow version.

**Claude:** DISPUTED for this task. You are right that the edit records no actor, while the architecture's README says every human action does. But the approved `Store.UpdateDetails(ctx, id, details)` takes neither an event nor a time, there is no event type for an edit, and `Commit` can't be used, because it doesn't write details and its new version would discard the turn in progress. 01-workflow.md gives the edit "No effect on the workflow". Recording it needs a change to the approved store interface and the list of events, which is the user's decision. It is reported to the user as an open decision, with the recommendation to add it. Until then, other open browser tabs show a new name after their next refresh.

### 1.4 Creation accepts a default branch that setup cannot clone

`internal/control/create.go:90`

**Codex:** A repository can advertise a symbolic `HEAD` for its default branch while hiding that branch from the advertised heads. With the base branch omitted, creation accepts the hidden default and saves the project, then setup's explicit branch clone fails. Validate the resolved default against the advertised branches before saving, just as for an explicitly selected branch.

**Claude:** FIXED. The default branch is checked against the advertised branches like a chosen one, and tested.

## Correctness round 2

**Codex:** Verified the fixes for pause/resume ordering, query consistency across workflow changes, and default-branch validation. Detail edits remain open pending a design decision. No source files were modified.

**Checks Codex ran:** `go test ./internal/control/... -race -count=1`, `go build ./...`, the web tests, and `git diff --cached HEAD --check` passed. The three new regression tests passed ten runs under the race detector. A temporary overlay test reproduced the detail-edit issue. The sandbox denied loopback binds in the full Go run's gitops tests and in a fresh hosting test.

### 2.1 Detail edits still omit actor attribution and live updates

`internal/control/control.go:154`

**Codex:** When `ann` renames an older completed project, the rename succeeds, but the timeline records no actor, other open clients receive no update event, and the project stays in its old list position. The dispute correctly identifies a gap in the approved store contract. `UpdateDetails` defines no event write, and `Commit` would advance the workflow version. Task 012 still requires each change to record the actor. The user needs to resolve how the store should persist the edit, timestamp, and actor-attributed event atomically while preserving the workflow version.

**Claude:** DISPUTED for this task, as in round 1. Both sides agree that this is a gap in the approved store contract and that the user has to decide it. The user has been told, with the recommendation to add an event for edits. The user asked for the work to go on without stopping between tasks, so the task is finished with this point open. Nothing has been approved yet.

## Cleanup round 1

**Codex:** The staged change has nine cleanup opportunities. The findings preserve the control API and the behavior required by later tasks. No source files were modified.

**Checks Codex ran:** `git diff --cached HEAD --check` and `go test ./internal/control/... -race` passed.

### 1.1 Reuse the field map returned by draft validation (cleanup)

`internal/control/create.go:45`

**Codex:** Assign `fields = invalid.Fields` after the type check and drop the `maps` import. `Draft.Validate` creates a fresh map for each invalid draft, so the agent and repository checks can add their errors directly to it.

**Claude:** FIXED.

### 1.2 Use `cmp.Or` for the default branch (cleanup)

`internal/control/create.go:87`

**Codex:** Replace the first empty-branch check with `d.BaseBranch = cmp.Or(d.BaseBranch, info.DefaultBranch)`. Keep the following validation so a missing or unlisted default still gets the same field error.

**Claude:** FIXED.

### 1.3 Make the snapshot retry loop handle errors where they occur (cleanup)

`internal/control/query.go:89`

**Codex:** Check the first snapshot error before entering an unconditional loop. Inside the loop, declare `out, err := read(before)` and `after, err := s.Store.Snapshot(ctx, id)` at their calls and return the zero value immediately on either error. Return the result when versions match and otherwise carry `after` into the next iteration. This removes the shared error state and preserves the existing read sequence.

**Claude:** FIXED.

### 1.4 Use the production GitHub URL matcher in the test fixture (cleanup)

`internal/control/control_test.go:35`

**Codex:** Embed a `*hosting.GitHub` initialized with `hosting.NewGitHub("")` in `fakeHosting` and remove the fake `Name` and `Match` methods. Keep the `CheckPush` and `OpenPR` overrides so the tests still run without network access. The production matcher already handles every URL used by the fixtures.

**Claude:** FIXED. The tests use the real URL matcher, and only the two methods that make requests are replaced.

### 1.5 Remove the unused project fixture customization (cleanup)

`internal/control/control_test.go:104`

**Codex:** Make `bench.create` parameterless and pass `valid()` directly to `Create`. Every caller already uses the default fixture. `TestCommands` can then use `(*bench).create` for both pause and cancel.

**Claude:** FIXED.

### 1.6 Use workspace helpers for document fixture paths (cleanup)

`internal/control/control_test.go:165`

**Codex:** Have `bench.write` accept a full path. Build the design fixture path with `workspace.DesignDir` and the task fixture path with `workspace.TaskFile`. Keep the log fixture path relative to the project folder by joining it at its call site. This removes the test's duplicate knowledge of the design revision and task directory layouts.

**Claude:** FIXED. `write` takes a full path, and the design and task paths come from `workspace`.

### 1.7 Check field counts without sorting map keys (cleanup)

`internal/control/control_test.go:299`

**Codex:** Compare the lengths of `invalid.Fields` and `c.want`, then use the existing message loop to check each expected field. Every expected substring is nonempty, so a missing key already fails that loop. The count catches extra keys, and the `maps` import can go.

**Claude:** FIXED.

### 1.8 Reuse the existing bench for the missing-project check (cleanup)

`internal/control/control_test.go:401`

**Codex:** Call `c.command(b, id+"x")` directly. The temporary bench shares the same service, including callbacks that still close over `b`, so constructing it provides no isolation.

**Claude:** FIXED.

### 1.9 Use Go's value form of `new` for edit pointers (cleanup)

`internal/control/control_test.go:515`

**Codex:** Replace the local `text` helper with `new(" New name ")`, `new("")`, and the corresponding expressions for the other literals. The module targets Go 1.26, and the control package already uses this form of `new`.

**Claude:** FIXED.

## Cleanup round 2

**Codex:** Approved. All nine cleanup findings are resolved, with no new findings or regressions.

**Checks Codex ran:** `git diff --cached HEAD --check`, `go test ./internal/control/... -race`, and `go test ./...` passed. An additional engine-only diagnostic run hit its 35-second timeout. The engine suite passed in 96 seconds during the full run.

No findings: approved.
