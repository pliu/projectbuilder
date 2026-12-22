# Workflow

## State

Every build tracks two independent values.

- **Phase**: where it is in the process.
- **Run state**: whether anything is happening.

| Run state | Meaning |
|---|---|
| `active` | The engine has work to do |
| `waiting` | The owner must answer questions, review a design, choose a proposal or evaluate a result |
| `paused` | The owner paused work |
| `failed` | It stopped on a problem and needs a human to retry or cancel |
| `finished` | The build has completed or was cancelled |

Keeping these separate avoids a status for every combination, such as "paused during planning".

An optional improvement session tracks its own stage. During assessment the build phase is `completed` while the run state can be `active` or `waiting`. Use the [available operations](05-api.md#improvement-commands) to decide which controls to show.

## Phases

```
 setup --> planning --> approval --> breakdown --> implementation --> delivery --> completed
              ^            |
              +-- feedback-+

 completed -- new brief --> planning
 any phase before completed --> cancelled
```

| Phase | What happens | Ends when |
|---|---|---|
| `setup` | Create the project folder, then initialize or clone the repo | The repo is ready |
| `planning` | The planner asks questions or writes the design | A valid design revision exists |
| `approval` | The owner or delegated reviewer checks the design | Approved, or feedback returns it to `planning` |
| `breakdown` | Commit the approved design, then the planner writes the task documents | Valid task documents exist |
| `implementation` | Implement and review each task, then evaluate the whole product | The review allows delivery or the improvement cycle takes over |
| `delivery` | Push and open a pull request, if applicable | The outcome is recorded |
| `completed` | The result is available | A new brief starts another build |
| `cancelled` | Work has stopped | Terminal |

## Setup

**From scratch:** run `git init` with branch `main` and make an empty first commit. Work happens on `main`.

**From an existing repo:** clone it, record the base commit, and create the branch `projectbuilder/<slug>-<suffix>`. The base branch is the repo's default unless the user names another.

These are checked when the project is created, so mistakes surface in the form and not at the end:

- The repo is reachable, has at least one commit, and contains the named base branch.
- If delivery will open a real pull request, a GitHub token is configured and can push to the repo.
- The base branch is not named `projectbuilder`, and neither is any branch of a repo that the result is pushed to. Git can't have both that branch and the work branches below its name.

After cloning, `setup` accepts an existing `docs/architecture/<slug>/` directory. It stops before running any agents if that path or either parent is a file, a link or a submodule.

## Continuing a completed build

A new brief goes straight to planning. The project keeps its ID, checkout, work branch, original delivery target and agents. The server checks that the request names the completed revision and that the checkout is clean at its saved final commit. It checks again at approval and immediately before publishing the design. Branch changes, local commits, files hidden only by local exclusions, populated submodules and any local files in the design directory require attention. Ignored dependency folders elsewhere can stay.

The planner begins a new conversation with the new brief, the last accepted brief and access to the accepted code and design when available. It writes a full replacement design. Breakdown plans only the requested changes. Question, revision and task numbers keep increasing. The approval creates a commit even when the design text is identical. The first task starts from this design commit. Earlier tasks stay in history and are excluded from the current progress and delivery summary.

## Improvement sessions

The [owner guide](../../README.md#improve-a-completed-project) covers strategies, limits and verification. Two entry points share the same cycle.

- A completed project begins at `Snapshot.Accepted()`. Rejected and discarded attempts keep their build numbers but never supply the next baseline.
- A Git import with a mission runs normal repository setup first. Its checked-out commit is the baseline until the first acceptance. An assessment alone creates no build, tasks or design. Selecting the first proposal starts Build 1.

| Stage | What happens | Next step |
|---|---|---|
| Start cycle | Reuse the remaining ranking when eligible | Choose directly from the backlog or inspect and rank |
| Inspect and rank | The reviewer inspects the baseline and the planner ranks up to ten proposals | End if none qualify. Otherwise the owner chooses, or delegation picks the first eligible proposal |
| Prepare | Run the owner's check in a fresh clone and create `candidate/` from the baseline | Turn the proposal into a brief |
| Build | Reuse planning, design approval, breakdown, implementation and task reviews | The full build reviews lead to measurement. Ordinary builds get a final product review before delivery |
| Measure and evaluate | Compare the candidate with the baseline, excluding the design directory | Review evidence, rerun checks, reject or accept. A failed check, empty diff or unresolved defect blocks acceptance |
| Promote | Fast-forward the clean accepted checkout in `repo/` to the candidate commit | Start another cycle from the new baseline or finish |
| Publish | An explicit request delivers outstanding accepted changes to GitHub or previews the PR | A later manual delivery also includes pending changes |

[Backlog selection](../../internal/project/backlog.go) uses the same transition for a new session and a new cycle. After acceptance or rejection, carry open and deferred proposals forward in rank order if the mission, strategy, scope and resulting baseline match. A ranking lasts five cycles including the first. Only open high- or medium-priority items qualify for reuse and delegation. A fresh ranking replaces the queue. The critic and ranker receive the latest status for each of up to 20 recent proposal IDs. The planner verifies older evidence against the checkout. Comparison data and verification checks stay with their original cycle.

The engine checks limits before another turn or verification command and again after ranking and evaluation. An expired deadline ends ranking without consuming an idea. At evaluation, a limit prevents another turn while preserving a completed decision. A failed check during a rerun still blocks acceptance if the evaluator cannot run.

### Where decisions live

- `internal/project` owns the rules. [Improvement policy](../../internal/project/improvement_policy.go) determines reviewer authority, verification vetoes and what happens at a limit. `AllowedImprovements` lists the operations that `Apply` accepts for the current version. `Next` chooses one engine action and `Advance` records its outcome. A cycle stores the evidence and decision. A build stores the work and its history boundaries.
- `internal/engine` runs the chosen action. `workspace` owns checkout paths, recovery markers and screenshots. `gitops` checks and moves commits. `roles` prepares prompts, parses agent output and formats the pull request.
- `internal/control` loads the snapshot and commits versioned changes. SQLite writes the current cycle with the project. Earlier cycles move to `improvement_history` in the same transaction. The project list uses build numbers and decisions to skip abandoned attempts without reading archived evidence. Runs carry a session and cycle for cost accounting and a build number for conversation ownership. Steering and stopping after a cycle leave the current turn valid. Pausing or discarding invalidates it.

Retry prompts select attempts by build for manual work and by session and cycle for improvements. The scope reviewer and candidate evaluator receive only the current build’s answers. A late planner result still records its usage. SQLite only saves its conversation if that build is still current. Within one build, retries continue the same conversation. Session cost tracking includes failed and interrupted turns. Unknown prices are reported separately.

## Planning

Each planner turn starts with a fresh checkout at the recorded base commit. Breakdown uses the design commit. The conversation can resume across turns. Files created in the checkout are discarded when the turn ends.

Each planner turn receives the brief, every question and answer for this build, and, after feedback, the previous design and all comments with their earlier responses. On import, assessment and planning check existing architecture documents against the code. The planner builds on a prior ProjectBuilder design or extends compatible custom documents, retaining relevant decisions and links. Importing a design does not count as approving a revision.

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

1. Copy the frozen documents to `docs/architecture/<slug>/` in the repo. For paths present at import and omitted from the approved list, restore their latest accepted versions from the Git index. Verify that the commit contains exactly the approved and preserved paths in this directory. Extra files in the draft folder stay out of Git. A later revision can still retire documents created after import by omitting them.
2. The planner splits the design into ordered tasks, each in its own document, written for an agent that has seen nothing else.

Tasks must be ordered so that each one builds on finished work. The repo should build and pass its tests after every task.

## Implementation

### Task correctness

For each numbered task, the implementer makes the initial change and the server saves a checkpoint. The first correctness review compares that checkpoint with the task's starting commit. Each subsequent review checks the diff from the preceding checkpoint, all previous findings and disputes, and any new regressions. Reviewers run focused checks and expand verification as needed. Even an empty diff requires judgment on disputed findings.

The loop ends when clean or after three reviews, including the first. Between reviews the implementer must fix or dispute every finding. The server squashes the task's changes into one commit and moves to the next task. No task starts a cleanup stage.

### Full build reviews

Finalizing the last task starts a separate repository-wide review in the same transaction. On every correctness and cleanup round, each reviewer inventories tracked files and inspects every area, including unchanged modules unrelated to the current build. The reviewer reports pre-existing problems as well as regressions and summarizes coverage, verification and any gaps. Correctness checks cover user journeys, cross-module behavior, failure paths, existing contracts and the requirements in the brief, owner answers and approved design. After a repair, it reassesses open defects from the latest full review and subsequent tasks. Reviewers, the build implementer and the final evaluator receive this build’s inline repair instructions. Optional cleanup suggestions stay in history and are excluded from the final evaluation. The diff from the design commit to the current checkpoint helps reviewers identify regressions. An empty diff still requires a full audit.

1. Run up to three rounds of full correctness review followed by implementation.
2. Run up to three rounds of full architecture and cleanup review followed by implementation.
3. Squash any build review fixes into a separate commit on top of the last task. Skip the commit if the tree did not change.
4. Evaluate the result or measure and evaluate the candidate.

Each stage ends early when clean. The completed build review determines which defects remain for acceptance, delivery and project status. Earlier task verdicts remain in history. Review work has separate conversations, findings, usage and logs. It does not consume a task number.

### Parallel build reviews

Claude checks numbered tasks alone, including disputed findings. For every full build correctness and cleanup round, Claude, Codex and agy independently inspect the same checkpoint. Each reviewer starts a fresh conversation in a separate disposable checkout. Usage, logs and reports are recorded separately. Each validated report is saved independently. A pause or restart interrupts only outstanding turns. A failed or quota-limited reviewer leaves the round pending. On retry the worker revalidates saved successful reports for that build review, stage and iteration and runs the missing checks. A missing CLI requires attention. Simulated reviews stay local.

Each finding retains the agent name and its own response ID. Whenever a round has findings, Codex receives every reviewer summary and finding in its separate implementer session at `xhigh` effort. It groups duplicates, checks conflicting claims against the product, implements justified changes once and responds to every ID. Codex can address findings in previously unchanged files. It must preserve the approved design and request an owner decision if a necessary fix conflicts with explicit restrictions. The number of reviewers supporting a finding does not determine its validity. A clean round ends the stage. Round three includes a final response when there are findings. Codex must verify its changes and report any gaps. There is no fourth review. Findings marked fixed close, and disputed findings from that round remain open for evaluation.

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
- **The reviewer cannot change code.** After its turn, the repo is reset to the checkpoint.
- **Agents cannot change the approved design.** The design directory is restored before each checkpoint. If the design can't be implemented as written, the implementer reports that it is blocked.
- **Conversations are scoped to a task or a build review.** Each role starts fresh for the integrated build. The task reviewer and task implementer keep their own conversations between rounds. Full build reviewers start fresh each round. The build implementer keeps its own session across fixes.
- **A numbered task still gets a review after an implementation without changes.** The task may already be satisfied or every finding disputed.

## Final product review

For a standard build, `Next` selects `EvaluateProduct` after the build reviews. This uses the configured reviewer with a fresh conversation and a disposable checkout of the final reviewed commit. The reviewer checks the brief, owner answers and approved design against integrated behavior and reports concrete observations. A simulated reviewer on a real build cannot grant automatic approval. A candidate uses `EvaluateCandidate` instead, combining the same journey checks with its baseline comparison and proposal criteria.

A successful turn records its verdict, evidence and commit in the same transaction as the state change. A pass starts delivery. Fail and inconclusive keep the project in `implementation` with state `waiting`. The owner can ask for another review or add a repair task. Only an inconclusive verdict permits explicit delivery approval. A malformed response follows the regular retry policy.

Repair instructions are saved with the task so a restart can resume it. The checkout must be clean at the reviewed commit before starting a repair. The repair receives task correctness checks followed by fresh full build reviews and another product evaluation. The latest report stays with the build when it is archived. Earlier attempts remain in Turns. Retrying delivery uses the same saved commit and does not repeat the evaluation.

## Delivery

| Project | Outcome |
|---|---|
| From scratch | Nothing to do; the work is on `main` in the project folder |
| GitHub repo, real agents | Keep the branch local unless the creator opted in to pushing and opening a pull request |
| GitHub repo, any simulated role | Dry run: store the title and body, push nothing. With `ALLOW_SIMULATED_DELIVERY=true`, use the same delivery choice as real agents |
| Other git source | The work stays on its local branch |

The pull request body contains the design summary, the task list and any unresolved defects. It is a draft if there are any, or a regular pull request with the same list if the repo does not support drafts. Open cleanup suggestions stay in the project history.

Before pushing, the server checks for an open pull request from the same repository and work branch to a different base. It checks again after pushing and reports if the branch was already published when a conflict arose. A retry exports the saved commit without switching the local branch. When reusing a pull request, the server replaces the previous generated summary and preserves manual notes and edited titles. If the old summary itself was edited, the new one appears above it. New defects move the pull request to draft where supported. Clearing the defects leaves an existing draft for a human to mark ready.

Delivery pushes the saved final commit by SHA, including on retries. If that commit is unavailable, delivery stops. A retry reuses an open pull request only when its repository, head and base match. A conflicting target requires attention.

## Human actions

| Action | Allowed when | Effect |
|---|---|---|
| Continue building | `completed`, `finished` | Archive the completed build and return to `planning`, `active` |
| Submit answers | `planning`, `waiting` | `active` |
| Approve | `approval`, `waiting` | Phase `breakdown`, `active` |
| Request changes | `approval`, `waiting` | Phase `planning`, `active` |
| Decide product review | `implementation`, `waiting` with `product_review` allowed | Request a fix, rerun the review, or approve an inconclusive result |
| Pause | `active` | Stops the current turn now; `paused` |
| Resume | `paused` | `active` |
| Retry, with optional guidance | `failed` | `active`; guidance is added to the next prompt |
| Cancel | The unfinished build named in the request | Stops the turn and keeps the folder at the last accepted commit |
| Edit name or notes | Always | No effect on the workflow; if anything changed, the timeline says who did it, and for a name the old and new one |

Pausing discards work still in progress. Completed reports remain available when the round resumes. Any other combination is rejected with a conflict error.

## History

Nothing said during a project is overwritten or deleted, including after it completes or is cancelled. The history contains:

- Every question round, with the answers given
- Every design revision, with each comment and the planner's response to it, and who approved it
- Each task implementation with its review, and each full build review with its reports, findings and implementer response
- Each failure that stopped the project, and the guidance given when retrying. When a failure occurs during a task, the entry names the task

## Failures

| Problem | Response |
|---|---|
| Agent crashes, times out or returns invalid output | Retry the turn automatically, up to three attempts in total, then `failed`. After invalid output, the retry prompt includes what was wrong |
| Agent hits a usage limit | Hold all turns for that agent until the limit resets, or for one hour if no time is given. Not counted as an attempt; the project stays `active` and shows when it will continue |
| Agent is unavailable (not installed or logged out) | `failed` straight away, naming the agent |
| Implementer reports it is blocked | `failed` straight away, with its reason. Retry with guidance is the expected response |
| Network error in clone, push or pull request | Same three attempts, then `failed` |
| Rejected credentials or missing permission | `failed` straight away |

Failed attempts do not use up review iterations, but their time and cost are recorded and included in totals. The same goes for turns stopped by a pause or cancel. A failure affects only its own project.

## Restart

On startup, agents that a killed server left running are stopped ([as far as they can be found](README.md#known-limits)), any turn recorded as queued or running is marked `interrupted`, and the engine continues every `active` project by computing its next action as usual.

Before changing the checkout, the worker records a pending reset. It clears the marker once the database accepts the corresponding commit or the checkout has been restored. A stopped turn loses any unaccepted edits. Wait for the recovery notice to clear before editing the checkout. If cleanup failed, a restart retries it from the saved state.

Before an implementer or reviewer turn, the repo is reset to the last checkpoint, so a half-finished turn leaves nothing behind. The turn is then repeated from the beginning. If it continues a conversation, the prompt says that the repo was reset, because the agent may remember edits that no longer exist. Automatic retries work the same way. A project that a human has stopped may have no next turn, so startup also finishes a reset that failed or was cut off. Resuming an interrupted turn midway would save some agent time and can be added later, since conversation ids are already stored.
