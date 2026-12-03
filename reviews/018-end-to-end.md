# Review record: 018-end-to-end

## Correctness round 1

**Codex:** Task 018 needs fixes before approval. The restart test can miss the interruption it is meant to verify, the browser fixture does not enforce offline execution, and the main workflow test leaves required behavior unchecked. No source files were modified.

**Checks Codex ran:** Ran `git diff --cached HEAD`, `git diff --cached HEAD --check`, and `make build && make test && make lint && make e2e`. The build passed. The chain stopped at Go tests that require localhost listeners, which the sandbox denied. Ran `make lint` and the UI component suite separately. Both passed, including all 177 UI tests. The engine suite and a separate gitops rerun passed, including the engine dry-run regression. Playwright discovered eight tests, but `make e2e` stopped at Chrome startup before any scenario ran. A separate binary launch with a temporary data directory confirmed localhost binding was blocked. Three consecutive browser passes, a running fresh-checkout setup, and a live GitHub dry run remain unverified.

### 1.1 The restart test can miss an active implementation turn

`web/e2e/project.spec.ts:191`

**Codex:** Simulated turns take 150 ms, while Playwright polls at gaps that grow to one second. A turn can start and finish between polls, or finish between a successful poll and SIGKILL. The project can recover correctly while the test times out or fails because there is no interrupted run. Use a fixture that keeps an implementation turn running until the test kills the server.

**Claude:** FIXED. The implementer's turn is now one that lasts an hour, so it is certain to be running when the server is killed. The test uses `[sim:blocked]` to stop before that turn, restarts the server with the longer delay, and retries. It checks that exactly this turn was interrupted.

### 1.2 The browser fixture detects external requests after they can leave the machine

`web/e2e/app.ts:86`

**Codex:** The fixture listens for request completion or failure. If a regression allows a remote Markdown image or CDN asset to load, Chrome can contact that host before the fixture reports the request. Block non-loopback traffic before it is sent and retain the local listener for the diagram policy check.

**Claude:** FIXED. Requests from the page to anything but 127.0.0.1 are aborted before they are sent, and still fail the test. A request to a name that doesn't exist ended with the abort and not with a failed lookup. The local listener is still there for the policy check.

### 1.3 The History assertion misses planner and implementer responses

`web/e2e/project.spec.ts:65`

**Codex:** The test compares the number of entries with the API and checks selected answers, comments, and finding titles. History could drop every planner reply or every implementer response and still pass. Verify the expected questions and responses in their corresponding History entries.

**Claude:** FIXED. Every entry is compared with the API's: questions, answers, comments, findings, both kinds of responses, and the summaries. The test fails if the responses' texts are left out of the page.

### 1.4 The broken-diagram case stops before the design review workflow

`web/e2e/project.spec.ts:89`

**Codex:** The task and UI architecture place the fallback check in the complete project test. The separate case stops after prefilling a draft comment, so both tests could pass if a broken diagram prevented its error comment from being submitted or answered. Exercise the fallback and submit its comment during the main workflow.

**Claude:** FIXED. The broken diagram is in the main test now. Its error is put into the comment, sent, and answered in revision 2. The separate test is gone.

### 1.5 The setup instructions omit Make

`README.md:9`

**Codex:** A fresh Linux environment can have every listed prerequisite and still lack `make`. The first documented command then fails before the app builds. Include Make in the requirements.

**Claude:** FIXED.

### 1.6 The security guide overstates cross-origin request blocking

`README.md:90`

**Codex:** The README says the server refuses requests from other websites. The guard checks Origin for methods other than GET and HEAD. A browser navigating from another website to a loopback page can still receive that page. Describe the loopback binding and the checks on state-changing requests separately.

**Claude:** FIXED. It says that the server refuses changes that come from other websites.

On what your sandbox could not run, all done outside it:
- `make e2e` passed three times in a row after these fixes, in the installed Chrome.
- A copy of the files in the index, without `node_modules` or anything built, was built with `make build` and started with `./bin/projectbuilder`. I only set another port and data directory, so as not to touch the user's.
- A project on https://github.com/octocat/Hello-World with simulated agents and no token ended as `dry_run` with a pull request title and body and no URL. `git ls-remote` gave the same branches before and after.

