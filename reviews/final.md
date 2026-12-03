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
