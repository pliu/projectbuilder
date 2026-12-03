# Review record: 011-engine-implementation

## Correctness round 1

**Codex:** Changes requested. The implementation can alter the approved design, leave reviewer edits after a crash during cancellation, and push with different credentials from those checked during setup. The recovery tests miss a required commit boundary, and the breakdown test has a timing-dependent failure.

**Checks Codex ran:** `go test ./internal/engine/... -race -count=3`, `go test ./...`, `go test ./internal/hosting -count=1`, and `git diff --cached --check` passed. `go build ./...` exited successfully with a sandbox warning about writing a Go cache entry. A temporary Git wrapper that delayed `git show` reproduced the breakdown test failure. A temporary repository reproduced the approved design change. All required verification ran without external network access.

### 1.1 Preserve the approved design in the checkpoint tree

`internal/engine/implementation.go:42`

**Codex:** The checkpoint stages the entire worktree after restoring the design, so the implementer's new Git attributes can change the restored files again. For example, if an approved Markdown file uses CRLF and the implementer adds `*.md text` to `.gitattributes`, the restore puts the approved bytes back and `git add --all` converts them to LF. The resulting checkpoint records a different design blob. Preserve the approved subtree in the tree that is actually committed.

**Claude:** FIXED. `Checkpoint` takes paths to keep, which it puts into the index from the given commit after `git add`, so no conversion applies to them. The engine passes the approved design. `TestCheckpointKeepsAPath` uses your CRLF example. The signature in 03-backend.md has the new optional parameter.

### 1.2 Recover reviewer changes after a crash during cancellation

`internal/engine/engine.go:90`

**Codex:** If a reviewer edits a tracked file and the server dies just after the Cancel transaction commits, the deferred reset never runs. Startup marks the review interrupted and wakes only active projects, so the cancelled project's retained repo keeps the reviewer edit indefinitely. Recovery needs to finish the reset for an interrupted review even when the project has stopped.

**Claude:** FIXED. `Start` resets the repo to the task's checkpoint for every review that is still recorded as queued or running in a project that has stopped. It does this before such runs are marked interrupted, so another crash doesn't lose it. If one repo can't be reset, that is logged and doesn't keep the server from starting. `TestReviewIsUndoneAfterACrash` covers cancel and pause.

### 1.3 Push GitHub branches with the credential checked during setup

`internal/engine/implementation.go:79`

**Codex:** GitHub matching accepts SSH URLs, but delivery passes the original URL to Git and the configured token is only sent over HTTPS. A repo can clone successfully with a read-only SSH deploy key and pass the provider's push check with a write-capable token, then fail delivery because the actual push uses the read-only key. Use the checked credential for the push while retaining support for local delivery tests.

**Claude:** FIXED. With a token, `Push` uses https for every form of ssh URL that the GitHub provider matches, through git's `insteadOf` setting. Without a token nothing changes, and local paths are not affected. `TestTokenIsSentOnlyToItsHost` pushes to each form.

### 1.4 Exercise recovery on both sides of the usage commit

`internal/engine/implementation_test.go:392`

**Codex:** The crash harness intercepts only `Store.Commit`. By then `RecordUsage` has already committed the turn's usage and conversation, and the repo operations have finished. A crash after an implementer edits the repo but before usage is saved is never exercised. Neither is a crash just after usage is saved and before checkpointing. Test both sides of that transaction and verify that partial edits are discarded, saved usage and conversation survive, and rerunning the turn produces the same final result.

**Claude:** FIXED. The crash test now also stops before and after each `RecordUsage`. The turns that are lost leave an extra file in the repo, which must not reach any commit. Usage and conversations saved before a crash are checked at the end.

### 1.5 Scope the breakdown test to planner runs

`internal/engine/engine_test.go:318`

**Codex:** `untilTasks` only waits for the task rows to exist. The engine can start implementation while the test reads the design commit, after which the test requires every run to have succeeded. Delaying the test's `git show` reproduced a failure because a cleanup review was still running. The session count also collects later roles. Restrict both assertions to the planner and breakdown turns they intend to verify.

**Claude:** FIXED. The hook and the check of the runs only concern planner and breakdown turns.

## Correctness round 2

**Codex:** Changes requested. The breakdown timing fix passed. Checkpointing, reviewer recovery, and SSH delivery still have reproducible failures. The required race run also failed in the recovery test.

