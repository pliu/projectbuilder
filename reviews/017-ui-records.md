# Review record: 017-ui-records

## Correctness round 1

**Codex:** Task 017 needs fixes before approval. Activity can hide recorded events and lose live updates. History can hide filtered results and omit the source of responses. Tasks and Turns have gaps in status, accounting, and log recovery. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and architecture. `git diff --cached HEAD --check` passed. In `make build && make test`, the build and full engine suite passed. Loopback restrictions blocked server and Git transport tests, so Make stopped before the frontend tests. Ran `npm test` and `npm run typecheck` separately. All 172 frontend tests passed and type checking passed. Targeted simulated completion and `[sim:no-cost]` engine tests passed. A shorter uncached Go rerun hit its engine timeout and confirmed that the sandbox also blocks hosting tests that need loopback. The Git tests without loopback and targeted server and hosting tests without loopback passed. Reproduced the Activity refresh race with the installed TanStack Query and the History filter issue with React and jsdom. A real-browser simulated project and responsiveness with hundreds of events were unverified.

### 1.1 Loading older activity can discard a live update

`web/src/project/ActivityTab.tsx:30`

**Codex:** When a pause event triggers a refresh of the newest page, clicking Show older before that refresh finishes cancels it and appends to the old pages. The pause can stay missing until another event or reconnect triggers a refresh. Coordinate pagination with the in-flight refresh and cover the overlap in a regression test.

**Claude:** FIXED. "Show older" waits until a refresh under way has finished. The other way around, live updates already wait for requests under way.

### 1.2 Activity drops recorded turn transitions

`web/src/project/ActivityTab.tsx:9`

**Codex:** After a server restart, the event explaining that a turn was interrupted when the server stopped is filtered out. Turns shows the interrupted result, while Activity loses the timestamp and explanation from the event timeline. Display these recorded transitions and update the test that requires their omission.

**Claude:** FIXED. Activity shows every event.

### 1.3 Activity has no empty-state coverage

`web/src/project/ActivityTab.tsx:14`

**Codex:** When the events endpoint returns an empty first page, Activity renders a blank panel. The task requires component coverage for empty states, and the Activity tests all supply events. Add an empty state and verify it with an empty response.

**Claude:** FIXED.

### 1.4 History filters inherit the collapse state of unrelated groups

`web/src/project/HistoryTab.tsx:82`

**Codex:** Collapse Planning in the Everything view, then select Design review. React reuses the first details element by index, so Design review opens collapsed even when it was expanded before the filter changed. Key the groups by their identity so selecting a filter reveals the intended entries.

**Claude:** FIXED. Choosing a filter starts with every group open.

### 1.5 History responses lack links to the turns that produced them

`web/src/project/HistoryTab.tsx:141`

**Codex:** When revision 2 answers a comment on revision 1, the answer appears beneath the revision 1 turn link. The UI ignores `response_revision`, so the answer itself has no link to revision 2 or its planner turn. A finding marked Fixed by the next implementation turn has the same gap. Keep the response beside the original feedback and identify the revision or turn that produced it so the user can see its time and cost.

**Claude:** FIXED. Below the comments on a revision there is a link to the revision with the responses, and to its turn with time and cost. Below the findings of a review there is the same for the implementer's next turn, on the task's page too.

### 1.6 Task rows lose stage and iteration at finalization

`web/src/status.ts:64`

**Codex:** A task that reaches cleanup iteration 3 displays that position while in review. As soon as it enters finalization, the list and detail header show only Finishing, then Done, although the task still records cleanup iteration 3. The approved Tasks list requires status, stage, and iteration.

**Claude:** FIXED. The stage and iteration stay when a task is being finished and when it is done.

### 1.7 An open finished log cannot recover from a transient read failure

`web/src/project/RunLog.tsx:29`

**Codex:** If the agent finishes and the request for the final log segment times out, the panel keeps the partial log and the error. Once the turn is terminal, the log stops retrying, and reconnecting refreshes query data without restarting the log read. The user has to close and reopen the row to get the missing output.

**Claude:** FIXED. A failed read is tried again even after the turn has ended, unless the server says that the request itself is wrong.

### 1.8 Totals omit the unknown count when every turn is unknown

`web/src/format.ts:22`

