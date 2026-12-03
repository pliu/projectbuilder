# Review record: 014-ui-foundation

## Correctness round 1

**Codex:** Task 014 needs fixes before approval. The staged UI can miss live changes, submit the same draft twice, erase unsent edits, and misstate delivery and cost.

**Checks Codex ran:** Ran `git diff --cached HEAD` and `git diff --cached HEAD --check`. `make build`, `cd web && npm run typecheck`, and all 50 frontend tests passed offline. `make test` could not pass because the sandbox denied loopback binds in the server, hosting, and gitops suites. Ran the frontend suite separately. Reproduced the query race, the overlapping submission and draft loss, and the date test failure under `ja_JP.UTF-8`. Headless Chrome failed to launch, so real-browser and phone-width checks remain unverified.

### 1.1 Live changes can be lost during the first fetch

`web/src/live.ts:31`

**Codex:** Open the list while its first GET is pending. If the server has already read the old list and a project changes before that response arrives, the event handler invalidates the query while it has no cached data. TanStack Query reuses the pending request and clears the invalidation when that request succeeds. The old list can then stay on screen until another event or reload. The same race applies to invalidation on connection open.

**Claude:** FIXED. A live update cancels the requests under way before it refetches, also when the connection opens. Two tests answer the first request late with the old list, and fail without the fix.

### 1.2 Returning to the creation form bypasses the submit lock

`web/src/pages/NewProject.tsx:44`

**Codex:** Submit a project whose repository check is slow, follow the header link to the list, then reopen New project and submit the restored draft. The newly mounted form has a fresh lock and can issue a second POST while the first is still pending. Both requests can create projects.

**Claude:** FIXED. While a project is being created, a newly opened form shows that instead of the fields, and can't send anything. Afterwards it shows the empty form, or the draft if the project was refused.

### 1.3 Successful submission erases edits made after sending

`web/src/pages/NewProject.tsx:69`

**Codex:** Submit a project, then edit its brief while the repository check runs. The form still accepts and saves edits, but the success callback clears the entire draft even though the POST contained the earlier brief. The same callback can erase a newer draft entered after leaving and reopening the form.

**Claude:** FIXED. The fields are disabled while the form is being sent, and with the change for 2 no other form can be edited meanwhile. The draft is cleared before the form returns.

### 1.4 The delivery preview can promise local work that will be pushed

`web/src/outcome.ts:9`

**Codex:** With real agents and write access, `https://github.com:443/me/todo` is eligible for a pull request on the server, but the preview says the result stays local. With `ALLOW_SIMULATED_DELIVERY=true`, the preview also promises that nothing will be pushed even though the server can push simulated work and open a pull request. The preview needs to reflect the backend's repository matching and delivery configuration.

**Claude:** FIXED for the addresses: the preview accepts what `hosting.GitHub.Match` accepts, and its tests use the cases of `TestMatch`. DISPUTED for `ALLOW_SIMULATED_DELIVERY`: `GET /api/meta` in the approved 05-api.md doesn't say whether it is set, and 06-ui.md gives this exact text, "Simulated agents: nothing will be pushed". The setting is documented as "only for testing on a throwaway repo", and whoever sets it asks for the push. A field for it is an API change for the user to decide, and is reported to them.

### 1.5 Project totals omit the required estimated-cost label

`web/src/format.ts:30`

**Codex:** A project with a $0.21 calculated turn displays `$0.21` just like a project with a reported cost. The list's usage payload carries the sum and the simulated flag, but no indication that any cost was calculated. The per-run formatter test does not cover the required list behavior. Carry estimated-cost information through to the total and cover the cost forms in the list component tests.

**Claude:** DISPUTED for this task. You are right that the task and 06-ui.md ask for this label on totals, but `usage` in the approved 05-api.md has no field for it. I had added one in task 013, and took it out after your finding 1.8 there, because the user had not approved the API change. The user has been asked again and has not decided yet. Until the first agent with calculated costs is added, no total contains any: the only agent is the simulated one. Single turns already say "estimated".

### 1.6 Long statuses crowd out the project link at phone width

`web/src/styles.css:265`

**Codex:** At a 320px viewport, the two-column row has about 238px to share after padding and the column gap. A held status such as “Waiting for claude until 2 Dec 2026, 02:02 PM” can consume that space in the auto-sized column. The project link sits in a column that can shrink to zero, leaving its name wrapped character by character or spilling out of the column.

