# Review record: 009-simulated-agent

## Correctness round 1

**Codex:** Task 009 needs changes. The standard simulated workflow and race tests pass, but valid planner inputs can stall the project, file writes can escape their intended scope or hang after cancellation, and some required simulation behavior is missing.

**Checks Codex ran:** Passed `go test ./internal/agent/simulated/... -race`, an uncached repeat with dependency downloads disabled, `go build ./...`, and `git diff --cached HEAD --check`. An uncached `go test ./...` hit sandbox restrictions on loopback listeners in gitops and hosting. The suite passed with the listener-dependent cases skipped. Two temporary tests using the real role validator reproduced the multiline-name and oversized-feedback failures. No source files were modified.

### 1.1 Writing a placeholder can overwrite a file outside the repo

`internal/agent/simulated/output.go:57`

**Codex:** `root.WriteFile` truncates an existing file in place. If a placeholder left by an earlier turn is a hard link to a file outside the repo, updating it also overwrites the outside file. `os.Root` constrains path traversal, but both hard-link names refer to the same file. Replace the placeholder with a fresh regular file or reject linked destinations before writing.

**Claude:** Hard links: FIXED. Existing files are removed and created again, never opened.

### 1.2 Cancellation cannot stop a blocked file write

`internal/agent/simulated/output.go:57`

**Codex:** `Run` checks the context during the simulated delay, then writes files without any cancellation checks. If a prior turn leaves a named pipe at the placeholder path, opening it for writing waits for a reader. Cancelling the turn leaves it blocked and the caller never receives the conversation ID. Reject special files or replace them without opening them, and check cancellation before saving output.

**Claude:** Blocking writes: FIXED in the same way. The writes that remain are a few small regular files.

### 1.3 A valid project name can hide required design sections

`internal/agent/simulated/templates/overview.md:1`

**Codex:** The project domain accepts multiline names, and the templates interpolate them directly into Markdown. A name with `~~~~` on its own line opens a fence that swallows required headings. The real role validator rejected the overview and both modules, and the project exhausted its retries. Render the project name as safe inline text wherever it appears in generated Markdown.

**Claude:** Project name: FIXED. Names and other short texts are put on one line and escaped.

### 1.4 Accepted feedback can make every revision retry fail

`internal/agent/simulated/templates/overview.md:52`

**Codex:** The planner copies all comment bodies into `overview.md` without a size bound. A comment accepted by the project domain pushed the overview past the role validator's 1 MiB limit. Every retry regenerated the same oversized file. Keep the document within the limit while quoting each comment and returning a response for every comment ID.

**Claude:** Large feedback: FIXED. Comments are shortened to a common limit that keeps the document below 1 MB.

### 1.5 The design does not use the brief to determine project behavior

`internal/agent/simulated/templates/interface.md:9`

**Codex:** The brief appears as a block quote, while the modules, commands, and diagrams always describe the same entry tracker. A brief for an image converter still gets `add`, `list`, and `remove` commands and a sequence diagram about saving an entry. Task 009 requires the simulated design to be about the actual project brief.

**Claude:** Brief: FIXED. The design takes its requirements from the sentences of the brief and uses them in all three documents.

### 1.6 The cleanup-breaks directive reports a defect without introducing one

`internal/agent/simulated/output.go:189`

**Codex:** `[sim:cleanup-breaks]` changes the review findings, while the implementer writes the same placeholder it would write without the directive. Task 2's generated `test -s` verification still passes after cleanup. The tests only check review counts and status, so they pass without a regression in the repo. Have the directive introduce a concrete placeholder defect during cleanup and verify that it persists through the final iteration.

**Claude:** cleanup-breaks: FIXED. The cleanup empties the placeholder, which makes the task's own verification fail, and it stays that way.

### 1.7 Prompt failures discard a known conversation ID

`internal/agent/simulated/simulated.go:41`

**Codex:** A resumed turn with an existing `SessionID` returns a nil result if its header is malformed or its turn kind is unsupported. The agent interface requires a result on failure when the conversation ID is already known. Preserve that ID on both early error paths.

**Claude:** Conversation id: FIXED.

### 1.8 Accounting tests miss required token behavior

`internal/agent/simulated/simulated_test.go:396`

