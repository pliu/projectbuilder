# projectbuilder

projectbuilder takes a project from an idea to working code by directing coding agents. You describe what you want, answer the planner's questions, and review its design. Agents split the design into tasks, implement each one and check its correctness. Once all tasks are complete, reviewers check the whole build for correctness and cleanup.

It works with **Claude Code**, **Codex** and **Google Antigravity** (`agy`). Install and sign in to the CLIs you use. New projects default to Codex for planning and task implementation and Claude Code for critique, scope and final evaluation. These choices are configurable when creating a project. A [test simulator](#trying-the-less-common-paths) is available by opt-in. See [Adding an agent](#adding-an-agent).

## Running it

You need macOS or Linux, Git 2.39 or later, Make, Go 1.26 or later, and Node.js 24.15 or a later 24.x, or 26 or later, with npm.

```sh
make build
./bin/projectbuilder
```

Open <http://127.0.0.1:8090>. Press Ctrl+C to stop. Work in progress continues the next time you start it.

## A first project

1. Choose **New project** and enter a name. Start from scratch or choose **Existing git repo** and supply a URL or folder. Describe what should be built, or [start by assessing an existing project](#improve-an-existing-repository).
2. Answer the planner's questions. Leave one blank to let the planner decide.
3. Open the design and read its documents and diagrams. Comment on a document or on the whole design and choose **Request changes**, or choose **Approve**. The next revision starts with a response to each comment.
4. Watch the tasks being implemented, or leave. You can pause and resume while agents are working, and cancel until the project is completed. Pausing or cancelling restores the last saved checkpoint and discards unfinished edits from the interrupted turn. Wait for checkout recovery to finish before editing files. Save local edits elsewhere before resuming or retrying. ProjectBuilder checks the saved checkpoint before continuing. If the project stops on a problem, you can retry it with guidance.
5. Each task gets up to three rounds of implementation followed by correctness review. The first review covers the task. Follow-ups check the latest changes, findings, disputes and any regressions. The server commits the task and continues.
6. After all tasks, reviewers audit the entire repository for correctness, then for architecture and cleanup, with up to three rounds each. Every round includes unchanged modules and pre-existing issues, even outside the build diff. Codex responds to every round with findings, including round three. A clean review ends the stage immediately. The server commits any resulting fixes together.
7. The reviewer then evaluates the [finished product](#final-product-review). A pass continues to delivery. If the reviewer finds a gap or needs your judgment, the project waits for you.

**Who reviews the work?** Claude reviews each task alone. [Full build reviews](docs/architecture/01-workflow.md#parallel-build-reviews) run Claude, Codex and agy in parallel on every correctness and cleanup round. All three need access to the repository and available quota, including on existing projects. Codex consolidates the reports in its separate implementer session, makes justified fixes anywhere in the repository within your explicit restrictions, and explains disputes. Each round requires three reports. Completed reports can be reused when one reviewer needs a retry. Projects using the simulated reviewer keep their simulated review flow.

The other tabs keep everything that was said and done:

- **Tasks** has each task’s document and findings, plus links to the full build reviews.
- **History** has every question, comment, finding and response.
- **Turns** has the time, cost, prompt and log of every agent turn.
- **Activity** is a timeline.

For GitHub, enter an HTTPS or SSH URL. Without `GITHUB_TOKEN`, Git can use your saved HTTPS credentials or SSH key. Make sure Git can read the repo without prompting for sign-in. If you set a token, ProjectBuilder uses it for GitHub HTTPS access.

Changes stay local by default. To publish, set `GITHUB_TOKEN` before starting the server and select **Push a branch and open a pull request on GitHub** when creating the project. This choice applies to later builds too.

| Start | Result |
|---|---|
| Scratch | A new repo in the project's folder, on `main` |
| GitHub with pull requests enabled | A branch and a pull request |
| GitHub with a simulated role | A preview of the pull request. To publish, enable `ALLOW_SIMULATED_DELIVERY` and select the pull request option |
| Any other repo | A branch in the project's own clone. The original is not changed |

## Final product review

Initial builds and **Continue building** each include a final turn by the configured reviewer. It starts a fresh conversation in a disposable copy of the saved commit, reads the brief, answers and approved design, and checks how the parts work together. It should exercise representative journeys, run relevant tests and say what it could verify. The extra turn counts toward usage.

| Verdict | What happens |
|---|---|
| **Pass** | ProjectBuilder continues to normal delivery. |
| **Fail** | Delivery stops. Choose **Request fixes** or **Rerun product review**. |
| **Inconclusive** | You get the same choices. If you verify the result yourself, you can also confirm **Approve delivery**. With pull requests enabled this can push the branch and open or update a PR. |

**Request fixes** adds one task within the approved design. You can supply guidance. The repair gets the usual task correctness checks, followed by fresh build correctness and cleanup reviews and another product evaluation. **Rerun product review** rechecks the same saved commit without changing the code. A failure cannot trigger an unlimited repair loop.

The report and commit appear in **Overview**. **Turns** keeps every review attempt. On self-improvement runs the existing evaluator also checks whole-product behavior while comparing the candidate with the baseline. Each candidate gets one combined evaluation unless you request a rerun.

## Improve an existing repository

In **New project**, choose **Existing git repo**. Enter the address and an
optional base branch, then choose how to begin.

- **Build from a brief** is the default. Describe the change you already have in mind.
- **Improve existing project** starts with a mission and allowed scope. Leave
  delegation off to choose which proposal to build and review the design
  and result yourself. The [same limits and checks](#improve-a-completed-project)
  apply as for a completed project.

ProjectBuilder clones the selected branch and uses its current commit as
the baseline. Agents inspect the code, conventions, documentation and tests
before proposing work. No prior ProjectBuilder design is needed. The first
selected proposal starts Build 1 and creates the first design for review.

If `docs/architecture/<project>/` already exists, the planner reads it
alongside the code and proposes updates in the same folder. Review each
proposed document in full. Approval replaces files at matching paths.
Other files from the import, including diagrams and decision records,
stay in place across builds.

If the assessment finds no work, you can run another assessment or choose
**Continue building** to supply a first brief. If you reject the first
candidate, the next attempt still starts from the imported commit.
Accepted changes stay local until publication or a later manual delivery.
The original local folder stays untouched.

## Continue building

Open a completed project, choose **Continue building**, describe the next change, and choose **Start next build**. For example, after building a todo list, ask for email reminders. The planner reads the existing code and approved design. Review the updated design before implementation starts.

Each build starts at the latest accepted commit on the same branch. The project keeps its folder, agents and delivery settings. There is no need to push, import the repo again or create a second project. Projectbuilder checks for a clean checkout at the recorded commit when you start, when you approve, and immediately before publishing the design. Save local work elsewhere before continuing, including files hidden by local Git exclusions or stored in the design folder. Changes made upstream are never pulled automatically.

**Overview** shows previous briefs, links to each build’s design and tasks, and the start and end commit IDs. Use `git diff <start>..<end>` in the project repo to inspect a build. Each approval adds a design commit, followed by one commit per task that changes files and a separate commit if build review fixes change files. Questions, revisions and tasks keep their numbers across builds.

With pull requests enabled, delivery pushes to the same branch. Projectbuilder checks for a conflicting target before pushing. It updates the generated summary on a matching pull request, preserves manual edits, and opens a new pull request if needed. Open defects make the pull request a draft where supported. Mark a draft ready yourself after reviewing the result. Local and dry-run projects stay local.

## Improve a completed project

Choose **Improve this project** on a completed project. Describe a mission and
the changes you allow. For example, use “Reduce the steps to enter a task on
a phone” and “Change the task form and its tests. Preserve validation and
storage.” Choose Balanced, Polish, Expand, Harden, Optimize or Simplify and
set the cycle limit and optional time limit. Choose **Assess project**.

New sessions default to **24 hours** and **one cycle**. Choose minutes, hours
or days for a deadline up to 30 days away. To keep working without a deadline,
select **No time limit** and increase **Max cycles** (up to 100). The session
still respects the cycle cap and review requirements. Each agent turn
has its own 60-minute timeout, configurable with `AGENT_TIMEOUT`.

Before a timed session expires, open **Extend deadline** on the project page.
Enter the extra time, check the new deadline and choose **Apply extension**.
Time is added to the existing deadline, up to 30 days total. The current turn
continues and the cycle limit stays in place.

The critic inspects the working product, then the planner ranks up to ten
proposals with priorities, evidence, expected benefits and acceptance criteria.
Open **Improvement backlog** to see the remaining ideas while a build runs.
ProjectBuilder saves their order and your choices across restarts.

One ranking covers up to five cycles, including the inspection cycle. For
example, cycles 2–5 can use the ranking from cycle 1. The critic and planner
refresh it together in cycle 6, or sooner if the mission changes or no open
high- or medium-priority ideas remain. A refresh starts a new five-cycle window.
The planner checks each reused idea against the current code before design.

A new session can continue the backlog after an acceptance or rejection if
the mission, scope, strategy and accepted commit still match. Deferring an
idea keeps it available for manual selection. Dismissing every idea requests
a fresh assessment if another cycle is allowed. A fresh assessment with no
useful ideas ends the session. If only low-priority items remain after that
assessment, assisted mode offers them and delegated mode stops.

Within a cycle, planning agents share the checks they ran on the baseline,
including tool versions, failures and workarounds. They reuse results when
the inputs and environment match and can run focused checks to fill gaps.
Each new cycle starts with fresh checks. Task reviews, candidate evaluation and your
verification command still run independently.

- **Assisted** is the default. Choose an improvement, edit the brief if
  needed, answer questions and review the design. After implementation,
  compare both versions and accept, reject or rerun the evaluation.
- **Delegated** uses the first open high- or medium-priority proposal, a separate scope review
  for design approval and a fresh evaluator after the build reviews. Material
  questions, uncertain scope or inconclusive results still come to you.
  A delegated rerun can automatically accept or reject the candidate.
  For real projects, automatic acceptance needs a verification command.
  A failed check, empty product diff or unresolved candidate defect blocks
  acceptance even if the evaluator recommends it.

Each proposal has one to eight criteria. A fresh evaluator checks the code
and diff against the baseline and reports an observation for each criterion.
The scope reviewer and the evaluator both receive your answers for this build.
The evaluator considers both check results and looks for regressions and changes outside
the allowed scope. The verdict is **pass**, **fail** or **inconclusive**.
Missing or subjective evidence calls for a human decision.

A passing command alone does not establish improvement. For example, if
the goal is to reduce task entry from six steps to four, have the command
print the step count and fail if the flow takes more than four steps or
creates a duplicate task. A failing baseline can then become a passing
candidate. ProjectBuilder records elapsed time and logs, but applies no
automatic performance threshold.

The optional verification command runs via `/bin/sh` in fresh local clones
of both commits, with a five-minute timeout on each side. Include dependency
setup and fixtures, for example `npm ci && npm test`. Use a repeatable
browser journey for UI work. It can write a PNG up to 1 MiB to
`$PB_SCREENSHOT` for a side-by-side comparison. The first 8 KiB of
combined output, elapsed time and exit status are recorded for each run.
If a command fails and its screenshot is invalid, the failure still counts.
A timeout follows the usual retry policy. ProjectBuilder stops background
helpers when the command exits.
Commands and logs can appear in agent prompts, so keep credentials out of
them. Use only trusted projects and commands. Agents and checks run with
your account's permissions, even in a disposable checkout.

Each cycle works in `candidate/`, which is replaced for the next attempt.
Your accepted version stays in `repo/`. Promotion checks the branch and
working tree before a fast-forward. If promotion fails while the branch
still points at the baseline, **Discard and stop** leaves local edits in
place. If the branch already points at the candidate, save local edits
elsewhere and choose **Retry** to record acceptance. If it points elsewhere,
preserve that work before restoring either recorded commit.

Rejected work stays in the history with its comparison and never
becomes the next baseline. A later manual build also starts from the last
accepted commit.

**Steer the next cycle** changes the mission for the next assessment.
**Stop after cycle** drops any queued mission and lets the current decision finish.
Both controls appear only when another cycle is possible. **Discard and stop**
keeps prior accepted work. Two consecutive rejections end the session.
Limits are checked before starting more turns. A turn in progress can
exceed the deadline. If ranking reaches the deadline,
the session ends before selection. Unbuilt proposals can return later.

Session costs are tracked for information. Unknown prices are shown separately.

When time runs out, you can still decide on an evaluated candidate. You
cannot start a new selection or rerun after the deadline. If the deadline
interrupts a rerun, the previous comparison stays visible. A failed required
check on the rerun still blocks acceptance.

With pull requests enabled, accepted changes stay local until **Publish accepted
changes** or delivery of a later manual build. Dry runs only preview the
pull request. The Overview shows cycle history, and Turns includes the
assessments, scope checks and evaluations. See the [workflow](docs/architecture/01-workflow.md#improvement-sessions) for how these stages fit together.

## Trying the less common paths

The simulator runs the full workflow with real files, commits and reviews. It writes placeholders and uses no model credits. The standalone server leaves it disabled by default. To try it after `make build`, run the following command and select **simulated** for all three roles.

```sh
ENABLE_SIMULATED_AGENT=true ./bin/projectbuilder
```

`make dev` enables the simulator unless you set `ENABLE_SIMULATED_AGENT=false`. Tests that need it enable it automatically. Enabling it leaves the default agent choices unchanged. A saved project that needs a disabled agent stops before its next action. Enable the agent, restart the server and retry the project.

Add any of these directives to a test brief to exercise less common paths.

| Directive | Effect |
|---|---|
| `[sim:product-fail]` | Final product review fails until you request fixes |
| `[sim:product-inconclusive]` | Final product review asks you to verify delivery or request fixes |
| `[sim:never-pass]` | Task 2 and the full build both reach three correctness reviews with an unresolved defect |
| `[sim:never-clean]` | The build keeps one cleanup suggestion after three reviews |
| `[sim:cleanup-breaks]` | Build cleanup breaks the second task’s placeholder and leaves a defect |
| `[sim:crash]` | The first implementer turn fails once |
| `[sim:invalid]` | The breakdown into tasks is invalid until you retry |
| `[sim:blocked]` | Task 1 is blocked until you retry with guidance |
| `[sim:no-cost]` | Review turns report no cost |
| `[sim:limit]` | The first review hits a usage limit for 30 seconds |

Use `[sim:backlog]` in the mission to try two proposals from one inspection.
Other improvement directives include `[sim:no-op]`, `[sim:reject]`,
`[sim:reject-second]`, `[sim:inconclusive]`, `[sim:scope]` or
`[sim:questions]`. Fully simulated projects
can exercise automatic acceptance without a verification command.

## Configuration

Set these as environment variables:

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8090` | Where the server listens, always on `127.0.0.1` |
| `DATA_DIR` | `~/projectbuilder` | The database and the project folders |
| `GITHUB_TOKEN` | none | Optional for GitHub HTTPS clones. Required to push and open pull requests. A fine-grained token needs write access to contents and pull requests |
| `DEFAULT_PLANNER` | `codex` | Planner and manager (ranks improvement proposals) |
| `DEFAULT_IMPLEMENTER` | `codex` | Implementer |
| `DEFAULT_REVIEWER` | `claude` | Critic, scope reviewer and final evaluator |
| `CLAUDE_MODEL` | `claude-opus-5-6` | Claude Opus 5.6. Set `opus` to follow Claude Code's Opus alias. |
| `CODEX_MODEL` | `gpt-6.3-astra` | The model for Codex |
| `AGY_MODEL` | `gemini-4-neon-xhigh` | Antigravity model ID including effort |
| `AGENT_TIMEOUT` | `60m` | The limit for one agent turn |
| `MAX_CONCURRENCY` | `2` | How many turns each agent may run at once |
| `LIMIT_COOLDOWN` | `1h` | How long to wait after a usage limit that names no time |
| `ENABLE_SIMULATED_AGENT` | `false` | Register the simulated agent for testing and development |
| `SIMULATED_DELAY` | `2s` | How long a simulated turn takes |
| `ALLOW_SIMULATED_DELIVERY` | `false` | Allows opting in to real pull requests for simulated work. The form warns when this applies. Use only on a throwaway repo |

ProjectBuilder passes `--model` to each CLI, overriding their local model defaults. Each model setting applies to every role that uses that CLI. Codex and Claude use `high` effort for task implementation. Codex uses `xhigh` for build-wide consolidation and fixes. Claude also uses `high` for scope review and final evaluation. Other Codex and Claude roles use `xhigh`, including the critic, correctness reviewer and cleanup reviewer. For agy, the model ID sets the effort for every role.

## Where things are

Set `DATA_DIR` to a fresh directory for the first run. ProjectBuilder creates a version 10 database there and reopens it on later runs. It refuses other schema versions.

```
~/projectbuilder/
  projectbuilder.db        everything except the documents and the code
  projects/<project>/
    repo/                  the code
    planner/               disposable checkout for planning, checks and evaluation
    candidate/             temporary improvement build
    design/rev-001/        each revision of the design
    design/approved-001/   files frozen for build 1
    design/approved-002/   files frozen for build 2
    tasks-001/             tasks for build 1
    tasks-002/             tasks for build 2
    runs/<turn>/           the prompt, log and output of each agent turn
```

Local edits to a draft are allowed. Approval checks the documents against the version shown for review. Once approved, the saved copy is used even if you edit the draft later. Projects approved before this feature still use their original revision files.

The approved design is also committed to `docs/architecture/<project>/` in the repo. To make a backup, stop the server and copy the whole folder.

## Security

- **Agents are not isolated.** Claude Code, Codex and agy run without asking for permission and without a sandbox, as you, and can reach whatever you can reach. Don't use them on repos you don't trust.
- **There is no login.** The server only listens on your own computer, and refuses changes that come from other websites. Any program on the computer can use it.
- The GitHub token is never written to disk or given to an agent. Agents run as the same user as the server, though, so this does not stop one that goes looking for it.

[Known limits](docs/architecture/README.md#known-limits) has more.

## Development

```sh
make dev       # the server, and the UI with live reload
make test      # all tests except those in a browser
make lint
make e2e       # tests of the whole application, in the installed Google Chrome
make generate  # TypeScript types, after changing those of the API
```

See the [architecture guide](docs/architecture/README.md) for the workflow, data model, backend, agents, API and UI.

### Adding an agent

Implement the `Agent` interface in a package under `internal/agent` and add it to `agent.NewRegistry` in `cmd/projectbuilder/main.go`. It then appears in the form for new projects. [04-agents.md](docs/architecture/04-agents.md#adding-a-real-agent) lists what an adapter must do, and `internal/agent/pricing` calculates the cost for agents that only report tokens.

## License

Projectbuilder is licensed under the [GNU Affero General Public License v3.0](LICENSE) (`AGPL-3.0-only`).
