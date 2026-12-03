# Final review of the whole repo

Requested by the owner after all tasks were done. Codex and Claude reviewed the code at `11438c8` independently, in three parts each.

## Correctness, first round

### Core, Codex

1. **Design publication can commit files the user never approved** (`internal/workspace/disk.go:125`)

   Medium. Reproduced. Publication scans the revision directory and ignores the database’s approved document list. Add a local `draft.md` before approving and it is committed even though the review UI never listed it. Remove a listed document and the engine publishes an incomplete revision. A Finder `.DS_Store` in the same directory blocks publication entirely.

   Response: FIXED. Only the documents that are recorded for the approved revision are published. Others are left out, and a missing one is named in the error.

2. **Pausing an implementer leaves discarded work in the checkout** (`internal/engine/implementation.go:28`)

   Medium. Reproduced. Pause after an implementer writes a file and the file remains after the worker exits and the server restarts. Pausing after the simulated implementer creates its Git checkpoint but before SQLite saves it also leaves the branch ahead of the stored checkpoint. The paused checkout can therefore contain work the workflow has discarded until the user resumes.

   Response: NOT CHANGED. This is the open decision about unfinished work, which the owner has been asked about for a cancel. After a pause, the repo is reset before the next turn.

3. **A repository’s ignore rules can silently discard all simulated task output** (`internal/engine/implementation.go:42`)

   Medium. Reproduced end to end with a local source repo whose `.gitignore` contains `*.md`. The engine commits the approved design, then skips every simulated task’s Markdown output during checkpointing. All three tasks show as done and the project completes with only the design commit.

   Response: DISPUTED. Only the simulated agent writes these files. What an agent creates and the repo ignores is not part of the result, which is the documented behavior of `Checkpoint`. A real implementer sees the ignore rules, and a real reviewer sees that files are missing.

4. **A temporary database write failure can strand an active project** (`internal/engine/engine.go:244`)

   Medium. Reproduced with injected write failures. When both the result commit and the fallback failure commit exhaust their retries, the worker exits. After the store recovers, the last run shows as failed while the project remains active with no worker and offers no Retry action.

   Response: FIXED. The failure is tried again until it can be saved, without another turn.

5. **An interrupted run can display as running after the project resumes** (`internal/engine/turn.go:268`)

   Medium. Reproduced with injected write failures. Pause a running turn while its final status write fails through all three attempts, then resume after the store recovers. The next turn can finish normally while the old turn still appears as running and its recorded usage is excluded from totals until restart.

   Response: DISPUTED. It needs a database that fails three times in a row for one write and works again. The next start corrects the turn, and nothing is lost.

6. **A base branch named projectbuilder passes validation but prevents setup** (`internal/gitops/repo.go:73`)

   Low. Reproduced with a local repo whose default branch is `projectbuilder`. The probe accepts the branch, and the clone creates it locally. Git then refuses to create `projectbuilder/<slug>-<suffix>` beneath that ref, so setup fails for a valid source and base branch.

   Response: FIXED. Such a base branch is refused in the form, and so is any branch of that name if the result is to be pushed.

### Core, Claude

1. **A linked git hook stops a project for good** (medium-high)

   Response: FIXED. Hooks never run, so they are removed. `TestLinkedHooks`.

2. **A stray file in the design folder makes the approved design unpublishable** (medium-high)

   Response: FIXED, see Codex core 1. `TestOnlyApprovedDocumentsArePublished`.

3. **The user's `insteadOf` settings bypass the checked token** (medium)

   Response: FIXED. With a token, the address is kept. `TestUsersGitConfig`.

4. **After a usage limit, work resumes late if the computer slept** (low-medium)

   Response: FIXED. The hold follows the clock on the wall and is checked every 30 seconds. An actual sleep was not tested.

5. **A repo whose `docs` is a link can never get past approval** (low)

   Response: FIXED. It fails before any agent has worked, with the reason. `TestNoRoomForDesign`.

