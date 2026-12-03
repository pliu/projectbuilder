# Review record: 010-engine-core

## Correctness round 1

**Codex:** Task 010 needs fixes. The staged tests pass, and supplemental checks reproduced defects in design publishing, cancellation, timing, accounting, and usage-limit handling. No source files were modified.

**Checks Codex ran:** Ran `git diff --cached HEAD` and `git diff --cached HEAD --check`. Both `go test ./internal/engine/... -race -count=5` and `go test ./...` passed. Eight supplemental tests run through temporary Go overlays reproduced the reported defects in design publishing, shutdown, timeout, timing, usage persistence, and limit handling. The sandbox allowed all required checks.

### 1.1 The engine can report a design as committed when Git ignored it

`internal/engine/action.go:99`

**Codex:** Clone a repo whose `.gitignore` contains `/docs/architecture/` and approve a design. `PublishDesign` copies the files, but `Checkpoint` skips them and returns the base SHA. The engine records that SHA as `DesignCommit` and proceeds to breakdown even though the approved documents are absent from the commit.

**Claude:** Ignored design: FIXED. `gitops.Stage` adds a path even if the repo ignores it, and the engine uses it before the commit. This adds one function to the documented list of gitops; nothing that was documented changes.

### 1.2 Shutdown can commit a turn it interrupted

`internal/engine/engine.go:216`

**Codex:** If an agent returns valid output and a nil error after `Stop` cancels its context, `step` commits that output with an uncancelled context. The run becomes `succeeded` and its result advances the workflow. Shutdown requires the run to be marked `interrupted`, with its usage retained and the action repeated after restart.

**Claude:** Shutdown: FIXED. Whatever an action returned after an interrupt is discarded and repeated.

### 1.3 A successful response after the agent deadline is accepted

`internal/engine/turn.go:133`

**Codex:** An agent that finishes writing output after its deadline and returns a nil error can still publish that output. The timeout check only runs when the agent returns an error. The expired turn should retain its usage, fail, and follow the automatic retry path.

**Claude:** Deadline: FIXED. A turn that ran past its limit fails even if the agent claims success.

### 1.4 Turn duration includes database time and is lost on panic

`internal/engine/turn.go:125`

**Codex:** The duration starts before the store writes the `running` status. A 150 ms delay in `UpdateRun` adds roughly 150 ms to the recorded duration of an immediate agent call. If the call panics, recovery happens outside `runAgent` and the failed run loses its measurable duration entirely.

**Claude:** Duration: FIXED. Only the agent's call is measured, also if it panics.

### 1.5 A transient accounting write failure loses usage and repeats paid work

`internal/engine/turn.go:144`

**Codex:** If the first `RecordUsage` call fails and the store immediately recovers, the engine leaves the first run's time, cost, and conversation unsaved and invokes the agent again. For an agent reporting cumulative conversation totals, the lost baseline can also misattribute usage on the next turn. Retry the accounting write for the same run before advancing or invoking the agent again.

**Claude:** Accounting writes: FIXED. They are tried three times. If that fails, the project stops for a human instead of calling the agent again. Other results are saved in the same way.

### 1.6 Other projects can start turns after the agent reports a usage limit

`internal/engine/turn.go:59`

**Codex:** With two slots, an agent can report a limit on one turn while its usage write is blocked. The gate is only held after that write returns, so another project can start through the free slot. The delay can also turn a short, explicitly supplied reset time into the full fallback cooldown if that reset time passes during the write.

**Claude:** Hold after a limit: FIXED. The gate is held as soon as the agent returns, with the time computed then.

### 1.7 Interrupting the project that hit a limit can erase the hold on restart

`internal/engine/engine.go:216`

**Codex:** Pause the project as its agent returns a limit with an hour left. The in-memory gate is held, but the interrupted or stale result path clears the run's reset time. Startup reconstructs holds only from `limited` runs, so a second project can immediately invoke the same agent after restart. The agent-wide hold needs to survive independently of whether the project's result is discarded.

**Claude:** Hold after a restart: FIXED. The reset time stays on the run whatever becomes of it, and startup uses it from every run.

### 1.8 A usage limit consumes a prompt attempt and removes validation feedback

`internal/roles/prompt.go:112`