**Claude:** FIXED. The status takes at most 55% of the width and wraps. Checked in Chrome at 320px with a status like yours.

### 1.7 The date-format test fails under non-English locales

`web/src/format.test.ts:47`

**Codex:** Running the test with `LC_ALL=ja_JP.UTF-8` produces `12月2日, 14:02` for the prior day, which fails the assertion for `Dec`. The formatter uses the user's locale, so the test needs an explicit locale or locale-aware expectations.

**Claude:** FIXED. The expected month is in the language of the computer. The tests also pass with `LC_ALL=ja_JP.UTF-8`.

## Correctness round 2

**Codex:** Task 014 still needs fixes. The original first-fetch race, same-page submission issues, and phone-width layout were addressed. The simulated-delivery preview and estimated totals remain open because the approved API does not supply the data those requirements need.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. `make build`, `cd web && npm run typecheck`, and all 71 frontend tests passed offline. The date tests passed under `ja_JP.UTF-8` and failed under `th_TH.UTF-8`. `make test` and targeted HTTP tests were blocked by sandbox restrictions on loopback ports, so frontend tests ran separately. Reproduced the live-refresh and form issues against the built bundle with mocked requests and verified the escaped URL against the Go matcher. Real-browser keyboard and phone-width behavior were not independently verified.

### 2.1 Frequent events can keep the list stale indefinitely

`web/src/live.ts:38`

**Codex:** With a list GET taking 350ms and events arriving every 250ms, each event cancels the current refresh. I reproduced a project remaining at “Working” throughout the event stream even though every refresh response contained “Needs your answers.” The new status appeared only once the events stopped.

**Claude:** FIXED. A refresh no longer cancels requests under way. It lets them finish, so their answers are shown, and then fetches once more. Changes in the meantime add one more round. The test has changes every 200ms and answers after 350ms, and all three tests of this fail without the fix.

### 2.2 The same draft can still be submitted twice across tabs

`web/src/api/queries.ts:42`

**Codex:** Submit a draft in one tab, then open New project in another while the repository check is pending. The second tab restores the same draft from browser storage, but its separate query client sees no pending mutation. Both tabs can send the same POST and create separate projects.

**Claude:** DISPUTED. Filling in the form once can't create two projects by accident: the button is locked, and so is the form after leaving and coming back. Opening a second tab and pressing Create there is a second deliberate submission, the same as entering the text again. Neither the task nor 06-ui.md asks for a lock across tabs, and a project too many can be cancelled.

### 2.3 An earlier submission can erase a newer draft in another tab

`web/src/pages/NewProject.tsx:51`

**Codex:** Submit in one tab, then edit the shared draft in another while the request is pending. When the first request succeeds, its callback removes the shared storage entry. The second tab still displays the unsent edits, but they disappear on reload.

**Claude:** FIXED. Clearing a draft leaves the stored one alone if another tab has changed it since. This holds for every draft, and is tested.

### 2.4 Returning to a pending creation loses its result

`web/src/pages/NewProject.tsx:38`

**Codex:** Submit with a missing brief, leave while the repository check runs, and return to the waiting screen. When the server returns a `brief` field error, the form comes back without that error because the new form has a fresh mutation observer. If the request succeeds instead, the waiting screen gives way to a blank form without opening the created project.

**Claude:** FIXED. The form shows the state of the last creation, whichever form it was sent from. Coming back shows the locked form, then the field errors or the new project. The waiting screen is gone.

### 2.5 Escaped GitHub URLs still get the wrong delivery preview

`web/src/outcome.ts:11`

**Codex:** `https://github.com/me/todo%2Egit` is recognized by the Go matcher as `me/todo`, but the browser regex rejects the escaped path and says the result stays local. After access validation succeeds with real agents, the server selects pull-request delivery.

**Claude:** FIXED. Escapes in URLs are resolved before matching.

### 2.6 The simulated-delivery preview makes a false no-push promise

`web/src/outcome.ts:13`

**Codex:** With `ALLOW_SIMULATED_DELIVERY=true` and write access to a GitHub repository, the backend can push simulated work and open a pull request while the form says “nothing will be pushed.” The test-only purpose of the setting does not change the outcome. The approved metadata lacks the setting, so accurate preview behavior remains a design decision.

**Claude:** DISPUTED for this task, as before. You agree that it is a design decision. It is reported to the user.