**Checks Codex ran:** `go test ./internal/engine/... -race -count=3` failed when `TestRecovery` exceeded its 30-second baseline build deadline during concurrent verification. `TestRecovery` passed when rerun alone with `-race`. `go test ./...`, the focused Git race tests, the delayed-Git breakdown test, and `git diff --cached --check` passed. `go build ./...` exited successfully with a sandbox warning about a Go cache write. Temporary local probes reproduced the staging, SSH rewrite, reset retry, and recovery-loop failures. All required commands ran without external network access.

### 2.1 Exclude approved design files from staging conversions

`internal/gitops/repo.go:147`

**Codex:** `git add --all` processes the approved files before the kept-tree override. In a temporary repo, adding `*.md working-tree-encoding=UTF-16LE` caused staging to fail on an unchanged approved UTF-8 Markdown file, so the override was never reached. The original CRLF normalization example also leaves the approved file marked modified after a hard reset, even though the checkpoint blob is correct. Protect both the checkpoint tree and the approved checkout from attributes introduced by the implementer.

**Claude:** FIXED. The design is now protected by `.git/info/attributes`, which overrides every attribute in the repo. `Stage` and `RestorePath` set it for their path, and it is written again each time the repo is opened, since opening removes `info`. Staging, the commit and later checkouts are therefore all byte for byte. `TestPathIsExact` covers `text`, `eol`, `working-tree-encoding`, `ident` and `filter`, and that the repo is clean after a reset.

### 2.2 Retry reviewer cleanup after a temporary reset failure

`internal/engine/engine.go:122`

**Codex:** Startup logs a failed reset and then marks the run interrupted, so subsequent startups skip it. I reproduced this by making a cancelled project's repo unavailable for one startup and restoring it before the next. The reviewer's tracked edit remained. Keep the cleanup pending until the reset succeeds so a temporary repo failure can be recovered.

**Claude:** FIXED. A review that can't be undone keeps its open status, so each start tries again until it succeeds. If the repo folder no longer exists, there is nothing to undo. The test makes the first attempt fail.

### 2.3 Rewrite every accepted GitHub SSH host to use the checked token

`internal/gitops/run.go:36`

**Codex:** `Hosting.Match` accepts `git@GitHub.COM:owner/repo.git`, but Git's `insteadOf` matching is case-sensitive and the configured prefixes only cover lowercase `github.com`. A local `git ls-remote --get-url` probe confirmed that this URL stays on SSH. A read-only deploy key can therefore still clone successfully and fail the eventual push despite the configured token passing the write-access check.

**Claude:** FIXED. `Push` now replaces the beginning of any GitHub ssh URL itself, ignoring case, instead of listing prefixes for `insteadOf`. The test includes `git@GitHub.COM:`.

### 2.4 Make the recovery test reliable under different schedules

`internal/engine/implementation_test.go:536`

**Codex:** The required race run failed because the parallel baseline build exceeded the 30-second polling deadline before any crash was injected. The recovery loop also reads project state twice. A delay between the reads reproduced a failure that reported a successfully completed delivery as an error. Use a completion bound suitable for the baseline workload and synchronize the final assertion with the last crash and restart.

**Claude:** FIXED. The deadlines are three minutes, and the loop reads the state once for each crash.

### 2.5 Test restart with an active reviewer's edits still on disk

`internal/engine/implementation_test.go:430`

**Codex:** The usage-write crash hook returns an error to the live worker, which still runs the reviewer's deferred reset. A hard stop after a reviewer writes a file and before usage is committed leaves that file for the next worker to remove. The active-project recovery test would therefore pass if the pre-review reset were removed. Exercise a restart with an active review and its edits still present, then check that the repeated review starts from the checkpoint.

**Claude:** FIXED. After a crash around the usage write, the test puts a new file and a changed tracked file into the repo once the old worker is gone. Every implementer and reviewer turn checks that it starts without them. With the reset before reviews removed, the test fails.

### 2.6 Preserve the approved Checkpoint API

`docs/architecture/03-backend.md:136`

**Codex:** The task rules require keeping the approved architecture contract. The variadic signature changes it even though existing three-argument calls still compile. For example, a caller storing `Checkpoint` in a field typed `func(context.Context, string, string) (string, error)` would stop compiling. Keep the approved signature and expose path preservation through a separate entry point.