6. **`clone.defaultRemoteName` and `push.gpgSign` break every git project** (low)

   Response: FIXED. `TestUsersGitConfig`.

### Agents and server, Codex

1. **A delayed duplicate Retry can start another attempt** (`internal/server/api.go:65`)

   Medium. Reproduced through the HTTP API with the real engine and a simulated project. Retry a failed [sim:blocked] project with an empty request, then resend that request after the implementer blocks again. The second request returns 200 and starts another turn. The API promises a 409 for duplicate actions, but Retry identifies the project without identifying the failure the user chose to retry.

   Response: DISPUTED. The UI sends a retry once and disables the button. Naming the failure in the request would change the approved API.

2. **A simulator placeholder can replace a file from the source repository** (`internal/agent/simulated/output.go:198`)

   Medium. Reproduced with a temporary worktree containing an existing simulated/task-1.md. The simulator chose that fixed path and replaced the file with its placeholder. Starting a follow-up project from an earlier result can hit the same collision. The replacement becomes part of the project's work branch and can appear in a pull request when simulated delivery is enabled.

   Response: DISPUTED. The file is a placeholder from the simulated agent, at a path that only an earlier simulated project uses. It is not pushed unless the owner allows that for a throwaway repo.

3. **The simulator can finish tasks whose files never reach Git** (`internal/agent/simulated/output.go:225`)

   Medium. Reproduced with real Git and a repository that already ignores /simulated/. The implementer reported success, but checkpointing returned the base commit because Git ignored the placeholder. The simulated reviewer decides from the prompt header, so the workflow can report finished tasks while the delivered branch contains none of their files.

   Response: DISPUTED, as core 3.

4. **GitHub's SSH-over-443 URL is classified as a local-branch source** (`internal/hosting/github.go:68`)

   Medium. Reproduced in the URL matcher with ssh://git@ssh.github.com:443/owner/repo.git. A user who clones through this GitHub endpoint gets local-branch delivery. The project skips the GitHub dry-run pull request preview or real delivery path that applies to the same repository at its HTTPS URL.

   Response: FIXED, in the server, in the push and in the form's preview.

5. **Delivery preflight accepts tokens that cannot open pull requests** (`internal/control/create.go:99`)

   Medium. Reproduced with mocked GitHub responses for a fine-grained token that can write Contents and read Pull requests. The push preflight succeeds, but GitHub rejects pull request creation. A user can finish the entire workflow and push the branch before discovering that the token also needs Pull requests write permission.

   Response: NOT CHANGED in the code: GitHub doesn't say whether a fine-grained token may open pull requests without trying. The README now names both permissions. After a failure, the token can be given the permission and the delivery retried.

6. **A failed repeat push prevents recovery of an already-open pull request** (`internal/engine/implementation.go:88`)

   Medium. Reproduced with a local Git remote and a fake hosting provider. The first delivery pushed the branch and opened the pull request, then lost the response. With the push endpoint unavailable on retry, delivery stopped before asking the provider for the existing pull request. This also affects a GitHub token that retains pull request read access after losing push access. The provider can recover the URL, but the engine never calls it.

   Response: DISPUTED. The push is an ordinary retryable step. Once the remote can be reached again, Retry finds the open pull request.

7. **An interrupted simulated quota hit can impose a second 30-second hold** (`internal/roles/prompt.go:114`)

   Low. Reproduced by passing a saved interrupted review with an expired quota reset through prompt generation and the simulated agent. If the server stops after saving the first quota reset but before committing the limited status, recovery records the run as interrupted. The prompt only recognizes runs marked limited, so the same [sim:limit] review hits the quota again when the first hold expires.

   Response: DISPUTED. It costs 30 seconds, only with the simulated agent and only if the server stops between two writes.

