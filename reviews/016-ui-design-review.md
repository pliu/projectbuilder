# Review record: 016-ui-design-review

## Correctness round 1

**Codex:** Task 016 needs changes. An open approval confirmation can approve a newer revision, some drafts are duplicated or changed during revision updates, and switching themes can blank a full-screen diagram.

**Checks Codex ran:** Ran `git diff --cached HEAD`, `git diff --cached HEAD --check`, and `make build && make test`. The diff check and build passed. The full Go run hit loopback bind restrictions, so Make stopped before the frontend tests. A separate server suite run passed, as did `npm test` in `web` with 141 tests and `npm run typecheck`. Temporary tests outside the workspace reproduced the approval, draft, document-link, and theme issues, using real Mermaid with stubbed SVG geometry for the theme checks. The real-browser check for all five diagram types in both themes remains unverified because the sandbox blocked Chromium startup.

### 1.1 An approval confirmation can approve the next revision

`web/src/project/DesignTab.tsx:85`

**Codex:** Open the discard confirmation while reviewing revision 1, then let a live refresh jump straight to revision 2. The confirmation stays open, but its handler now submits revision 2. Clicking the existing confirmation approves the replacement before the user has reviewed it.

**Claude:** FIXED. The decision has a key per revision, so an open question goes away with it.

### 1.2 Edits during submission can leave sent comments in the next batch

`web/src/project/DesignTab.tsx:217`

**Codex:** Send two comments and edit one while the request is pending. After the server accepts the original batch, the edited draft no longer matches that batch, so the UI carries both comments into the next revision. The unchanged comment can be sent a second time. The comment fields and diagram comment button remain editable while a decision is pending.

**Claude:** FIXED. The comment fields, their buttons and "Comment on this" can't be used while a decision is being sent.

### 1.3 Mermaid can load remote images in development

`web/vite.config.ts:8`

**Codex:** Under `make dev`, Vite serves the page without the Go server's image policy. Opening a design with a remote image in a Mermaid flowchart causes Mermaid to request the image while drawing, even in strict mode. Blocking images in the Markdown renderer does not cover this request.

**Claude:** FIXED. Vite sends the image part of the policy too. Checked in Chrome with `make dev`'s server and a remote image in a flowchart: the image was blocked and its server got no request.

### 1.4 Changing themes can blank a full-screen diagram

`web/src/components/Diagram.tsx:154`

**Codex:** Open a sequence diagram full screen and switch the system theme. The inline and full-screen SVGs share an ID, so Mermaid draws into an existing SVG while generating the replacement. The replacement loses its diagram content in both views. A temporary test reproduced this with the bundled Mermaid library.

**Claude:** FIXED. Every drawing gets an id of its own.

### 1.5 Blank draft boxes become sendable comments

`web/src/project/comments.ts:17`

**Codex:** Keep a real draft and leave a second comment box blank on a document that the next revision removes. Migration adds an `About …` prefix to the blank box. That prefix makes it count as a written comment, so Request changes sends a comment the user never wrote.

**Claude:** FIXED. Blank comments on a document that is gone are dropped.

### 1.6 Returning to the Design tab can hide the revision-change notice

`web/src/project/DesignTab.tsx:31`

**Codex:** Write a draft on revision 1, then reload after revision 2 becomes available. The draft is restored, but the latest revision is initialized as already seen. The user gets no notice that the draft is now attached to a different revision.

**Claude:** FIXED. The draft has the revision on which it was last edited, and the notice starts from it. Dismissing the notice is remembered.

### 1.7 A migrated draft moves back when its document returns

`web/src/project/comments.ts:35`

**Codex:** Write a comment on a module in revision 1. When revision 2 removes the module, the draft appears under the whole design. If revision 3 restores the module before the user edits the draft, the comment silently moves back to the module and loses the old-document prefix. The migration is calculated for display and never saved.

**Claude:** FIXED. The comments are adapted to each revision since the draft was edited, one after the other. This is calculated and not saved, so that a tab with an older draft can't overwrite a newer one.

### 1.8 Per-diagram configuration can override the app theme

`web/src/components/Diagram.tsx:26`

**Codex:** A sequence diagram whose frontmatter sets `theme: neutral` uses neutral colors even when the app is dark. Mermaid applies document configuration after initialization. A temporary test confirmed that the configured diagram retained neutral message text colors.

**Claude:** FIXED. Diagrams can't set `theme`, `themeVariables`, `themeCSS` or `darkMode`.

### 1.9 Cross-document links discard heading fragments