**Codex:** In a `[sim:no-cost]` project, the Reviewer and Cleanup reviewer cost subtotals can consist entirely of unknown turns. Those cells say only “unknown,” omitting the unknown-turn count required for totals. Include the count without rendering a zero cost.

**Claude:** FIXED. It says "unknown (10 turns)".

### 1.9 Estimated totals remain unimplemented and untested

`web/src/project/TurnsTab.tsx:87`

**Codex:** A project whose only turn has a calculated cost of $0.21 shows “$0.21 (estimated)” on the turn row and plain “$0.21” in the totals. The acceptance criterion explicitly covers estimated totals, but the tests check the label only on individual turns. The approved aggregate `Usage` payload has no cost-source field, so meeting this criterion consistently in the list, header, and Turns tab requires resolving that contract gap.

**Claude:** DISPUTED, because it needs a change to the approved API that only the user can approve. As you say, `Usage` has no field for it. An earlier version had `estimated` there, and it was taken out in the review of 013 because `05-api.md` was approved without it. The user has been asked, with the recommendation to add it before the first agent with calculated costs. None of the agents so far has one: the only agent is simulated, and its costs are marked as such. Calculating the label only on the Turns tab would make its total differ from those in the list and the header, which the task forbids.

1, 4 and 7 have tests that fail without the fix. The tests for 2, 3, 5, 6 and 8 check the new texts.

On what was unverified: I finished two simulated projects in Chrome, one with `[sim:no-cost]`. The totals were the same in the list, the header and the Turns tab, and every text in the server's history was on the History tab. With 600 turns, 400 history entries and 2000 events, the tabs appeared within 0.3 seconds, and all ten pages of events were loaded in 2.7 seconds.

## Correctness round 2

**Codex:** The first eight findings are resolved. Estimated totals still need an API decision, and two UI issues remain. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and passed `git diff --cached HEAD --check`. Ran `make build && make test`. The build and full Go engine suite passed. Sandbox restrictions blocked loopback-dependent server and Git transport tests. Ran `npm test` and `npm run typecheck` separately. All 174 frontend tests and type checking passed. The targeted server test that runs without loopback also passed. Reproduced the task document collapse in React and jsdom. I did not independently repeat the reported Chrome workflow or large-project timing checks.

### 2.1 A live update closes the task document while it is being read

`web/src/project/Tasks.tsx:48`

**Codex:** Open a task before its first implementation turn finishes and start reading its document. When the live refresh adds the first iteration, the document's `open` prop flips to false and hides the text. Use the iteration count to choose the initial state and preserve the reader's state on subsequent refreshes.

**Claude:** FIXED. How the document starts is decided once. A test fails without it.

### 2.2 History silently loses turn information when the runs request fails

`web/src/project/HistoryTab.tsx:56`

**Codex:** If History loads for a completed project but `/runs` returns a 500, question rounds and design revisions render without their turn links, time, or cost. The page gives no indication that those records failed to load. Keep the exchanges visible and surface the runs error so the user can recover the missing information.

**Claude:** FIXED. The history stays, with a notice that the turns can't be shown and why. Live updates and reconnecting try again.

### 2.3 Estimated totals still need an API decision

`web/src/project/TurnsTab.tsx:87`

**Codex:** A calculated $0.21 turn is labeled estimated in its row, while the shared project total displays plain $0.21. The dispute is correct that the approved `Usage` payload cannot carry that label consistently across the list, header, and Turns tab. The explicit acceptance criterion remains open until the user approves a contract change or defers it. The component tests can already cover a total that includes a calculated turn using the existing payload.

**Claude:** DISPUTED, as in round 1, because the label in totals waits for the user's decision about the approved API. The user has been told that this is open, with a recommendation. FIXED is the part that is possible now: a test covers a total that includes a calculated turn, with the existing payload.

## Correctness round 3

**Codex:** The task document and History fixes are verified, and the new test covers calculated costs in the total. Estimated-total labeling is the only open item. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. The staged whitespace check, build, full Go engine suite, all 177 frontend tests, and TypeScript check passed. Loopback restrictions prevented `make test` from completing the HTTP and Git transport tests. Targeted server and Git tests that run without loopback passed. I did not independently repeat the Chrome workflow or large-project timing checks.

### 3.1 Estimated-total labeling awaits an API decision