**Codex:** After invalid breakdown output followed by a usage limit, the next prompt counts the limited run as an attempt and replaces the missing-file feedback with an empty string. With `[sim:invalid]`, this can let breakdown succeed after only two invalid outputs and without a manual retry. The engine passes limited runs into the prompt history that drives both behaviors.

**Claude:** Limits in prompts: FIXED. They no longer count as attempts or remove the feedback. The header says separately that a limit was hit, which `[sim:limit]` now uses.

### 1.9 A panic during an availability check can terminate the process

`internal/engine/turn.go:97`

**Codex:** When an agent has no positive cached availability, the engine invokes `Registry.Refresh` inside the action. Refresh runs each availability probe in a separate goroutine. If a probe panics, the action's recovery handler cannot catch it, so the process exits and all projects stop.

**Claude:** Panic in an availability check: FIXED. Such an agent counts as unavailable.

### 1.10 Cached availability can turn a login failure into three retries

`internal/engine/turn.go:94`

**Codex:** If an agent logs out after a successful registry check, the engine trusts the cached positive result and calls `Run`. A normal authentication error from `Run` follows the three-attempt retry path, which can finish before the next registry refresh. The workflow requires immediate failure naming the unavailable agent.

**Claude:** Logged out after the check: FIXED. After a failed turn the agent is checked again, and if it is unavailable the project fails at once, with what the agent said.

### 1.11 The concurrency test bypasses the configured limit

`internal/engine/engine_test.go:414`

**Codex:** `TestConcurrency` replaces the constructed gate directly. If `New` ignored `Deps.MaxConcurrency` and always created two slots, this test would still pass. Exercise the required behavior by supplying the limit to `New` and checking that a second project waits while the first holds the only slot.

**Claude:** Concurrency test: FIXED. It sets `MaxConcurrency`.

### 1.12 The staged change alters the approved Workspace contract

`docs/architecture/03-backend.md:106`

**Codex:** The task rules treat the architecture as approved. Adding two required methods to its `Workspace` interface changes that contract, and an implementation of the approved interface can no longer be passed to `New`. `TaskFile` serves implementation turns, which are outside task 010.

**Claude:** Workspace interface: FIXED. The interface is unchanged again. Two functions in the package derive the paths from `RepoDir`. `TaskFile` is used by the shared turn sequence, which belongs to this task.

## Correctness round 2

**Codex:** Task 010 still needs fixes. The required tests passed, but targeted checks reproduced seven engine defects and a race in the accounting test.

**Checks Codex ran:** Ran `git diff --cached HEAD`, `git diff --cached HEAD --check`, `go test ./internal/engine/... -race -count=5`, and `go test ./...`. Both test commands passed. A 50-run race check of `TestAccounting` and `TestConcurrency` also passed. Seven regression tests run through temporary Go overlays reproduced the engine defects, and a separate race run reproduced the test race by varying scheduling. The sandbox allowed all required checks. No source files were modified.

### 2.1 An accounting failure on a limited turn still triggers another agent call

`internal/engine/turn.go:58`

**Codex:** When a turn returns a usage limit and all three accounting writes fail, the returned error wraps both the accounting failure and the limit. The limit check wins, so the project stays active and invokes the agent again after the hold expires. This loses the first turn's usage and may resume with an outdated accounting baseline.

**Claude:** Accounting failure on a limited turn: FIXED. The accounting error no longer wraps the turn's error, so the project stops for a human.

### 2.2 A reserved slot lets an agent call bypass a new hold

`internal/engine/turn.go:121`

**Codex:** With two slots, project B can reserve a slot and stall while writing its running status. If project A reports a limit during that write, B still invokes the agent after the hold has begun. Admission needs to respect holds that arrive before the agent call starts.

**Claude:** Hold that arrives while a turn is being recorded: FIXED. After the turn is recorded as running, the hold is checked again. If there is one, the turn gives its slot back and waits as queued.

### 2.3 A crash after usage is saved can still erase the agent hold

`internal/engine/turn.go:138`

**Codex:** The reset time lives only in memory until the final workflow commit. If the process dies after `RecordUsage` succeeds but before that commit, startup finds an interrupted run with a zero `NotBefore`. Other projects can then invoke the agent before its quota resets.