`web/src/project/DesignTab.tsx:180`

**Codex:** A link to `modules/storage.md#interface` opens the Storage document but drops `#interface`. A reader following a reference in a long document lands without the linked section.

**Claude:** FIXED. The heading is part of the address, and the document scrolls to it once its text is there.

### 1.10 Responses for removed documents lose their document links

`web/src/project/DesignTab.tsx:126`

**Codex:** If revision 2 removes a module in response to a comment, the response summary shows the old path as plain text. The original document is still available in revision 1 and is the document concerned. Link to it so the reader can check the context for the planner's response.

**Claude:** FIXED. It links to the document in the revision that was commented on.

### 1.11 The waiting-for-review action panel still uses the placeholder

`web/src/project/ActionPanel.tsx:34`

**Codex:** Open a project waiting for review on its Overview tab. The action panel offers only Open the design. The approved panel calls for Approve and Request changes, and task 015 allowed the placeholder only until task 016.

**Claude:** FIXED. The panel has Approve and Request changes. On the Design tab they are only in the bar that stays in view, so that they don't appear twice.

### 1.12 The required script-in-a-diagram test is missing

`web/src/components/Markdown.test.tsx:8`

**Codex:** The Markdown test exercises a script outside a diagram. All diagram tests mock Mermaid, so they cannot catch a regression that allows a script in a diagram to reach the rendered output. Add the required case using the bundled renderer.

**Claude:** FIXED. `Diagram.test.tsx` draws with the bundled Mermaid. It also covers 4 and 8, and fails with the `loose` security level.

### 1.13 The staged change adds a requirement to the approved architecture

`docs/architecture/05-api.md:148`

**Codex:** The API architecture now requires a page-wide content security policy. Task 016 can use a content security policy to enforce the existing remote-image rule, but the task rules keep the approved design fixed. Leave the architecture text as approved.

**Claude:** FIXED. The architecture is as approved again. The policy stays in the code, where it enforces the rule about remote images.

Except for 3 and 13, each has a test.

## Correctness round 2

**Codex:** The updated change fixes the original approval and full-screen diagram failures. Five problems remain in draft handling, revision notices, and Markdown navigation.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check` and `make build && make test`. The build passed. Loopback bind restrictions stopped the full Go test run. The targeted UI server tests passed separately. All 149 frontend tests and TypeScript checking passed. Five temporary regression tests reproduced the findings below. Chromium startup was blocked by the sandbox, so I could not independently verify the five diagram types in both themes.

### 2.1 Dismissing the revision notice can overwrite a newer draft

`web/src/project/DesignTab.tsx:42`

**Codex:** Leave the revision notice open in one tab, then edit the draft in another tab. Clicking Dismiss in the first tab writes its stale copy to browser storage. Reloading the second tab then loses the newer edit. Acknowledging the notice should preserve the latest stored draft.

**Claude:** FIXED. The last revision that the user has seen is stored on its own. Dismissing the notice writes only that.

### 2.2 Sent comments can reappear after a reload during submission

`web/src/project/comments.ts:45`

**Codex:** Send two comments, reload before the server decision becomes visible, and edit one of them. When the accepted batch and next revision arrive, the edited comment prevents the whole draft from matching the server batch. Both comments carry forward, including the unchanged comment the server already accepted.

**Claude:** FIXED. Comments are compared one by one with those that the server got with a revision, and the ones it has are left out. An edited one stays.

### 2.3 One submitted comment can clear multiple unsent drafts

`web/src/project/comments.ts:34`

**Codex:** Keep two identical drafts on a document while another tab submits just one matching comment. When the next revision loads, both drafts are cleared because each matches the same server comment. The API accepts repeated comments, so one stored comment cannot account for both drafts.

**Claude:** FIXED. Each comment on the server accounts for one in the draft.

### 2.4 The revision notice still disappears when returning without a draft

`web/src/project/comments.ts:53`

**Codex:** Read revision 1, leave the Design tab without writing a comment, and return after revision 2 arrives. The tab initializes the latest revision as already seen and opens it without the required notice. The same happens after a reload.

**Claude:** FIXED. With the stored revision, the notice appears whenever the user comes back to a newer one, with or without comments, until it is dismissed. It is only shown while that revision can be reviewed.

### 2.5 Markdown footnote links point to missing anchors

`web/src/components/Markdown.tsx:82`

**Codex:** Open a design containing a GFM footnote. The link renderer adds the heading prefix to the generated footnote target and drops the reference link's ID. Both the footnote reference and the return link fail to navigate.

**Claude:** FIXED. Footnotes use the same prefix as headings, and their links keep their own address and id.

Each has a test. For 2 to 5, I checked that they fail without the fix.

## Correctness round 3

**Codex:** The draft reconciliation fixes passed review. Four problems remain in revision notices and Markdown anchor navigation.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check` and `make build && make test`. The build passed. Loopback bind restrictions blocked the full Go suite. The targeted UI server tests passed separately. All 151 frontend tests and TypeScript checking passed. Temporary tests confirmed the reload-during-submission fix and reproduced the four findings below. The sandbox blocked Chromium startup, so I could not independently verify all five diagram types in both themes.

