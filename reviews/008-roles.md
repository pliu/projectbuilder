# Review record: 008-roles

## Correctness round 1

**Codex:** Task 008 needs fixes before approval. Output validation can accept linked or incomplete results, cleanup prompts lose required context, and long pull request descriptions can omit required entries or exceed GitHub’s limit. No source files were changed.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `go test ./internal/roles/...` passed with network access disabled. `go test ./...` hit sandbox restrictions in Git and hosting tests that open loopback listeners. The suite passed with those listener-dependent tests skipped. Temporary Go overlay probes confirmed the output-validation and pull request failures below. `git diff --cached HEAD --check` reported trailing whitespace in saved prompt fixtures.

### 1.1 Reject symlinked output directories

`internal/roles/output.go:47`

**Codex:** `os.OpenRoot(dir)` follows symlinks in the directory path before the file checks run. If the agent replaces its `output` directory with a symlink to another run’s directory, `ReadOutput` accepts that run’s `result.json`. A correctness review can therefore be approved using an empty findings list from outside its own output directory. Test the output directory itself as well as links to individual files.

**Claude:** Linked output directories: FIXED. The output folder itself is checked without following links, through its parent folder. A missing or replaced folder is a problem the agent is told about.

### 1.2 Report independent output problems together

`internal/roles/output.go:109`

**Codex:** A JSON type error ends validation for the entire result. A breakdown with a numeric title and two missing task files reports only the title problem, so the planner has to spend another attempt discovering the missing files. Report type errors alongside independent field and file problems when the JSON is syntactically valid.

**Claude:** Independent problems: FIXED. Every value of the wrong type is reported with its position, and the remaining checks still run.

### 1.3 Validate sections as Markdown headings

`internal/roles/output.go:378`

**Codex:** The line matcher rejects a valid `Goal` heading written with a Setext underline and accepts `# Goal` inside an HTML comment. It also treats a fence delimiter followed by a nonbreaking space as a closer, allowing a `# Goal` line still inside the code block to satisfy the check. Count headings according to the Markdown block structure.

**Claude:** Headings: FIXED. Documents are parsed with goldmark (pinned, no dependencies of its own) instead of regular expressions.

### 1.4 Require a named module document

`internal/roles/output.go:206`

**Codex:** `isModule` checks only the directory prefix. A design listing `overview.md` and `modules/.md` passes if both contain the required headings, even though it has no `modules/<name>.md` document.

**Claude:** Named module: FIXED. `.md` without a name is not a document name; the check is shared with the workspace.

### 1.5 Include historical comment IDs in planner prompts

`internal/roles/templates/prompts.md:96`

**Codex:** The feedback contract requires each comment’s ID, document and prior response. The historical comment template includes the revision, document and response but omits the ID. In a fresh planning conversation for revision 3, the planner cannot match revision 1 comments to their recorded IDs from the prompt.

**Claude:** Historical comment ids: FIXED.

### 1.6 Preserve finding kinds in cleanup prompts

`internal/roles/templates/prompts.md:38`

**Codex:** The shared findings renderer drops `Kind`, and the cleanup implementer prompt describes every item as a simplification. If cleanup review 2 reports a behavior regression, the following implementer is told the task works, and review 3 receives the previous finding without its `defect` classification. That can cause a still-open regression to be carried forward as a cleanup suggestion and omitted from delivery.

**Claude:** Finding kinds: FIXED. Every finding shows its kind, the cleanup implementer is told what each kind means, and the cleanup reviewer is told that an open defect stays one.

### 1.7 Keep required pull request entries within the final size limit

`internal/roles/pullrequest.go:61`

**Codex:** Truncating the assembled body can remove whole tasks and defects. A long first task title can consume the budget before the second task or the unresolved defects section appears. The final fence closure also runs after truncation and can exceed the limit. A finding location containing a long backtick run produced a 119,821-character body in a probe. Budget for task and defect entries, shorten their details as needed, and enforce the limit on the final output.

**Claude:** Pull request size: FIXED. If the body is too long, each text in it is shortened further until everything fits, so all tasks and defects stay listed. Agent-written text is quoted, which also ends any open code block, so no fence is added afterwards. Only with more entries than fit at the smallest size is the end cut off.

### 1.8 Test rejection of every required document section

`internal/roles/output_test.go:171`