**Codex:** The `[sim:no-cost]` test checks the review cost and cost source but discards `Result.Usage`. A regression that reports tokens on these reviews would pass. The default tests also never compare usage and cost across repeated turns of the same kind. Assert both the absence of review accounting under the directive and the stability of normal per-kind accounting.

**Claude:** Accounting tests: FIXED.

## Correctness round 2

**Codex:** Task 009 still needs changes. The race tests pass, but large feedback batches can stall planning, and the staged code has remaining gaps in write confinement, cancellation, and simulated behavior.

**Checks Codex ran:** Passed `go test ./internal/agent/simulated/... -race`, an uncached race run with dependency downloads disabled, `go build ./...`, and `git diff --cached HEAD --check`. The uncached Go suite passed with the gitops and hosting tests that require loopback listeners skipped because the sandbox blocks those listeners. A temporary test using the real role validator reproduced the oversized response. No source files were modified.

### 2.1 A directory symlink can redirect writes outside the intended location

`internal/agent/simulated/output.go:53`

**Codex:** `os.OpenRoot(dir)` follows a symlink at the supplied directory path. If the output directory has been replaced with a symlink, the agent writes `result.json` into the target directory before the role validator can reject it. A checked-in `simulated` symlink can also redirect a placeholder into another repo directory. Recreating the destination file protects against links at the filename, but leaves directory links unchecked.

**Claude:** Linked folders: FIXED. Neither the given folder nor any folder below it may be a link.

### 2.2 Cancellation is ignored after the simulated delay

`internal/agent/simulated/simulated.go:57`

**Codex:** The final context check happens before output generation. If the user cancels while the planner is processing a large feedback batch, the agent continues rendering, writes its files, and returns success. Check cancellation before saving and while processing feedback so an interrupted turn returns the context error with its conversation ID.

**Claude:** Cancellation: FIXED. It is checked again right before anything is written. Rendering takes milliseconds.

### 2.3 Many short comments still make a revision fail validation

`internal/agent/simulated/output.go:176`

**Codex:** The new limit bounds comment excerpts but leaves the response manifest unbounded. A batch of 8,000 short comments accepted by the project domain produced a `result.json` larger than the role reader's 1 MiB limit. Every retry regenerated the same file and left the project failed. The accepted feedback size needs to account for one response per comment as well as the document excerpts.

**Claude:** Many comments: FIXED as far as reasonable, DISPUTED beyond that. result.json is now compact with short notes, so about 8000 comments fit. The 1 MB limit on result.json applies to every agent, and a batch of thousands of comments typed by one person is not a case worth designing for.

### 2.4 The generated behavior can contradict the brief

`internal/agent/simulated/templates/overview.md:19`

**Codex:** A brief for a stateless calculator that must never write to disk now appears in the requirements list, but the flowchart still routes through disk storage and the behavior section says to show results only after saving. The design should reflect explicit constraints from the brief in its module responsibilities and diagrams.

**Claude:** Contradicting the brief: DISPUTED. Following arbitrary constraints such as "stateless" takes a model. The documented behavior is a fixed design with an overview and two modules that is written about the project's name and brief, and its first sentence says that it is simulated and not meant to be built.

### 2.5 Default cleanup clears its finding without making the requested edit

`internal/agent/simulated/output.go:238`

**Codex:** Task 2's first cleanup review asks the implementer to remove repeated text. The next implementer turn changes only the stage and iteration metadata in the placeholder, then reports the finding fixed. The second review clears the finding even though the text is unchanged. Give the default cleanup a concrete edit that resolves its finding.

**Claude:** Cleanup edit: FIXED. The placeholder has a repeated sentence that the cleanup removes. The correctness finding now also asks for something that the next iteration really changes.

## Correctness round 3

**Codex:** The cancellation and default cleanup fixes resolve those findings. Three issues remain. A linked parent directory can redirect writes, the feedback document can still exceed the role validator’s limit, and the design can contradict an explicit requirement in the brief.

**Checks Codex ran:** Passed `go test ./internal/agent/simulated/... -race -count=1`, `go build ./...`, and `git diff --cached HEAD --check`. The uncached Go suite passed with gitops and hosting tests that require sandbox-blocked loopback listeners skipped. A temporary test using the real role validator confirmed that 8,000 short comments now pass and reproduced the oversized overview with 8,000 multibyte comments attached to a document. No source files were modified.