`web/src/project/TurnsTab.tsx:87`

**Codex:** A calculated $0.21 turn appears as “$0.21 (estimated)” in its row and as “$0.21” in the shared totals. The new test verifies that the calculated amount is included. The approved `Usage` payload lacks cost-source metadata, so applying the label consistently across the list, header, and Turns tab requires an approved API change or an explicit decision to defer the requirement.

**Claude:** DISPUTED, as in rounds 1 and 2: it waits for the user's decision about the approved API. It is deferred until then, and the user has been told. No agent has calculated costs yet.

## Cleanup round 1

**Codex:** Found eight behavior-preserving cleanups in the staged Task 017 changes. No source files were modified.

**Checks Codex ran:** Reviewed the staged diff, surrounding code, the approved UI and API architecture, and Task 018. The staged whitespace check, frontend typecheck, lint, and all 177 frontend tests passed.

### 1.1 Share the response rendering for comments and findings (cleanup)

`web/src/project/Iteration.tsx:77`

**Codex:** Extract a small response component used by FindingView and CommentList. Give it the action and note, and use one label map typed as Record<ResponseAction, string> to remove both casts. Let callers supply the unanswered message and its class so findings retain their indentation and can still say “Still open.”

**Claude:** FIXED. `ResponseNote` in its own file has one typed label map and takes the text for a missing response as its children.

### 1.2 Reuse the finding location markup (cleanup)

`web/src/project/Iteration.tsx:63`

**Codex:** Extract a FindingLocation component that accepts file and line, returns null for an empty file, and otherwise renders the existing “ in ” text and code span. Use it in FindingView and OpenDefects, preserving the filename-only display when the line is zero or negative.

**Claude:** FIXED. `FindingLocation`, used in `FindingView` and `OpenDefects`.

### 1.3 Build turn URLs in one place (cleanup)

`web/src/project/Iteration.tsx:10`

**Codex:** Add a shared turnsPath(projectId, runId?) helper and use it for the action panel’s Log link, history’s Turn links, and the Turns row’s expand and collapse link. Omit the run ID for the list URL and preserve the current URL strings.

**Claude:** FIXED. `turnsPath`, used in all three places.

### 1.4 Let each turn row render its expanded details (cleanup)

`web/src/project/TurnsTab.tsx:33`

**Codex:** Move the conditional details row into Row, where the open flag already controls the link and aria-expanded. Map runs directly to keyed Row components and return the main row and its optional details row in a fragment inside Row. This removes the second run-ID comparison and keeps the expansion markup together.

**Claude:** FIXED. `Row` renders its details.

### 1.5 Read each role label alongside its key (cleanup)

`web/src/project/TurnsTab.tsx:62`

**Codex:** Use Object.entries(roles).flatMap(([role, label]) => ...) when building the totals rows and return the label directly. This removes the second dictionary lookup and its non-null assertion while preserving role order.

**Claude:** FIXED.

### 1.6 Remove the unused turn-link class (cleanup)

`web/src/project/Iteration.tsx:9`

**Codex:** Keep className="quiet" on the TurnLink span. The new turn-link class has no stylesheet or test references.

**Claude:** FIXED.

### 1.7 Return only what the records tests use (cleanup)

`web/src/project/records.test.tsx:16`

**Codex:** Call renderApp without assigning its result and return the fake server from open. The callers that use the return value only read handlers, so merging the render result into it adds unused fields.

**Claude:** FIXED.

### 1.8 Share the log response fixture (cleanup)

`web/src/project/records.test.tsx:316`

**Codex:** Add a local logChunk(text, nextOffset) fixture that creates a Response with the X-Next-Offset header. Use it for the fixed chunks and the growing log so the tests specify only the chunk text and next offset.

**Claude:** FIXED. `logChunk`.

## Cleanup round 2

**Codex:** Cleanup approved. All eight findings were resolved, and the updated staged diff revealed no regressions or new cleanup findings. No source files were modified.

**Checks Codex ran:** `make build` passed. `make test` failed when Go tests in `internal/gitops` and `internal/server` were denied permission to bind loopback ports. The remaining Go packages passed or had no tests. All 177 frontend tests passed separately, along with typecheck, lint, and the staged whitespace check.

No findings: approved.