**Claude:** Crash after a limit: FIXED. The time is saved in the run as soon as the agent returns, before its usage.

### 2.4 An expired explicit reset time causes a full fallback hold

`internal/engine/turn.go:125`

**Codex:** If an agent supplies a reset time that passes just before `Run` returns, the engine holds every project on that agent for the fallback hour. The workflow specifies that fallback only when the agent supplies no reset time.

**Claude:** Reset time that has passed: FIXED. The fallback applies only if the agent gave no time. A time that has passed, or almost, becomes the ordinary retry delay of five seconds, so that a wrong clock can't make the agent run in a tight loop.

### 2.5 Shutdown can publish a result while retrying its commit

`internal/engine/engine.go:227`

**Codex:** If the first result commit fails with a transient error and `Stop` happens before the retry, the retry uses a context that ignores shutdown. It can publish the result and mark the turn `succeeded` after shutdown has begun, leaving nothing to repeat on restart.

**Claude:** Shutdown while a commit is retried: FIXED. An interrupt ends the retries, and the turn is recorded as interrupted.

### 2.6 Pausing before invocation can still launch the agent

`internal/engine/turn.go:121`

**Codex:** If the running-status write commits and the project is paused before that write returns, the engine proceeds to call the agent with an already cancelled context. The agent can start work and incur usage after the project has been paused.

**Claude:** Pause before the call: FIXED. The context is checked after the turn is recorded as running. Such a run has no start time, so it doesn't count as a turn.

### 2.7 The saved start time precedes actual agent invocation

`internal/engine/turn.go:117`

**Codex:** The duration excludes the running-status write, but `StartedAt` is still set before it. Delaying that write by 120 ms made the persisted start time precede the actual call by the same amount. The data model defines `started_at` as when the agent starts.

**Claude:** Start time: FIXED. It is taken directly before the call and saved with the result.

### 2.8 The accounting test replaces the store while its worker can still read it

`internal/engine/engine_test.go:673`

**Codex:** Observing the project in `waiting` only establishes that the result committed. The worker can still be about to read `e.Store` on its next iteration when the test replaces that field. The race detector reported both accesses when the test delayed the commit's return and let the worker continue before the next command.

**Claude:** Race in the test: FIXED. The test stops the engine and starts a new one with the other store.

## Correctness round 3

**Codex:** Task 010 still needs fixes. The required race run reproduced a shutdown defect, and targeted checks reproduced four other issues.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `git diff --cached HEAD --check` and `go test ./...` passed. The required `go test ./internal/engine/... -race -count=5` failed in `TestStopWhileSaving`. A focused 30-run race check reproduced that failure three times. Four temporary Go overlay tests reproduced the remaining findings. The sandbox allowed all required checks. No source files were modified.

### 3.1 Shutdown can still publish a result during a commit retry

`internal/engine/engine.go:261`

**Codex:** After a transient commit failure, shutdown can wake the retry through the engine context before cancellation reaches the worker context. The retry sees the worker context as live and starts a commit with cancellation removed. The staged `TestStopWhileSaving` reproduced a published result and a `succeeded` run where it expected `interrupted`.

**Claude:** Shutdown during a commit retry: FIXED. A retry only waits on the context it was given, so it can't start a write after that has ended. Writes that must happen use a context that doesn't end. To keep shutdown short for them, the wait between attempts is now one second.

### 3.2 A panic while recording a turn leaks the agent slot

`internal/engine/turn.go:122`

**Codex:** With `MAX_CONCURRENCY=1`, a panic in `UpdateRun` after the slot is acquired fails the project but leaves the slot occupied. The caller installs its deferred release only after `begin` returns. Every other project on that agent can then remain queued until restart.

**Claude:** Slot lost in a panic: FIXED. The slot is given back in a deferred call unless the turn has started.

### 3.3 Limit timing and usage can still be lost independently on a crash

`internal/engine/turn.go:166`

**Codex:** The engine retries the reset-time write before saving usage, then continues even if all reset-time writes fail. A crash after a successful reset-time write but before accounting loses the returned turn's usage and conversation. If the reset-time writes fail and accounting succeeds, a crash before the workflow commit instead loses the hold. Save the reset time with the returned usage and conversation in the same transaction.