### 3.1 A newer revision is announced only while it can be reviewed

`web/src/project/DesignTab.tsx:46`

**Codex:** Read revision 1, then return after revision 2 was published and approved. The Design tab opens revision 2 silently because the notice requires the Approve action. The approved design requires the notice when a newer revision replaces the one the user saw.

**Claude:** FIXED. The notice appears whenever the latest revision is open and newer than the one the user saw.

### 3.2 An older tab can undo acknowledgment of a newer revision

`web/src/project/DesignTab.tsx:50`

**Codex:** Leave the revision 2 notice open in one tab and dismiss the revision 3 notice in another. Dismissing revision 2 afterward overwrites the stored acknowledgment with 2. Reloading then shows the revision 3 notice again.

**Claude:** FIXED. Dismissing never stores an older revision than another tab has.

### 3.3 A heading can take over a footnote link

`web/src/components/Markdown.tsx:44`

**Codex:** A design containing the heading `FN-1` and footnote `[^1]` gives both targets the ID `doc-fn-1`. The footnote link jumps to the heading instead of the note. Headings and footnotes need distinct ID prefixes.

**Claude:** FIXED. Headings and footnotes have separate prefixes, and neither can start with the other.

### 3.4 A design link can scroll to the dry-run preview

`web/src/components/Markdown.tsx:38`

**Codex:** A completed dry run renders a `Tasks` heading in its pull request preview even when the preview is closed. A link to a `Tasks` heading in a design finds the preview's `doc-tasks` first because the lookup spans the page. The requested design section stays out of view.

**Claude:** FIXED. Every text has ids of its own. Only the document on the Design tab has a fixed prefix, because links from other documents need it.

Each has a test that fails without the fix.

## Correctness round 4