8. **Pull request text drops unresolved defects that fit within the body limit** (`internal/roles/pullrequest.go:28`)

   Low. Reproduced the issue disputed in review 008 with 2,450 unresolved defects on one task. The generated body listed 2,301. Grouping those same defects under one task number left room for every full title at 49,022 bytes. The workflow requires the pull request to list unresolved defects, and this case fits within the application's existing body limit.

   Response: DISPUTED, as in the review of 008. A pull request with thousands of open defects is not readable either way, and it says how many are left out.

### Agents and server, Claude

1. **Six open tabs block the whole UI** (medium)

   Response: FIXED for tabs: hidden ones close their connection and catch up when they are shown. Six windows that are all visible would still reach the browser's limit.

2. **After sleep, a usage-limit hold lasts too long** (medium)

   Response: FIXED, see core 4.

3. **A renamed GitHub repo passes the creation check, but delivery fails for good** (medium)

   Response: FIXED. Git operations with a token go on at the new address if that is on GitHub too. `TestMovedRepo`, against a local server.

4. **A hidden file in the design folder makes an approved project fail** (medium)

   Response: FIXED, see Codex core 1.

5. **Publishing the design deletes documents already in its folder** (medium)

   Response: FIXED. A project whose design folder already exists in the repo fails before any agent has worked, and the message says to use another name. The slug is fixed at creation in the approved design, so another folder can't be chosen.

6. **Closing the terminal during `make dev` leaves the server and Vite running** (low)

   Response: FIXED.

7. **The form hides why an address was refused** (low)

   Response: FIXED.

8. **An agent's final message is never shown or saved** (low)

   Response: FIXED. It is added to the turn's log.

### UI and docs, Codex

1. **[Medium] Retrying a failed create can produce two projects** (`internal/server/api.go:125`)

   The API persists the project and wakes the engine before reading the project back for the HTTP response. If that read fails, the form reports a server error and allows the user to submit again while the first project already exists. A Go overlay that failed the first snapshot read reproduced an HTTP 500 followed by an HTTP 201 and two stored projects.

   Response: DISPUTED. The local database would have to fail on a read right after the write succeeded. The second project can be cancelled.

2. **[Medium] One failed live refresh can hide a project that needs answers** (`web/src/pages/ProjectList.tsx:12`)

   If the list refresh triggered by `questions_asked` gets a transient HTTP 500, the list keeps showing its cached “Working” status without a warning. The project is waiting for the user, so it may emit no further event to trigger another refresh. Reproduced with a mocked event stream and a list endpoint that recovered immediately after the failed request.

   Response: FIXED. Reads are also tried again after a server error.

3. **[Medium] An answer from another tab deletes a different unsent draft** (`web/src/project/QuestionForm.tsx:20`)

   Type an answer in one tab, then submit a different answer to the same round in another. When the first tab receives the live update, it deletes the stored draft solely because the round has an `answered_at` timestamp. The unsent text disappears and cannot be recovered after reload. Reproduced with a component test that delivered the other tab’s answer through the live-update path.

   Response: DISPUTED. The round has been answered, so the draft can't be sent any more. This is the documented behavior of drafts.

4. **[Medium] Approving in a stale tab can discard comments without confirmation** (`web/src/project/Decision.tsx:36`)

   Open the same review in two tabs, draft a comment in one, then click Approve in the other. The approving tab checks only the draft it loaded earlier, so it submits without the required discard confirmation. The approval update causes the drafting tab to remove its unsent comment. Reproduced with two app instances sharing browser storage.

   Response: FIXED. Approve reads the stored comments when it is clicked, and asks about them.

5. **[Medium] Reopening an edited design can still show the old text for approval** (`web/src/api/queries.ts:51`)

   Read a design, edit its Markdown file in the project folder, then leave and reopen Design. The tab serves the cached text for that revision while approval publishes the files currently on disk. A component test reproduced the stale text and the enabled Approve button. The backend publication path confirms that it copies the current files.

   Response: FIXED. A document is read again whenever it is opened, and the old text isn't shown meanwhile.

