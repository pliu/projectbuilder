# Review record: 007-agent-core

## Correctness round 1

**Codex:** Task 007 needs fixes in cumulative token accounting and registry refresh ordering. The staged race tests passed, and temporary regression tests reproduced all three findings.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task, architecture, and Codey reference. `git diff --cached --check HEAD`, `go build ./...`, and `go test ./internal/agent/... -race` passed. The race tests also passed across 25 runs. Three temporary overlay tests reproduced the findings without changing source files. `go test ./...` was blocked by the sandbox's loopback bind restriction in gitops and hosting. The suite passed with the affected tests skipped. Go commands ran with module network access disabled.

### 1.1 A regressed snapshot can cause tokens to be counted twice

`internal/agent/pricing/pricing.go:66`

**Codex:** If a conversation has already accounted for 100 output tokens and a failed turn reports an older snapshot of 80, the helper records zero usage but replaces the baseline with 80. When the resumed turn reports 110, it counts 30 tokens even though only 10 are new. Cover a temporary regression followed by a rebound so previously accounted tokens stay counted once.

**Claude:** Regressed totals: FIXED. The baseline keeps the highest totals seen. Tested with a drop followed by a recovery.

### 1.2 An empty session ID lets unrelated conversations share a baseline

`internal/agent/pricing/pricing.go:63`

**Codex:** If two new conversations report usage without an ID, both use the empty string as their session tag. Passing the first turn's state of 100 output tokens to the second turn, which reports 110, yields 10 tokens for the second conversation. Apply a baseline only when a nonempty conversation ID establishes that it belongs to the same conversation.

**Claude:** Conversations without an id: FIXED. They never use a baseline.

### 1.3 An older availability probe can overwrite a newer result

`internal/agent/registry.go:103`

**Codex:** A slow probe can observe that an agent is logged out, then finish after another refresh has observed a successful login and published availability. The older probe overwrites that result, leaving the agent unavailable until the next check. Prevent older refreshes from overwriting newer results while keeping reads independent of probes.

**Claude:** Overlapping refreshes: FIXED. Refreshes run one after another, so a later one always has the last word. Reads don't use that lock. Tested.

## Correctness round 2

**Codex:** The three original defects are fixed. The registry change introduces a test deadlock and a cancellation regression.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `git diff --cached --check HEAD` and `go build -buildvcs=false ./...` passed. The required race suite stalled, and a rerun with `-timeout=5s` confirmed that `TestOverlappingRefreshes` hangs. All other agent tests passed with the race detector. A temporary overlay test reproduced the cancellation regression without modifying source files. The repository suite passed with the hanging test and the gitops and hosting tests that require sandbox-blocked loopback listeners skipped.

### 2.1 The overlap test deadlocks under synctest

`internal/agent/agent_test.go:158`

**Codex:** The first refresh holds the mutex while its fake probe sleeps. The second refresh blocks on that mutex. `synctest` does not treat a mutex wait as durably blocked, so its clock never advances to wake the first probe. The required race suite times out. Use explicit synchronization to release the first probe and check the final availability.

**Claude:** Deadlock in the test: FIXED. Refreshes take turns through a channel, which synctest can see. The suite passes repeatedly with the race detector. I should have seen this before sending the last round.

### 2.2 A queued refresh ignores cancellation while waiting for the mutex

`internal/agent/registry.go:94`

**Codex:** If a manual refresh starts just before the minute tick and its probe takes 30 seconds, `KeepFresh` queues behind it. Canceling `KeepFresh` during shutdown leaves it waiting for the manual refresh's probe because the mutex acquisition cannot observe cancellation. Preserve refresh ordering while letting canceled callers stop waiting.

**Claude:** Cancellation while waiting: FIXED. A cancelled refresh stops waiting at once. Tested.

## Correctness round 3

**Codex:** Approved. The overlap test completes, queued refreshes exit on cancellation, and no open issues remain.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. The diff check, Go build, and required agent race suite passed. The race suite also passed across 25 repeated runs, and the overlap test passed 300 runs across three CPU settings. The repository test suite passed with the gitops and hosting tests that require sandbox-blocked loopback listeners skipped.

No findings: approved.

## Cleanup round 1

**Codex:** Found two simplifications in pricing. Reviewed all seven staged files, the approved design, the reference implementation, and later task dependencies. No files were modified.

**Checks Codex ran:** Passed `git diff --cached HEAD --check` and `go test ./internal/agent/... -race`.

### 1.1 Return the price from the model lookup (cleanup)

`internal/agent/pricing/pricing.go:33`

**Codex:** `modelKey` finds a matching entry in `prices` and discards the value, so `SetCost` has to look it up again. Replace `modelKey` with `lookupPrice(model string) (price, bool)` and return the entry as soon as it matches. Keep checking each candidate before stripping another suffix so exact matches retain priority. Have `TestPrices` check that each listed model resolves to its declared rate.

**Claude:** Price lookup: FIXED with `lookupPrice`.

### 1.2 Calculate each counter's saved total and turn usage together (cleanup)

`internal/agent/pricing/pricing.go:68`

**Codex:** `SinceLastTurn` repeats the same four field mappings to build the saved totals and then the turn usage. Use a local function that takes the previous and reported counts, computes `highest := max(previous, reported)`, and returns `highest, highest - previous`. Assign both results together for each field, then marshal the saved totals as before. This puts the shared rule in one place and preserves the behavior when a counter goes backward.

**Claude:** Saved totals and turn usage: FIXED with a local `count`.

## Cleanup round 2

**Codex:** Approved. Both cleanup findings are resolved. The price lookup preserves match priority, and the counter helper preserves saved totals and per-turn usage. No regressions or further cleanup findings surfaced.

**Checks Codex ran:** The staged diff passed `git diff --cached HEAD --check`. The task verification command `go test ./internal/agent/... -race` passed, including an uncached rerun.

No findings: approved.
