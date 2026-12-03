# Decisions after the final review

The owner approved these changes after the final review: `PublishDesign` takes the list of approved documents, edits to the name and notes are recorded, failures and retries name their task, usage totals say when they include calculated costs, and `docs/architecture/` is corrected where earlier reviews found gaps. Codex and Claude reviewed them together.

## Correctness, first round

### Codex

1. **Publishing can commit a different path from the one approved** (`internal/workspace/disk.go:186`)

   Medium. Reproduced through the engine with real Git on a case-insensitive disk. Approve a revision listing `modules/interface.md` and `Modules/storage.md`. Publication succeeds, but the commit contains `modules/storage.md`. A link using the approved path then breaks on a case-sensitive checkout. The duplicate check compares full paths, so it misses the shared directory with conflicting spellings.

   Response: FIXED. First by refusing such a list in the output check, then by the check of the stored names (see the second round).

2. **The architecture promises a dry run when real simulated delivery is enabled** (`docs/architecture/01-workflow.md:135`)

   Medium. Reproduced the delivery selection with the focused control test and verified the form text in code. With `ALLOW_SIMULATED_DELIVERY=true` and GitHub write access, the form says nothing will be pushed, but the backend selects real pull-request delivery. The unconditional promise also appears in `docs/architecture/README.md` and `docs/architecture/06-ui.md`. No external push was attempted.

   Response: FIXED in the text. Changing the form is a decision that the owner has not made.

3. **The API overpromises rejection of duplicate actions** (`docs/architecture/05-api.md:69`)

   Low. Reproduced through the in-process HTTP handler and the simulated engine. Retry a `[sim:blocked]` project without guidance, let it fail again, and resend the same request. The second request returns 200 and starts another attempt. The documented 409 depends on the project's state when the request arrives.

   Response: FIXED in the text. The behavior is intended.

4. **Task-filtered history omits failure and retry events from before migration** (`docs/architecture/06-ui.md:105`)

   Low. Verified with the migration test and the filter code. After upgrading a project whose task failed and was retried before migration 002, the old entries remain under Everything and Retries. They have `task: 0`, so selecting that task leaves them out. The workflow and UI docs promise task attribution without describing this intended exception.

   Response: FIXED in the text. The behavior is intended.

5. **The edit-event documentation omits no-op behavior** (`docs/architecture/02-data-model.md:155`)

   Low. Reproduced through the in-process HTTP handler. Save a new name and then submit the same name again. Both requests succeed and Activity gains exactly one `details_changed` event. The data model says edits add an event in the same transaction and omits the approved condition that the saved details must actually change.

   Response: FIXED in the text.

6. **The Git documentation overstates what tasks contribute to history** (`docs/architecture/03-backend.md:157`)

   Low. Reproduced with the focused Git tests. A new untracked file matching `.gitignore` is excluded from `Checkpoint`, despite the claim that it stages everything. If a task leaves the same tree it started with, squash reuses the base commit, despite the architecture README's promise of one final commit per task.

   Response: FIXED in the text.

7. **Unsent answers can disappear after a submission in another tab** (`docs/architecture/06-ui.md:131`)

   Low. Verified against the current code and previously reproduced in the final review. Draft an answer in one tab and submit a different answer to the same round in another. The live update clears the first tab's draft because the round is answered. The UI architecture says unsent answers survive until submitted and omits this cross-tab exception.

   Response: FIXED in the text.

### Claude

1. **Rename events show escape codes** for names with quotes or joined emoji (`internal/control/control.go`).

   Response: FIXED.

2. **The package table has wrong dependencies** for `engine` and `server` (`docs/architecture/03-backend.md`).

   Response: FIXED in the text.

3. **Three older statements are incomplete**: the 403 status, `runs.not_before` and the prompt header.

   Response: FIXED in the text.

## Correctness, second round

### Codex

1. **Publication still accepts paths the disk merges under one spelling** (`internal/workspace/disk.go:186`)

   Medium. Reproduced with the engine and real Git on a case-insensitive Mac volume. A saved revision from before the new validation can list both `modules/interface.md` and `Modules/legacy.md`. Approving that revision commits `modules/legacy.md`. A new revision can also pass validation with `Café/a.md` and `Café/b.md` using composed and decomposed accents. Publication commits both under `Café/`. The validation runs only when reading new planner output and compares lowercased strings. In either scenario, a link using the approved spelling can break on a case-sensitive checkout.

   Response: FIXED. `copyDocuments` compares the names that the disk stored with the list, for imports and for publishing. A design that was stored with two spellings earlier is refused on such a disk.