6. **[Low] A review opened through History can stay pinned to a superseded revision** (`web/src/project/DesignTab.tsx:41`)

   Follow History’s link to the current revision and start a draft. If another tab requests changes and the planner publishes the next revision, the header announces the new revision while the document stays on the old one. The replacement notice and review controls disappear until the reader manually switches revisions. Reproduced with a live revision update.

   Response: FIXED. Links to the latest revision don't pin it, and an older one says that another is waiting.

7. **[Low] Task-filtered History omits why the task stopped and how it resumed** (`web/src/project/HistoryTab.tsx:61`)

   Use `[sim:blocked]`, retry task 1 with guidance, then filter History to task 1. Its implementation turns appear, but the failure and guidance disappear because the task filter matches only iteration entries. Reproduced with the corresponding History response in a component test.

   Response: NOT CHANGED. The API's history doesn't say which task such an entry belongs to. That is a change of the approved API for the owner. The entries are there under Everything and Retries.

8. **[Low] The documented Node.js range includes versions the test dependencies reject** (`README.md:9`)

   The README says Node.js 24 or later. The locked jsdom version requires at least 24.15.0 on the Node 24 line and excludes Node 25. A contributor using either Node 24.0.0 or Node 25.0.0 with strict engine checking cannot install the dependencies for the documented Make commands. Reproduced both rejections with npm’s engine checker against the lockfile.

   Response: FIXED in the README.

9. **[Low] The walkthrough promises controls in states where they are unavailable** (`README.md:23`)

   The README says users can pause, resume, or cancel at any time. At design review there is no Pause action, Resume is available only while paused, and completed projects cannot be cancelled. The architecture overview also says users can pause at any time. Verified against the backend’s action matrix test and the UI’s use of `allowed_actions`.

   Response: FIXED in the README. The sentence in docs/architecture/README.md needs the owner's approval.

### UI and docs, Claude

1. **Six open tabs block the whole app** (medium-high)

   Response: FIXED, see server 1.

2. **A design opened from History stays on the old revision** (medium)

   Response: FIXED, see Codex web 6.

3. **Long words in questions make the page scroll sideways on narrow windows** (low)

   Response: FIXED.

4. **A cancelled project still says that its design is waiting for review** (low)

   Response: FIXED.

## Correctness, check of the fixes

OpenAI's filter stopped Codex before it reported ("flagged for possible cybersecurity risk"), and it was not retried. The points marked Codex come from the tests in its log. It gave no verdict on the disputed findings, and did not see the fixes below. Claude accepted the disputes.

| Found by | Comment | Response |
|---|---|---|
| Claude, Codex | Typing in one tab replaces the text in another, also in a second New project form | FIXED. Tabs don't follow each other's drafts any more. |
| Codex | Approve can miss a comment that another tab has just saved | FIXED. It reads the stored comments on the click. |
| Codex | A design can be approved while a reopened document still shows its old text | FIXED. |
| Claude, Codex | An approved document whose name starts with a dot can't be published | FIXED. |
| Claude, Codex | An unapproved document that is a link or too large blocks publishing | FIXED. It is left out. |
| Claude | If `docs` is a submodule, the project fails only after approval | FIXED. `TestSubmoduleInPlaceOfDesign`. |
| Codex | Removing hooks deletes a branch `topic/hooks` if there is a `topic/HEAD` | FIXED. `TestBranchesNamedLikeGitFiles`. |
| Codex | An `insteadOf` setting for exactly the repo's address still applies | FIXED. `TestUsersGitConfig`. |
| Claude | `GitHub.com` and `:443` in an address miss the new protections | FIXED. `TestUsesToken`. |
| Claude | `TestMovedRepo` has a data race | FIXED. |

A last check by Claude:

| Comment | Response |
|---|---|
| An approved document that was renamed only in upper or lower case is silently left out | FIXED. `TestRenamedDocumentIsNotLeftOut`. |
| The config of a repo that an agent hides below `.git/refs` is no longer cleaned | FIXED. A folder counts as a repo if it has all that git requires. |
| The config of a submodule whose data is in the working copy is not cleaned, so a program named there can run during `Checkpoint`. It gets no token. This was so before | NOT CHANGED. For the owner to decide before real agents are connected. |

The fixes of this last check were tested by the author and not reviewed again before the cleanup review.

## Cleanup

Codex and fresh Claude reviewers reviewed the code at `0e578e2` independently, in the same three parts.

### Core, Codex

1. **Share the directory replacement and rollback sequence** (`internal/gitops/repo.go`)

   Git setup and workspace document imports both move the old directory aside, install the staged directory, then restore the backup if installation fails. Extract that sequence into one internal helper that accepts a rename function and returns the installation error plus whether the backup must be kept. Call it with os.Rename from Git setup and the project root's Rename from workspace. Keep staging creation, link checks, cleanup, and the existing recovery messages at the call sites.

   Response: DECLINED. The sequence is about ten lines in each place, with different recovery messages and path types (absolute paths and `os.Root`). Sharing it would tie two separate packages together. The Claude reviewer came to the same conclusion.

2. **Share the byte-exact design restore** (`internal/engine/implementation.go`)

   Repo reset and implementer checkpointing both call KeepExact immediately before RestorePath for the design directory. Extract those two calls into a private engine helper that takes the repo, design path, and source commit. Pass the reset target from reset.go and the approved design commit from implement. Keep the existing whole-operation boundaries and the order of RestorePath and ResetTo.

   Response: DONE, as `restoreDesign`.

3. **Make the run-ending helper specific to interruption** (`internal/engine/turn.go`)

   Both callers of action.endRun pass RunInterrupted and an empty message. Rename it to interruptRun(ctx), set those values inside it, and update the two calls in engine.go. This removes two parameters and leaves the existing accounting and event write in one place.

   Response: DONE, as `interrupted`.

4. **Describe reset-to as a pending-reset marker** (`docs/architecture/02-data-model.md`)

   The folder diagram and ResetFile comment describe the marker as the source of the target commit. Update both to say that the marker records a pending reset and that recovery selects the commit from the stored snapshot. In 03-backend.md, have the Wait branch in the worker sketch attempt any pending reset before exiting. Remove the package comment's claim that restart needs no special handling and the implementation.go claim that every action there starts with a reset.

   Response: DONE in the code comments. The wording in 02-data-model.md and 03-backend.md needs the owner's approval.

5. **Describe the simulator constant without a delivery rule** (`internal/project/project.go`)

   Replace the comment with “SimulatedAgent is the registered name of the built-in simulator.” Draft.Delivery already defines the policy, including the DeliverSimulated override.

   Response: DONE.

6. **Correct the SQLite helper comments** (`internal/store/sqlite/sqlite.go`)

   Describe querier as the methods shared by *sql.DB and *sql.Tx. Describe execOne as executing a single-row write and returning store.ErrNotFound when zero rows are affected. Its callers include upserts, and its implementation checks only for a zero row count.

   Response: DONE.

### Core, Claude

1. **`finishReset` opens the project folder only to see whether a note exists**

   Response: DONE.

2. **The code that creates, writes and closes a new file is in three packages**

   Response: DONE, as `safefile.Create`.

3. **Removing a submodule's hooks before `inspect` is not needed any more**

   Response: DONE.

4. **`call` measures a duration that its caller can measure**

   Response: DONE.

5. **`endRun` has two parameters that never vary**

   Response: DONE.

6. **Three small rewrites in project, gitops and sqlite**

   Response: DONE.

7. **`TestIgnoredDesign` builds by hand what test helpers provide**

   Response: DONE.

8. **Five comments are wrong or out of date**

   Response: DONE.

9. **Publishing selects the documents twice, because `PublishDesign` doesn't take a list**

   Response: NOT CHANGED. It changes an approved interface, so the owner decides. Recommended.

### Agents and server, Codex