**Codex:** The failing breakdown fixture omits only Expected behavior, Acceptance criteria and Verification. The failing module fixture omits only Interface and Interactions. Removing Goal, Context or Scope from the breakdown validator, or Responsibility or Behavior from the module validator, would leave the suite green despite the requirement for passing and failing coverage of each check.

**Claude:** Section tests: FIXED. Each required section of each document type is left out once.

## Correctness round 2

**Codex:** Task 008 still needs fixes. The updated tests pass, but the review reproduced output validation bypasses, rejected valid headings, and missing entries in pull request descriptions.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `go test ./internal/roles/...` and `git diff --cached HEAD --check` passed. `go test ./...` hit sandbox restrictions in Git and hosting tests that open loopback listeners. The suite passed with those listener-dependent tests skipped. Temporary Go overlay probes reproduced the findings below. No source files were changed.

### 2.1 Reject links in the parent of the output directory

`internal/roles/output.go:57`

**Codex:** The new check rejects a symlink named `output`, but `os.OpenRoot(filepath.Dir(dir))` still follows symlinks in its parent path. If the run directory is replaced with a symlink to another run, the other run’s ordinary `output` directory passes the new check. A correctness review can then be approved using the other run’s empty findings list.

**Claude:** Linked parent: FIXED. Neither the output folder nor the run's folder may be a link. Folders above those belong to the user's data directory, where links are legitimate.

### 2.2 Reject duplicate JSON fields that can erase findings

`internal/roles/output.go:135`

**Codex:** Both decoding passes discard earlier values for duplicate keys. A review object with a populated `findings` field followed by a second `findings` field containing `[]` returns approval without an error. Reject repeated fields that resolve to the same output field so conflicting review data reaches the retry prompt.

**Claude:** Duplicate fields: FIXED. A repeated field is rejected, compared without regard to case, like the decoder does.

### 2.3 Preserve whitespace in parsed heading text

`internal/roles/output.go:449`

**Codex:** The AST walk concatenates text nodes without accounting for soft line breaks or decoded entities. A Setext heading with `Expected` and `behavior` on consecutive lines renders as “Expected behavior” but is checked as `expectedbehavior`. The same heading written as `## Expected&#32;behavior` also renders correctly and is rejected.

**Claude:** Heading text: FIXED. A heading is rendered and then read as displayed.

### 2.4 Require a module file directly under `modules/`

`internal/roles/output.go:272`

**Codex:** The shared filename check rejects `modules/.md`, but module detection still accepts every path with the `modules/` prefix. A design with only `overview.md` and `modules/notes/appendix.md` passes when both have the required headings, even though no file matches `modules/<name>.md`.

**Claude:** Module files: FIXED. Only files directly under `modules/` count.

### 2.5 Keep all unresolved defects in large pull request bodies

`internal/roles/pullrequest.go:33`

**Codex:** The final fallback still cuts the assembled Markdown in the middle of the defect list. A probe with 902 unresolved defects rendered only 778, although a compact list of all defect titles fits within the limit. Drop optional detail such as excerpts and dispute notes before dropping entire entries.

**Claude:** Many defects: FIXED. When texts would become shorter than 100 characters, only titles are listed, which fits more than 1500 defects.

### 2.6 Render task titles as literal text in pull requests

`internal/roles/pullrequest.go:49`

**Codex:** Task titles are inserted directly into Markdown list items. A valid title beginning with `<!-- Note` is interpreted as an HTML comment and the rendered list item is empty, including its status. Escape task titles so Markdown syntax in agent-written text cannot hide an entry.

**Claude:** Task titles: FIXED. Task and defect titles are escaped.

## Correctness round 3

**Codex:** Task 008 still needs fixes. The staged revision can read review results through a linked `runs` directory, and large pull request bodies can still omit defects.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against the task and approved architecture. `go test ./internal/roles/...` and `git diff --cached HEAD --check` passed. The full Go suite passed with listener-dependent Git and hosting tests skipped after the sandbox blocked loopback listeners. Temporary Go overlay probes verified the linked-directory behavior, JSON parsing cost, and pull request truncation. No source files were changed.

### 3.1 Reject a linked project runs directory

`internal/roles/output.go:62`

**Codex:** The validator now rejects links at the run and output levels, but opens the project’s `runs` directory as its root and follows a link there. Workspace creation already rejects a linked `runs` directory, so this differs from a legitimate link in the configured data path. A probe with a linked `runs` directory accepted an empty review result from the link target.

**Claude:** Linked runs folder: FIXED. Every folder from the project's folder down is checked, and tested one by one.