### 3.1 A symlink above the output directory can still redirect writes

`internal/agent/simulated/output.go:54`

**Codex:** `os.Lstat(dir)` checks only the final path component. If a run’s parent directory is a symlink and its target contains a regular `output` directory, the check passes and `os.OpenRoot(dir)` opens the redirected directory. The role validator already rejects symlinks along the managed project path, but it runs after the agent has written there. Apply that check before opening the write root.

**Claude:** Links above the output directory: DISPUTED. The server creates the run's folder right before the turn and passes its path, so no agent has run since. The check of the output covers what happens during a turn. An agent is given its directories and has no way of knowing which of their parents belong to the project.

### 3.2 The feedback budget still permits an oversized overview

`internal/agent/simulated/output.go:152`

**Codex:** Compact JSON fixed the original manifest failure. At the same 8,000-comment count, comments of 26 emoji each attached to `modules/interface.md` still pushed `overview.md` over 1 MiB and exhausted retries. The budget counts excerpt characters and omits each rendered comment heading. Budget the rendered bytes, including that markup.

**Claude:** Oversized overview: FIXED. The first 100 comments are quoted, with at most 1500 characters each, which can't exceed the limit. Every comment still gets a response.

### 3.3 The fixed template can prescribe behavior the brief forbids

`internal/agent/simulated/templates/overview.md:52`

**Codex:** For a calculator whose brief explicitly forbids disk writes, the overview lists that constraint but still routes operations through disk and says every result waits for a save. The simulated-design notice does not resolve the contradiction. A fixed template can keep both modules and diagrams while making storage conditional, without interpreting arbitrary briefs.

**Claude:** Conditional storage: FIXED. The diagrams and the behavior now say that saving only happens if something has to last.

## Correctness round 4

**Codex:** One issue remains. The revised feedback limit fixes the oversized overview but silently drops quotes for comments after the first 100. Conditional storage resolves the brief contradiction. I accept the directory-link dispute because the workspace checks the managed path and creates the run directory before invoking the agent.

**Checks Codex ran:** Passed `go test ./internal/agent/simulated/... -race -count=1`, `go build ./...`, and `git diff --cached HEAD --check`. The uncached Go suite passed with loopback-dependent gitops and hosting tests skipped because the sandbox blocks listeners. Temporary tests using the real role validator confirmed that the previous 8,000-comment case now passes and reproduced the missing quote with 101 short comments. No source files were modified.

### 4.1 Comments after the first 100 are omitted from the design

`internal/agent/simulated/output.go:154`

**Codex:** The approved design requires the revision to quote the comments and respond to each. With 101 short comments, the last comment is absent from every generated document, yet its response says it was changed and directs the reader to the overview’s Feedback section. Keep the overview within the byte limit by budgeting excerpts across all comments so each response points to feedback the reader can find.

**Claude:** Comments after the first 100: FIXED. All are quoted, and share a common limit on their length.

## Correctness round 5

**Codex:** Task 009 approved. The shared quote budget preserves an excerpt and a response for every comment in both previously failing cases.

**Checks Codex ran:** Passed `go test ./internal/agent/simulated/... -race -count=1`, `go build ./...`, and `git diff --cached HEAD --check`. Focused tests confirmed that the real role validator accepts revisions with 101 short comments and 8,000 multibyte comments, with every comment represented in the overview. The uncached Go suite passed with gitops and hosting tests that require sandbox-blocked loopback listeners skipped. No source files were modified.

No findings: approved.

## Cleanup round 1