1. **Read the live-event cursor directly from the event table** (`internal/control/query.go`)

   Each stream connection currently loads the project list, including task and run summaries, then queries the newest event for each project to compute one ID. Add a SQLite reader using `SELECT COALESCE(MAX(id), 0) FROM events` and wire it through a `ReadLastEventID` function in `control.Deps`. Keep `Service.LastEventID` as a forwarder so the documented `store.Store` interface and the stream’s reconnect rules stay intact.

   Response: DECLINED. It would add a second way to the database next to the documented `Store`. The query runs once for each connection, over a local list of projects.

2. **Reuse the domain’s role-to-agent lookup at creation** (`internal/control/create.go`)

   The availability check builds a map that repeats both the role names and the mapping from each role to an `Agents` field. Iterate over `project.RolePlanner`, `project.RoleImplementer`, and `project.RoleReviewer` and get each selection with `n.Agents.For(role)`. Use `string(role)` in the existing error field keys.

   Response: DONE.

3. **Share one-line Markdown shortening** (`internal/agent/simulated/output.go`)

   Move the simulator’s `shorten` helper into `markdown` as `ShortenLine` and use it from the simulator and the two pull-request call sites that independently compose `OneLine` and `Shorten`. Keep each caller’s existing length limit and apply escaping separately where it already happens.

   Response: DECLINED. The helper only combines two existing calls.

4. **Use one run-kind value throughout prompt generation** (`internal/roles/prompt.go`)

   Compute `kind := in.Action.RunKind()` once. Use it to select the prompt data, fill the header, and match earlier runs. Keep the separate cleanup template name and use the original action kind in the unsupported-action error. This removes the second run-kind lookup and the parallel dispatch on action kinds.

   Response: DONE in part: the run kind is looked up once. A switch on the run kinds would be no shorter.

5. **Remove the text-response helper’s unconditional error result** (`internal/server/api.go`)

   `respondText` always returns nil after writing, so its signature implies an error path that callers can never take. Make it return nothing, then call it and return nil explicitly in `design` and `runLog`. Keep the same content type and handling of write failures.

   Response: DONE.

6. **Describe where the local actor comes from** (`docs/architecture/03-backend.md`)

   The HTTP server supplies no actor today. Replace the current description with one that says `control` reads an actor from the context and defaults to `local`, and that the server will populate the context when login is added.

   Response: NOT CHANGED. It needs the owner's approval.

7. **Remove the stale explanation for strict port parsing** (`internal/config/config.go`)

   The Vite proxy now converts `PORT` to a number before constructing its target, as recorded in the HTTP API review. Keep the plain-digit validation and replace the comment with `port accepts decimal digits in the range 1 to 65535.`

   Response: DONE.

8. **Correct the prompt template’s opening comment** (`internal/roles/templates/prompts.md`)

   The shared output template is named `result`, and every prompt includes role-specific instructions after it. Replace the comment with `Every prompt starts with header and uses result to name the output folder.`

   Response: DONE.

### Agents and server, Claude

1. **Each config reader handles its own default**

   Response: DONE.

2. **"Convert it unless it is nil" is written three ways**

   Response: DONE, as `maybe`.

3. **A method builds a list for one error message**

   Response: DONE.

4. **The planner's prompt filters out unanswered rounds, which can't occur**

   Response: DONE.

5. **Two flags and a loop instead of `slices.ContainsFunc`**

   Response: DONE.

6. **A negative log offset is rejected twice**

   Response: DONE at first, and undone after the check below.

7. **`github.Ptr(false)` instead of `new(false)`**

   Response: DONE.

8. **A guard in `dev.mjs` that `stop` already provides**

   Response: DONE.

### UI and docs, Codex