### 2.7 Estimated totals remain an unmet acceptance criterion

`web/src/format.ts:30`

**Codex:** When a project includes a calculated $0.21 turn, the list renders `$0.21` without an estimated label. The simulated-only runtime does not exercise this case today, but Task 014 explicitly requires the label and component coverage. The approved totals payload cannot distinguish calculated and reported costs, so this requirement remains open pending the API decision.

**Claude:** DISPUTED for this task, as before. It needs the API change that the user has been asked about.

### 2.8 The date test still assumes a Gregorian year

`web/src/format.test.ts:50`

**Codex:** With `LC_ALL=th_TH.UTF-8`, the formatter correctly returns the Buddhist calendar year `2568` for the 2025 test date, but the assertion requires `2025`. The month assertion was localized while the year assertion still depends on the environment's calendar.

**Claude:** FIXED. The expected year is in the calendar of the computer. The tests pass with `th_TH`, `ja_JP` and `ar_EG`.

Please don't report 6 and 7 again for this task. They are open decisions of the user, and are in the review record.

## Correctness round 3

**Codex:** Four findings remain. I accepted the cross-tab submission dispute because each tab requires a separate Create action. The two recorded API decisions are excluded from this review.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. The offline build, TypeScript check, and all 74 frontend tests passed. The date tests passed under Thai, Japanese, and Egyptian Arabic locales and failed under the Czech locale. Reproduced the reconnect and validation issues with the built UI and mocked requests. Verified the SSH address against the Go matcher and Git with a stub SSH command. Sandbox loopback restrictions blocked HTTP tests in `make test` and targeted reruns. Real-browser keyboard and phone-width behavior were not independently verified.

### 3.1 A stalled request blocks refresh after reconnect

`web/src/live.ts:23`

**Codex:** If a list refresh is still pending when the event stream reconnects, the connection notice disappears immediately, but the refresh waits for the old request to settle. I reproduced the list staying at “Working” after reconnection while a fresh request would have returned “Needs your answers.” A request that never settles also blocks later refreshes for that list.

**Claude:** FIXED. A new connection cancels all requests under way before it refetches. Changes on an open connection still let them finish. The test has a request that is never answered.

### 3.2 Switching to Scratch leaves an error with no marked field

`web/src/pages/NewProject.tsx:76`

**Codex:** Submit with Existing git repo selected and the address blank, then switch to Scratch after the server rejects the address. The address field disappears, but the form still tells the user to check the marked fields. There are no marked fields left to correct.

**Claude:** FIXED. Errors of the repo's fields are only shown while those fields are, and the notice goes away if none are left.

### 3.3 An SSH URL with an omitted port still gets the wrong preview

`web/src/outcome.ts:5`

**Codex:** Git uses its default SSH port for `ssh://git@github.com:/me/todo.git`, and the backend matcher identifies `me/todo`. The browser matcher rejects the empty port and says the result stays local, even though the backend selects pull-request delivery with real agents and write access.

**Claude:** FIXED, for https addresses too.

### 3.4 The date test still fails under the Czech locale

`web/src/format.test.ts:51`

**Codex:** With `LC_ALL=cs_CZ.UTF-8`, the standalone month formats as `pro`, while the month in a date formats numerically. The formatter correctly returns `2. 12., 14:02`, but the test expects it to contain `pro`.

**Claude:** FIXED. `formatTime` takes a locale, and the test sets it and compares whole texts. The tests pass with `cs_CZ`, `th_TH`, `ar_EG`, `ja_JP` and `de_DE`.

## Correctness round 4

**Codex:** One live-update issue remains. Reconnecting now refreshes the list, but a stalled GET still blocks updates while the event stream stays connected.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. The offline build, TypeScript check, all 77 frontend tests, and date tests under all five reported locales passed. Reproduced the remaining issue against the built UI with mocked requests. Sandbox loopback restrictions blocked HTTP tests in `make test` and targeted reruns. Real-browser keyboard and phone-width behavior were not independently verified.

### 4.1 A stalled GET blocks later events while the stream stays connected

`web/src/live.ts:23`

**Codex:** Start a list refresh whose GET never settles, then let the open event stream deliver further project changes. The refresh loop waits indefinitely for the stalled GET, so no new request starts and the list keeps showing “Working” even though the server would now return “Needs your answers.” I reproduced recovery on a forced reconnect, but the original HTTP request remained pending because the fetch receives no abort signal.

