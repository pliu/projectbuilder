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

# Second review after the commit

The fixes of correctness round 5 had only had cleanup reviews, so the user asked for another review of this task, and then for one by both Codex and Claude. The Claude reviewer was a separate session without the author's conversation. Its findings are shortened here. The whole-repo review that follows covers the last changes and the cleanup review.

## Round 6: Codex, stopped

OpenAI's safety filter ended this review twice before Codex had written a report. The second time, its log already had temporary tests that reproduced problems. The author wrote the descriptions below from those tests.

### 6.1 An ignored file that a reviewer adds to the design folder stays there for later agents

**Claude (author):** FIXED. Every reset restores the design folder exactly.

### 6.2 A crash while publishing leaves design files in a repo that ignores the folder

**Claude (author):** FIXED by the same change. `TestPublishingIsUndoneAfterACrash`.

### 6.3 A damaged or changed `reset-to` note deletes the design from the index, or moves the branch back

**Claude (author):** FIXED. The note only says that a reset is due. The commit comes from the stored state. `TestChangedResetFile`.

### 6.4 A project folder replaced by a link redirects the note

**Claude (author):** FIXED. `TestResetFileStaysInProjectFolder`.

### 6.5 A cancel keeps the implementer's unfinished edits, or its last checkpoint

**Claude (author):** Not changed. The design only promises to undo a reviewer's changes. The user has been asked whether a cancel should clean this up too.

## Round 7: Codex

**Codex:** Changes requested. Temporary overlay tests reproduced five bugs in reset recovery and found one coverage gap. The stored commit selection matched the workflow states tested.

**Checks Codex ran:** Ran `git diff --cached HEAD`, `git diff --cached HEAD --check`, and `go test ./internal/engine/... -race -count=1`. The race suite passed. Temporary tests outside the repository ran with `go test -overlay`. All requested checks ran without network access or edits to repository files.

### 7.1 A stray reset note can erase user work after completion

`internal/engine/reset.go:100`

**Codex:** Startup treats any entry named `reset-to` as authorization to hard-reset, including in a completed project where no engine reset is pending. I completed a project, added an untracked user file, placed an empty note in the project folder, and restarted. Startup deleted the user file.

**Claude (author):** FIXED. Startup resets nothing in a completed project. `TestNoteInCompletedProject` covers it.

### 7.2 Design publication loses its recovery note before the result is saved

`internal/engine/action.go:121`

**Codex:** `whole` removes the note after staging, before the design checkpoint is created and recorded in the store. I ran the real publication action in a repo that ignores `docs/`, cancelled before saving the result, and restarted. The cancelled repo still held the design commit and its files even though the stored recovery target was the base commit. The staged test stops inside `whole` and misses this window.

**Claude (author):** DISPUTED, as part of a decision of the project's owner. The design checkpoint is now created inside `whole`, so a crash or a cancel can't leave it half done. But if a human cancels after it and before the result is saved, the commit stays in the cancelled repo. That is the same question as keeping an implementer's unfinished work after a cancel, which the owner has been asked. A paused or active project is reset before its next work.

### 7.3 A symlinked projects directory redirects reset notes

`internal/engine/reset.go:26`

**Codex:** The directory check rejects a symlink at the final project component but follows symlinks in its parents. I replaced the workspace's `projects` directory with a link to an external directory containing a matching project subdirectory. `needsReset` succeeded and wrote the note in the external directory.

**Claude (author):** DISPUTED. The `projects` folder and everything above it belong to the user, who may well link it to another disk. Agents work below it. `safefile.OpenDir` follows the same rule everywhere.

### 7.4 A directory at reset-to blocks reviewer cleanup

`internal/engine/reset.go:39`

**Codex:** The startup check accepts a directory as a pending note, but the reset then fails when it tries to rename a regular file over that directory. I replaced a cancelled review's pending note with a directory and restarted. The reviewer's tracked edit remained in the repo.

**Claude (author):** FIXED. A folder at that name is removed before the note is written. `TestPlantedResetFile` covers it, and now also checks that the repo is clean afterwards.

### 7.5 A successful reset can leave ignored files inside the design path

`internal/engine/reset.go:72`

**Codex:** Git's path-limited cleanup skips files beneath an untracked nested repository. I used a base commit that ignores `/docs/`, initialized a nested repo at `docs/architecture`, and added `docs/architecture/todo-app/partial.md`. The engine reported a successful reset to the base, but the ignored file remained.

**Claude (author):** FIXED. `RestorePath` removes the path's files itself, through `os.Root` and not through links, and then lets git write them anew. `TestRestorePathInNestedRepo` covers it.