### 3.2 Continue validating independent fields after a duplicate

`internal/roles/output.go:194`

**Codex:** The duplicate-field check stops validation at the first repeated key. A syntactically valid review with two `summary` fields and no `findings` field reports only the duplicate. The retry should also say that `findings` is required, since its absence can be checked without deciding which summary to use.

**Claude:** Continuing after a duplicate: FIXED. It is reported like any other problem.

### 3.3 Avoid quadratic work when checking JSON field names

`internal/roles/output.go:192`

**Codex:** Each field name is compared with every previous name in its object. A 720 KB result with 48,000 distinct extra fields took roughly 11 seconds to validate, despite staying below the file size cap. Track normalized names in a set so the duplicate check scales with the number of fields.

**Claude:** Quadratic check: FIXED. Names are kept in a set.

### 3.4 Keep the full defect list when a compact rendering fits

`internal/roles/pullrequest.go:34`

**Codex:** The title-only fallback still uses a full heading for every defect and then cuts the body mid-list. A probe with 3,002 unresolved defects included only 2,990, although grouping the short titles under their task and rendering them as list items would fit all of them within the limit.

**Claude:** Compact defects: FIXED. Defects are list items under their task, and the test has 3001 of them.

## Correctness round 4

**Codex:** The duplicate-field fixes are verified. Two issues remain in output-path validation and pull request generation.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `go test ./internal/roles/...` and `git diff --cached HEAD --check` passed. The full Go suite passed with listener-dependent Git and hosting tests skipped after the sandbox blocked loopback listeners. Temporary Go overlay probes reproduced both findings. No source files were changed.

### 4.1 Reject a symlink at the project directory itself

`internal/roles/output.go:64`

**Codex:** `os.OpenRoot` follows a symlink at the project directory before the descendant checks run. A probe with the project directory linked to another project accepted an empty review result from the target. The workspace already rejects links at the project directory while allowing links in the configured data path above it. Apply the same boundary here.

**Claude:** Linked project folder: FIXED. The check starts at the project's folder, the same boundary as in the workspace.

### 4.2 Preserve the defect list when findings span many tasks

`internal/roles/pullrequest.go:34`

**Codex:** Grouping defects fixes the case with thousands of findings on one task. With one short-titled defect on each of 1,000 tasks, the final cut retained only 738 of those defects. The task list already identifies each task, so a compact defect list with inline task numbers can preserve all entries within the body limit.

**Claude:** Many tasks: FIXED. Each defect names its task in its own line. Tested with a defect in each of 1000 tasks.

## Correctness round 5

**Codex:** The project-directory symlink fix is verified. One pull request truncation regression remains.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. `go test ./internal/roles/...` and `git diff --cached HEAD --check` passed. The full Go suite passed with listener-dependent Git and hosting tests skipped after the sandbox blocked loopback listeners. A temporary Go overlay probe reproduced the truncation. No source files were changed.

### 5.1 Preserve defects concentrated on one task

`internal/roles/pullrequest.go:63`

**Codex:** Putting the task number on every defect line fixes the 1,000-task case but regresses the previous case with thousands of defects on one task. A probe with 3,002 short-titled defects on one task retained only 2,847 before the body was cut. All entries fit when the task number is written once for the group. Keep both regression cases and choose the compact format that fits.

**Claude:** Thousands of defects on one task: DISPUTED. This needs about 3000 unresolved defects on a single task, and choosing between two formats would only move the limit. Any format ends somewhere, the pull request is still a draft that says so, and projectbuilder keeps the complete list.

## Cleanup round 1

**Codex:** The staged change has nine cleanup opportunities. No source files were modified.

**Checks Codex ran:** Reviewed the staged diff, surrounding code, approved architecture, and later task requirements. The uncached role and workspace tests passed, and `git diff --cached HEAD --check` passed.

### 1.1 Compute retry information in one pass (cleanup)

`internal/roles/prompt.go:111`

**Codex:** Fold `earlierAttempts` into the loop that sets `Repeated`, `Attempt`, and `Problems`. Skip runs for other steps and runs that are still open. On a matching success, reset all three values, then continue through the remaining history. This removes the temporary slice and preserves which failure supplies the retry message.

**Claude:** Retry information: FIXED.

### 1.2 Track response IDs in one map and name both allowed actions (cleanup)

`internal/roles/output.go:457`