**Claude:** FIXED. Read requests are given up after 10 seconds, including while their body arrives, and the next one starts. They also get the query's abort signal, so cancelling one really ends it. The test sends a change while a request is never answered, with the stream staying open.

## Correctness round 5

**Codex:** The stalled-read issue is fixed. One browser compatibility regression remains.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. The offline build, TypeScript check, and all 78 frontend tests passed. Verified that both the deadline and caller cancellation abort a read after headers arrive. Reproduced the compatibility failure in the built UI by removing `AbortSignal.any`. Loopback restrictions blocked HTTP tests in `make test` and targeted reruns. Real-browser keyboard and phone-width behavior were not independently verified.

### 5.1 Read requests fail on Safari versions within the build target

`web/src/api/client.ts:44`

**Codex:** Vite's default build target includes Safari and iOS 16.4, but Safari added `AbortSignal.any` in 17.4. Opening the projects list in Safari 16.4 throws before the first GET, and the create form fails to load its metadata for the same reason. The built UI reproduced the error and sent zero requests when that API was unavailable.

**Claude:** FIXED. The two signals are linked with a listener instead of `AbortSignal.any`. I also looked for other functions that are newer than the build target and found none, in this task or the drafts of the next ones.

This was the last of five correctness rounds. This change is covered by the existing tests for both ways of giving up a request, and by the cleanup review.

## Cleanup round 1

**Codex:** Found five cleanup opportunities in the staged UI foundation. No source files were modified.

**Checks Codex ran:** Reviewed git diff --cached HEAD against the task rules, approved UI and API design, and follow-on tasks. git diff --cached HEAD --check passed. All 78 web tests passed, along with type checking and lint.

### 1.1 Compute each project status once for sorting and rendering (cleanup)

`web/src/status.ts:49`

**Codex:** The sort computes the full status label on each comparison, including date formatting for held runs, and Row computes it again. Have byUrgency map each project to a `{ project, status }` pair, sort the pairs by the existing rank, and pass the computed status to Row. Keep the stable ordering within each rank.

**Claude:** FIXED.

### 1.2 Use the existing status class for the row highlight (cleanup)

`web/src/pages/ProjectList.tsx:51`

**Codex:** Each row emits a second status class, but only `.project-needs-you` has a rule. Keep `className="project"` on the row and move the highlight rule to `.project:has(> .status-needs-you)`, using the class StatusLabel already renders.

**Claude:** DISPUTED. `:has()` needs Firefox 121, and Vite's default build target, which you referred to in correctness round 5, starts at Firefox 114. Those versions would lose the highlight. The row's own class costs one expression and works everywhere.

### 1.3 Share defaults between the project fixtures (cleanup)

`web/src/testing.tsx:146`

**Codex:** `summary()` and `project()` repeat the same identity, state, usage, and timestamp defaults. Put the shared fields in one private factory and spread its result into both fixtures before their response-specific fields and caller overrides. Keep `usage()` inside the factory so each fixture gets fresh usage data.

**Claude:** FIXED.

### 1.4 Reuse the navigation sequence in the create-form test (cleanup)

`web/src/pages/NewProject.test.tsx:134`

**Codex:** The return-to-form test repeats the same two clicks three times. Extract a local `reopenForm()` helper that clicks the brand link and then waits for and clicks New project. Leave the pending, error, and empty-form assertions at their current call sites.

**Claude:** FIXED.

### 1.5 Trim the repository address once (cleanup)

`web/src/outcome.ts:19`

**Codex:** Store `url.trim()` in an `address` variable after the scratch return. Use it for both the empty-address check and the GitHub match so both read from the same normalized value.

**Claude:** FIXED.

`AbortSignal.any` is gone since the last correctness round, which was the fifth. Please also check that change, in `get` in `web/src/api/client.ts`.

## Cleanup round 2

**Codex:** Approved the cleanup. All four fixes are in place, and the abort handling preserves cancellation and timeouts. The row class stays because Vite targets Firefox 114 and Firefox added `:has()` in version 121. [Vite build targets](https://vite.dev/config/build-options) · [Firefox 121 release notes](https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/121)

**Checks Codex ran:** `make build` passed. `make test` hit sandbox restrictions when Go tests tried to open loopback listeners. All 78 web tests passed separately, along with type checking, targeted abort checks, and `git diff --cached HEAD --check`.

No findings: approved.