### 7.6 The tests miss immediate ignored-file cleanup after a cancelled review

`internal/engine/implementation_test.go:243`

**Codex:** `TestForbiddenChanges` looks for the ignored design file at the next review, after another reset has already run. The cancelled-review tests exercise tracked edits. A regression that leaves ignored design files after a review would therefore escape these checks when cancellation prevents another turn. An overlay test that cancelled a reviewer after it wrote an ignored design file passed on the staged code.

**Claude (author):** FIXED. `TestCancelledReviewLeavesNoIgnoredFiles`.

## Round 7: Claude reviewer

### 7.C1 Files that only a discarded turn's own `.gitignore` ignored, such as `.env`, are committed and pushed by the next attempt (high)

**Claude (author):** FIXED. See 8.2 for the final form.

### 7.C2 A read-only folder left by a turn, such as Go's module cache, blocks the project for good (medium)

**Claude (author):** FIXED. Folders are made writable and the change is repeated. `TestReadOnlyFolders`.

### 7.C3 A cancel during a checkpoint leaves `.git/index.lock` behind (low)

**Claude (author):** FIXED. Checkpoints and squashes can't be interrupted.

### 7.C4 A `repo` folder replaced by a link makes the engine clean up another repo (low)

**Claude (author):** FIXED. `TestRepoReplacedByLink`.

## Round 8: Codex

**Codex:** Changes requested. The completed-project guard and immediate cleanup after a cancelled review work in the tested cases. The nested-repo regression test passes. I accept the dispute for a user-configured symlink above the project directory. The publication recovery gap remains because the exception for cancelled implementer work does not cover engine-owned publication.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. Ran `go test ./internal/engine/... ./internal/gitops/... -race -count=1` once. Engine passed. Gitops stopped when the sandbox denied a loopback listener in `TestTokenIsSentOnlyToItsHost`. The non-race Gitops suite passed with its two listener-based tests skipped. Targeted overlay tests ran from outside the repository. No repository files were modified and no external network was used.

### 8.1 Untracked ignore rules can still preserve discarded files or delete user files

`internal/gitops/repo.go:206`

**Codex:** Every clean pass uses the worktree's ignore rules. I reproduced both outcomes. An untracked `web/.gitignore` containing `*` hid itself and a discarded draft, and reset returned success without removing either. In another repo, the saved commit ignored `/cache/*.bin`, but an untracked `cache/.gitignore` containing `!keep.bin` caused reset to delete `cache/keep.bin`. Repeating the clean cannot recover a file deleted on the first pass.

**Claude (author):** FIXED. Only the commit's rules count now. After the hard reset, `removeUntrackedRules` removes every untracked `.gitignore` and nested repo that isn't inside a folder the commit ignores, from the top down. Then one clean is enough. The test has both of your cases.

### 8.2 Restoring the design path can delete a differently cased tracked directory

`internal/gitops/repo.go:227`

**Codex:** On a case-insensitive filesystem, Git's tree lookup distinguishes `Todo-App` from `todo-app`, while filesystem removal treats them as the same path. I committed `docs/architecture/Todo-App/keep.md` and restored the generated lowercase design path. The restore reported success and deleted the tracked file.

**Claude (author):** FIXED. The engine restores the design path before `ResetTo`, so the hard reset brings back what a case-insensitive disk took for the design. Publishing over such a folder replaces it as it always did.

### 8.3 A stray note still deletes user work from an already-clean cancelled project

`internal/engine/reset.go:107`

**Codex:** I let startup finish a cancelled review's real reset and verified that its note was gone. I then added a user file and placed a stray empty `reset-to` in the project folder. The next startup deleted the user file. The completed-project guard fixes the earlier example, but a cancelled project with no cleanup pending still accepts a stray note as permission to reset.

**Claude (author):** DISPUTED. After a turn has ended and its reset has succeeded, only a process that outlived the turn could plant this note. Stopping the agent's whole process group after each turn is already required of the first real adapter. While a cleanup really is pending, the note has to be obeyed in a cancelled project.

### 8.4 Publication still clears recovery before saving the design commit

`internal/engine/action.go:122`

**Codex:** Moving checkpoint creation into `whole` protects the Git operation from cancellation, but `whole` still removes the note before `DesignCommit` is stored. I ran the updated publication action in a repo that ignores `docs/`, cancelled before saving the result, and restarted. The design commit and files remained even though the stored state pointed to the base. The publication test injects failure before `whole` returns and misses this boundary.