**Codex:** Approved. All four prior findings are resolved, with no new findings.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` and ran `git diff --cached HEAD --check` and `make build && make test`. The build passed. Sandbox restrictions blocked loopback listeners in the full Go suite. The targeted UI server tests passed separately. All 153 frontend tests, TypeScript checking, and four independent regression checks passed. Chromium startup was blocked by the sandbox, so I could not independently verify all five diagram types in both themes.

No findings: approved.

## Cleanup round 1

**Codex:** Reviewed the staged Task 016 changes against the approved design and the requirements for Tasks 017 and 018. Found the following behavior-preserving cleanups. No source files were changed.

**Checks Codex ran:** Ran git diff --cached HEAD --check, TypeScript type checking, the Go TestUI test, and five affected Vitest suites. All 79 frontend tests passed. Also verified that the installed Mermaid version retains its default secure keys when adding the four theme keys.

### 1.1 Let Mermaid supply its default secure keys (cleanup)

`web/src/components/Diagram.tsx:20`

**Codex:** Delete the copied `defaults` array and pass only `theme`, `themeVariables`, `themeCSS`, and `darkMode` in `secure`. The pinned Mermaid version merges that array with its own defaults, so the effective list stays identical.

**Claude:** FIXED. A test now also covers a diagram that tries to set `securityLevel` and `secure`.

### 1.2 Adapt each draft comment in one pass (cleanup)

`web/src/project/comments.ts:16`

**Codex:** Replace the `filter` and `map` pair with one `flatMap` that checks `has(c.document)` once. Return the original comment when its target still exists, an empty array for a blank comment on a removed document, and the existing whole-design replacement for a nonblank comment on a removed document. Keep the default argument to `has` so omitted document values still work.

**Claude:** FIXED.

### 1.3 Derive nonblank draft comments once (cleanup)

`web/src/project/comments.ts:48`

**Codex:** Replace the array-returning `written` helper with a `hasText` predicate and derive `unsent = all.filter(hasText)` in `useComments`. Expose `unsent` for `Decision`, the diagram-comment handler, and document counts. Use `draft.comments.some(hasText)` for the cleanup check and `own.every(hasText)` for Add another comment. Keep `all` for editing and the revision notice, which currently includes blank draft rows.

**Claude:** FIXED.

### 1.4 Reuse the selected revision's link parameter (cleanup)

`web/src/project/DesignTab.tsx:148`

**Codex:** Pass the existing `explicit` value from `Design` to `Summary` and use it for links to documents in the selected revision. This removes the second calculation of whether the selected revision is the latest. Keep the explicit previous revision number on links to removed documents.

**Claude:** FIXED.

### 1.5 Resolve the Markdown link once per URL (cleanup)

`web/src/project/DesignTab.tsx:198`

**Codex:** Compute `linkedPath(path, href)` before searching the document list. Check that the result exists with `revision.documents.some(...)`, then pass that path to `designPath`. The resolver currently repeats URL parsing and decoding for each candidate. Make `linkedPath` file-local since this resolver is its only caller.

**Claude:** FIXED.

### 1.6 Use the standard nonmutating array operations (cleanup)

`web/src/project/CommentBoxes.tsx:25`

**Codex:** Use `own.toSpliced(i, 1, ...by)` for editing or removing a comment and `p.revisions.toReversed()` for the revision picker. These replace the manual slice-and-spread splice and the copy-before-reverse while preserving order and leaving the input arrays untouched.

**Claude:** DISPUTED. `toSpliced` and `toReversed` need Firefox 115, and the build supports Firefox 114. Vite translates syntax, but adds no missing functions. The `findLast` from task 015 is older (Firefox 104).

### 1.7 Remove unused styling hooks (cleanup)

`web/src/styles.css:487`

**Codex:** Delete the `pre.text` rule because the dry-run pull request body was its only caller and now uses `Markdown`. Also drop `className="answered"` from the responses section in `DesignTab.tsx`. No stylesheet or test uses that class.

**Claude:** FIXED.

### 1.8 Share the diagram tests' browser shims (cleanup)

`web/src/components/Markdown.test.tsx:20`

**Codex:** Put the dialog `showModal` and `close` shims in `test-setup.ts` and remove the copies from the diagram and Markdown suites. Use one test helper that stubs `matchMedia` with an `EventTarget` and returns a function that updates `matches` and dispatches `change`. The diagram, Markdown, and design-tab tests can then share listener handling while retaining their existing assertions.

**Claude:** FIXED. `fakeTheme` is in `testing.tsx`.

### 1.9 Serve the broken diagram on the initial test request (cleanup)

`web/src/project/DesignTab.test.tsx:162`

**Codex:** Register the `broken.md` response in `open`'s fixture routes before rendering. The broken-diagram test can then await Comment on this directly and drop the handler mutation and forced reconnect. The test covers adding a diagram error to a comment and does not depend on refetching.

**Claude:** FIXED.

### 1.10 Check the CSP header on the existing root response (cleanup)

`internal/server/server_test.go:685`

**Codex:** Move the header assertion into the `tc.path == "/"` case of the existing GET loop and use its `resp`. This removes the second identical request while keeping the same assertion.

**Claude:** FIXED.

## Cleanup round 2

**Codex:** One cleanup remains. I found no regression from the fixes. The array-method dispute is resolved in the author's favor. The installed Vite targets Firefox 114, and both methods were introduced in Firefox 115. [Mozilla release notes](https://developer.mozilla.org/en-US/docs/Mozilla/Firefox/Releases/115#javascript)

**Checks Codex ran:** `make build` passed. `make test` stopped at the Go suite because the sandbox denied loopback binds. An uncached retry also confirmed the restriction in hosting tests. The engine suite passed, as did all 154 frontend tests run separately, TypeScript checking, lint, and `git diff --cached HEAD --check`.

### 2.1 Count each document's comments from one list (cleanup)

`web/src/project/DesignTab.tsx:67`

**Codex:** Before rendering, use `revision.comments` as the list to count and append `comments.unsent` only when `reviewing` is true. In the document loop, filter that list by `d.path` once. This removes the repeated filter and keeps drafts out of counts for read-only revisions.

**Claude:** FIXED.

## Cleanup round 3

**Codex:** Approved. The simplified comment count still includes drafts only for the revision under review. No cleanup findings or regressions remain.

**Checks Codex ran:** `make build`, all 154 frontend tests, TypeScript checking, lint, and the staged diff whitespace check passed. `make test` reached the Go suite, where the sandbox denied loopback binds in the `gitops` and `server` tests. The engine suite and the standalone `TestUINotBuilt` test passed.

No findings: approved.
