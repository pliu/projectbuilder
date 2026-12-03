# Review record: 015-ui-project

## Correctness round 1

**Codex:** Task 015 needs fixes for draft handling, live project state, conflict feedback, and two action-panel requirements.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved UI architecture. `git diff --cached HEAD --check`, `make build`, and `make lint` passed. Ran `make test`, which stopped after sandbox restrictions blocked loopback listeners in the Go server and Git integration tests. All 106 frontend tests passed separately. Reproduced the draft, stale-response, and conflict bugs against the built UI with mocked requests. The simulated browser flow remains unverified because the app could not bind a loopback port and headless Chromium did not launch.

### 1.1 Saving clears edits made while the request is pending

`web/src/project/Overview.tsx:51`

**Codex:** Save notes containing `first`, then change them to `second` while the PATCH is pending. When the response arrives, the field reverts to `first` and reports Saved. The answer form has the same problem because its text boxes and suggested options remain editable while submission is pending, and success clears the latest draft.

**Claude:** FIXED. The fields and the suggested options are disabled while they are being sent, in all three forms of the page.

### 1.2 Reverting one field can silently overwrite another session’s edit

`web/src/project/Overview.tsx:51`

**Codex:** Edit Notes, then restore its original text until Save is disabled. If a subsequent live refresh brings in newer notes from another session, editing and saving only Name still sends the original notes in the PATCH. The reverted field remains in the draft and overwrites the newer server value.

**Claude:** FIXED. A field that is changed back leaves the draft, and is not sent.

### 1.3 A late mutation response can undo a newer live update

`web/src/api/queries.ts:89`

**Codex:** Save notes while planning is active. If a live refetch shows design review before the earlier PATCH response arrives, that response replaces the entire project and brings back the Working panel and Pause button. With no subsequent event, the page can stay stale. The action mutation also replaces the cached project unconditionally.

**Claude:** FIXED. Answers to changes are no longer put in the cache. The project is fetched again instead, and the change counts as under way until then. After creating a project, its answer is shown but fetched again too.

### 1.4 A submitted answer draft can remain in browser storage

`web/src/project/QuestionForm.tsx:20`

**Codex:** Submit round 1 and delay its response until a live refetch displays round 2. The reused form’s draft reference now points at round 2, so the round 1 success callback compares the old storage key against the new draft and leaves the sent answers in storage.

**Claude:** FIXED. A draft is cleared with the key and value from when it was sent.

### 1.5 A failed conflict refresh presents stale status as current

`web/src/pages/ProjectPage.tsx:33`

**Codex:** If Pause returns 409 because the project entered approval and the follow-up GET fails, the banner says the project is now shown as Working and still offers Pause. The banner needs to distinguish a successful refresh from a refresh that failed.

**Claude:** FIXED. If the project can't be loaded again after a failed action, the notice says that it may have changed.

### 1.6 The working panel omits the run log link

`web/src/project/ActionPanel.tsx:51`

**Codex:** While a reviewer is checking a task, the panel shows the agent and elapsed time but gives no way to open the current run’s log. The approved design requires a link, and the existing log endpoint can serve it before the Turns tab is implemented.

**Claude:** FIXED. It links to the log endpoint. The link will lead to the turn's page once task 017 adds it.

### 1.7 The completed panel only counts unresolved defects

`web/src/project/ActionPanel.tsx:129`

**Codex:** For a locally delivered project with two open defects, the panel says `2 open defects` without identifying either one or linking to its details. The approved design calls for showing unresolved issues in the completed panel, where local delivery has no pull request to consult.

**Claude:** FIXED. Each task lists the defects that the last review of each stage found, with their places. That is the definition of `OpenFindings` on the server.

2, 3 and 4 have tests that fail without the fixes.

## Correctness round 2

**Codex:** The staged revision fixes the original reproductions. Three problems remain around failed refreshes, overlapping saves, and answer drafts after reload.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 015 and the approved UI architecture. `git diff --cached HEAD --check`, `make build`, `make lint`, and all 110 frontend tests passed. `make test` ran the Go suites but stopped after sandbox restrictions blocked loopback listeners in the Git and HTTP integration tests. The same restriction blocked the simulated browser flow. Reproduced all three findings against the built UI with mocked requests.

### 2.1 A failed refresh hides the result of a successful write

`web/src/api/queries.ts:77`

**Codex:** If Cancel succeeds and the follow-up GET fails, the page still shows Working and re-enables Pause and Cancel without an error. If saving notes succeeds under the same conditions, the form clears the draft, displays the old notes, and says Saved. Both paths discard the successful response and fail to tell the user that the displayed state is stale.

**Claude:** FIXED. What a change returned is shown again, unless the page already has a project with the same or a later `updated_at`. The project is fetched again in any case. If that fails, the page says that the project may have changed, after a success as well as after a conflict.

### 2.2 Switching tabs permits overlapping notes saves

`web/src/project/Overview.tsx:66`