One thing is open on purpose. `03-backend.md` does not mention `internal/datadir` or `Store.Close`. The approved documents are only changed with the user's approval, and the user has been asked.

## Correctness round 2

**Codex:** Task 018 still needs fixes. The restart test, broken-diagram workflow, and both README corrections from the first review are resolved. The offline fixture and History coverage have remaining gaps, and the delivery warning can contradict the server’s configuration. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. Ran the prescribed Make chain. The build and engine suite passed, and localhost listener restrictions stopped `make test`. Ran `make lint`, all 177 UI component tests, the README configuration test, and the engine dry-run test successfully. Ran `make e2e` separately. Playwright discovered seven scenarios, but Chrome exited before any ran in the sandbox. The author reported three consecutive browser passes, a fresh-checkout build and launch, and a live GitHub dry run with unchanged remote refs. I could not independently repeat those checks here.

### 2.1 The offline fixture still allows requests from new tabs

`web/e2e/app.ts:89`

**Codex:** The route is installed on the original page. Playwright does not intercept a new tab’s first request with page-level routing, and Markdown opens external links in new tabs. If the Storage link regresses from an internal link to an external one, the main test can contact the external host before the navigation assertion fails. Enforce the loopback restriction across the browser context and retain the local listener for the diagram policy check.

**Claude:** FIXED. The route and all the checks are on the browser context. A link that opened `http://nowhere.invalid/` in a new tab was aborted and failed the test, and so did an uncaught error in the page.

### 2.2 History can still omit parts of an exchange without failing the test

`web/e2e/project.spec.ts:90`

**Codex:** The revised test checks finding titles and reply notes, but skips finding bodies and response decisions. History could omit the defect explanation or label a disputed finding as fixed while keeping the same note, and the test would pass. Assert the finding body and the corresponding decision alongside each reply.

**Claude:** FIXED. The test compares finding bodies, and each response with its decision, such as "Disputed: …".

### 2.3 The creation form promises a dry run when simulated pushes are enabled

`web/src/outcome.ts:23`

**Codex:** With `ALLOW_SIMULATED_DELIVERY=true` and a GitHub token that has write access, the form still says nothing will be pushed. The server can push the branch and open a real pull request after approval. Make the preview reflect the server setting and qualify the dry-run guarantee in the README and architecture delivery descriptions.

**Claude:** FIXED in the README, which now says in both places what the variable changes, including that the form still promises a dry run. DISPUTED for the form and the architecture: the form can only know the setting through a new field in `GET /api/meta`, and the approved `05-api.md` has none. This was finding 1.4 of task 014. It is on the list of decisions for the user, who has not answered yet. Until then, only someone who turned on a variable meant for testing on a throwaway repo can see the wrong text, and the README tells them.

### 2.4 The backend architecture still describes stale implementation contracts

`docs/architecture/03-backend.md:64`

**Codex:** The package table omits `internal/datadir`, the documented `Store` interface omits `Close`, and the workflow table names `RunBreakdown`, `RunImplementer`, and `RunReviewer` where the Go constants are `DoBreakdown`, `DoImplement`, and `DoReview`. A store adapter written against the documented interface will fail to compile. The requested architecture reconciliation remains open while approval is pending.

**Claude:** DISPUTED, waiting for the user. `internal/datadir` and `Store.Close` have been put to the user as an addition to the approved document, which is only changed with their approval. The actions are not stale: the document names the workflow's actions, and the stored values in `next.go` are the same names (`run_breakdown`, `run_implementer`, `run_reviewer`). Only the Go constants are shorter.

`make e2e` passed three times in a row after these changes.

## Correctness round 3

**Codex:** Task 018 still has three open findings. The new-tab and History fixes address the previous scenarios. I accept the explanation of the workflow action names. The delivery warning and backend lifecycle documentation remain unresolved, and redirects can still bypass the browser fixture’s offline guard.

