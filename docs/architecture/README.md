# projectbuilder: architecture

Status: **approved 2026-12-03**

ProjectBuilder coordinates coding agents to build what the owner describes, or what agents suggest after inspecting a project and the owner selects. For each [piece of work](01-workflow.md#pieces-of-work), the owner also chooses what to approve: the design (assisted, the default) or the result (delegated).

## Documents

| Document | Covers |
|---|---|
| This file | Goals, decisions, assumptions, system overview, limits |
| [01-workflow.md](01-workflow.md) | Phases, human actions, the review loop, failure and restart behavior |
| [02-data-model.md](02-data-model.md) | Project folder layout, database schema, what is authoritative where |
| [03-backend.md](03-backend.md) | Go packages, their interfaces, and how they interact |
| [04-agents.md](04-agents.md) | Agent interface, the contract for each role, the simulated agent, adding real agents |
| [05-api.md](05-api.md) | HTTP API and live updates |
| [06-ui.md](06-ui.md) | Screens and behavior |

## System overview

```
 Browser (React)
    |  JSON commands and queries        ^  live updates (SSE)
    v                                   |
+---------------------------------------------------------------+
| Go server (one process, localhost)                            |
|                                                               |
|  server ----> control ----> store (SQLite)                    |
|  (HTTP)       (commands,      ^                               |
|                queries)       |                               |
|                  | wake       |                               |
|                  v            |                               |
|               engine ---------+----> roles ----> agent        |
|               (runs the next  |      (prompts,   (registry,   |
|                action per     |       output      simulated)  |
|                project)       |       checks)                 |
|                  |                                            |
|                  +----> workspace, gitops, hosting (GitHub)   |
+---------------------------------------------------------------+
                          |
                          v
        <data dir>/projects/<project>/   one folder per project
```

The central idea: **the next action is always computed from stored state.** The engine loads a project, works out the one thing to do next, does it, and saves the result together with the state change. No progress lives only in memory, so recovering from a restart uses the same path as normal operation.

## Decisions you made

| Topic | Decision |
|---|---|
| Stack | Go backend, React + TypeScript UI |
| Deployment | Local and single-user now, hosted later |
| Agents | Claude Code, Codex, Google Antigravity (`agy`) and an optional simulator for development and testing (`ENABLE_SIMULATED_AGENT=true`) |
| Agent choice | Per project, separately for planner, implementer and reviewer |
| Clarifying questions | Structured rounds, as many as the planner needs |
| Documents | Approved architecture docs are committed to the repo; task docs stay outside it |
| Existing GitHub repo | Work on a local branch by default. Opt in at creation to publish with a pull request |
| Publishing | Always an explicit command of the owner, also for the owner's own builds |
| From-scratch project | Local git repo only |
| Design feedback | Comments on individual documents and on the design as a whole; the planner responds to each |
| History | Every question, answer, design comment, review finding and response is kept and shown in one place |
| Cleanup review | After full build correctness, reviewers look across the product for duplication and unnecessary complexity |
| Time and cost | Recorded for every agent turn, including failed ones; calculated from tokens when the agent reports no cost, if the tokens and their price are known |
| Diagrams | Mermaid diagrams in documents are drawn in the UI |
| Kinds of work | The owner's or discovered, each assisted or delegated, on one path. Every project can use all four, except that agents need something to inspect |
| Known defects | The owner may accept a result despite open findings or a failed final check, and the pull request lists them. A failed verification command or a build without changes can't be accepted |
| Giving up work | Discarding returns to the last accepted version, so that something else can be started |

## Defaults

These were not specified.

1. **What an iteration is.** Each numbered task gets up to three rounds of implementation followed by review, then a final response if the third review has findings. Each global stage gets up to three rounds of review followed by implementation. A clean review ends either loop immediately.
2. **Issues left after iteration three.** The implementer fixes or disputes the findings of a task's third review and work moves on. They stay in history but are not recorded as open issues. The full build review examines the whole product. Remaining build defects fail the final check, which is repaired up to three times. If the owner accepts them, they make the pull request a draft when supported.
3. **Cleanup limits.** The implementer can respond to all three cleanup reviews, including the last. Cleanup suggestions still open after that are recorded but don't count as issues, because the code already works. A defect introduced by the cleanup does count.
4. **No approval of the task breakdown.** Approving the design starts breakdown and then implementation without another stop. You can pause whenever agents are working.
5. **Order.** Tasks within a project run one at a time. Different projects run in parallel, up to a limit per agent.
6. **Human controls.** Pause, resume, retry and discard exist in addition to the actions you described.
7. **Project notes** are for you. They are not sent to agents.
8. **Commits.** The server makes the commits, not the agents, with one commit in the final history for each task that changed something.
9. **Other git sources.** A local path or a non-GitHub URL works as a starting point, but the result stays on a local branch. Only GitHub supports optional pull requests.
10. **Simulated work stays local by default.** If any role uses the simulated agent, publishing to GitHub only previews the pull request. Publishing requires both `ALLOW_SIMULATED_DELIVERY=true` and an explicit choice to open a pull request.

## What is built for "hosted later"

Three boundaries exist now because adding them afterwards would touch everything:

- **Store**: an interface with a SQLite implementation. Postgres can be added beside it.
- **Workspace**: all project-folder access goes through one package, so it can move to another disk or host.
- **Identity**: every human action records an actor. Locally this is always `local`.

Login, permissions, multiple server processes and per-user credentials are not designed here.

## Relationship to codey

The agent layer follows `pliu/codey`, which already drives these CLIs. Reused ideas: the small `Agent` interface with resumable conversations, a registry that probes availability, a per-agent concurrency gate, a distinct usage-limit error, and removing credentials from agent environments. codey's packages are `internal`, so code is copied and adapted rather than imported. If a third project keeps needing it, extracting a shared module would make sense.

Two deliberate differences:

- Agents return structured results in **files**, not in their final message (see [04-agents.md](04-agents.md)).
- The GitHub token is never written into a git remote URL (see [03-backend.md](03-backend.md#gitops)).

## Known limits

- **Agents are not sandboxed.** Real agents run unattended as your OS user, with the permission checks and sandboxes of their CLIs turned off. Removing the token from their environment prevents casual use of it, but does not stop a determined or hijacked agent from reading your files or calling this server. Container isolation should come before hosting, and is worth considering before running agents on repos you don't trust.
- **Each approved design revision is fixed.** Substantial owner feedback on a finished result reopens planning and requires approval of a new revision.
- **No Git LFS support.** Repos that keep files in Git LFS are not tested and may not work.
- **Submodules are not fully guarded.** Git settings that an agent plants in a submodule inside the working copy are not removed, and can run a program when the server commits. It does not get the GitHub token. Without a sandbox, an agent can run such a program itself, so this matters only once agents are isolated.
- **Some leftover processes can survive a turn.** The server starts from processes that show the turn's marker in their environment and from process groups it has seen during the turn, and follows children and groups from there. It looks every two seconds, so a program that none of these links leads to by then escapes. Programs started with a clean environment don't show the marker, and on macOS neither do system programs such as `sleep`. After the server was killed, the groups it had seen are unknown. See [04-agents.md](04-agents.md#running-a-cli).
- **No rebase on a moving base branch.** If the base branch changes during the project, the pull request may show conflicts for you to resolve.
- **Projects cannot be deleted** from the UI. Those cancelled during setup remain listed and keep their folders.
