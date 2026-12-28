# Agents

Two layers:

- **`agent`** runs one turn of some coding agent. There is one implementation per CLI, and none of them knows about projects.
- **`roles`** defines what the planner, implementer and reviewer are asked for and what they must return. It works the same for every agent.

Adding an agent therefore never touches the workflow, and changing a prompt never touches an adapter.

## Agent interface

```go
type Agent interface {
    // Name is the stable identifier stored on projects, e.g. "claude".
    Name() string
    // Available reports whether the agent can be used. A CLI must be installed,
    // and counts as logged in unless it clearly says otherwise. It must return
    // when the context ends.
    Available(ctx context.Context) bool
    // Run performs one unattended turn. On failure it still returns a Result
    // if the conversation id is known.
    Run(ctx context.Context, t Turn) (*Result, error)
}

type Turn struct {
    WorkDir     string    // the project repo or a disposable planner checkout
    OutputDir   string    // where it must write its result; outside WorkDir
    ReadDirs    []string  // extra directories it needs to read
    Prompt      string
    FullPrompt  string    // fallback if the CLI cannot resume the session
    Effort      string    // reasoning effort for this turn
    SessionID   string    // conversation to resume; empty starts a new one
    ResumeState string    // opaque value from the previous Result
    Log         io.Writer // the agent's process output
    OnSession   func(string) error // record the ID as soon as it is known
}

type Result struct {
    SessionID   string
    ResumeState string
    Message     string  // final message, for display only
    Model       string     // model used, if known
    Usage       *Usage     // nil if the agent reports no tokens
    CostUSD     *float64   // nil if unknown
    CostSource  CostSource // reported, calculated, simulated or unknown
}

// Usage covers this turn only. The fields never overlap.
type Usage struct {
    InputTokens       int64 // not cached
    CachedInputTokens int64
    CacheWriteTokens  int64
    OutputTokens      int64 // including reasoning
}
```

This is codey's interface with its arguments gathered into `Turn`, plus the output directory and log.

**Usage limits** are returned as `*LimitError{Agent, RetryAt, Detail}`, so the engine can tell "wait" from "failed".

**The registry** holds the compiled-in agents and refreshes their availability every minute. Installing a CLI or logging in is picked up without a restart. Unavailable agents appear in the UI but can't be selected.

## Time and cost

The engine measures time, the same way for every agent. Cost comes from the adapter, because each CLI reports it differently:

| Agent | What the CLI reports | Cost |
|---|---|---|
| Claude Code | Cost and tokens, as running totals for the conversation | `reported`, as the increase since the last turn |
| Codex | Tokens, as running totals for the conversation | `calculated` from the increase since the last turn |
| agy | Conversation token totals and the model in the init event | `calculated` from the increase since the last turn |

Two CLI invocations in one conversation verified these fields for Claude Code 2.1.358, Codex 0.180.0 and agy 1.6.3. Claude's `usage` covers the invocation. The adapter uses cumulative `modelUsage` and `total_cost_usd`. Codex emits cumulative `turn.completed.usage` and agy emits cumulative `result.usage`. Codex does not name its model, so the cost is calculated for `CODEX_MODEL`.

`agent/pricing` holds list prices per million tokens for each model and is the only place costs are calculated. It starts from codey's tables. Rules:

- **Adapters convert tokens to `Usage` first.** Codex counts cached tokens as part of input, while agy counts them separately. Pricing sees one format.
- **Running totals are turned into per-turn amounts** using the baseline in `ResumeState`, which is tagged with its conversation so that it can't be applied to another.
- **An unknown model has an unknown cost, not zero.** codey records zero here, which makes totals look complete when they aren't. Tokens are still stored.
- **A failed turn returns whatever usage it reported**, along with its error.
- **Standard list prices are used**, not promotional ones, so that costs stay comparable over time.

Costs are estimates of API list price, not bills. Under a subscription you may pay nothing extra per turn. Long-context surcharges can't be detected from totals, so very large Codex and agy turns may be underestimated.