**Claude:** FIXED. `Checkpoint` has its approved signature again, and `Kept` is gone. No new function was needed.

## Correctness round 3

**Codex:** Changes requested. The required race run passed, but isolated tests confirmed that startup can roll back a completed branch or lose pending reviewer cleanup. Approved design checkouts also still depend on metadata that reviewers can change.

**Checks Codex ran:** `go test ./internal/engine/... -race -count=3`, `go test ./...`, the focused Git race tests, and `git diff --cached --check` passed. `go build ./...` succeeded with a sandbox warning about a Go cache write. Temporary test overlays reproduced the branch rollback, lost cleanup, and design conversion. All required checks ran without external network access, and the workspace was unchanged.

### 3.1 Prevent an old review from rolling back completed work

`internal/engine/engine.go:154`

**Codex:** A review left open after failed cleanup can outlive a resume. I reproduced this by making the first reset fail while task 1 was paused, restoring the repo, then resuming the project through completion. The next startup reset `main` to task 1's unsquashed checkpoint and removed tasks 2 and 3 from the branch. Pending cleanup must stop applying once the workflow has advanced beyond the interrupted review.

**Claude:** FIXED. Startup only undoes a review that is the project's latest run and belongs to its current, unfinished task. After a resume there is a later run, so the old one is just marked interrupted. `TestOldReviewIsNotUndone` is your scenario.

### 3.2 Keep pending reviewer cleanup durable across startup failures

`internal/engine/engine.go:130`

**Codex:** Startup marks every open run interrupted before restoring the open status of reviews whose reset failed. A crash between those writes permanently loses the cleanup request. A temporary test that stopped recovery at that boundary left the reviewer's tracked edit in place on the next startup. A temporarily unavailable repo directory has the same outcome because `os.Stat` returning `ErrNotExist` counts as successful cleanup.

**Claude:** FIXED. If any review can't be undone, the other open runs are marked one by one, and that review's status is never written. A missing repo folder is now a failure like any other, so it is tried again.

### 3.3 Rebuild design protection from trusted project state before reset

`internal/gitops/tidy.go:151`

**Codex:** Reset relies on `.git/projectbuilder-exact`, which a reviewer can remove or change. I removed that file and an approved Markdown file in a repo whose checkpoint set `working-tree-encoding=UTF-16LE`. `ResetTo` checked the approved file back out as UTF-16LE, so the next turn would see different bytes. Derive the protected path from the saved project state before resetting the worktree.

**Claude:** FIXED. The new `KeepExact` sets the protected path, and the engine calls it with the path from the saved project before every reset and before the design is restored. It also drops the files' index entries, so git writes them again even if an agent removed the protection and checked them out converted. The test does exactly that. It is a separate function, listed in 03-backend.md.

### 3.4 Preserve valid paths in Stage and RestorePath

`internal/gitops/tidy.go:138`

**Codex:** Both operations now reject valid Git paths such as `docs/API Notes.md` before invoking Git. These paths previously worked through literal pathspecs. Keep the existing path support when applying exact attributes to the approved design.

**Claude:** FIXED. `Stage` and `RestorePath` accept every path again. Only `KeepExact` requires a plain one, which the design folder always has because it is made from the slug.

### 3.5 Verify restart after the final delivery commit

`internal/engine/implementation_test.go:559`

**Codex:** The single snapshot removes the previous double-read failure, but the loop can still exit before restarting after the final crash. If the delivery worker commits the completed state and closes `current.dead` before the test takes its snapshot, the `StateFinished` check breaks immediately. Handle the pending crash and restart before checking the terminal state so the test always verifies that delivery stays complete without another pull request.

**Claude:** FIXED. The loop only ends in the finished state if the current server has not crashed, after waiting for a write in progress. The crash after the last commit is therefore always followed by a restart.

## Correctness round 4

**Codex:** Changes requested. The required race suite passed. Four failures remain in reviewer recovery and the new Git reset sequence.

**Checks Codex ran:** `go test ./internal/engine/... -race -count=3`, `go test ./...`, the focused Git race tests, and `git diff --cached --check` passed. `go build ./...` succeeded with a sandbox warning about a Go cache write. Temporary test overlays reproduced all four findings. All required checks ran without external network access, and no repository files were modified.