**Claude:** Reset time and usage: FIXED. They are written in one transaction. `RunUsage` has a new field for the time, which the store saves as the run's `not_before`. The signature of `RecordUsage` is unchanged.

### 3.4 A valid future reset time is extended for every project on the agent

`internal/engine/turn.go:162`

**Codex:** When an agent explicitly says its quota resets in one second, the engine replaces that timestamp with the five-second retry delay. The workflow says to hold until the supplied reset time. A guard against repeated past timestamps should preserve valid future timestamps.

**Claude:** Valid reset times: FIXED. They are used as given. Only times that have passed are replaced.

### 3.5 A crash before invocation counts an agent turn that never started

`internal/engine/turn.go:121`

**Codex:** The running-status write persists a provisional `StartedAt` before the agent is called. If the process dies after that write but before invocation, startup marks the run `interrupted` and usage totals count it as a turn with unknown duration and cost. The later correction to `StartedAt` only covers runs that return.

**Claude:** Crash between recording and calling: DISPUTED. Recording a turn and starting an outside process can't be one atomic step, so one of two errors is possible in a crash at that moment: counting a turn that never ran, or not counting one that did. The data model asks for the first: after a crash during a turn, its time and cost "are unknown and are shown that way". The turn shows as unknown and adds nothing to the sums. Without the start time in the first write, every turn cut off by a crash would disappear from the totals, and the UI could not show the time of a running turn.

## Correctness round 4

**Codex:** Two cancellation defects remain. I accept the crash-accounting dispute. Recording the turn before invoking the agent follows the approved sequence and preserves an unknown-usage record if the process dies at that boundary.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `git diff --cached HEAD --check`, `go test ./internal/engine/... -race -count=5`, `go test ./...`, and 30 focused race runs of `TestStopWhileSaving` passed. Two targeted tests run through a temporary Go overlay reproduced the findings. The sandbox allowed all required checks. No source files were modified.

### 4.1 Outcome persistence can start a write after shutdown cancellation

`internal/engine/engine.go:253`

**Codex:** `persist` starts each write without checking its context. If shutdown cancels the worker after `step` checks cancellation but before `persist` starts, the commit runs with cancellation removed. A targeted test cancelled the engine while it was logging a failed action and reproduced a committed failure that consumed an attempt and marked the run `failed` instead of `interrupted`. A retry can also start if its timer and cancellation are both ready and the timer wins.

**Claude:** Write after shutdown: FIXED. The context is checked before every write, including the first and those after a wait. A test stops the engine while it logs a failure.

### 4.2 Cancellation between admission checks leaks the agent slot

`internal/engine/turn.go:139`

**Codex:** `tryBegin` reads `ctx.Err()` twice in the same return. If cancellation arrives between the reads and the gate is open, it returns `started=true` with `context.Canceled`. The deferred cleanup keeps the slot because `started` is true, and the caller exits on the error before registering its own release. With `MAX_CONCURRENCY=1`, pausing one project at this point can leave every other project on that agent queued until restart.

**Claude:** Slot lost between two checks: FIXED. The context is read once.

## Correctness round 5

**Codex:** Approved. Both cancellation fixes are in place, and no open findings remain.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `git diff --cached HEAD --check`, `go test ./internal/engine/... -race -count=5`, and `go test ./...` passed. Thirty focused race runs of the shutdown and agent admission tests also passed. The sandbox allowed all required checks. No source files were modified.

No findings: approved.

## Cleanup round 1

**Codex:** Reviewed the staged changes against task 010, the approved architecture, and the follow-on tasks. Found seven behavior-preserving cleanups. The workspace was left unchanged.

**Checks Codex ran:** `git diff --cached HEAD --check` passed. `go test ./internal/engine/... -race -count=5` passed.

### 1.1 Reuse the existing registry test fixture (cleanup)

`internal/agent/agent_test.go:205`

**Codex:** Delete `panickingAgent` and construct the registry with `registry(t, fake{"bad", func(context.Context) bool { panic("boom") }})`. The existing fake already accepts a custom availability check, and `registry` already handles construction errors.

**Claude:** Registry fixture: FIXED. The test uses the existing fake and helper.