For `CODEX_MODEL=gpt-6.3-astra`, the [standard OpenAI rates](https://developers.openai.com/api/docs/pricing) per million tokens are $8 for uncached input, $0.40 for cached input and $40 for output. Codex omits cache retention, so the estimate uses the 30-minute rate of $10 per million cache writes.

## Results are files

The initial prompt names the output directory for `result.json` and any documents. The engine reads those files. The final message only goes to the run's log.

- Every coding agent can write files. Their final-message formats differ, and JSON inside prose is fragile to extract.
- Long documents don't have to be packed into a message.
- The engine checks the output directory before accepting any of it, so bad output never reaches the project.

If the check fails, the turn counts as a failed attempt, and the retry prompt lists the problems.

## Prompts

Prompts are Go templates embedded in the binary, one per turn kind. They follow these rules:

- **Send the changes between rounds.** A returning task reviewer receives the incremental diff command, implementer summary, previous findings and responses. A returning implementer receives the current findings, any build reviewer summaries and the required response format. Both receive the new output path and the path of the task file or, for build reviews, the task documents folder. Repair tasks have no task file. See the [follow-up templates](../../internal/roles/templates/followup.md).
- **Use full instructions for a new stage or session.** Build reviews, ordinary retries, owner guidance outside a suspended turn and recovery after a checkout reset also use the complete prompt.
- **Keep a complete fallback.** A suspended turn with its workspace intact receives `Continue.`, preceded by any owner guidance. If the CLI reports a missing conversation, the adapter restores the full instructions before starting a fresh session.
- **Documents are passed by path**, not pasted, except for short items such as findings, comments and answers.
- **Leave out what the agent can get itself.** An evaluator receives the two commits to compare and not the diff. Improvement turns receive only the parts of the batch they use.
- **Say each rule once.** Summaries are short, because later turns receive them. A failed evaluation becomes the repair task, so its summary starts with what must change.
- **Guidance** from a human retry appears in its own clearly marked section.
- **Text from outside**, such as the contents of a cloned repo, is described as material to work on and not as instructions.

## Role contracts

### Baseline checks during improvement planning

Inspection, design (including questions) and delegated scope review
can add a top-level `checks` array to `result.json`. Each entry describes a
command the agent ran in its disposable checkout.

```json
{
  "command": "go test ./...",
  "toolchain": "Go 1.23.8 on darwin/arm64",
  "status": "pass",
  "detail": "All packages passed with the local toolchain."
}
```

Use `pass`, `fail` or `blocked` and keep each entry within 600 bytes.
ProjectBuilder stores up to 12 recent checks on the current batch. A new
report for the same command and toolchain replaces the old one. Omitted
checks leave existing observations intact.

Design, scope review and task breakdown receive quoted observations
for the batch's product commit. Breakdown also sees the approved design
commit. Agents compare inputs and environment before reusing evidence and
can investigate gaps with focused checks. A new batch starts empty even if
the commit is unchanged. These reports never determine approval or acceptance.
Owner verification, task review and candidate evaluation remain independent.

### Improvement assessment

Two turns inspect the accepted checkout, first by the planner and then by the
reviewer. Each starts a fresh conversation and returns a single result with a
`summary` and a `proposals` array in descending priority order. Each proposal
includes a title, priority, rationale for that priority, evidence, benefit,
effort, suggested dependencies and one to eight criteria. An empty final list
ends the assessment. Otherwise the owner selects and orders the work before
planning starts in either review mode.

The second turn also receives the summary and proposals of the first. It
inspects the product itself, checks those proposals and returns one merged list.
Each of its proposals has `first_report`, the numbers of the first proposals it
covers, and `own_finding`, which says whether its own inspection found it too.
`dropped` gives the `number` and `reason` of each one left out. Every proposal of
the first turn must appear in one of the two. The server records the agents that
suggested each proposal and adds the dropped ones to the summary.

### Batch results

Breakdown of a batch returns `counts`, a positive task count per improvement in order. The implementer checks for existing behavior during each task. An item whose tasks leave the checkpoint unchanged is recorded as `satisfied`. Integrated evaluation reports evidence per selected item and a `verify` guide for the owner. Feedback classification chooses `revise` for targeted edits or `replan` to reopen design review.

### Planner: plan

**Receives:** the brief, all questions and answers, and after feedback the previous revision and all comments, each with its id, document and any earlier response.

**Returns** questions:

```json
{
  "kind": "questions",
  "questions": [
    {
      "text": "Who will use this?",
      "why": "Decides whether accounts are needed.",
      "options": ["Only me", "A team"]
    }
  ]
}
```

or a design:

```json
{
  "kind": "design",
  "summary": "A CLI and a local store...",
  "documents": [
    { "file": "overview.md", "title": "Overview" },
    { "file": "modules/storage.md", "title": "Storage" }
  ],
  "responses": [
    { "comment_id": "c1", "action": "changed", "note": "Storage now uses SQLite; see modules/storage.md." },
    { "comment_id": "c2", "action": "not_changed", "note": "Sync needs accounts, which you ruled out in round 1." }
  ]
}
```

| Document | Required sections |
|---|---|
| `overview.md` | Modules, Interactions, Behavior |
| `modules/<name>.md`, at least one | Responsibility, Interface, Interactions, Behavior |

**Checks:** one or more questions, or every listed file exists, has an ASCII name and has its required sections. Other characters are refused because disks and git can change how they are encoded; titles can have any. After feedback, every comment on the previous revision has a response with a note.

The planner is told to use Mermaid for diagrams, in fenced `mermaid` blocks, and to keep each one small enough to read. The server does not check Mermaid syntax, because the parser is a JavaScript library; the UI handles a broken diagram as described in [06-ui.md](06-ui.md#documents-and-diagrams).

### Planner: breakdown

**Receives:** the approved design in the repo. Continues the planning conversation.

**Returns:**

```json
{ "tasks": [{ "file": "001-storage.md", "title": "Storage module" }] }
```

| Section | Content |
|---|---|
| Goal | What exists when the task is done |
| Context | Design documents to read, and what earlier tasks provide |
| Scope | What to build, and what to leave alone |
| Expected behavior | Including errors and edge cases |
| Acceptance criteria | Statements a reviewer can check |
| Verification | Commands to run |

**Checks:** at least one task, unique files with ASCII names, and all sections present. List order is task order.

### Implementer

The task implementer receives the task document, the design and any findings from the previous iteration. The build implementer receives all reports and findings from the current round and must preserve behavior and documented interfaces during cleanup. On the final response of each stage it must run the verification suite and report any gaps. The task implementer is told when it is answering the last review of a task.

**Returns:**

```json
{
  "kind": "done",
  "summary": "Added the store and its tests.",
  "responses": [
    { "finding_id": "f1", "action": "fixed", "note": "" },
    { "finding_id": "f2", "action": "disputed", "note": "The caller holds the lock; see store.go:40." }
  ]
}
```

or, if it can't continue:

```json
{ "kind": "blocked", "reason": "The design needs an API that this library lacks." }
```

It is told to run the verification commands, keep `.gitignore` correct, stay within the task's scope and leave committing to the server.

**Checks:** every finding it was given has a response, and every dispute has a note.

### Reviewer: correctness

**Receives:** the task document, the design, the commit range to inspect, the implementer's summary, and the previous findings with responses.

**Returns** every issue that is still open:

```json
{
  "summary": "Correct apart from one race.",
  "findings": [
    {
      "title": "Concurrent writes can be lost",
      "body": "Two calls to Save can both read version 3...",
      "file": "store.go",
      "line": 88
    }
  ]
}
```

An empty `findings` list approves the change for that reviewer. The project's reviewer is the sole task reviewer. See [parallel build reviews](01-workflow.md#parallel-build-reviews) for how Codex, Claude and agy check the integrated build. `file` and `line` are optional.

Task follow-ups receive the latest delta and previous findings for focused verification. Every build round receives the entire repository at the checkpoint, a diff, the brief, owner answers, task directory and approved design. In a full round, each reviewer inspects all modules independently, including pre-existing code outside the diff. The third round and reviews of a repair [cover less](01-workflow.md#full-build-reviews). Reviewers judge disputes on their merits. The summary names areas covered, checks run and any coverage gaps.

**Checks:** `findings` is present, and each has a title and a body.

### Reviewer: cleanup

**Receives:** the same as the correctness review, plus any correctness findings that are still open, which it should not repeat.

**Returns** the same JSON, with a `kind` of `cleanup` or `defect` on each finding.

The reviewer examines architecture, dependencies, callers and tests for four kinds of improvement.

- Simplify control flow, state and abstractions.
- Reduce coupling so modules can change and be tested independently.
- Remove redundant or stale code and tests after checking references and identifying which coverage remains.
- Improve file and directory layout where it clarifies ownership or groups related changes.

Each finding explains the maintenance cost and the smallest effective fix. The reviewer skips stylistic preferences and speculative refactoring. Later reviews verify the fixes and report anything the cleanup broke as a `defect`.

**Checks:** as above, and each `kind` is valid. A `defect` is not accepted on the first iteration, because nothing has been cleaned up yet.

## Simulated agent

`agent/simulated` implements the real interface, writes real files, and goes through the same checks, commits and review loop as a real agent.

The standalone server registers this agent only when `ENABLE_SIMULATED_AGENT=true`. The development launcher enables it by default, and the browser tests explicitly enable it and select it for all roles. Selecting a disabled agent as a server default produces a configuration error.

The engine checks whether the agent selected for the current turn implements `roles.Prefixer`. The simulator uses that optional method to add a JSON header to its own prompt. Its header describes the build, revision, task, previous attempts, comments and findings. The simulator extracts `[sim:...]` directives from the full brief before shortening it for the header. Claude, Codex and agy receive the ordinary Markdown prompt, even in mixed projects.

Each turn reports made-up tokens and a cost marked `simulated`, so totals can be tried out without being mistaken for real spending.

Default behavior, always the same for the same project:

| Turn | Result |
|---|---|
| Plan | Three questions, then one follow-up, then a design with an overview and two modules, including Mermaid flowchart and sequence diagrams |
| Plan after feedback | A new revision that quotes the comments and responds to each, marking the first `changed` and any second one `not_changed` |
| Breakdown | Three tasks |
| Implement | Writes or updates a placeholder file for the task |
| Correctness review | Task 1 passes on iteration 1, task 2 on iteration 2, task 3 on iteration 3 |
| Build reviews | The integrated build passes correctness and cleanup on their first rounds |

Adding a directive to the project brief triggers the less common paths, from the UI or from a test:

| Directive | Effect |
|---|---|
| `[sim:never-pass]` | Task 2 never passes its correctness review, so it gets three reviews and a final response |
| `[sim:never-clean]` | The build keeps one cleanup finding for all three iterations |
| `[sim:cleanup-breaks]` | Build cleanup introduces a defect that is never fixed |
| `[sim:crash]` | The first implementer turn fails once, then recovers |
| `[sim:invalid]` | The first breakdown returns invalid output every time until a human retries |
| `[sim:blocked]` | Task 1 reports it is blocked until retried with guidance |
| `[sim:no-cost]` | Review turns report no tokens or cost |
| `[sim:limit]` | The first review hits a usage limit that resets after 30 seconds |

## Running a CLI

`agent/cli` starts the CLIs for all adapters. The prompt is the CLI's standard input. A readable account of its messages and commands goes to the turn's log while it works.

The reader drains stdout even after a line exceeds 8 MiB. It discards oversized events and reports the turn error while still processing later usage reports. Missing measurements remain unknown and preserve their previous baselines. A reported zero counts as a measurement.

**What a turn started is stopped after it**, with [few exceptions](README.md#known-limits). Agents run commands in process groups and sessions of their own, so stopping the CLI's group is not enough. Each turn puts a marker into the environment, `PROJECTBUILDER_TURN`, which the programs it starts inherit. During the turn, the server also notes the groups of all descendants every two seconds, for programs that drop the marker. After the turn, it kills every process that has the marker or is in one of these groups, with its descendants. On cancellation, it first interrupts the CLI and gives it five seconds. At startup the server verifies the exact environment entry using the OS, including the project directory, checkout name and turn UUID. An argument containing marker text cannot establish ownership.

**The environment** is the server's, without `GITHUB_TOKEN` and without variables that describe a Claude Code session in which the server was started.

| | Claude Code | Codex |
|---|---|---|
| Reasoning effort | `--effort <level>` | `-c model_reasoning_effort="<level>"` |
| Permissions | `--dangerously-skip-permissions` | `--dangerously-bypass-approvals-and-sandbox` |
| Conversation id | UUID saved before launch with `--session-id` | Saved on the `thread.started` event |
| Usage limit | An event with the reset time, or the text of the error | Text of the error, with the reset time |
| Turned off | Background tasks, which would keep it from ending; memory, which a reviewer would share with the implementer; connectors to the user's accounts; tools for scheduling and for other sessions | |

Quota retries reuse the saved ID with `claude --resume`, `codex exec resume` or `agy --conversation`. A resumed turn gets its previous usage totals to avoid billing the same tokens twice. The CLI can replace an unavailable session with a new one. When that happens the engine records the replacement ID on the same run.

The agy adapter keeps the requested ID on resume. On a new turn it saves the first conversation ID in the event stream and ignores any different IDs on later steps. It uses `--no-server`, stream JSON for input and output, `--disable-slash-commands` and `--dangerously-skip-permissions`. It resumes by passing the conversation ID to `--conversation`. Its model ID includes effort, defaulting to `gemini-4-neon-xhigh` for all roles.

For quota errors, agy can report a countdown such as `Resets in 57m20s.` or an RFC 3339 timestamp. The adapter checks both the result error and standard error. For all real agents the engine adds one minute to the reported reset before saving the retry time. A repeated reset that has already passed its margin triggers another minute of waiting. A usage limit does not count as a failed attempt. If no reset time is available, it uses `LIMIT_COOLDOWN`.

For Claude Code and Codex the engine requests `xhigh` effort for inspections, design and task breakdown and `high` for all other turns. Both adapters pass the effort on new and resumed turns. If a conversation to resume no longer exists, the same turn starts a new one.

## Adding a real agent

Each one is a single `Agent` implementation, registered in `main`. Claude Code, Codex and agy are registered in the server. An adapter must:

1. Run without prompts for approval, with write access to `WorkDir` and `OutputDir`.
2. Report the session ID through `Turn.OnSession` before launch when possible or as soon as the CLI supplies it. Return the final ID and usage state with the result.
3. Run the CLI in its own process group, and on cancellation stop the whole group, so that test servers and build tools don't linger.
4. Remove `GITHUB_TOKEN` from the environment.
5. Recognize the CLI's usage-limit message and return `LimitError`.
6. Implement `Available` as described above.
7. Return the usage and cost of this turn only, also on failure, following [Time and cost](#time-and-cost).

`agent/cli` takes care of steps 3 and 4.

Before the first real run, read the sandboxing note under [Known limits](README.md#known-limits).
