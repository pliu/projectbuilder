# Implementation tasks

Tasks are done in order, one at a time. Each document is written for an agent that has seen nothing else.

| Task | Result |
|---|---|
| [001-scaffold](001-scaffold.md) | A Go server that starts, reads its configuration and serves an embedded placeholder React app, with one command each for build, test and development. |
| [002-project-domain](002-project-domain.md) | `internal/project` defines every domain type and decides the whole workflow as pure functions. |
| [003-store](003-store.md) | `internal/store` and `internal/store/sqlite` persist all state, with atomic workflow changes. |
| [004-gitops](004-gitops.md) | `internal/gitops` performs every git operation safely in repos that untrusted agents can modify. |
| [005-workspace](005-workspace.md) | `internal/workspace` owns the project folder and safely moves agent-written documents into place. |
| [006-hosting](006-hosting.md) | `internal/hosting` recognizes GitHub repos, checks push access and opens pull requests. |
| [007-agent-core](007-agent-core.md) | `internal/agent` defines how any coding agent is run, and `agent/pricing` turns tokens into cost. |
| [008-roles](008-roles.md) | `internal/roles` builds the prompt for each kind of turn and turns an output directory into a checked result. |
| [009-simulated-agent](009-simulated-agent.md) | `internal/agent/simulated` plays every role realistically enough to run whole projects without a real agent. |
| [010-engine-core](010-engine-core.md) | `internal/engine` runs projects from setup until tasks exist, with concurrency, limits, accounting and failures handled. |
| [011-engine-implementation](011-engine-implementation.md) | The engine implements, reviews, finalizes and delivers, and survives being stopped at any point. |
| [012-control](012-control.md) | `internal/control` offers every human command and query as one Go API. |
| [013-http-api](013-http-api.md) | `internal/server` exposes the control service over HTTP with live updates, and the complete backend runs. |
| [014-ui-foundation](014-ui-foundation.md) | A user can see all projects update live and create a new one. |
| [015-ui-project](015-ui-project.md) | A user can follow a project, answer its questions and control it. |
| [016-ui-design-review](016-ui-design-review.md) | A user can read designs with working Mermaid diagrams, comment on documents, and approve or request changes. |
| [017-ui-records](017-ui-records.md) | A user can see everything that happened in a project, and what each turn took and cost. |
| [018-end-to-end](018-end-to-end.md) | The complete application is proven in a real browser, and a new user can run it from the README. |

## Rules for every task

- Read the listed architecture documents first. They are approved: don't change the design to suit the code. If something can't be built as written, stop and say so.
- Stay within the task's scope. Later tasks rely on the documented interfaces.
- Everything must build and all tests must pass when the task ends, not only the new ones.
- Tests never use the network, real credentials or `~/projectbuilder`.
- Add a dependency only if the documents name it or it clearly saves substantial work.
- Pin dependency versions, and commit lock files.

## Process

1. Implement the task and run its verification commands.
2. Review the change against the task and the architecture documents, reporting only problems that should be fixed.
3. Fix or dispute each finding, then review again, for up to five iterations.
   Record every finding and its response in `reviews/<task>.md`, and show them to the user.
4. Run a cleanup review in a new conversation. It looks for duplication, needless complexity, unused code and missed reuse, without changing behavior. Fix or dispute its findings and review again, for at most three cleanup reviews. Later ones also check that the cleanup broke nothing. Record these findings and responses in the same file.
5. Make one commit for the task, and note any unresolved findings.