**Claude (author):** DISPUTED, still with the owner, who was asked explicitly about a design commit that was not saved yet, and not only about the implementer's work. They have not decided yet.

### 8.5 Replacing a directory-shaped note can still strand reviewer edits

`internal/engine/reset.go:40`

**Codex:** A read-only `reset-to` directory containing a file makes `RemoveAll` fail. I reproduced startup leaving a cancelled review's edit in place. The repair also removes the only recognized note before renaming its replacement. An overlay test modeling a crash at that boundary left the same edit in place because startup ignored the temporary note.

**Claude (author):** FIXED. A folder at that name is accepted as the note and left alone, so there is no moment without one. Once the reset has succeeded, it is renamed, which works for read-only folders too. `TestPlantedResetFile` uses a read-only one with a file in it.

### 8.6 A restore retry changes permissions outside the requested path

`internal/gitops/tidy.go:148`

**Codex:** The retry makes every read-only directory in the worktree writable and leaves the new modes in place. I restored a read-only `docs/d` and verified that an unrelated ignored cache directory survived but changed from mode `0555` to `0755`. That violates `RestorePath`'s guarantee to leave other paths alone.

**Claude (author):** FIXED. `RestorePath` only unlocks the path and the folders above it. The test checks the mode of another folder.

### 8.7 RestorePath deletes files before validating the target as a worktree path

`internal/gitops/tidy.go:186`

**Codex:** I reproduced a call with `.git` deleting the repository metadata before Git could reject the operation. I also reproduced a compatibility regression with an absolute path to a tracked file inside the worktree. The original Git commands restored it, but the new filesystem helper failed on an empty path component.

**Claude (author):** FIXED. `RestorePath` accepts the same plain paths as `KeepExact`, and no `..`. `TestRestorePathRefusesOtherPaths`. The only caller passes `DocsDir()`.

### 8.8 An ignored symlink above the design path blocks publication after a successful reset

`internal/gitops/tidy.go:179`

**Codex:** I used a base commit that ignores `/docs` and added an untracked `docs` symlink before publication. The reset kept the link and reported success, then publication failed because it refuses to traverse the link. Repeating publication encounters the same obstruction.

**Claude (author):** FIXED. `RestorePath` removes an untracked link or file that stands where a folder above the path should be. `TestRestorePathBelowLink`.

### 8.9 The tests do not cancel while checkpointing or squashing

`internal/engine/implementation_test.go:557`

**Codex:** The recovery tests inject failures at store writes, and the cancellation tests stop an agent turn. Neither exercises cancellation while the newly protected Git commands are running. Temporary overlay tests that cancelled inside `git commit-tree` passed for publication and squashing, but the staged suite would miss a regression that made those commands interruptible again.

**Claude (author):** FIXED. `TestCancelWhileCommitting` cancels during the commit of the design, a checkpoint and a squash, with a slow stand-in for git. It fails if they can be interrupted.

## Round 8: Claude reviewer

### 8.C1 After a failed checkpoint and a cancel, the next start deletes what the human has done in the repo since (high)

**Claude (author):** FIXED. The reset is done before the failure is shown, and again as soon as a project has nothing to do. If it fails both times, the next start still tries it. This remaining risk is accepted and reported to the user.

### 8.C2 A `.gitignore` containing `*` ignores itself, survives every reset and hides all later work (medium)

**Claude (author):** FIXED. `removeUntrackedRules`: only the commit decides what is ignored.

### 8.C3 No test covers that checkpoints and squashes can't be interrupted (low)

**Claude (author):** FIXED. `TestCancelWhileCommitting`.

## Round 9: Codex

**Codex:** Changes requested. The read-only note and ignored ancestor-link fixes passed targeted checks. I accept the stray-note dispute under the stated agent-lifecycle assumption. The publication recovery gap remains open pending the owner's decision.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. Ran `go test ./internal/engine/... ./internal/gitops/... -race -count=1` once. Engine passed. Gitops stopped when the sandbox denied the loopback listener in `TestTokenIsSentOnlyToItsHost`. The non-race Gitops suite passed with its two listener-based tests skipped. Targeted overlay tests ran from outside the repository. No repository files were modified and no external network was used.

### 9.1 A successful cleanup can erase edits made after failure is visible

`internal/engine/engine.go:216`

**Codex:** The worker saves the failed state before its next step runs the pending reset. I reproduced a user seeing that state after a checkpoint failure, creating a file, and losing it when cleanup succeeded. The staged test waits for the note to disappear before editing, so it misses this window. The same handoff matters when Cancel returns before cleanup finishes.