2. **The architecture summary still says simulated work is never pushed** (`docs/architecture/README.md:80`)

   Low. Reproduced real pull-request delivery selection in the focused control test, with no push attempted. A reader using `ALLOW_SIMULATED_DELIVERY=true` on a GitHub project sees the bold claim that simulated work is never pushed, even though the same entry describes an exception. The summary needs to state that dry run is the default.

   Response: FIXED in the text.

3. **The workflow table still promises an Activity entry for a no-op edit** (`docs/architecture/01-workflow.md:153`)

   Low. Reproduced in the focused control test. Save a new project name and then submit that same name again. The second edit succeeds without adding an event. The data model describes this correctly, but the workflow table still states the timeline effect unconditionally.

   Response: FIXED in the text.

4. **The workflow still promises a squash commit for an unchanged task** (`docs/architecture/01-workflow.md:103`)

   Low. Reproduced in `TestSquashWithoutChanges`. If an implementer finds the task already satisfied and the final tree matches the task's starting tree, squash reuses the base commit. The architecture summary now accounts for that case, but the workflow still says the task's checkpoints are squashed into one commit.

   Response: FIXED in the text.

5. **The draft guarantee still omits comments discarded by approval** (`docs/architecture/06-ui.md:131`)

   Low. Reproduced in a component test with a simulated live update. Leave a comment draft open in one tab and approve the revision from another. When the first tab receives the approval, the editor closes and the saved draft is cleared without being submitted. The general draft guarantee names the cross-tab exception for answers but covers comments without mentioning approval.

   Response: FIXED in the text.

6. **The UI documentation gives the wrong behavior for links between design documents** (`docs/architecture/06-ui.md:136`)

   Low. Reproduced in the focused design component test. Clicking a Markdown link from the overview to a document in the same revision opens that document in the current Design tab. The UI behavior section says Markdown links open in a new tab.

   Response: FIXED in the text.

### Claude

1. **`runs.not_before` is not always kept**: it is cleared when a waiting run starts.

   Response: FIXED in the text.

## Correctness, third round

### Codex

1. **Git can publish an approved document under a different Unicode spelling** (`internal/engine/action.go:156`)

   Medium. Reproduced with the engine and real Git on case-insensitive APFS. Approve a design containing `modules/café.md`, where the accent is a combining character. The filesystem preserves that spelling, so the new workspace check passes. Git's default `core.precomposeunicode=true` stages `modules/café.md` with a single accented character, and publication succeeds. A relative link using the approved spelling can break on a checkout that distinguishes the two names.

   Response: FIXED. File names of designs and tasks must be ASCII. Titles and contents can have any characters. Designs stored earlier are published as before.

2. **The workflow still promises old and new names for a notes-only edit** (`docs/architecture/01-workflow.md:153`)

   Low. Reproduced in `TestUpdateDetails`. Clear a project's notes while leaving its name alone. Activity records the actor and “Notes edited”. The old and new names appear only when the name changes.

   Response: FIXED in the text.

3. **The data model omits the unchanged-task case for `commit_sha`** (`docs/architecture/02-data-model.md:104`)

   Low. Reproduced in `TestNoChanges`. When task 2 leaves the tree unchanged, its `commit_sha` is the same as task 1's commit because that is task 2's base. A reader using this field to identify a new commit created by each task would misattribute task 1's commit to task 2.

   Response: FIXED in the text.

4. **The simulated delivery summary gives the exception too broad a scope** (`docs/architecture/README.md:80`)

   Low. Reproduced in the focused creation tests with no remote push. A scratch project using simulated agents has no delivery step, and a project cloned from a local path stays on a local branch. The summary should limit simulated dry runs and the `ALLOW_SIMULATED_DELIVERY=true` override to GitHub projects.

   Response: FIXED in the text.