**Codex:** Start saving `first`, open Design, then return to Overview before the request completes. The remounted form enables editing and lets you save `second` while the first request is still pending. If the server applies the second request first, the earlier save overwrites the newer notes. The pending state needs to survive tab navigation.

**Claude:** FIXED. Whether a save or an action is under way is now read from all mutations of the project, not from the component that started it. A form that was opened again in the meantime also forgets the draft when it has been saved.

### 2.3 Reloading after the server accepts answers can leave the submitted draft behind

`web/src/project/QuestionForm.tsx:20`

**Codex:** Submit a round and reload after the server records the answers but before the response reaches the page. The reloaded project can show design review while the submitted answers remain in browser storage. Cleanup currently depends on receiving the mutation response. Loading a project with an answered round also needs to reconcile that round’s stored draft.

**Claude:** FIXED. Loading a project removes the drafts of its answered rounds. The form for name and notes drops fields that are like on the server, which also replaces the handling of fields that are changed back.

Each has a test.

## Correctness round 3

**Codex:** The original save-overlap and answer-cleanup cases are fixed. Five issues remain in refresh handling, conflict feedback, and draft reconciliation.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 015 and the approved UI architecture. `git diff --cached HEAD --check`, `make build`, `make lint`, and all 114 frontend tests passed. Ran `make test`, which stopped after sandbox restrictions blocked loopback listeners in the Git and HTTP integration tests. The app also could not bind a loopback port for the simulated browser flow. Reproduced all five findings against the built UI with mocked requests.

### 3.1 Timestamp comparison can discard a newer successful save

`web/src/api/queries.ts:44`

**Codex:** The server sends sub-millisecond precision, but `Date.parse` truncates it. If the cached project is stamped `.000100Z` and a successful notes save returns `.000800Z` in the same second, the comparison treats them as equal. If the follow-up GET fails, the form still clears the draft and says Saved while showing the old notes.

**Claude:** FIXED. The times are compared as text, with all their decimals. They are always in UTC.

### 3.2 A conflict can lose its explanation when the project page is reopened

`web/src/api/queries.ts:90`

**Codex:** Click Pause, go to the projects list, and reopen the project before the request finishes. If Pause returns 409 because the planner reached design review, the page refreshes but shows no conflict message. Pending state follows the original mutation across navigation, while its error is only available to the component that started it.

**Claude:** FIXED. Actions and edits share `useChange`, which reads the whole state of the last change from the mutation cache: whether it is under way, its error and its success. Dismissing an error removes it there.

### 3.3 The project list keeps the old name after a successful rename

`web/src/api/queries.ts:113`

**Codex:** Open a project from the list, rename it in Overview, and return to the list. The detail page shows the new name, but the cached list still shows the old one. The PATCH emits no live event, and the save refreshes only the detail query, so a paused or finished project's old name can persist until reload.

**Claude:** FIXED. A change also refetches the project list.

### 3.4 Draft reconciliation can overwrite newer notes stored by another tab

`web/src/project/Overview.tsx:55`

**Codex:** Leave a draft name and notes in tab A, then enter newer draft notes in tab B. If tab A receives a refresh where the server name matches its draft name, it removes that field and writes its older notes back to shared storage. Reloading tab B then restores the older notes and loses its unsent edit.

**Claude:** FIXED. The name and the notes have separate drafts, and a live update no longer writes or removes any.

### 3.5 Live updates can replace unsent notes while the field is focused

`web/src/project/Overview.tsx:56`

**Codex:** Type `Done` into Notes and leave the field focused without saving. If a live refresh reports `Done` from another session, the form clears the local draft. A subsequent refresh with different notes then replaces the text in the still-focused field. Matching server text alone does not establish that the user finished editing.

**Claude:** FIXED. An edit that matches the server is only dropped when the user leaves the field, or when the form opens.

1, 2, 3 and 5 have tests that fail without the fixes. The test for 4 checks that the other tab's draft is kept.

## Correctness round 4

**Codex:** The original five reproductions are fixed. Two cases remain involving reverted edits and live updates across browser tabs.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 015 and the approved UI architecture. `git diff --cached HEAD --check`, `make build`, `make lint`, and all 119 frontend tests passed. Reproduced both findings against the built UI with mocked requests. Sandbox restrictions blocked loopback listeners in the Git and HTTP integration tests during `make test` and prevented the simulated browser flow.

### 4.1 A live update before blur can turn a reverted edit into a stale write

`web/src/project/Overview.tsx:46`

**Codex:** With Notes focused, change `old` to `temporary` and back to `old`. Save becomes disabled. If a live refresh brings in `new notes` before the field loses focus, blur keeps the reverted value because it now differs from the server. Editing and saving only Name then also sends `old`, overwriting `new notes`.

**Claude:** FIXED. The draft of a field remembers what the server had when the edit began. Text that is the same as that is not a change, whatever the server has by now. A test fails without it.

### 4.2 Renaming a project leaves other open tabs stale

`internal/store/sqlite/write.go:153`