**Codex:** Seed one `map[string]bool` with each expected ID set to false. Use `answered, known := seen[id]` for the duplicate and unknown checks, then mark every encountered ID true so a repeated unknown ID still gets the duplicate diagnostic. Keep the final pass over `ids` to preserve diagnostic order. Give the helper two named action parameters since both callers always pass exactly two.

**Claude:** Responses: FIXED.

### 1.3 Share the current-task check between prompt and output handling (cleanup)

`internal/roles/output.go:91`

**Codex:** Extract one package-private helper that calls `Snapshot.CurrentTask`, checks the action's task ID, and returns the task or the existing error. Call it from both `Prompt` and `ReadOutput` so the two entry points share the same validation and diagnostic.

**Claude:** Current task: FIXED with `currentTask`.

### 1.4 Keep the JSON decoding path at the top level (cleanup)

`internal/roles/output.go:132`

**Codex:** Return false directly from the missing, unreadable, and blank file cases in `load`. Move the decoder and validation out of the switch's default branch and end with `return true`. This removes a level of nesting while preserving the order of diagnostics. Use `bytes.TrimSpace(b)` for the blank check since the input is already a byte slice.

**Claude:** Decoding path: FIXED.

### 1.5 Use the rendered defect list as the presence check (cleanup)

`internal/roles/pullrequest.go:62`

**Codex:** Remove the separate `hasDefects` flag in `pullRequestBody`. Each included defect writes a list item even when details are omitted, so use `defects.Len() > 0` to decide whether to append the section and to return the flag before the final body length cap is applied.

**Claude:** Defect flag: FIXED.

### 1.6 Embed the single template file as a string (cleanup)

`internal/roles/prompt.go:31`

**Codex:** Use a string variable for the existing `go:embed` directive and pass it to `Template.Parse` after registering the functions. All executions use named templates from that one file, so the embedded filesystem and repeated filename are unnecessary.

**Claude:** Template: FIXED.

### 1.7 Use the standard slice comparisons in the test assertions (cleanup)

`internal/roles/output_test.go:69`

**Codex:** Replace the length check and indexed loop in `expect` with `slices.EqualFunc(problems, want, strings.Contains)`. In `TestConditionalParts` in `prompt_test.go`, replace the loop that sets `want` with `slices.Contains(c.parts, part)`. Both replacements preserve the existing assertions.

**Claude:** Slice comparisons: FIXED.

### 1.8 Remove dead assignments from the findings fixture (cleanup)

`internal/roles/prompt_test.go:87`

**Codex:** Delete the assignment to `a.Kind` and `b.Kind` in the cleanup branch of `withFindings`. The values have already been copied into `in.Snapshot.Findings`, so changing the locals has no effect on the fixture. Keep the append of the open correctness defect.

**Claude:** Finding kinds in the fixture: FIXED by setting the kind before the findings are copied, as intended. One of the two stays a defect, so the saved prompts show both kinds.

### 1.9 Remove the unused empty document from the design fixture (cleanup)

`internal/roles/output_test.go:181`

**Codex:** Delete `empty.md` from the map returned by `TestDesign`'s `files` helper. No case lists it in `result.json`. The test already covers missing sections in an empty document by setting the listed `overview.md` to an empty string.

**Claude:** Unused document: FIXED.

## Cleanup round 2

**Codex:** The nine prior findings are resolved, and the saved cleanup prompts now cover both finding kinds. One cleanup opportunity remains in the revised retry loop. I found no regressions and made no source changes.

**Checks Codex ran:** `go test ./internal/roles/...`, `go test -count=1 ./internal/roles/... ./internal/workspace/...`, and `git diff --cached HEAD --check` all passed.

### 2.1 Reuse `Run.Ended` to detect prior attempts (cleanup)

`internal/roles/prompt.go:116`

**Codex:** After matching the step, skip runs for which `r.Ended()` is false. Keep the reset on success and continue immediately after it. Update `d.Repeated` once for the remaining runs, then update the attempt count and output problems only for failed or limited runs. This removes the duplicated `StartedAt` check and keeps the definition of an ended run in `project.Run`.

**Claude:** Ended runs: FIXED.

## Cleanup round 3

**Codex:** Approved. The retry loop now reuses `Run.Ended` and preserves behavior for all supported run statuses. No source files were modified.

**Checks Codex ran:** `go test ./internal/roles/...`, uncached role and workspace tests, and `git diff --cached HEAD --check` all passed.

No findings: approved.