5. **The architecture summary promises a calculated cost when none is available** (`docs/architecture/README.md:63`)

   Low. Reproduced with `[sim:no-cost]`. Review turns have neither tokens nor a cost, so their cost stays unknown. The summary says cost is calculated whenever an agent reports none. Calculation requires sufficient usage and pricing data.

   Response: FIXED in the text.

6. **The UI documentation still says same-document links open a new tab** (`docs/architecture/06-ui.md:136`)

   Low. Reproduced in the Markdown footnote component test. A footnote reference and its return link stay in the current document. Heading anchors do the same. The revised link rule only makes an exception for links between design documents.

   Response: FIXED in the text.

7. **The UI documentation says a new revision always replaces the one being read** (`docs/architecture/06-ui.md:84`)

   Low. Reproduced in the Design component test. Open a URL pinned to revision 1, then let revision 2 arrive. The page keeps revision 1 open and shows a link to revision 2. Automatic switching applies when the reader is following the latest revision.

   Response: FIXED in the text.

### Claude

1. **On HFS+, a document with an accent in its name is refused** with a misleading message (`internal/workspace/disk.go`).

   Response: FIXED by the rule for file names.

## Correctness, fourth round

### Codex

1. **Activity can show the same message for two different renames** (`internal/control/control.go:157`)

   Low. Reproduced with the control service and SQLite. Renaming `A` to `B” to “C` and renaming `A” to “B` to `C` both record `Renamed from “A” to “B” to “C”`. Activity displays that message verbatim, so a reader cannot tell where the old name ends and the new name begins.

   Response: DECLINED. It needs a name that contains `” to “`, and the message is only there to be read.

2. **The pinned-revision shortcut disappears after approval** (`docs/architecture/06-ui.md:84`)

   Low. Reproduced in a focused UI test. Open a URL pinned to revision 1 while revision 2 awaits review, then approve revision 2 in another tab. The pinned page stays on revision 1, but its direct link to revision 2 disappears. Revision 2 remains available in the picker. The documented shortcut applies only while the latest revision awaits approval.

   Response: FIXED in the text.

3. **Returning to the same workflow state does not make stale feedback valid** (`docs/architecture/05-api.md:69`)

   Low. Reproduced in the workflow test. Request changes to revision 1, wait for revision 2 to reach the same approval state, then replay the original request. The revision check rejects it with the conflict mapped to HTTP 409. The API paragraph says the replay counts as a new action when the project returns to the same state, but revision and question-round checks still apply.

   Response: FIXED in the text.

4. **Simulated delivery requires the override to be enabled** (`docs/architecture/README.md:80`)

   Low. Reproduced in a configuration test. Set `ALLOW_SIMULATED_DELIVERY=false` explicitly and a simulated GitHub project still uses dry-run delivery. The summary says setting the variable is enough. The workflow table and form description use the same wording and should specify `ALLOW_SIMULATED_DELIVERY=true`.

   Response: FIXED in the text.

### Claude

No findings.

## Cleanup, first round

### Codex

1. **Keep publishing assertions in the dedicated tests** (`internal/workspace/disk_test.go:79`)

   `TestLayout` publishes the same kind of nested design and checks the same destination as `TestPublish`. The extra `.DS_Store` and `draft.md` fixture in `TestPublish` also repeats `TestOnlyApprovedDocumentsArePublished`, which checks the committed result with both those files present. Keep `TestLayout` focused on the project layout and document reads, and keep `TestPublish` focused on revision selection, replacement, and preservation of unrelated repo files. Saves about 4 lines.

   Response: PARTLY DONE. The repeated engine test is gone. `TestLayout` still publishes, because it checks the layout of the whole project folder.

2. **Describe when a repeated action is checked** (`docs/architecture/05-api.md:69`)

   `control.command` reads state after acquiring its lock and retries validation if the engine changes state before commit. Replace the paragraph with wording that says a repeat returns 409 if the action is no longer allowed or its round or revision is stale. Keep the example that a retry can succeed again after another failure. Saves about one sentence.

   Response: DONE.

3. **Specify which revision URLs stay pinned** (`docs/architecture/06-ui.md:84`)

   `DesignTab` pins the view only when the URL’s `revision` matches an existing revision. Otherwise it follows the latest. Say that a valid revision in the URL pins the view and that a pinned older revision links to the latest while it awaits review. Leave draft handling to the Behavior section, which already covers it, and move the removed-document detail there. Saves roughly one sentence.

   Response: DONE, except that the sentence on drafts stays where it explains the point at hand.