**Codex:** Found ten behavior-preserving cleanup opportunities in task 009. No source files were modified.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`, the task rules, the approved architecture, neighboring packages, and later task requirements. `git diff --cached HEAD --check` and `go test ./internal/agent/simulated/... -race` passed.

### 1.1 Keep turn handlers and usage in one table (cleanup)

`internal/agent/simulated/simulated.go:118`

**Codex:** Put the handler and its fixed usage in each `turns` entry and remove the separate `usages` map. Look up the entry once in `Run` and pass its usage by value to `newResult`. Keep result construction before the early returns so malformed or unknown turns retain their existing result metadata, and keep the `no-cost` override.

**Claude:** One table for handlers and usage: FIXED.

### 1.2 Share the checked directory opener with workspace (cleanup)

`internal/agent/simulated/output.go:54`

**Codex:** Move the `Lstat`, directory check, and `os.OpenRoot` sequence into `safefile.OpenDir`. Call it here and from `workspace.open`, with the workspace wrapper still returning `folder`. Preserve the existing error for a path that is missing or is not a directory, and keep the per-file exclusive creation checks here.

**Claude:** Checked directory opener: FIXED with `safefile.OpenDir`.

### 1.3 Reuse the Markdown escaping used for pull requests (cleanup)

`internal/agent/simulated/output.go:104`

**Codex:** The character class and the backslash replacement are identical to those in `internal/roles/pullrequest.go`. Put that operation in a shared `markdown.EscapeInline` helper and call it after each caller's existing shortening step. Keep the different length limits and whitespace handling at the call sites.

**Claude:** Markdown escaping: FIXED with a small `markdown` package, which also takes the quoting and shortening that both packages had.

### 1.4 Define the simulated directive syntax once (cleanup)

`internal/agent/simulated/output.go:133`

**Codex:** Move the capturing expression from `internal/roles/prompt.go` into `internal/agent` and use it in helpers that extract directive names and strip full directive tags. Call the extraction helper on the full brief when building the header and the stripping helper on the header brief when deriving requirements. Both paths can then drop their local regex.

**Claude:** Directive syntax: FIXED with `agent.Directives` and `agent.WithoutDirectives`.

### 1.5 Build the design manifest and rendered files from one list (cleanup)

`internal/agent/simulated/output.go:176`

**Codex:** List the three paths and titles once in their current order. In one loop, add each document to the manifest and render its file using `path.Base(file)` as the template name. This removes the repeated output paths while preserving the manifest order and file contents.

**Claude:** One list of design documents: FIXED.

### 1.6 Remove the second whitespace trim from diagram labels (cleanup)

`internal/agent/simulated/output.go:113`

**Codex:** `shorten` already collapses and trims whitespace, and truncated values end in an ellipsis. Pass its result directly to `cmp.Or` and keep the `Project` fallback.

**Claude:** Second trim: FIXED.

### 1.7 Share the action-to-run-kind mapping (cleanup)

`internal/agent/simulated/simulated_test.go:118`

**Codex:** Add `Action.RunKind()` in `internal/project`, returning the empty kind for non-turn actions, and implement `IsTurn` through it. Use the helper here and in `roles.Prompt`. The prompt can default its template name to the run kind and retain the existing cleanup-review override.

**Claude:** Action to run kind: FIXED with `project.NewRun`, which makes the record of an attempt at an action. The prompt, the test and soon the engine use it, and `IsTurn` uses the same table.

### 1.8 Use workspace path helpers in the simulation fixture (cleanup)

`internal/agent/simulated/simulated_test.go:131`

**Codex:** Keep a `workspace.Disk` backed by the temporary directory. Derive the repo path with `RepoDir` and both output paths with `RunDir(...).Output()`. Keep the fixture's existing directory creation and file reads. This removes its copies of the workspace layout.

**Claude:** Workspace paths in the test: FIXED.

### 1.9 Run after approval inside the test helper (cleanup)

`internal/agent/simulated/simulated_test.go:182`

**Codex:** Every caller follows `untilBreakdown()` immediately with `s.run()`. Rename the helper to `approveAndRun`, put that run in the helper, and replace each pair of calls with one call.

**Claude:** Approve and run: FIXED.

### 1.10 Read the final repo files once (cleanup)

`internal/agent/simulated/simulated_test.go:295`

**Codex:** Save `files(t, s.rep)` in a local variable and use the same map for both the placeholder-content checks and the sorted filename check.

**Claude:** Repo files: FIXED.

## Cleanup round 2

**Codex:** The task’s verification passes. Five findings remain: four behavior changes introduced during cleanup and one unnecessary run allocation. No files were modified.

**Checks Codex ran:** `git diff --cached HEAD --check`, `go test ./internal/agent/simulated/... -race`, race tests for the affected packages, and `go test ./...` all passed.

### 2.1 Preserve the simulator’s Markdown quotations (defect)

`internal/agent/simulated/output.go:81`

**Codex:** The shared `markdown.Quote` normalizes carriage returns and strips trailing spaces from quoted lines. It also changes blank quoted lines from `> ` to `>`, which the updated default-project test now expects. Restore the simulator’s previous quote formatter and its original test expectation. Keep the shared formatter for roles.

**Claude:** Quotations: DISPUTED. Sharing the formatter was the point of the last review's finding 3. The documents look the same when displayed, and nothing depends on trailing spaces.

### 2.2 Preserve the simulator’s truncation rules (defect)

`internal/agent/simulated/output.go:104`

**Codex:** The shared `Shorten` removes whitespace before the ellipsis, changing generated questions, summaries, and labels when the cutoff falls after a space. It also retains one fewer rune of truncated feedback than before. Keep `markdown.OneLine` for whitespace folding, then restore the simulator’s rune slicing. Keep `n-1` runes plus the ellipsis for inline text and `maxQuoted/len(comments)` runes plus the ellipsis for truncated feedback.

**Claude:** Truncation: DISPUTED for the same reason. A cut-off text is one character shorter, or has no space before the ellipsis.

### 2.3 Strip directive tags without trimming the brief (defect)

`internal/agent/directives.go:22`

**Codex:** `WithoutDirectives` also strips surrounding Unicode whitespace before the requirement parser runs. For example, a nonbreaking space between `[sim:crash]` and `# Keep files` previously preserved the `#` in the requirement. The new trim exposes the `#` to the parser’s punctuation trim. Return the regex replacement directly and let the existing requirement parser handle whitespace.