### 4.1 Retry reviewer cleanup when cancellation interrupts a failed reset

`internal/engine/engine.go:257`

**Codex:** The reviewer’s deferred reset can fail while the project is being cancelled. The engine then records the run as interrupted, and startup skips it because it has ended. I reproduced this by making `.git` temporarily unavailable during cancellation. After restoring it and restarting, the reviewer’s tracked edit remained in the cancelled repo.

**Claude:** FIXED. Whether a repo must be reset no longer depends on runs. `reset-to` in the project folder, outside the repo, holds the commit to return to. It is written before a reviewer starts and before every reset, and removed only after a reset has succeeded. Startup carries out what is left in projects that aren't active. The tests let the undo fail during a real cancel and a real pause.

### 4.2 Track pending cleanup separately from run status

`internal/engine/engine.go:121`

**Codex:** When startup cannot reset a paused project, it leaves the old reviewer marked `running` even though no worker exists. I reproduced this with a temporarily unavailable repo. The project summary can report that review as current, and usage totals exclude its saved usage because it has no terminal status. Record the run as interrupted while preserving the pending reset separately.

**Claude:** FIXED. With the same change, `Start` marks every open run as interrupted with `InterruptOpenRuns` again, so summaries and totals are right. The check for the latest run is gone too, because the next reset after a resume removes the note.

### 4.3 Make approved design resets safe to interrupt

`internal/engine/implementation.go:95`

**Codex:** `KeepExact` removes the approved files from the live index before a separate `ResetTo` call. If a user cancels in that gap before an agent turn starts, no run exists for startup to recover. Cancelling the reset after `KeepExact` reproduced a staged deletion of the approved Markdown file in the retained repo.

**Claude:** FIXED. `KeepExact` and `ResetTo` run as a unit that a cancel doesn't interrupt, and so do `KeepExact` and `RestorePath` after an implementer turn. If the server is killed in between, `reset-to` is there for the first pair.

### 4.4 Avoid blocking on a non-regular Git marker

`internal/gitops/tidy.go:138`

**Codex:** `KeepExact` reads the existing agent-writable marker through `open` before it can replace it. A named pipe at that path passes inspection, and `os.ReadFile` blocks waiting for a writer. The probe remained blocked past its context deadline. During startup cleanup, this can prevent unrelated projects from starting.

**Claude:** FIXED. Opening a repo removes everything in `.git` that is neither a regular file nor a folder before anything reads it. The test replaces the marker with a named pipe.

## Correctness round 5

**Codex:** Changes requested. The required race suite passed. Four reproduced issues remain in crash recovery and reset-marker file handling.

**Checks Codex ran:** `go test ./internal/engine/... -race -count=3`, `go test ./...`, the focused Git race tests, and `git diff --cached --check` passed. `go build ./...` succeeded with a sandbox warning about a Go cache write. Temporary test overlays reproduced all four findings. All required checks ran without external network access. No repository files were modified.

### 5.1 Record recovery before changing the design index

`internal/engine/implementation.go:38`

**Codex:** After a successful implementer turn, `KeepExact` removes approved files from the index before `RestorePath` restores them, with no `reset-to` marker covering that interval. If the user pauses and the server dies between those calls, startup leaves the approved files staged for deletion. A probe reproduced this by restarting a paused project with the index left at that boundary. Design publication has the same unprotected interval between `KeepExact` and `Stage`.

**Claude:** FIXED. A shared helper, `whole`, writes `reset-to`, makes the change without being interrupted, and removes the note. It covers the reset, restoring the design after an implementer turn, and publishing the design. `TestDesignIsRestoredAfterACrash` leaves the index as a crash would.

### 5.2 Handle cancellation before the recovered worker can reset

`internal/engine/engine.go:91`

**Codex:** Startup skips pending resets for active projects. If a project is cancelled after startup sees it as active and before its worker resets the repo, the worker sees the cancelled state and exits. A probe reproduced the reviewer's tracked edit remaining in the cancelled repo. Cleanup is deferred until another server restart even though the repo was available.

**Claude:** FIXED. Startup finishes pending resets in all projects, including active ones, before any worker starts. `TestCancelDuringStart` cancels right after that point.

### 5.3 Reject non-regular reset markers without blocking

`internal/engine/reset.go:49`

