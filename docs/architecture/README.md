# projectbuilder: architecture

Status: **approved 2026-12-03**

ProjectBuilder coordinates coding agents to build from a brief or improve an existing project. By default the owner answers planning questions and approves designs. [Improvement sessions](01-workflow.md#improvement-sessions) also let the owner choose a proposal and review the result, or delegate those decisions.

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
| Agents | Claude Code, Codex, and an optional simulator for development and testing (`ENABLE_SIMULATED_AGENT=true`). agy and Grok are planned |
| Agent choice | Per project, separately for planner, implementer and reviewer |
| Clarifying questions | Structured rounds, as many as the planner needs |
| Documents | Approved architecture docs are committed to the repo; task docs stay outside it |
| Existing GitHub repo | Work on a branch, then push it and open a pull request |
| From-scratch project | Local git repo only |
| Design feedback | Comments on individual documents and on the design as a whole; the planner responds to each |
| History | Every question, answer, design comment, review finding and response is kept and shown in one place |
| Cleanup review | After a task passes its review, a second review looks for duplication and needless complexity |
| Time and cost | Recorded for every agent turn, including failed ones; calculated from tokens when the agent reports no cost, if the tokens and their price are known |
| Diagrams | Mermaid diagrams in documents are drawn in the UI |
| Follow-up work | Start a manual build or assess the accepted commit for improvements |

## Assumptions I made

These were not specified. Please check them; each is cheap to change now.

1. **What an iteration is.** One implementer turn plus the review of it. Five iterations means at most five implementer turns (the first attempt and four fixes) and five reviews. The loop always ends on a review, so the recorded issues describe the code as it stands.
2. **Issues left after iteration five.** The task is marked `done_with_issues`, the open findings are kept and shown, and work moves on. If any task ends this way, the pull request is opened as a **draft** that lists them, or as a regular one if the repo does not support drafts.
3. **Cleanup limits.** A task gets at most three cleanup reviews, with up to two rounds of changes between them. Cleanup suggestions still open after that are recorded but don't count as issues, because the code already works. A defect introduced by the cleanup does count.
4. **No approval of the task breakdown.** Approving the design starts breakdown and then implementation without another stop. You can pause whenever agents are working.
5. **Order.** Tasks within a project run one at a time. Different projects run in parallel, up to a limit per agent.
6. **Human controls.** Pause, resume, retry and cancel exist in addition to the actions you described.
7. **Project notes** are for you. They are not sent to agents.
8. **Commits.** The server makes the commits, not the agents, with one commit in the final history for each task that changed something.
9. **Other git sources.** A local path or a non-GitHub URL works as a starting point, but the result stays on a local branch. Only GitHub gets a push and a pull request.
10. **Simulated work is not pushed by default.** If any role uses the simulated agent, delivery to GitHub is a dry run that shows the pull request it would have opened, unless `ALLOW_SIMULATED_DELIVERY=true` is set for testing. Otherwise, trying the app on a real repo would open a pull request full of placeholder files.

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
- **The design stays fixed within a build after approval.** If implementation shows the design is wrong, the agent reports that it is blocked. You can retry with guidance, or cancel and start again.
- **No Git LFS support.** Repos that keep files in Git LFS are not tested and may not work.
- **Submodules are not fully guarded.** Git settings that an agent plants in a submodule inside the working copy are not removed, and can run a program when the server commits. It does not get the GitHub token. Without a sandbox, an agent can run such a program itself, so this matters only once agents are isolated.
- **Some leftover processes can survive a turn.** The server starts from processes that show the turn's marker in their environment and from process groups it has seen during the turn, and follows children and groups from there. It looks every two seconds, so a program that none of these links leads to by then escapes. Programs started with a clean environment don't show the marker, and on macOS neither do system programs such as `sleep`. After the server was killed, the groups it had seen are unknown. See [04-agents.md](04-agents.md#running-a-cli).
- **No rebase on a moving base branch.** If the base branch changes during the project, the pull request may show conflicts for you to resolve.
- **Projects cannot be deleted** from the UI. Cancelled projects remain listed and keep their folders.
