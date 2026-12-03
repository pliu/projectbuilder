# projectbuilder

projectbuilder takes a project from an idea to working code by directing coding agents. You describe what you want, answer the planner's questions, and review its design. Agents then split the design into tasks and implement each one, with two reviews: one for correctness and one for cleanup.

It works with **Claude Code** and **Codex**, which must be installed and logged in. You choose one for each role; Claude Code is preselected for planning and reviewing, and Codex for implementing. There is also a **simulated** agent, which goes through the whole process with real files, commits and reviews, but writes placeholders instead of code. Choose it for every role to try the app without spending anything. agy and Grok are planned; see [Adding an agent](#adding-an-agent).

## Running it

You need macOS or Linux, Git 2.39 or later, Make, Go 1.26 or later, and Node.js 24.15 or a later 24.x, or 26 or later, with npm.

```sh
make build
./bin/projectbuilder
```

Open <http://127.0.0.1:8090>. Press Ctrl+C to stop. Work in progress continues the next time you start it.

## A first project

1. Choose **New project**, and enter a name and what should be built. Start from scratch, or from an existing git repo by URL or folder.
2. Answer the planner's questions. Leave one blank to let the planner decide.
3. Open the design and read its documents and diagrams. Comment on a document or on the whole design and choose **Request changes**, or choose **Approve**. The next revision starts with a response to each comment.
4. Watch the tasks being implemented, or leave. You can pause and resume while agents are working, and cancel until the project is completed. If the project stops on a problem, you can retry it with guidance.

The other tabs keep everything that was said and done:

- **Tasks** has the document, reviews and findings of each task.
- **History** has every question, comment, finding and response.
- **Turns** has the time, cost, prompt and log of every agent turn.
- **Activity** is a timeline.

What you get in the end depends on where the project started:

| Start | Result |
|---|---|
| Scratch | A new repo in the project's folder, on `main` |
| A repo on GitHub | A branch and a pull request. With a simulated agent in any role this is a dry run: it shows the pull request, and nothing is pushed unless `ALLOW_SIMULATED_DELIVERY=true` |
| Any other repo | A branch in the project's own clone. The original is not changed |

## Trying the less common paths

Put one or more of these in the description of a project that uses the simulated agent:

| Directive | Effect |
|---|---|
| `[sim:never-pass]` | Task 2 never passes its correctness review and ends with open defects |
| `[sim:never-clean]` | Task 1 keeps one cleanup suggestion |
| `[sim:cleanup-breaks]` | The cleanup of task 2 breaks something and is never repaired |
| `[sim:crash]` | The first implementer turn fails once |
| `[sim:invalid]` | The breakdown into tasks is invalid until you retry |
| `[sim:blocked]` | Task 1 is blocked until you retry with guidance |
| `[sim:no-cost]` | Review turns report no cost |
| `[sim:limit]` | The first review hits a usage limit for 30 seconds |

## Configuration

Set these as environment variables:

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8090` | Where the server listens, always on `127.0.0.1` |
| `DATA_DIR` | `~/projectbuilder` | The database and the project folders |
| `GITHUB_TOKEN` | none | For private clones, pushes and pull requests on GitHub. A fine-grained token needs write access to contents and pull requests |
| `DEFAULT_PLANNER` | `claude` | The agent that is preselected for planning |
| `DEFAULT_IMPLEMENTER` | `codex` | The same for implementing |
| `DEFAULT_REVIEWER` | `claude` | The same for both reviews |
| `CLAUDE_MODEL` | `opus` | The model for Claude Code. `opus` is the latest Opus |
| `CODEX_MODEL` | `gpt-6.2-sol` | The model for Codex |
| `AGENT_TIMEOUT` | `30m` | The limit for one agent turn |
| `MAX_CONCURRENCY` | `2` | How many turns each agent may run at once |
| `LIMIT_COOLDOWN` | `1h` | How long to wait after a usage limit that names no time |
| `SIMULATED_DELAY` | `2s` | How long a simulated turn takes |
| `ALLOW_SIMULATED_DELIVERY` | `false` | Pushes simulated work and opens real pull requests, although the form for new projects still says that nothing will be pushed. Only for testing on a repo you can throw away |

## Where things are

```
~/projectbuilder/
  projectbuilder.db        everything except the documents and the code
  projects/<project>/
    repo/                  the code
    design/rev-001/        each revision of the design
    tasks/                 a document for each task
    runs/<turn>/           the prompt, log and output of each agent turn
```

The approved design is also committed to `docs/architecture/<project>/` in the repo. To make a backup, stop the server and copy the whole folder.

## Security

- **Agents are not isolated.** Claude Code and Codex run without asking for permission and without a sandbox, as you, and can reach whatever you can reach. Don't use them on repos you don't trust.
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

The design is in [docs/architecture](docs/architecture/README.md), the work it was split into in [tasks](tasks/README.md), and the review of each task in [reviews](reviews).

### Adding an agent

Implement the `Agent` interface in a package under `internal/agent` and add it to `agent.NewRegistry` in `cmd/projectbuilder/main.go`. It then appears in the form for new projects. [04-agents.md](docs/architecture/04-agents.md#adding-a-real-agent) lists what an adapter must do, and `internal/agent/pricing` calculates the cost for agents that only report tokens.