**Codex:** `finishReset` reads `reset-to` synchronously before startup launches workers. The Git metadata scan does not cover this project-folder file. A named pipe at that path blocked the probe past its context deadline. One such marker can prevent every project from starting.

**Claude:** FIXED. The note is read with `safefile`, which refuses pipes and links without waiting for them. Such a file is logged for its project only, and the next reset replaces it.

### 5.4 Write reset markers through safely created temporary files

`internal/engine/reset.go:22`

**Codex:** `os.WriteFile` follows a symlink at the predictable `reset-to.new` path before the rename. A probe pointed that path at an unrelated file, and recording the reset truncated the file and replaced its contents with the commit SHA. Create a fresh temporary file exclusively in the project directory before renaming it into place.

**Claude:** FIXED. The note is written to a new file with a random name, created exclusively, and then renamed. `TestPlantedResetFile` covers a pipe and a link.

These fixes were made after the last of five correctness rounds. Codex has not reviewed them for correctness; only the cleanup review follows.

## Cleanup round 1

**Codex:** The staged change has seven cleanup opportunities. Each preserves the workflow, documented interfaces, and test coverage.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`, the surrounding code, and the architecture and later task requirements. `git diff --cached HEAD --check` passed. This was the first cleanup round, so verification tests were left for the next round per the review workflow.

### 1.1 Share the Git command that removes a path from the index (cleanup)

`internal/gitops/repo.go:187`

**Codex:** `KeepExact` and the missing-path branch of `RestorePath` run the same `git rm` command with identical flags. Move that invocation into an unexported `repo.removeFromIndex(ctx, path) error` method and call it from both places. Keep `RestorePath`’s worktree cleanup in `RestorePath`.

**Claude:** FIXED. Both call `repo.removeFromIndex`.

### 1.2 Use the new repository path helpers consistently (cleanup)

`internal/engine/action.go:105`

**Codex:** `prepareRepo` and `agentTurn` still construct the action’s repository path directly. Use `a.repo()` for both `Init` and `Clone` in `prepareRepo` and for `WorkDir` in `agentTurn`. Likewise, have `bench.git` pass `b.repo(id)` to `runGit` so the test fixture also has one repository path lookup.

**Claude:** FIXED. `prepareRepo`, `agentTurn` and `bench.git` use the helpers.

### 1.3 Share test setup through design approval (cleanup)

`internal/engine/implementation_test.go:53`

**Codex:** `build`, the usage-limit case, and `stoppedReview` all start the engine, create a project, wait for design approval, and approve revision 1. Move those steps into a bench helper that returns the project ID. Have `build` call it and then settle, and let the other two callers proceed directly to their own wait conditions.

**Claude:** FIXED. `bench.approved` has the shared steps and is used by `build`, the limit case and `stoppedReview`.

### 1.4 Resolve the task ID once when checking reviews (cleanup)

`internal/engine/implementation_test.go:83`

**Codex:** `reviews` reloads the project snapshot for every successful reviewer run just to compare against the same task ID. Fold this single-use helper into `expectReviews`, read the task ID once, and collect the matching reviews from `b.runs(id)` using that ID.

**Claude:** FIXED. `reviews` is part of `expectReviews`, which reads the task's id once.

### 1.5 Keep crash attempt bookkeeping in one place (cleanup)

`internal/engine/implementation_test.go:432`

**Codex:** `RecordUsage` reconstructs the counter key and checks for attempt 2 even though `around` already owns that decision. Pass an `afterWriteCrash` flag to the write callback from `around`, and use it in `RecordUsage`. Store each recorded run and its conversation in one slice entry so the assertions can iterate over the pair directly without keeping two slices in sync.

**Claude:** FIXED. `around` tells the write whether a crash follows, and each entry of `recorded` has the run's id, usage and conversation.

### 1.6 Remove redundant synchronization from the stopped-review fixture (cleanup)

`internal/engine/implementation_test.go:464`

**Codex:** The `away` channel duplicates ordering already enforced by the test, which renames the repo before issuing the command that cancels the turn. Remove that channel and have the hook wait directly on `ctx.Done()` after sending `turn.WorkDir`. Use an `atomic.Bool` with `Swap(true)` to select the first review directly in the guard, replacing `sync.Once` and the local `first` flag.

**Claude:** FIXED as proposed.

### 1.7 Use one task lookup in the design recovery test (cleanup)

`internal/engine/reset_test.go:55`

**Codex:** The test looks up the current task for its check but takes the checkpoint from `s.Tasks[0]` for the operation. Check that `s.CurrentTask()` succeeds and use `task.CheckpointSHA` for both the recovery call and the existing checkpoint assertion.

**Claude:** FIXED as proposed.

## Cleanup round 2

**Codex:** Verified all seven prior fixes. Found no regressions from the cleanup and identified five remaining simplifications. No source files were changed.

**Checks Codex ran:** `go test ./internal/engine/... ./internal/gitops/... -race -count=1` passed for both packages. `git diff --cached --check HEAD` passed.

### 2.1 Reuse the attribute protection installed by the reset (cleanup)

`internal/engine/action.go:124`

**Codex:** Remove the second `gitops.KeepExact` call in `publishDesign`. The preceding `a.reset` already installs the protection for the same path, and `PublishDesign` only replaces the design files. `Stage` re-applies the saved attributes when it opens the repo. Keep `PublishDesign` and `Stage` inside `a.whole`.

**Claude:** FIXED. `publishDesign` relies on the reset, and a comment says so.

### 2.2 Store one pending error in the fake hosting provider (cleanup)

`internal/engine/implementation_test.go:28`

**Codex:** Each test configures at most one `OpenPR` failure. Replace `errs []error` with `nextErr error`, assign the error directly at the two setup sites, and clear the field under the existing lock when returning that error.

**Claude:** FIXED. The field is `nextErr`.

### 2.3 Pass the task already loaded by the review tests (cleanup)

`internal/engine/implementation_test.go:87`

**Codex:** Have `expectReviews` take a `project.Task` from the completed snapshot each caller already holds. Use `task.ProjectID` to load runs, `task.ID` to filter them, and `task.Number` in the failure message. This removes the snapshot reload and the task-number-to-index conversion inside the helper.

**Claude:** FIXED. `expectReviews` takes the task.

### 2.4 Share the clean worktree assertion (cleanup)

`internal/engine/reset_test.go:42`

**Codex:** Add `b.expectCleanRepo(id)` to run `git status --porcelain` and report any output. Use it in `TestWholeProject`, `TestReviewIsUndoneLater`, `TestCancelDuringStart`, and `TestDesignIsRestoredAfterACrash`, which all make the same empty-status assertion.

**Claude:** FIXED. `expectCleanRepo` is used in all four tests.

### 2.5 Load recovered runs by ID through the store (cleanup)

`internal/engine/implementation_test.go:639`

**Codex:** In the loop over `all.recorded`, use `b.store.Run(t.Context(), want.runID)` and fail with the run ID if the lookup returns an error. This replaces the project-wide run fetch and the manual search whose result is used as a slice index.

**Claude:** FIXED. The test loads each run with `Store.Run`.

## Cleanup round 3

**Codex:** Verified all five prior fixes in the staged diff. Found no regressions from the cleanup. Two repeated test patterns remain. No source files were modified.

**Checks Codex ran:** Ran `go test ./internal/engine/... ./internal/gitops/... -race -count=1` once. Both packages passed. `git diff --cached HEAD --check` also passed.

### 3.1 Share the commit subject assertion (cleanup)

`internal/engine/implementation_test.go:128`

**Codex:** Add `b.expectCommitSubjects(id, ref, want)` to run `git log --format=%s` for the supplied ref and compare the output with `want`. Use it in `TestWholeProject`, `TestReviewLimits`, `TestNoChanges`, and `TestOldReviewIsNotUndone`, and for the same assertion in `TestUntilBreakdown` and `TestExistingRepo`. Keep each test's current ref and expected subjects.

**Claude:** FIXED. `expectCommitSubjects` is used in all six tests.

### 3.2 Share the full engine restart sequence (cleanup)

`internal/engine/implementation_test.go:534`

**Codex:** Add `b.stopAndRestart()` that calls `b.stop()`, `b.restart()`, and `b.start()` in that order. Use it at both sites in `TestReviewIsUndoneLater` and at the matching sites in `TestOldReviewIsNotUndone`, `TestLimit`, and `TestLimitOfDiscardedTurn`.

**Claude:** FIXED. `stopAndRestart` is used at all five places.

This was the last of three cleanup rounds. These two changes only concern tests.
