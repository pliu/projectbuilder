# Design and correctness audit

This report records the findings on `e278e09` on macOS. The findings and line references below describe that commit.

## Resolution

All four design changes and eight correctness fixes are implemented. The regular suite now includes the ten regression cases under `TestAudit`, plus coverage for stale approvals, frozen design files, changes in delivery policy, oversized output and partial usage reports. The original patch remains available to reproduce the failures on `e278e09` only.

New approvals require the hashes returned by the project API. Migration 003 preserves older approvals and their original revision files. Git delivery uses the saved commit, and planning and breakdown use disposable checkouts.

The Go suite passed with the race detector on macOS. All 156 web tests and eight Chrome tests passed, along with lint, type checking and the production build. The browser suite now exercises stale approval and frozen document contents. Delivery policy and URL matching share the Go implementation, so the web suite no longer duplicates the URL test table. Git tests used local remotes and simulated hosting. The Linux CLI package cross-compiled, with process cleanup exercised on macOS.

## Pass 1 · Design improvements

1. **Show the actual consequences of creating a project.** The form mirrors GitHub URL matching and delivery policy in [outcome.ts](../web/src/outcome.ts#L16). It promises that simulated work stays local even when [the server will push it](../internal/project/create.go#L44) with `ALLOW_SIMULATED_DELIVERY=true`. This is a [known discrepancy](../docs/architecture/06-ui.md#L44). Have the backend preview delivery using the same provider and draft logic as creation, without contacting the remote. If the submitted choice would produce a different outcome, ask the user to review it again. Show a separate warning when any selected agent can run commands with the user's permissions. A dry run still executes real agents in mixed projects.

2. **Bind approval to document contents.** [Approval](../internal/project/apply.go#L183) records the revision number and its document list. [Publication](../internal/workspace/disk.go#L117) reads the files later, including on retries. A file can retain its name while its contents change. Keep local editing possible by exposing a digest of the ordered paths and contents to the review screen. Check it on approval and publish the same bytes from a saved copy. If the design changed while open, show which documents need another look and preserve draft comments.

3. **Use smaller database reads for live updates.** [LastEventID](../internal/control/query.go#L245) loads every project, task and run, then queries each project's newest event. A single `SELECT coalesce(max(id), 0) FROM events` gives the required cursor. [Each log poll](../internal/control/query.go#L278) also loads a [workflow snapshot](../internal/store/sqlite/read.go#L54) with questions, revisions, tasks and findings. Fetch just the run's project folder for this path. Both changes would reduce work on the [single SQLite connection](../internal/store/sqlite/sqlite.go#L39). Verify with query counts as the number of projects and revisions grows.

4. **Bound the memory used by CLI output.** [The line reader](../internal/agent/cli/cli.go#L124) accumulates bytes until a newline arrives. One long tool result can consume server memory before the log shortener runs. Give the reader an explicit size limit, report oversized events as turn errors, and keep draining or cancel the command so its pipes cannot block. Cover a long unterminated line and a valid multiline stream with a large event.

## Pass 2 · Correctness

### High

1. **Startup cleanup can kill unrelated programs.** [The process scan](../internal/agent/cli/processes.go#L115) searches a string containing both arguments and environment. A real helper with the marker only in an argument was selected. In a controlled listing, an unrelated peer and its child were selected too. [Cleanup](../internal/agent/cli/processes.go#L136) sends every selected PID `SIGKILL`. The tests only inspected the selection. Read the exact environment entry separately from arguments and validate its value before using it to establish ownership. If ownership cannot be established, skip that candidate. Covered by `TestAuditActualArgs` and `TestAuditCleanup`.

2. **Retrying delivery can publish an unreviewed commit.** In `TestAuditDelivery`, the initial push succeeded and the fake provider rejected PR creation. I committed a local experiment in the project checkout and retried. The remote advanced to the experiment and the project completed, although the last task still recorded the previous commit. [Delivery](../internal/engine/implementation.go#L86) passes only the branch name to [Push](../internal/gitops/repo.go#L276). Pass the final saved SHA too. Verify it in the temporary bare clone and push that exact object, or stop with a clear mismatch error. Preserve the local work.

### Medium

3. **An approved document can disappear from the design commit.** `TestAuditDesign` added `extra/.git/notes.md` to three valid documents. All four reached approval. [Publication](../internal/engine/action.go#L156) succeeded, but `git ls-tree` showed only three. Reject Git-reserved path components during [design validation](../internal/roles/output.go#L429). Compare the committed design paths with the approved list before advancing to breakdown, including for previously saved revisions.

4. **A retry can reuse a pull request against the wrong base.** `TestAuditBase` requested a PR into `main`. The fake GitHub server returned an existing PR from the same repo and head into `other`. [findPR](../internal/hosting/github.go#L172) returned its URL as success. Include the requested base branch in both lookups and check the returned base. If a different target is already open, report the conflict before declaring the project complete.

5. **A failed planner can change the next attempt's inputs.** `TestAuditPlanner` wrote a scratch file and returned an error. The next planning attempt saw that file in a project that was supposed to start empty. [Planning and breakdown](../internal/engine/action.go#L42) go directly into the same writable checkout. Give these read-only roles disposable checkouts at the saved base or design commit, or restore the appropriate checkpoint between attempts. Preserve the original checkout if it contains user edits.

### Low

6. **A repeated clock time can delay every turn for an extra hour.** In Berlin on 25 October 2026, at the first 02:25, [NextClock](../internal/agent/cli/cli.go#L212) selected the second 02:30. `TestAuditClock` measured a 65-minute wait for a reset five minutes away. The code only checks for a later occurrence. Consider both offsets across the transition and choose the earliest matching instant within the existing five-minute lookback or in the future.

7. **A queued turn can display an expired usage limit.** `TestAuditExpiredHold` kept all slots occupied past the reset. The [gate](../internal/engine/gate.go#L22) stopped enforcing the limit, but the queued run retained its deadline. [The UI](../web/src/status.ts#L18) treats any queued deadline as a current hold, potentially until another long turn finishes. Clear the queued deadline and emit a run update when the hold expires while capacity is still exhausted. Keep historical limit records intact.

8. **Partial CLI reports confuse unknown usage with zero.** The two `TestAuditUsage` tests use synthetic streams. [Codex](../internal/agent/codex/codex.go#L126) recorded zero tokens and zero estimated cost for a completion without a usage object. [Claude](../internal/agent/claude/claude.go#L236) dropped 99 reported input tokens when the cost field was absent. Track completion, token counts and cost independently. Preserve the prior baseline for a missing measurement and distinguish an explicit zero. The frequency of these partial reports in live CLI sessions is unknown.

## Verification on the original commit

The existing Go suite passed with `go test -race -count=1 ./...`. Go vet, all 187 web unit tests, TypeScript, web lint and all seven Chrome tests passed. The browser tests ran from a clean copy of the reviewed commit with simulated agents. Delivery tests used temporary local Git remotes and fake hosting. No live GitHub delivery or paid agent turns were performed.

The [reproduction patch](audit-tests.patch) adds ten tests under five packages. All ten failed on the reviewed commit as described above. The patch is for the original commit only. To reproduce, use a disposable checkout of `e278e09`, copy the patch into `reviews/`, and run these commands from the checkout root.

```sh
git apply reviews/audit-tests.patch
go test -count=1 -run '^TestAudit' ./internal/agent/... ./internal/hosting ./internal/engine
```
