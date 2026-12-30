# projectbuilder

projectbuilder takes a project from an idea to working code by directing coding agents. You describe what you want, answer the planner's questions, and review its design. Agents split the design into tasks, implement each one and check its correctness. Once all tasks are complete, reviewers check the whole build for correctness and cleanup.

It works with **Claude Code**, **Codex** and **Google Antigravity** (`agy`). Install and sign in to the CLIs you use. New projects default to Claude Code for planning and implementation and Codex for task review, scope and final evaluation. Both inspect a product for improvements. These choices are configurable when creating a project. A [test simulator](#trying-the-less-common-paths) is available by opt-in. See [Adding an agent](#adding-an-agent).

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
4. Watch the tasks being implemented, or leave. You can pause and resume while agents are working, and cancel until the finished build is added to `repo/`. Pausing stops the agent and keeps its unfinished work. When you resume, it continues in the same session. To start the turn over instead, choose **Discard unfinished work** while the project is paused. Cancelling restores the last saved checkpoint. Agents work in `candidate/`, so don't edit that folder while a turn is unfinished. You can look at a build and try it there, but your own changes in it are not kept. `repo/` stays as it is until the build is finished. If the project stops on a problem, you can retry it with guidance.
5. Each task gets up to three rounds of implementation followed by correctness review. The first review covers the task. Follow-ups check the latest changes, findings, disputes and any regressions. If the third review has findings, the implementer responds once more. The server commits the task and continues.
6. After all tasks, reviewers audit the entire repository for correctness, then for architecture and cleanup, with up to three rounds each. The first two rounds of each include unchanged modules and pre-existing issues, even outside the build diff. The third checks only the latest fixes. The implementer responds to every round with findings, including round three. A clean review ends the stage immediately. The server commits any resulting fixes together.
7. The reviewer then evaluates the [finished product](#final-product-review). A pass continues to delivery. If the reviewer finds a gap or needs your judgment, the project waits for you.

**Who reviews the work?** The project's reviewer checks each task alone. [Full build reviews](docs/architecture/01-workflow.md#parallel-build-reviews) run Claude, Codex and agy in parallel on every correctness and cleanup round. All three need access to the repository and available quota, including on existing projects. The implementer consolidates the reports in a separate session, makes justified fixes anywhere in the repository within your explicit restrictions, and explains disputes. Each round requires three reports. Completed reports can be reused when one reviewer needs a retry. With the simulated reviewer selected, the simulator does all of these reviews.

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

**Request fixes** adds one task within the approved design. You can supply guidance. The repair gets the usual task correctness checks, followed by a build correctness review of the repair and another product evaluation. There is no cleanup review after a repair. **Rerun product review** rechecks the same saved commit without changing the code. A failure cannot trigger an unlimited repair loop.

The report and commit appear in **Overview**. **Turns** keeps every review attempt. On self-improvement runs the existing evaluator also checks whole-product behavior while comparing the candidate with the baseline. It tests the integrated batch once, after the full reviews.

## Improve an existing repository

In **New project**, choose **Existing git repo**. Enter the address and an
optional base branch, then choose how to begin.

- **Build from a brief** is the default. Describe the change you already have in mind.
- **Improve existing project** starts with a direction and optional scope. You select and order the work in both [review modes](#improve-a-completed-project).

ProjectBuilder clones the selected branch and uses its current commit as
the baseline. Agents inspect the code, conventions, documentation and tests
before proposing work. No prior ProjectBuilder design is needed. The first
selected batch starts Build 1 and creates the first design for review.

If `docs/architecture/<project>/` already exists, the planner reads it
alongside the code and proposes updates in the same folder. Review each
proposed document in full. Approval replaces files at matching paths.
Other files in that folder, including diagrams, decision records and what a
sync brings from upstream, stay in place across builds.

On a disk that ignores case, as on most Macs, a repository can't be imported
if two of its names differ only in case or if it spells that folder
differently, such as `Docs/`. Rename them in the repository first.

If the assessment finds no work, you can run another assessment or choose
**Continue building** to supply a first brief. If you reject the first
candidate, the next attempt still starts from the imported commit.
Accepted batches stay local until explicit publication.
The original local folder stays untouched.

If publishing fails, for example because of an expired token, fix the cause and choose **Retry**. You can also choose **Finish without publishing**. The build is already in `repo/`, so you can keep building and select **Publish accepted changes** later. Later builds stay local until you do.

## Continue building

Open a completed project, choose **Continue building**, describe the next change, and choose **Start next build**. For example, after building a todo list, ask for email reminders. The planner reads the existing code and approved design. Review the updated design before implementation starts.

Each build starts at the latest accepted commit on the same branch. The project keeps its folder, agents and delivery settings. There is no need to push, import the repo again or create a second project. Projectbuilder checks for a clean checkout at the recorded commit when you start, when you approve, and immediately before publishing the design. Save local changes elsewhere before continuing, including untracked files. Ignored files such as `.env` can stay. Changes made upstream are never pulled automatically.

**Overview** shows previous briefs, links to each build’s design and tasks, and the start and end commit IDs. Use `git diff <start>..<end>` in the project repo to inspect a build. The commits of a rejected or discarded batch are not there, so they are not shown. Each approval adds a design commit, followed by one commit per task that changes files and a separate commit if build review fixes change files. Questions, revisions and tasks keep their numbers across builds.

If you have unpublished changes, the manual build stays local with them until explicit publication. Otherwise, with pull requests enabled, delivery pushes to the same branch. Projectbuilder checks for a conflicting target before pushing. It updates the generated summary on a matching pull request, preserves manual edits, and opens a new pull request if needed. Open defects make the pull request a draft where supported. Mark a draft ready yourself after reviewing the result. Local and dry-run projects stay local.

## Improve a completed project

Choose **Improve this project**. Describe your priorities in **Improvement direction**. For example, “Reduce the steps to add a task on mobile while preserving keyboard navigation.” Leave **Allowed scope** blank to allow changes anywhere in the project needed for those improvements. To narrow the work, enter restrictions such as “Only change the form and its tests. Preserve storage and validation.” Agents and reviewers use these instructions. They do not restrict filesystem access.

| Mode | Planning and design | Acceptance |
|---|---|---|
| Assisted | Answer questions and approve one integrated design | Passing work is accepted locally |
| Delegated | AI records routine assumptions and asks about consequential decisions. An independent reviewer checks the design | Review the whole batch and decide whether to accept it |

Choose **Assess project**. The planner inspects the accepted checkout and proposes improvements. The reviewer then does its own inspection, checks the planner's proposals and merges both into one ranked list of up to ten. Each proposal explains its priority and names the agents that suggested it. The assessment lists what was left out and why. In both modes, you select the proposals you want, put them in order and edit their briefs. You can defer proposals for later or dismiss them. New evidence can bring back a dismissed idea.

**Start batch** locks the selection and order. Planning checks suggested dependencies and raises conflicts with you. After task breakdown, the implementer starts the first task directly. If earlier work already meets a task’s requirements, the implementer verifies it without making changes. If an agent is blocked or a turn keeps failing, the batch stops, shows the reason and waits for you. **Retry** with guidance to continue from the same task, or discard the batch.

Each task gets correctness reviews. Improvements that needed no changes count as satisfied. Full correctness and cleanup reviews run on the integrated product against the outcomes of all improvements, followed by an independent comparison with the accepted version. The verification command is optional. Without one, that comparison relies on the journeys and tests the evaluator runs. A failed evaluation can trigger up to three integrated repairs, each followed by a correctness review of the repair and another evaluation. A failed required check, empty product diff or unresolved defect blocks acceptance. An inconclusive integrated evaluation requires your judgment.

When a decision is needed, **Review batch** shows the summary, verification steps, evidence and diff. Leave feedback beside any item and choose **Request changes** to adjust or remove it. Material changes reopen design review. Minor changes go directly to a repair task. **Accept batch** applies the whole result locally. **Reject batch** retains the prior version. **Rerun evaluation** checks the same candidate again.

After a batch, ProjectBuilder reassesses the accepted version and waits for your next selection. **End assessment** returns to the completed project. You can pause, resume or discard a running batch. There is no session deadline. Individual agent turns still use `AGENT_TIMEOUT`.

### Optional verification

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

Each batch works in `candidate/`, like every build, and your accepted
version stays in `repo/`. Promotion checks the branch and working tree
before a fast-forward. If promotion fails, save your local work elsewhere
and choose **Retry**, or choose **Discard and stop**, which leaves local
edits in place. If the branch already has the candidate, only **Retry** is
possible. It records the acceptance.

Rejected work stays in the history with its comparison and never
becomes the next baseline. A later manual build also starts from the last
accepted commit.

### Git and publication

**Sync with upstream** is available for completed Git projects. It merges the configured base branch in a disposable checkout. A conflict leaves the accepted branch unchanged. ProjectBuilder never syncs automatically.

For GitHub projects with pull requests enabled, **Publish accepted changes** pushes the long-lived work branch and opens or updates its pull request. You can accumulate multiple batches locally. Dry runs only preview the pull request. See the [workflow](docs/architecture/01-workflow.md#improvement-sessions) for implementation details.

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
| `[sim:never-pass]` | Task 2 and the full build both reach three correctness reviews. The build keeps an unresolved defect |
| `[sim:never-clean]` | The build keeps one cleanup suggestion after three reviews |
| `[sim:cleanup-breaks]` | Build cleanup breaks the second task’s placeholder and leaves a defect |
| `[sim:one-task]` | The breakdown has one task instead of three |
| `[sim:crash]` | The first implementer turn fails once |
| `[sim:invalid]` | The breakdown into tasks is invalid until you retry |
| `[sim:blocked]` | Task 1 is blocked until you retry with guidance |
| `[sim:no-cost]` | Review turns report no cost |
| `[sim:limit]` | The first review hits a usage limit for 30 seconds |

Use `[sim:backlog]` in the mission to try two proposals from one inspection.
Other improvement directives include `[sim:no-op]`, `[sim:reject]`,
`[sim:reject-second]`, `[sim:inconclusive]`, `[sim:scope]` or
`[sim:questions]`. Assisted acceptance also works without a verification command.

## Configuration

Set these as environment variables:

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8090` | Where the server listens, always on `127.0.0.1` |
| `DATA_DIR` | `~/projectbuilder` | The database and the project folders |
| `GITHUB_TOKEN` | none | Optional for GitHub HTTPS clones. Required to push and open pull requests. A fine-grained token needs write access to contents and pull requests |
| `DEFAULT_PLANNER` | `claude` | Planner for design and task breakdown, and the first inspection for improvements |
| `DEFAULT_IMPLEMENTER` | `claude` | Implementer of tasks and of fixes after full build reviews |
| `DEFAULT_REVIEWER` | `codex` | Second inspection for improvements (merges and ranks proposals), task reviewer, scope reviewer and final evaluator |
| `CLAUDE_MODEL` | `claude-opus-5-6` | Claude Opus 5.6. Set `opus` to follow Claude Code's Opus alias. |
| `CODEX_MODEL` | `gpt-6.3-astra` | The model for Codex |
| `AGY_MODEL` | `gemini-4-neon-xhigh` | Antigravity model ID including effort |
| `AGENT_TIMEOUT` | `60m` | The limit for one agent turn |
| `MAX_CONCURRENCY` | `2` | How many turns each agent may run at once |
| `LIMIT_COOLDOWN` | `1h` | How long to wait after a usage limit that names no time |
| `ENABLE_SIMULATED_AGENT` | `false` | Register the simulated agent for testing and development |
| `SIMULATED_DELAY` | `2s` | How long a simulated turn takes |
| `ALLOW_SIMULATED_DELIVERY` | `false` | Allows opting in to real pull requests for simulated work. The form warns when this applies. Use only on a throwaway repo |

When an agent reports a usage limit with a reset time, ProjectBuilder waits one extra minute before retrying. For example, an 8:29 AM reset allows work to resume at 8:30 AM. If the agent gives no reset time, ProjectBuilder uses `LIMIT_COOLDOWN` instead.

If the limit is reset early, select **Continue _agent_ now** on the project's Overview tab. This ends the wait for that agent in all projects. If the limit still applies, the agent waits again, and no attempt is used up.

After a usage limit, ProjectBuilder keeps the unfinished checkout and output folder for the saved agent session, including across server restarts. Each parallel reviewer resumes separately. Pausing a project and stopping the server with Ctrl-C keep them too, and tell the agent that it was interrupted. If the server is killed or crashes during a turn, that turn starts over from the last checkpoint. Leave these files alone until the turn has finished. A missing session ID triggers a clean retry. If the CLI has forgotten a saved session, it gets the full instructions and can inspect the partial work.

ProjectBuilder passes `--model` to each CLI, overriding their local model defaults. Each model setting applies to every role that uses that CLI. Codex and Claude use `xhigh` effort for inspections, design and task breakdown and `high` for everything else. For agy, the model ID sets the effort for every role.

## Where things are

Set `DATA_DIR` to a fresh directory for the first run. ProjectBuilder creates a database there and reopens it on later runs. It refuses a database with another schema version.

```
~/projectbuilder/
  projectbuilder.db        everything except the documents and the code
  projects/<project>/
    repo/                  your copy of the accepted code
    planner/               disposable checkout for planning, checks and evaluation
    candidate/             where a build works, replaced by the next one
    design/rev-001/        each revision of the design
    design/approved-001/   files frozen for revision 1
    design/approved-002/   files frozen for revision 2
    tasks-001/             tasks for build 1
    tasks-002/             tasks for build 2
    runs/<attempt>/        prompt and log per attempt, output in the first attempt
```

Agents never work in `repo/`. When a build is finished, the server fast-forwards it to the result, before any pull request. Files there that git ignores, such as `.env`, are left alone, and the update stops if it would overwrite one. It also stops if you have changed the branch or have local changes. Save them elsewhere and choose **Retry**.

This also means that agents don't see your ignored files. If the tests need a `.env`, describe in the brief how to run them without it, for example with sample settings in the repo. Each build installs its dependencies again.

Local edits to a draft are allowed. Approval checks the documents against the version shown for review. Once approved, the saved copy is used even if you edit the draft later.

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