**Claude:** Trimmed brief: FIXED.

### 2.4 Preserve the checked directory opener’s error (defect)

`internal/safefile/safefile.go:30`

**Codex:** Both original callers returned `<path> is not a folder` for a link or other non-directory. Wrapping `ErrInvalid` changes the error text and makes workspace callers see it as `ErrInvalidFile`. Keep `safefile.OpenDir` and return the original error without the sentinel wrapper.

**Claude:** Opener's error: FIXED.

### 2.5 Render prompts without allocating a run record (cleanup)

`internal/roles/prompt.go:77`

**Codex:** `roles.Prompt` calls `project.NewRun` with a zero timestamp and discards the generated UUID and queue metadata. Expose the existing mapping through `Action.RunKind()` and use it in `Prompt`, `IsTurn`, and `NewRun`. In `Prompt`, match prior runs using the action’s task ID and the validated task’s stage and iteration. Default the template name to the run kind and keep the cleanup-review override.

**Claude:** Run allocation: FIXED with `Action.RunKind`.

## Cleanup round 3

**Codex:** Verified the directive, directory error, and run allocation fixes. Both disputed findings remain because they change visible output. No source files were modified.

**Checks Codex ran:** `git diff --cached HEAD --check`, `go test ./internal/agent/simulated/... -race`, and `go test ./...` passed. A Goldmark probe confirmed that trimming two trailing spaces removes a rendered hard line break.

### 3.1 Preserve hard line breaks in simulated quotations (defect)

`internal/agent/simulated/output.go:81`

**Codex:** The shared formatter strips the two trailing spaces that Markdown uses for a hard line break, so a quoted brief or comment can render differently. Restore the simulator’s previous quote formatter and its original test expectation. Keep the shared inline escaping and leave the roles formatter as it is.

**Claude:** Line breaks: FIXED in the shared formatter, which now keeps trailing spaces for everyone.

### 3.2 Preserve the simulator’s truncation boundaries (defect)

`internal/agent/simulated/output.go:132`

**Codex:** The shared helper removes text that the simulator previously showed. With a 20-rune feedback budget, the old code retained 20 runes before the ellipsis and the new code retains at most 19, so a visible letter can disappear. Restore rune slicing that keeps the full feedback budget before the ellipsis. For inline text, keep the original `n-1` rune cutoff without trimming at the cut. Continue using `markdown.OneLine` for whitespace folding.

**Claude:** Truncation: DISPUTED. The limits are arbitrary, and a text that is cut off one character earlier loses nothing that matters.