4. **Name the value that enables simulated delivery** (`README.md:37`)

   The top-level README says setting the variable enables pushes, but explicitly setting it to `false` still gives a dry run. Say `unless ALLOW_SIMULATED_DELIVERY=true`. The architecture workflow and UI descriptions already match the GitHub-only override and the unchanged form preview. The architecture overview can also drop its final hypothetical sentence, which repeats the reason for the default. Saves one sentence across the two README files.

   Response: DONE, except that the reason in decision 10 stays.

5. **Say what migration 002 leaves unassigned** (`docs/architecture/01-workflow.md:164`)

   The parenthetical can read as though earlier versions recorded neither failures nor retries. Migration 002 preserves those events and gives them task number 0. Shorten the bullet to say history includes failures that stopped the project and retry guidance, with task numbers on applicable events recorded since database version 2. Saves a few words on the same line.

   Response: DONE.

6. **Use an excerpt for the project usage example** (`docs/architecture/05-api.md:99`)

   The response example shows a simulator-only project with `simulated: false` and `estimated: true`, and a running task 2 missing from `tasks`. It also omits fields of the full response. Show the `usage` object as an excerpt, explain that task, role, and agent totals share its shape, and point to the API types for the full response. Saves roughly 15 lines and keeps the example focused on the fields it explains.

   Response: CORRECTED, not cut down, because it shows readers the response as a whole.

7. **Describe what refetches when the stream reopens** (`docs/architecture/06-ui.md:134`)

   The hidden-tab and lost-connection bullets both say everything refetches. On stream open, the UI invalidates cached queries and immediately refetches active ones. Combine the two bullets into one that describes closing the stream in hidden tabs, showing the notice on connection loss, and refreshing displayed data when the stream opens. Saves one bullet.

   Response: DONE.

8. **Describe where agents write results and final messages** (`docs/architecture/04-agents.md:83`)

   The role prompts give the output directory before their result examples, so the instructions do not necessarily end the prompt. The engine appends the final message to the run log. Replace the paragraph with one sentence saying prompts name the directory for `result.json` and any documents, and the final message goes to the run log. Saves one sentence.

   Response: DONE.

### Claude

1. **Delete `TestOnlyApprovedDocumentsArePublished`**: the filtering that it tested is gone.

   Response: DONE. A smaller check came back in the second round.

2. **Use one check for names that the disk merges** in `copyDocuments`.

   Response: DONE, and the two tests for it are one.

3. **Clearer sentences** for `/history` in 05-api.md and the last history bullet in 01-workflow.md.

   Response: DONE.

4. **`ALLOW_SIMULATED_DELIVERY=true`** in the root README.

   Response: DONE.

## Cleanup, second round

### Codex

1. **Keep coverage for publishing a revision with stray files** (`internal/engine/engine_test.go:986`)

   Deleting TestOnlyApprovedDocumentsArePublished removes the only test that adds unapproved files to a saved revision, approves it through the engine, and checks the resulting Git commit. TestPublish supplies the approved list directly and uses only ordinary stray files. TestMissingDocumentIsNamed covers a missing approved file. Neither catches an engine regression that adds an unapproved Markdown file to the list or refuses publication because of an unapproved symlink or oversized file.

   Response: FIXED. `TestMissingDocumentIsNamed` also leaves an unapproved document and a link in the folder, and checks what is committed.

2. **Qualify which failures and retries have a task number** (`docs/architecture/01-workflow.md:164`)

   The revised history bullet says every failure and retry recorded since database version 2 has a task. Events also have task 0 when no task is current, such as a setup failure and its retry. The version exception applies to events that would otherwise have a task.

   Response: FIXED in the text.

3. **The project response example still depicts an impossible snapshot** (`docs/architecture/05-api.md:116`)

   Task 2 cannot be in review with an empty revisions array because implementation follows design approval. The example also omits the project timestamps and required fields from the run and task objects, so it still falls short of showing the response as a whole. Use a consistent complete example or label it as an excerpt.

   Response: FIXED. The example has an approved revision and is labelled as an excerpt.

### Claude

No findings.

The fixes of this last round change a test and two statements. The author tested them, and they were not reviewed again.