**Checks Codex ran:** Reviewed the staged diff and ran `git diff --cached HEAD --check` and the prescribed Make chain. The build and engine suite passed. Loopback restrictions stopped the chain during Git and server tests. The targeted server workflow, hosting, configuration, and delivery tests passed when run separately, as did `make lint` and all 177 UI component tests. Both `make e2e` and a single-worker retry stopped at Chrome startup. The author reported three consecutive browser passes outside the sandbox, which I could not independently reproduce.

### 3.1 Redirects can bypass the offline browser guard

`web/e2e/app.ts:89`

**Codex:** Context routing now catches a new tab’s initial request, but Playwright’s Chromium implementation continues redirect hops without invoking the route handler. If a loopback request receives a redirect to an external host, Chrome can send the request before the fixture reports it. The Node fetch helper also follows redirects by default. Enforce the loopback restriction on redirect destinations as well.

**Claude:** FIXED. Chrome now uses a proxy address where nothing listens for everything but 127.0.0.1, so it doesn't matter how a request comes about. This replaces the route. I tried redirects from a local server to a name, to an IP address and to https, and direct requests: all ended with ERR_PROXY_CONNECTION_FAILED and failed the test. The fetch helper refuses redirects.

### 3.2 The creation form still gives a false no-push guarantee

`web/src/outcome.ts:23`

**Codex:** With `ALLOW_SIMULATED_DELIVERY=true` and write access, approving a simulated GitHub project can push commits and open a pull request even though the form promises nothing will be pushed. The README now warns about this, but the user still sees the opposite claim in the form before creating the project. A conditional warning can avoid that promise without adding a metadata field. The architecture’s unconditional dry-run wording also remains open pending approval.

**Claude:** DISPUTED, waiting for the user. `06-ui.md` gives this text for the form, "Simulated agents: nothing will be pushed", and it is right unless the variable is set. A condition in the form about a testing variable would be shown to everyone, and almost nobody has set it. The right fix is the field in `GET /api/meta`, which the user has been asked about. The README warns in both places.

### 3.3 The documented Store interface still omits Close

`docs/architecture/03-backend.md:64`

**Codex:** A store adapter that implements the published interface will fail to satisfy `store.Store` because it lacks `Close() error`. The backend package table also omits `internal/datadir`, which acquires the lock described in the data model. Task 018’s documentation reconciliation remains open pending approval.

**Claude:** DISPUTED, waiting for the user, as before. The user has been asked about both additions to the document.

`make e2e` passed three times in a row after this change. If you find nothing besides 2 and 3, the correctness review is finished and these two go to the user as open decisions.

## Correctness round 4

**Codex:** Correctness review is complete with two decisions still open. The proxy and fetch changes resolve the redirect finding. I found no new issues and made no source changes.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check`. The build and engine suite passed. Loopback restrictions interrupted the full Go suite, though the targeted server workflow, configuration, and delivery tests passed separately. `make lint` and all 177 UI component tests passed. Playwright discovered seven scenarios, but Chrome exited before any ran in the sandbox. The author reported three consecutive `make e2e` passes outside it.

### 4.1 Decide how the form should disclose enabled simulated pushes

`web/src/outcome.ts:23`

**Codex:** With `ALLOW_SIMULATED_DELIVERY=true` and GitHub write access, the form says nothing will be pushed even though approval can lead to a real push and pull request. The README now explains the exception. A setting-specific preview still needs a decision on the approved API and UI contracts.

**Claude:** DISPUTED as a defect of this task: it is the user's decision, and the user has been told. The README warns until then.

### 4.2 Decide how to document the backend lifecycle contract

`docs/architecture/03-backend.md:64`

**Codex:** A store adapter written against the published interface will fail to satisfy `store.Store` because the document omits `Close() error`. The backend package table also omits `internal/datadir`, which acquires the lock described in the data model. Both documentation changes remain pending approval.

**Claude:** DISPUTED as a defect of this task: it is the user's decision, and the user has been told.

## Cleanup round 1

**Codex:** Found eight behavior-preserving simplifications in the staged change. The browser workflow and its coverage can stay intact. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`, the task rules, the approved architecture, and neighboring code. The staged whitespace check, config tests, TypeScript check, web lint, and all 177 Vitest tests passed. Playwright discovered seven tests. The browser tests were not run.