1. **Keep the latest-revision link rule in one place** (`web/src/project/DesignTab.tsx`)

   Design computes an `explicit` revision and passes it through `Summary` and `DocumentView`. History independently makes the same decision in its `path` wrapper. Let `designPath` take the project, document path, and requested revision number. Have it omit the `revision` query parameter when the number matches the latest revision. Remove the `explicit` props and the History wrapper. Older links stay pinned, including links to removed documents.

   Response: DONE.

2. **Remove classes that no stylesheet uses** (`web/src/components/PhaseBar.tsx`)

   In `PhaseBar`, use `done` and `active` booleans and style the current phase through the existing `[aria-current="step"]` attribute. This removes the `phase-done`, `phase-next`, and duplicate `phase-current` classes. In `ProjectList`, emit `project-needs-you` only for rows that need attention. The other row variants have no consumers. This keeps the highlight without relying on `:has()`.

   Response: DONE for the phase bar. In the project list, adding the class only to some rows would make the code longer.

3. **Remove the unused public directory placeholder** (`web/public/.gitkeep`)

   Delete `web/public/.gitkeep`. It is the directory's only file, and Vite copies it into the production output. Keep `web/dist/.gitkeep`, which lets Go embed the directory before the UI has been built.

   Response: DECLINED. A build empties `web/dist`, including the tracked `web/dist/.gitkeep` that Go needs for embedding. This file puts it back.

4. **Drop the inert scroll option from turn links** (`web/src/project/TurnsTab.tsx`)

   Remove `preventScrollReset` from the turn row's link. The installed React Router uses it with data or framework routing and scroll restoration. This app uses `BrowserRouter` and has no router scroll restoration.

   Response: DONE.

5. **Use the shared timer teardown in the records tests** (`web/src/project/records.test.tsx`)

   Delete the suite-local `afterEach(() => vi.useRealTimers())` and its import. The configured `src/test-setup.ts` already restores real timers after every test.

   Response: DONE.

6. **Keep the field control type private** (`web/src/components/Field.tsx`)

   Remove `export` from `ControlProps`. Only `Field` uses the type by name, and callers infer it from the render callback.

   Response: DONE.

7. **Replace the unused lint directive with the reason for the effect** (`web/src/project/Overview.tsx`)

   Replace the `eslint-disable-line react-hooks/exhaustive-deps` directive with `Clear a stale draft when the form opens.` The configured lint command does not enable that rule. Keep the empty dependency list so a live update cannot clear a draft while its field is being edited.

   Response: DONE.

8. **Correct the query-key comment** (`web/src/api/queries.ts`)

   Replace the claim that everything about a project uses its key with `Live updates invalidate the project key and its child queries.` Design documents deliberately use their own key and are read again when opened.

   Response: DONE.

9. **Remove the misleading stop comment** (`web/e2e/app.ts`)

   Delete the comment that describes `stop()` as a SIGKILL. Normal teardown defaults to SIGTERM, and the crash scenario already passes `SIGKILL` explicitly.

   Response: DONE.

10. **Describe the project response as a snapshot** (`docs/architecture/05-api.md`)

   Change the `GET /api/projects/{id}` description from “Everything the project page needs except document text” to “Project snapshot with allowed actions and usage totals.” The routes below already document the separate task details, history, turns, and activity reads.

   Response: NOT CHANGED. It needs the owner's approval.

11. **Name both editable fields in the Overview description** (`docs/architecture/06-ui.md`)

   Change “brief, editable notes, source, folder and agents” to “brief, editable name and notes, source, folder and agents.” The Overview has one form for both fields.

   Response: NOT CHANGED. It needs the owner's approval.

### UI and docs, Claude

1. **Test helpers were written again in each UI task**

   Response: DONE, in `testing.tsx`.

2. **Six query hooks repeat the same call**

   Response: DONE, as `useRead`.

3. **`phaseName` handles phases that never reach it**

   Response: DONE.

4. **`useMemo` in the history has no benefit**

   Response: DONE.

5. **A style rule and a test teardown that shared code covers**

   Response: DONE.

6. **Seven one-line trims**

   Response: DONE.