### 1.2 Handle successful runs in the status switch (cleanup)

`internal/roles/prompt.go:107`

**Codex:** Move the `RunSucceeded` reset into the existing status switch, immediately after the shared `Repeated` update. The success case resets `Repeated` to false along with the attempt, limit flag, and problems, so the separate condition and `continue` can go away.

**Claude:** Status switch: FIXED. Successful runs are a case of it.

### 1.3 Share the agent availability diagnostic (cleanup)

`internal/engine/turn.go:133`

**Codex:** Build the installed-and-logged-in message in one helper that wraps `errUnavailable`. Return that error from `tryBegin` and wrap it together with the original agent error from `runAgent` using `fmt.Errorf("%w. It said: %w", unavailable, err)`. This keeps both error matches and gives the shared instruction one source.

**Claude:** Availability message: FIXED. One helper makes it for both places.

### 1.4 Share the source repository setup in engine tests (cleanup)

`internal/engine/engine_test.go:303`

**Codex:** Extract a test helper that initializes `trunk`, stages the directory, and commits `Theirs` with `--allow-empty`. Reuse the command execution and error handling behind `bench.git` by extracting a helper that takes a directory. Call the source setup from `TestExistingRepo` and from `TestIgnoredDesign` after it writes `.gitignore`.

**Claude:** Repo setup in tests: FIXED. `makeRepo` and `runGit` are shared, and `bench.git` uses the latter.

### 1.5 Reuse the single-attempt command write in engine tests (cleanup)

`internal/engine/engine_test.go:138`

**Codex:** Extract `bench.commitCommand(ctx, id, request)` to load the snapshot, apply the request, and return the commit error. Use it in `bench.command`, `TestDiscardedResult`, and `TestNoWakeIsLost`. Keep stale retries and wake or interrupt calls with their current callers so the tests still exercise their distinct worker transitions.

**Claude:** Commands in tests: FIXED. `commitCommand` makes one attempt and is used in all three places.

### 1.6 Share the workspace task directory name (cleanup)

`internal/workspace/workspace.go:53`

**Codex:** Define one private `tasksDir` constant and use it in `TaskFile`, `Disk.Create`, `Disk.ImportTasks`, and `Disk.ReadTask`. The agent-facing path and the disk operations then use the same directory name.

**Claude:** Name of the tasks folder: FIXED. It is one constant.

### 1.7 Remove the duplicate usage write in the store test (cleanup)

`internal/store/storetest/storetest.go:415`

**Codex:** Delete the `RecordUsage` call immediately before the limit checks. The loop already records the same usage with a limit and then without one, and the final assertion still verifies that the usage survives subsequent run updates.

**Claude:** Duplicate usage write: FIXED. Removed.

## Cleanup round 2

**Codex:** Six findings are resolved. The repository fixture cleanup introduced one test coverage regression. No source files were changed.

**Checks Codex ran:** `git diff --cached HEAD --check` passed. `go test ./internal/engine/... -race -count=5` passed. Race tests for agent, roles, store, and workspace passed. A focused Git fixture check reproduced the coverage regression.

### 2.1 Ensure the ignored-design test commits its ignore rule (defect)

`internal/engine/engine_test.go:234`

**Codex:** `makeRepo` uses `git add .` and `--allow-empty`. When a configured Git excludes file matches `.gitignore`, the helper silently creates an empty commit. I reproduced a clone without `.gitignore` and confirmed that `TestIgnoredDesign` still passes, so it can pass without exercising publication into an ignored directory. Change the helper to use `git add --force -- .` so the fixture’s `.gitignore` is included. Keep `--allow-empty` for `TestExistingRepo`.

**Claude:** Ignore rule in the test repo: FIXED. The helper adds files with `--force`, whatever the user's git ignores.

## Cleanup round 3

**Codex:** Approved. The fixture now commits `.gitignore` even when Git’s configured excludes match it. No open findings or new regressions were identified.

**Checks Codex ran:** `git diff --cached HEAD --check` passed. `go test ./internal/engine/... -race -count=5` passed. A focused check confirmed the clone retains `.gitignore`, ignores `docs/`, and passes `TestIgnoredDesign` with the configured exclusion.

No findings: approved.