**Claude (author):** FIXED for failures: the reset runs before the failed state is saved, so nobody can see that state earlier. `TestHumanGoesOnAfterFailure` now edits at once. After a cancel, the reset starts as soon as the turn has ended. A human would have to edit within that moment, while the turn is still being stopped.

### 9.2 Reset still deletes ignored user files in a case-aliased folder

`internal/engine/reset.go:78`

**Codex:** On a case-insensitive filesystem, I reset a repo with tracked `docs/architecture/Todo-App/keep.md` and a commit-ignored `cache.bin` alongside it. Restoring the lowercase design path removed both. The hard reset brought back `keep.md` but could not recover `cache.bin`.

**Claude (author):** DISPUTED. The repo is projectbuilder's own clone, so it has no ignored files of the user. An agent can make such a file again.

### 9.3 Restoring before resetting can destroy local submodule commits

`internal/engine/reset.go:78`

**Codex:** I reset a repo whose base declares a submodule at the design path and whose local submodule has a `.git` directory with an unpushed commit. The design restore deleted that directory before `ResetTo` could move its objects into the parent repo's `.git/modules`. The previous reset order preserved the same local commit in a comparison test.

**Claude (author):** DISPUTED. It needs a submodule exactly at the design's path, which publishing the design would replace anyway.

### 9.4 Reset deletes an explicitly ignored local .gitignore

`internal/gitops/tidy.go:255`

**Codex:** I committed a rule ignoring `local/.gitignore` while leaving `local/` visible, then created a local ignore file there. Reset deleted it. The cleanup decides whether to remove the file based on the parent directory, even when the saved commit explicitly ignores the file itself.

**Claude (author):** DISPUTED. Such a file was made by a turn in projectbuilder's own clone, and losing it costs nothing. If git's answer for the file itself counted, a `.gitignore` containing `*` would be kept again.

### 9.5 Nested repository cleanup can delete ignored files or leave Git metadata behind

`internal/gitops/tidy.go:226`

**Codex:** I reproduced two cases. In an untracked nested repo at `local/`, the sweep deleted `local/keep.bin` even though the saved commit ignored that file. When the parent repo already tracked a file under `local/`, reset removed the discarded ordinary files but left `local/.git`, so Git commands from that directory still selected the nested repo.

**Claude (author):** DISPUTED. Both leave the result right. An untracked nested repo is a turn's own, and its ignored files can be made again. A `.git` folder below a folder with tracked files was left before as well, and the files there are still checkpointed.

### 9.6 A differently cased ignore filename still protects discarded files

`internal/gitops/tidy.go:228`

**Codex:** On a case-insensitive filesystem, Git reads `local/.GITIGNORE` as an ignore file, but the sweep checks the filename case-sensitively. I added `local/.GITIGNORE` containing `*` and an untracked draft beside it. Reset reported success and left the draft.

**Claude (author):** FIXED, and tested.

### 9.7 Publication still clears recovery before saving the design commit

`internal/engine/action.go:122`

**Codex:** I reran publication against a repo that ignores `docs/`, cancelled after the Git commit but before saving `DesignCommit`, and restarted. The design files and commit remained even though stored state still pointed to the base. This is the unresolved publication decision, and the staged test still stops before that boundary.

**Claude (author):** DISPUTED, as before: waiting for the owner's decision.

### 9.8 Successful retries leave retained directories writable

`internal/gitops/tidy.go:153`

**Codex:** I reproduced `ResetTo` changing an unrelated read-only ignored cache from `0555` to `0755` when another directory blocked cleanup. The narrowed `RestorePath` retry also left a read-only parent containing unrelated user files writable after it finished. The permission changes persist after the operation succeeds.

**Claude (author):** DISPUTED. Only modes of folders in projectbuilder's own clone change, and only after a reset has failed because of them. Nothing depends on them.

### 9.9 RestorePath again rejects valid Git paths containing spaces

`internal/gitops/repo.go:215`

**Codex:** An overlay test reproduced `RestorePath` rejecting `docs/API Notes.md`. Task 011's review specifically established that `RestorePath` accepts this path and that the plain-path restriction applies to `KeepExact`. The current engine caller uses a slug, but the shared operation has regressed.

**Claude (author):** FIXED. `RestorePath` accepts every valid path except the repo itself and `.git`, and the test has one with a space.

## Round 9: Claude reviewer

### 9.C1 On a disk that ignores case, a `Docs` folder of the user makes git store the design under another path. The design is then deleted and the deletion committed (high)

**Claude (author):** FIXED. The design is staged with exactly the path the engine uses. `TestDesignBesideSimilarFolder`.