7. **06-ui.md doesn't list `web/src/project/`**

   Response: NOT CHANGED. It needs the owner's approval.

## Cleanup, check of the changes

Claude approved the change without findings. Codex had ten:

1. **A reset preserves hooks from an absorbed local submodule** (`internal/gitops/tidy.go`)

   `inspect` returns the hooks path in its removal list, and this caller discards that list. The first reset now moves the hooks into the parent's `.git/modules` directory. A temporary test confirmed that an inert file in the hooks directory survives the first reset. HEAD removes it.

   Response: DISPUTED. The next git operation removes them, and hooks never run: `core.hooksPath` is `/dev/null`.

2. **Reset recovery silently accepts a linked project directory** (`internal/engine/reset.go`)

   `os.Lstat(note)` follows symlinks in the parent path. If the project directory is a symlink and its target has no reset marker, recovery now returns success. HEAD rejected the linked project directory and surfaced the error through `tryReset`.

   Response: DISPUTED. Without a note there is nothing to reset. If there is one, the linked folder is still refused before anything is written.

3. **The control service accepts a negative offset when a run has no log** (`internal/control/query.go`)

   `Service.Log` now returns an empty successful result for a queued run with offset `-1`. With an existing log, it returns a seek error instead of `project.InvalidError`. The HTTP handler still validates the offset, but direct control callers lost the original validation.

   Response: FIXED. The check in `control` is back.

4. **A lock removal failure now leaves unfinished Git state behind** (`internal/gitops/tidy.go`)

   Appending `unfinished` to the paths from `inspect` reverses the cleanup order. A readable but unwritable refs directory containing a stale lock now causes `open` to return while `MERGE_HEAD` remains. The same test against HEAD removes `MERGE_HEAD` before returning the lock removal error.

   Response: DISPUTED. In both versions the operation fails and nothing is done with the repo. The next one cleans up everything again.

5. **Run-kind dispatch can still reject non-agent actions** (`internal/roles/prompt.go`)

   `Action.RunKind()` returns an empty value for non-agent actions. A switch on the run kind can reach the same default branch and report `in.Action.Kind`, so the stated reason for retaining action-kind dispatch does not hold.

   Response: The reason was wrong and has been corrected above. The switch stays, because one on the run kinds would be no shorter.

6. **The phase bar still uses the three-way state marked as removed** (`web/src/components/PhaseBar.tsx`)

   The phase classes are gone, but the phase bar still computes `done`, `current`, or `next` as strings and compares them throughout the render. The requested `done` and `active` booleans were part of the phase-bar suggestion marked done.

   Response: FIXED.

7. **The implementation comment still overstates when a reset happens** (`internal/engine/implementation.go`)

   `deliver` calls `gitops.Push` without resetting to a saved commit. `Push` opens and cleans up the local Git repository before pushing, so delivery changes the repo even though the new comment says every repo-changing step resets first.

   Response: FIXED.

8. **The query-key comment overstates what live updates refetch** (`web/src/api/queries.ts`)

   Live updates invalidate all matching project queries. TanStack Query immediately refetches active matches by default. Cached queries for unmounted tabs are marked stale, so the new comment's claim that everything matching the key is refetched is inaccurate.

   Response: FIXED.

9. **The safefile package comment overstates the new creation helper's link checks** (`internal/safefile/safefile.go`)

   The package comment now applies its link-refusal claim to creation. `Create` refuses an existing destination, but `os.Root.OpenFile` can follow a parent symlink that resolves inside the root.

   Response: FIXED.

10. **The execOne comment still misstates when ErrNotFound is returned** (`internal/store/sqlite/sqlite.go`)

   `execOne` returns `store.ErrNotFound` when the statement affects zero rows. For example, an upsert in `table.save` can return that error because its ownership condition skips an existing row. The comment should describe the affected-row check.

   Response: FIXED.

These last fixes restore a check, correct comments and simplify the phase bar. The author tested them, and they were not reviewed again.