**Codex:** Rename a paused project in one browser tab while another tab shows the project list. The saving tab refreshes its own cache, but the PATCH records no event, so the other tab keeps showing the old name until it reloads, reconnects, or receives an unrelated update.

**Claude:** DISPUTED, because it needs a change to the approved design that only the user can approve. Other tabs are told of changes by stored events, and the design has none for edits: `Store.UpdateDetails` records no event, and there is no event type for it. This is the same open decision as in the reviews of 012 and 013 (record edits of the name and notes, with the actor and a live update). I recommend it to the user, and it would fix this without changes to the UI. Until then, another tab has the new name after its next update, reconnect or reload.

## Correctness round 5

**Codex:** The reverted-edit fix passes. Live updates for detail edits across tabs remain an open design decision. No new findings.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 015 and the approved architecture. The diff check, `make build`, `make lint`, and all 120 frontend tests passed. Verified the reverted-edit fix and the stale second tab against the built UI with mocked requests. Sandbox restrictions blocked loopback listeners in the Git and HTTP integration tests during `make test` and prevented the simulated browser flow.

### 5.1 Project detail edits still leave other open tabs stale

`internal/store/sqlite/write.go:153`

**Codex:** Rename a paused project in one tab while another tab shows the project list. The second tab keeps the old name because the edit writes no event to trigger a refresh. The dispute correctly identifies a gap in the approved store contract. Recording an actor-attributed event atomically with the edit, while preserving the workflow version, remains pending the user's design decision.

**Claude:** DISPUTED, as in round 4. This is the same finding, and Codex agrees that it waits for the user's decision about the approved design. The user has been told about it again, with the recommendation to record the edits.

## Cleanup round 1

**Codex:** Found eight behavior-preserving simplifications in the staged changes. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`, the surrounding code, the approved UI design, and tasks 016–018. `git diff --cached HEAD --check` passed. Tests were not run.

### 1.1 Use `findLast` to select the latest review (cleanup)

`web/src/project/OpenDefects.tsx:7`

**Codex:** Replace `filter(...).at(-1)` with `task.iterations.findLast((it) => it.stage === stage && it.reviewer)`. This keeps the same selection rule and avoids building an array of all matching iterations.

**Claude:** FIXED.

### 1.2 Use TanStack Query’s default mutation state selector (cleanup)

`web/src/api/queries.ts:42`

**Codex:** Remove `select: ({ state }) => state` from `useLast`. The installed version of `useMutationState` returns each mutation’s state by default.

**Claude:** FIXED.

### 1.3 Build the project API path in one place (cleanup)

`web/src/api/queries.ts:26`

**Codex:** Define `projectPath(id)` to return `/projects/${encodeURIComponent(id)}`. Use it directly for the project GET and PATCH, and append the existing suffixes for task reads and action POSTs.

**Claude:** FIXED.

### 1.4 Reuse the status already shown in the header (cleanup)

`web/src/pages/ProjectPage.tsx:28`

**Codex:** Compute `const status = projectStatus(p)` once in `Loaded`. Pass it to `StatusLabel` and use `status.text` in the action error notice.

**Claude:** FIXED.

### 1.5 Reuse the draft removal helper (cleanup)

`web/src/draft.ts:45`

**Codex:** After the equality check in `clear`, call `dropDraft(key)`. Keep the event dispatch as-is. This leaves `dropDraft` as the only caller that encodes removal as `write(key, undefined)`.

**Claude:** FIXED.

### 1.6 Use one class for button rows (cleanup)

`web/src/styles.css:402`

**Codex:** Use the existing `.buttons` class for the submit rows in `Overview` and `QuestionForm`, then remove `.submit` from the shared CSS rule. The two selectors currently apply exactly the same styles.

**Claude:** FIXED. `.submit` is gone.

### 1.7 Use one setup helper for project page tests (cleanup)

`web/src/pages/ProjectPage.test.tsx:49`

**Codex:** Switch the three tests that use `show` to `open(change)` and delete `show`. Both install the same project GET, render `/projects/p1`, and wait for the same heading. Also remove `...view` from `open`’s return value because its callers only use `sent`, `change`, and `handlers`.

**Claude:** FIXED. `open` and `click` also moved to the top of the file, before their first use.

### 1.8 Reuse the revision fixture directly (cleanup)

`web/src/project/ActionPanel.test.tsx:67`

**Codex:** Type `revision` as `Revision` in place of `as const`, then use `revisions: [{ ...revision, number: 1 }, revision]`. Both entries can use the empty `documents` and `comments` arrays already in the fixture.

**Claude:** FIXED.

## Cleanup round 2

**Codex:** Approved. All eight cleanup findings are resolved, and the updated diff showed no regressions or new cleanup findings.

**Checks Codex ran:** `make build`, TypeScript checking, and all 120 web tests passed. `make test` encountered sandbox loopback bind errors. All Go packages passed across the retries, with `internal/gitops` verified in two groups. `git diff --cached HEAD --check` passed.

No findings: approved.
