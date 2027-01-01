# Workflow

## State

Every build tracks two independent values.

- **Phase**: where it is in the process.
- **Run state**: whether anything is happening.

| Run state | Meaning |
|---|---|
| `active` | The engine has work to do |
| `waiting` | The owner must answer questions, review a design, choose a proposal or decide on a result |
| `paused` | The owner paused work |
| `failed` | It stopped on a problem and needs a human to retry or discard |
| `finished` | Nothing is under way |

Keeping these separate avoids a status for every combination, such as "paused during planning".

Each [piece of work](#pieces-of-work) also has a stage. Outside its build, for example during an inspection, the build phase is `completed` while the run state can be `active` or `waiting`. Use the [available operations](05-api.md#work-commands) to decide which controls to show.

## Phases

```
 setup --> planning --> approval --> breakdown --> implementation --> completed
              ^            |                             |                |
              |<- feedback-+                             |                |
              |<- feedback that changes the design ------+                |
              +<- new work -----------------------------------------------+

 setup --> cancelled
```

Discarding work leads from any phase after `setup` to `completed`. A project whose agents inspect it first goes from `setup` to `completed`, and to `planning` once the owner has selected something.

| Phase | What happens | Ends when |
|---|---|---|
| `setup` | Create the project folder, then initialize or clone the repo | The repo is ready |
| `planning` | The planner asks questions or writes the design | A valid design revision exists |
| `approval` | The owner, or the reviewer of delegated work, checks the design | Approved, or feedback returns it to `planning` |
| `breakdown` | Commit the approved design, then the planner writes the task documents | Valid task documents exist |
| `implementation` | Implement and review each task, review the whole build, then run the final check | The result is accepted, rejected or discarded |
| `completed` | The accepted version is available. A blank project has none yet | New work starts |
| `cancelled` | The owner gave up the project during `setup` | Terminal |

## Setup

**From scratch:** run `git init` with branch `main` and make an empty first commit. Work happens on `main`.

**From an existing repo:** clone it, record the base commit, and create the branch `projectbuilder/<slug>-<suffix>`. The base branch is the repo's default unless the user names another.

These are checked when the project is created, so mistakes surface in the form and not at the end:

- The repo is reachable, has at least one commit, and contains the named base branch.
- If publishing will open a real pull request, a GitHub token is configured and can push to the repo.
- The base branch is not named `projectbuilder`, and neither is any branch of a repo that the result is pushed to. Git can't have both that branch and the work branches below its name.

After cloning, `setup` accepts an existing `docs/architecture/<slug>/` directory. It stops before running any agents if that path, its `modules` folder or either parent is a file, a link or a submodule, or if `overview.md` there is not a regular file. The same goes for a repo that the disk can't represent, such as two names that differ only in case, and for one that has files under another spelling of the design's folder, such as `Docs/`, if the disk treats both as the same. The clone is checked before it becomes `repo/`. A repeated setup keeps a finished `repo/` with everything the owner has added since. Git never converts the files of that directory.

## Pieces of work

All work follows one path. Two settings, chosen by the owner for each piece of work, decide who acts where. They are independent, and both are open to every project. The one exception is that agents can't choose the work for a blank project, which starts from scratch and has no accepted build yet.

| | Owner's work, assisted | Owner's work, delegated | Discovered, assisted | Discovered, delegated |
|---|---|---|---|---|
| Choosing the work | The owner writes a brief | The same | The reviewer inspects, the planner inspects and merges, and the owner selects and orders | The same |
| Design | The planner asks what would change the design | It asks only about consequential decisions | As for the owner's assisted work | As for the owner's delegated work |
| Design approval | Owner | Reviewer; the owner only if it doesn't pass | Owner | Reviewer; the owner only if it doesn't pass |
| Build | Tasks, then full build reviews | The same | The same | The same |
| Final check | Against the brief and the starting version | The same | Against the selected items and the starting version | The same |
| Passes | Accepted automatically | The owner accepts or rejects | Accepted automatically | The owner accepts or rejects |
| Fails | Up to three automatic repairs, then the owner decides | The same | The same | The same |
| Afterwards | Done | Done | Inspects again and waits for the next selection | The same |

Each piece of work is stored as a batch of items. The owner's brief is a batch with a single item, without a number of its own: the UI calls it by its build. Discovered batches are numbered from 1 within a session, which ends when the owner stops it or an inspection finds nothing.

| Stage | Transition |
|---|---|
| Inspect | Discovered work only. The reviewer inspects the baseline and returns ranked proposals with reasons. The planner then inspects it as well, checks those proposals and merges both into the list that the owner sees. The first result is saved, so a retry of the second turn does not repeat it. An empty merged list finishes. Otherwise both modes wait for selection. |
| Select | Discovered work only. Validate an ordered list of one to ten distinct open or deferred proposal IDs. Freeze briefs and criteria. |
| Prepare | Measure the baseline with the verification command, if there is one. A blank project has nothing to measure. Start one build. |
| Scope | The reviewer checks the initial design for delegated work and reviews implementation-time design corrections for all builds. It refers consequential decisions and uncertainties to the owner with an explanation. |
| Build | The phases from planning to implementation. An item is building from its first task until its last one finishes. It then counts as passed, or as satisfied if its tasks changed nothing. A turn that is blocked or fails three times stops the project. The owner can retry it with guidance or discard the work. |
| Measure and evaluate | The [final check](#final-check). |
| Decide | The owner accepts, rejects, requests changes or has the check run again. |
| Feedback | The planner decides whether the requested changes need another design revision or only a task. Items that they remove from a batch are dismissed and left out of the published summary. |
| Promote | [Accept the result](#acceptance). |

The project keeps its ID, repo, work branch, publishing target and agents. The server checks that a request names the current version of the project, and before it starts the owner's own work also that the checkout is clean at its accepted commit. It checks the checkout again when the baseline of a selection is measured, at approval and immediately before committing the design. Branch changes, local commits and local changes, including untracked files, require attention. Ignored files can stay.

For each build, the planner begins a new conversation with the brief, the last accepted brief and access to the accepted code and design when available. It writes a full replacement design. Breakdown plans only the requested changes, for a batch in one contiguous group of tasks per item in the selected order. Question, revision and task numbers keep increasing. The approval creates a commit even when the design text is identical. The first task starts from this design commit. Earlier tasks stay in history and are excluded from the current progress and pull request summary.

**Discarding** stops the turn, gives up the work and returns to the last accepted version. A blank project then waits for another brief, and it starts over from its first commit. The candidate is replaced when the next build begins.

[Owner commands](../../internal/project/work_commands.go) and [transitions, including acceptance](../../internal/project/work_advance.go) live in the domain model. The engine runs one persisted action at a time. SQLite archives the earlier batch in the same transaction that starts the next one. Retry prompts only describe earlier attempts of the same session and batch.

## Planning

Each planner turn starts with a fresh checkout at the recorded base commit. Breakdown uses the design commit. The conversation can resume across turns. The checkout survives while the turn is suspended by a usage limit, a pause or a shutdown, and is discarded when the turn ends.

Each planner turn receives the brief, every question and answer for this build, and, after feedback, the previous design and all comments with their earlier responses. On import, inspection and planning check existing architecture documents against the code. The planner builds on a prior ProjectBuilder design or extends compatible custom documents, retaining relevant decisions and links. Importing a design does not count as approving a revision.

The turn ends in one of two ways:

1. **Questions.** They are stored as a round, and the project becomes `waiting`. The user submits the whole round at once. A question can be left blank, which tells the planner to use its judgment and state the assumption it made. The next planner turn then starts.
2. **A design.** It is stored as a new numbered revision, and the project moves to `approval`. After feedback, it must include a response to every comment on the previous revision: what changed, or why nothing did.

There is no limit on rounds. The planner is told to ask only questions whose answers would change the design.

## Approval

The user reads the documents, then does one of the following:

- **Approve.** The server compares the submitted hashes with the current files and saves those exact bytes. A change or missing document leaves the revision open for review. A successful approval moves the project to `breakdown`.
- **Request changes.** The user sends one or more comments together, each about a single document or the design as a whole. They are stored against that revision, and the project returns to `planning`. The planner may ask more questions or produce the next revision. Earlier revisions are kept.

Both actions name the revision being reviewed. If that is no longer the current one, for example because of a stale browser tab, the request is rejected.

## Breakdown

1. Clone the accepted checkout into the candidate, where the whole build works. A revision requested after the final check continues in the existing candidate. Copy the frozen documents to `docs/architecture/<slug>/` there. Restore every other file in that folder from the Git index, including files that came from upstream. Only documents of the accepted design, or of an earlier revision of the same build, are retired, unless they were present at import. Verify that the commit contains exactly the approved and preserved paths in this directory. Extra files in the draft folder stay out of Git. A later revision retires such a document by omitting it.
2. The planner splits the design into ordered tasks, each in its own document, written for an agent that has seen nothing else.

Tasks must be ordered so that each one builds on finished work. The repo should build and pass its tests after every task.

## Implementation

### Task correctness

For each numbered task, the implementer makes the initial change and the server saves a checkpoint. The first correctness review compares that checkpoint with the task's starting commit. Each subsequent review checks the diff from the preceding checkpoint, all previous findings and disputes, and any new regressions. Reviewers run focused checks and expand verification as needed. Even an empty diff requires judgment on disputed findings.

The loop ends when a review is clean. After each review with findings, including the third, the implementer must fix or dispute every one. There is no fourth review. The findings of the third count as answered and are not kept as open issues, because the full build review examines the whole product again. The server squashes the task's changes into one commit and moves to the next task. No task starts a cleanup stage.

### Full build reviews

The repository-wide review starts when the last task finishes. If no task changed anything, the build ends instead, without this review or a final check, and the accepted version stays. In the first two correctness and cleanup rounds, each reviewer inventories tracked files and inspects every area, including unchanged modules unrelated to the current build. The reviewer reports pre-existing problems as well as regressions and summarizes coverage, verification and any gaps. Correctness checks cover user journeys, cross-module behavior, failure paths, existing contracts and the requirements in the brief or of all selected items, owner answers and approved design. Reviewers, the build implementer and the final check receive this build’s inline repair instructions. Optional cleanup suggestions stay in history and are excluded from the final check. The diff from the design commit to the current checkpoint helps reviewers identify regressions. An empty diff still requires a full audit.

Two kinds of review are narrower. Reviewers follow the effects of the diff into any module and still report other material problems they come across, but they don't audit unrelated code again.

- **The third round of a stage** covers the diff from the preceding checkpoint, the previous findings and the responses to them.
- **The review after a repair** covers the diff from the commit that the last build review approved. If that review ended with a response to findings, no reviewer has seen those fixes, so the diff starts before all of that review's fixes. The same applies if its last correctness round ended that way, because cleanup doesn't check those fixes for defects. The first round also reassesses the defects that were left open. Only the correctness stage runs, and the final check then runs again. A task that implements a revised design starts from the new design commit and gets the full reviews of both stages.

Build reviewers don't compare speed with a baseline or judge speed targets, because they run at the same time on one machine. They run a benchmark's functional checks and report slowdowns that the code explains. Task implementers, task reviewers and the final check run one at a time within a project and measure speed.

1. Run up to three rounds of correctness review followed by implementation.
2. Run up to three rounds of architecture and cleanup review followed by implementation. Skip this after a repair.
3. Squash any build review fixes into a separate commit on top of the last task. Skip the commit if the tree did not change.
4. Run the [final check](#final-check).

Each stage ends early when clean. The completed build review determines which defects remain for acceptance, the pull request and project status. Earlier task verdicts remain in history. Review work has separate conversations, findings, usage and logs. It does not consume a task number.

### Parallel build reviews

The project's reviewer checks numbered tasks alone, including disputed findings. For every full build correctness and cleanup round, Claude, Codex and agy independently inspect the same checkpoint. Each reviewer starts a fresh conversation in a separate disposable checkout. Usage, logs and reports are recorded separately. Each validated report is saved independently. A pause or restart interrupts only outstanding turns. A failed or quota-limited reviewer leaves the round pending. On retry the worker revalidates successful reports and runs the missing checks. A suspended reviewer resumes its own conversation for the same checkpoint, stage and round. Other reviewers and later rounds never inherit that session. A missing CLI requires attention. Simulated reviews stay local.

Each finding retains the agent name and its own response ID. Whenever a round has findings, the project's implementer receives every reviewer summary and finding in a separate session. It groups duplicates, checks conflicting claims against the product, implements justified changes once and responds to every ID. The implementer can address findings in previously unchanged files. It follows the current design, including approved corrections. Changes to explicit restrictions need an owner decision. The number of reviewers supporting a finding does not determine its validity. A clean round ends the stage. Round three includes a final response when there are findings. The implementer must verify its changes and report any gaps. There is no fourth review. Findings marked fixed close, and disputed findings from that round remain open for the final check.

### Cleanup review

The cleanup reviewer looks for ways to reduce complexity, make modules easier to change independently, remove redundant or stale code and tests, and improve file and directory layout. Each pass examines the repository's architecture, including module responsibilities, dependency direction and shared state. Each finding explains a concrete maintenance cost and proposes a small change that preserves the approved design, documented interfaces and distinct test coverage.

Changes must not alter behavior. From the second cleanup review on, the reviewer also runs the verification commands and checks that the cleanup broke nothing. Its findings are therefore of two kinds:

- **`cleanup`**: something could be simpler. If still open at the end, it is recorded, and the build review can still be `done`.
- **`defect`**: the cleanup broke something. If still open at the end, the build review is `done_with_issues`.

Findings from the correctness stage are always defects. The cleanup reviewer is told which are still open and doesn't repeat them.

Each cleanup reviewer starts independently of the correctness conversations.

### Rules

- **Only material issues merit a finding.** Correctness findings identify a violated requirement or contract, a realistic trigger and the impact, supported by a reproduction, a failing test or a concrete code path. Rare serious failures still qualify. Architecture findings identify a specific maintenance cost worth the risk of changing the code. Reviewers omit cosmetic preferences and speculative concerns. They apply the same threshold to prior findings on each pass. An empty list ends the stage.
- **The implementer may dispute a finding** with a reason. When another round follows, reviewers reassess the dispute and either drop the finding or report it again.
- **The reviewer cannot change code.** Edits by a task reviewer are undone before the next turn in the candidate, or when the project stops.
- **A build does not touch the owner's checkout.** `repo/` can hold the only copy of files that Git ignores, such as local settings, so agents work in `candidate/` and resets apply only there. `repo/` changes once, by a fast-forward to the finished build. Git refuses that if it would overwrite an ignored file. Agents are not sandboxed, so this prevents accidents, not deliberate access.
- **The approved revision stays frozen.** An implementation checkpoint with declared design edits waits for a separate correction review, including on the final response of any stage. The project reviewer checks the proposed checkpoint in a disposable checkout. Approval advances the original implementation result, including its finding responses. Rejection leaves the previous checkpoint and findings in effect and repeats the turn with feedback. Three consecutive rejections stop the loop for owner guidance. An owner decision pauses the project until the owner approves or rejects the proposal, or discards the build.
- **Conversations are scoped to a task or a build review.** Each role starts fresh for the integrated build. The task reviewer and task implementer keep their own conversations between rounds. Full build reviewers start fresh each round. The build implementer keeps its own session across fixes.
- **A numbered task still gets a review after an implementation without changes.** The task may already be satisfied or every finding disputed.

## Final check

After the build reviews, the engine runs the verification command, if there is one, on the candidate for up to `CHECK_TIMEOUT`, and records the diff from the starting version. Without a command, nothing is measured and the reviewer relies on the journeys and tests it runs.

The configured reviewer then checks the reviewed commit with a fresh conversation in a disposable checkout. It compares the result with the starting version, checks the brief or every selected item, the owner's answers and the approved design against integrated behavior, and reports concrete observations and a guide for the owner to verify them. For a first build from scratch, the starting version is an empty commit. A malformed response follows the regular retry policy.

| Verdict | Assisted | Delegated |
|---|---|---|
| Pass | Accepted | The owner decides |
| Fail | Repair, at most three times, then the owner decides | The same |
| Inconclusive | The owner decides | The same |

A failed verification command, including one that runs into the timeout or leaves an invalid screenshot, an empty diff and defects that the build review left open turn any other verdict into a failure. An empty diff isn't repaired. It means that the changes cancel out, because a build in which no task changed anything [ends earlier](#full-build-reviews).

A repair is one added task with the report as its instructions, which are saved so that a restart can resume it. It starts from the reviewed commit. Anything that the owner left in the candidate while trying it out is discarded, including files that Git ignores. The same happens before a rerun of the final check and before a revised design is committed. The repair receives task correctness checks followed by a build correctness review of the repair and another final check. Requested changes run the same way, unless they need another design.

The owner can accept a result with known defects: open findings and a failed final check don't prevent it, and the pull request lists both. A failed verification command and an empty diff do.

A simulated reviewer cannot approve a real build, so its pass counts as inconclusive. The latest report stays with the batch. Earlier attempts remain in Turns.

## Acceptance

Accepting fast-forwards `repo/` to the candidate's reviewed commit and records it as the accepted version. If the branch has moved or has local changes, the project stops with an error until the owner has saved them elsewhere and retries. Repeating the step after a crash does nothing, even if the owner has gone on working there. If Git was not allowed to delete a file, the step fails and names it. A failed step can be discarded only while `repo/` doesn't have the build.

Rejected and discarded work stays in the history with its comparison and never becomes a baseline.

## Publishing and syncing

Accepting never publishes. The owner's command **Publish accepted changes** delivers all accepted builds that are still local.

| Project | Outcome |
|---|---|
| From scratch | Nothing to publish; the work is on `main` in the project folder |
| GitHub repo, real agents | The branch stays local unless the creator opted in to pushing and opening a pull request |
| GitHub repo, any simulated role | Dry run: store the title and body, push nothing. With `ALLOW_SIMULATED_DELIVERY=true`, use the same choice as real agents |
| Other git source | The work stays on its local branch |

The pull request body contains the design summary, the task list, any unresolved defects and a final check that failed. It is a draft if there are any, or a regular pull request with the same list if the repo does not support drafts. Open cleanup suggestions stay in the project history. When several accepted builds are published together, the body lists each with its changes, and the defects that the last one left open.

Before pushing, the server checks for an open pull request from the same repository and work branch to a different base. It checks again after pushing and reports if the branch was already published when a conflict arose. It pushes the saved accepted commit by SHA, including on retries, without switching the local branch. If that commit is unavailable, it stops. A retry reuses an open pull request only when its repository, head and base match. When reusing a pull request, the server replaces the previous generated summary and preserves manual notes and edited titles. If the old summary itself was edited, the new one appears above it. New defects move the pull request to draft where supported. Clearing the defects leaves an existing draft for a human to mark ready.

**Sync with upstream** merges the source branch into the accepted branch. A merge that the disk can't represent, such as two names that differ only in case, is refused like a conflict. Sync records its target before promotion for restart recovery.

Both commands are available between builds. During a session of discovered work, publishing is also available while it waits for a selection. They run beside the session, which keeps its stage. A failed one can be stopped.

## Human actions

| Action | Allowed when | Effect |
|---|---|---|
| Start new work | `completed`, `finished` | Archive the last build. The owner's brief goes to `planning`; discovered work starts with an inspection |
| Submit answers | `planning`, `waiting` | `active` |
| Approve | `approval`, `waiting` | Phase `breakdown`, `active` |
| Request changes | `approval`, `waiting` | Phase `planning`, `active` |
| Select, defer or dismiss proposals | A session waits for a selection | A selection starts one build |
| Accept, reject, request changes or rerun the final check | A result waits for a decision | See [final check](#final-check). Accepting requires a passing verification command and a diff |
| Discard | Any work under way, until its acceptance starts | Stops the turn and returns to the last accepted version |
| Publish or sync | See [publishing and syncing](#publishing-and-syncing) | |
| Pause | `active` | Stops the current turn now and keeps its unfinished work; `paused` |
| Resume | `paused` | `active`; a stopped turn continues in its session |
| Discard unfinished work | `paused`, with a stopped turn to continue | Restores the checkpoint; the project stays `paused`, and the turn starts over in a new session |
| Retry, with optional guidance | `failed` | `active`; guidance is added to the next prompt |
| Cancel | `setup` | Gives up the project for good. The folder is kept |
| Continue an agent now | A turn waits for its usage limit | Ends the wait for that agent in all projects, for a limit that was reset early. If the limit still applies, the agent is held again without consuming an attempt |
| Edit name or notes | Always | No effect on the workflow; if anything changed, the timeline says who did it, and for a name the old and new one |

In a parallel review, completed reports remain available when the round resumes. Any other combination is rejected with a conflict error.

## History

Nothing said during a project is overwritten or deleted, including after work is rejected or discarded. The history contains:

- Every question round, with the answers given
- Every design revision, with each comment and the planner's response to it, and who approved it
- Each task implementation with its review, and each full build review with its reports, findings and implementer response
- Each failure that stopped the project, and the guidance given when retrying. When a failure occurs during a task, the entry names the task

## Failures

| Problem | Response |
|---|---|
| Agent crashes, times out or returns invalid output | Retry the turn automatically, up to three attempts in total, then `failed`. After invalid output, the retry prompt includes what was wrong |
| Agent hits a usage limit | Hold all turns for that agent until one minute after the reported reset. With no reset time, use `LIMIT_COOLDOWN` (default one hour). The project stays `active` and shows when it will continue without consuming an attempt |
| Agent is unavailable (not installed or logged out) | `failed` straight away, naming the agent. If it was to continue a suspended turn, that work is kept for **Retry** |
| One build reviewer fails while another waits for its usage limit | The waiting reviewer gives up its place, so that the retry or the failure isn't delayed. It continues in the next attempt |
| Implementer reports it is blocked | `failed` straight away, with its reason. Retry with guidance is the expected response |
| Network error in clone, push or pull request | Same three attempts, then `failed` |
| Rejected credentials or missing permission | `failed` straight away |

Failed attempts do not use up review iterations, but their time and cost are recorded and included in totals. The same goes for turns stopped by a pause or a discard. A failure affects only its own project.

## Restart

On startup, agents that a killed server left running are stopped ([as far as they can be found](README.md#known-limits)), any turn recorded as queued or running is marked `interrupted`, and the engine continues every `active` project by computing its next action as usual.

At startup, the server also removes copies that it was still making when it was killed. It keeps one that contains both a new and a previous folder, since that can be the only copy.

Before changing the candidate, the worker records a pending reset. It clears the marker once the database accepts the corresponding commit or the candidate has been restored. Discarding a paused turn undoes its edits. If cleanup failed, a restart retries it from the saved state.

A usage limit, a pause and an orderly shutdown suspend the turn when the CLI supplied a session ID. The next invocation reuses its checkout, output folder and usage baseline. The worker matches the kind of turn, task, round, reviewer and checkpoint before sending `Continue.` After a pause or shutdown, the prompt first says that the turn was interrupted and its commands were stopped. If the session was started by an earlier turn, the prompt also names the file with the instructions, because the agent may not have received them. Locks that stopped git commands left behind are removed. Only the newest attempt that started counts, so one that failed because the agent was unavailable changes nothing. If a later one in the queue had already prepared a clean checkout, the turn continues there with complete instructions. A scope check starts over instead, because the draft may have changed.

If the server was killed during a turn, that turn starts over from the checkpoint in a new session, because something it started may have gone on working and the old session remembers work that is undone. This also applies to a turn that had been resumed.

A pause or shutdown can also arrive after the agent has finished but before the result is saved. The checkout is therefore only cleaned up after that, and the turn continues with its finished work. If the turn had failed instead, the failure is recorded even if the pause came just before it, so that the next attempt learns what was wrong.

The worker checks the checkout and output folder before resuming. The project's branch may have commits on top of the checkpoint, made by the agent or by the server when it saved the work. The agent may also have switched to another branch. If either is unavailable, it prepares a clean checkout and sends complete instructions with the new output path. If only the CLI session is missing, the adapter starts a new session with full instructions to inspect the retained work. Ordinary failures still trigger checkout cleanup.