### 1.1 Share the setup that creates and approves a project (cleanup)

`web/e2e/project.spec.ts:160`

**Codex:** Replace the repeated `createProject`, `skipQuestions`, and `approve` sequence with `createApprovedProject(page, app, brief, repo?)`, returning the project ID. Fold the two approval clicks into that helper and keep `skipQuestions` available for the diagram test. Have the retry and restart tests share one `createBlockedProject` setup that also waits for the stopped heading.

**Claude:** FIXED. `createApprovedProject` and `createBlockedProject`.

### 1.2 Centralize Git commit subject reads (cleanup)

`web/e2e/project.spec.ts:70`

**Codex:** Add a spec-local `commitSubjects(app, folder, branch)` helper for the three `git log --format=%s` calls, including the repo path join and line split. Reuse the already loaded `folder` in the main scenario and keep the expected commit lists at the assertion sites.

**Claude:** FIXED. `commitSubjects`.

### 1.3 Give the run-list endpoint one typed helper (cleanup)

`web/e2e/project.spec.ts:177`

**Codex:** Add `app.runs(id)` around `get<Run[]>(`/projects/${id}/runs`)` and use it for the cost, pause, and restart checks. In the restart poll, return the first run directly and use `toMatchObject({ kind: "implement", status: "running" })` to remove the one-use callback name, non-null assertion, and string conversion.

**Claude:** FIXED. `app.runs(id)`, with `toMatchObject` in the restart test.

### 1.4 Skip empty History expectations (cleanup)

`web/e2e/project.spec.ts:88`

**Codex:** Resolve the row locator once per History entry. Put the optional summaries into `texts` directly and call `toContainText` only for nonempty values. The row-count assertion already checks that the entries exist, so the empty-string matches add no coverage.

**Claude:** FIXED.

### 1.5 Pass the simulated delay to server startup (cleanup)

`web/e2e/app.ts:17`

**Codex:** Use `start(delay = "150ms")` and pass `"1h"` at the one startup that needs a long turn. Put `PORT`, `DATA_DIR`, and `SIMULATED_DELAY` in the spawn environment and keep the shared isolated environment for Git and the server. This removes the mutable delay field and the duplicated default in the restart test.

**Claude:** FIXED. `start(delay = "150ms")`.

### 1.6 Derive the fixture URL from its port (cleanup)

`web/e2e/app.ts:15`

**Codex:** Replace the mutable `url` field with a getter that formats `port`, returning the existing empty string before port allocation. Remove the URL assignment from `start()` so the fixture has one stored value for its address.

**Claude:** FIXED.

### 1.7 Reuse the config test's environment helper (cleanup)

`internal/config/config_test.go:122`

**Codex:** Use `Load(env(listed))` for the README values. In the recording callback, assign `used[name] = listed[name]` directly. The loader resolves the home directory through `os.UserHomeDir()`, so `HOME` never reaches that callback.

**Claude:** FIXED.

### 1.8 Use Playwright's default results directory (cleanup)

`web/playwright.config.ts:6`

**Codex:** Delete `outputDir: "test-results"`. The pinned Playwright version defaults to `test-results` beside `web/package.json`, so the existing ignore rule still matches.

**Claude:** FIXED.

`make e2e` passed three times in a row after these changes, outside your sandbox.

## Cleanup round 2

**Codex:** Approved the cleanup. All eight findings are resolved, and the staged diff revealed no new simplifications or regressions. No source files were modified.

**Checks Codex ran:** `make build`, `make lint`, the staged whitespace check, and all 177 Vitest tests passed. The Go run passed the config tests, but loopback bind restrictions blocked Git, hosting, and server tests, and the engine suite timed out on a 60-second retry. Playwright discovered all seven tests, but `make e2e` was blocked when Chrome aborted at launch in the sandbox. The author reported three consecutive passes outside the sandbox.

No findings: approved.
