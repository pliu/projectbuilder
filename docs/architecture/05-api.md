# HTTP API

JSON over HTTP under `/api`. Everything else serves the UI.

## Conventions

Errors have one shape:

```json
{ "error": { "code": "conflict", "message": "Revision 1 is no longer current.", "fields": {} } }
```

| Status | Code | When |
|---|---|---|
| 400 | `invalid` | Bad input; `fields` maps field names to messages |
| 403 | `forbidden` | Wrong `Host` or `Origin`, or a change that is not sent as `application/json` |
| 404 | `not_found` | |
| 409 | `conflict` | The action isn't allowed in the current state |
| 500 | `internal` | Details are logged, not returned |

Request and response types are Go structs in `internal/server`. TypeScript types are generated from them with `tygo` and checked in, and a test fails if they are out of date.

## Endpoints

### General

| Method and path | Purpose |
|---|---|
| `GET /api/meta` | Registered agents with `name`, `available` and `test_only`, role defaults, and whether a GitHub token is set |
| `GET /api/events` | Live updates |

### Projects

| Method and path | Body | Purpose |
|---|---|---|
| `GET /api/projects` | | List, most recently updated first |
| `POST /api/delivery-preview` | `source`, `agents`, optional `pull_request` | Return `kind` and `repository` without probing the remote |
| `POST /api/projects` | See below | Create and start |
| `GET /api/projects/{id}` | | The project as it is now, with its allowed actions and usage totals |
| `PATCH /api/projects/{id}` | `name`, `notes` | Edit details; omitted fields are unchanged |

GitHub imports default to `local_branch`. Set `pull_request: true` in both requests to opt in to pushing and opening a pull request. Creation then checks the server token and write access. Simulated GitHub projects still preview a PR as `dry_run` unless simulated delivery is enabled. A recognized GitHub source returns its `repository` even for local delivery.

Pass the preview’s `kind` as `expected_delivery` on creation. A mismatch returns HTTP 409 before any repository probe. Callers that omit this field accept the current server policy.

### Actions

Approval requires the current revision’s `hashes` array from the project response. Missing, unreadable or changed files cause HTTP 409. Refresh the project and review any changes before submitting again.

Each action returns the updated project. [01-workflow.md](01-workflow.md#human-actions) says when each is allowed.

| Method and path | Body |
|---|---|
| `POST /api/projects/{id}/product_review` | Current `version`, `decision` and optional `guidance` for a [product review](#product-review) |
| `POST /api/projects/{id}/improve` | Current project `version`, an `operation` and its [inputs](#improvement-commands) |
| `POST /api/projects/{id}/continue` | `revision` of the completed build and a new `brief` |
| `POST /api/projects/{id}/answers` | `round`, `answers` (question id to text) |
| `POST /api/projects/{id}/approve` | `revision`, `hashes` from that revision in document order |
| `POST /api/projects/{id}/feedback` | `revision`, `comments` (at least one; see below) |
| `POST /api/projects/{id}/pause` | `{}` |
| `POST /api/projects/{id}/resume` | `{}` |
| `POST /api/projects/{id}/retry` | `guidance` (optional) |
| `POST /api/projects/{id}/cancel` | `build` number from the confirmation |

Cancel requires the current `build` number. A missing or stale number returns HTTP 409. If `recovery_pending` is true, wait before editing files. The UI polls the project until the worker exits and cleanup has finished.

Feedback is sent as one batch

```json
{
  "revision": 1,
  "comments": [
    { "document": "modules/storage.md", "body": "Use SQLite instead of JSON files." },
    { "document": "", "body": "Overall this is more than I need. Drop sync." }
  ]
}
```

An empty `document` means the whole design. Any other value must name a document in that revision, and `body` can't be blank.

Repeating an action gets a 409 if it is no longer allowed, or if its round or revision is no longer the current one. A repeated retry is accepted if the project has failed again.

### Documents and history

| Method and path | Returns |
|---|---|
| `GET /api/projects/{id}/designs/{revision}/{path...}` | A design document as Markdown with its `X-Document-Hash` header |
| `GET /api/projects/{id}/screenshots/{name}` | A PNG referenced by a measurement in this project |
| `GET /api/projects/{id}/tasks/{number}` | The task, its document, and findings by stage and iteration |
| `GET /api/projects/{id}/history` | Questions and answers, design comments and responses, review findings and responses, and failures and retries, oldest first |
| `GET /api/projects/{id}/runs` | Runs, newest first |
| `GET /api/projects/{id}/events?before=` | Timeline page, newest first. Each event has the number of the `task` being worked on, or 0 |
| `GET /api/runs/{id}` | One run with its prompt |
| `GET /api/runs/{id}/log?offset=` | Log text from an offset, plus the next offset |

## Creating a project

Use the agent names returned by `GET /api/meta`. The examples below use a server started with `ENABLE_SIMULATED_AGENT=true`. A standalone server with the default configuration offers `claude`, `codex` and `agy`. The `reviews` object lists the task reviewer, build reviewers and build implementer. Metadata gives the real-agent policy and each project returns its resolved assignments.

```json
{
  "name": "Todo app",
  "brief": "A command-line todo list that...",
  "notes": "",
  "source": { "kind": "git", "url": "https://github.com/me/todo", "base_branch": "" },
  "agents": { "planner": "simulated", "implementer": "simulated", "reviewer": "simulated" }
}
```

For a from-scratch project, `source` is `{ "kind": "new" }`. An empty `base_branch` means the repo's default.

The request checks access to the repo before it returns, which can take a few seconds. Cloning happens afterwards, in `setup`. The response is `201` with the project.

For a Git project, replace `brief` with `improvement` to assess the selected branch first. Its value has the same shape as `settings` below.

## Product review

Read `builds[].product_review` for the reviewed commit, verdict, summary and evidence. The field is null when no report is available. An evaluation turn with an empty session is a standard product review. Improvement evaluations have their own session and cycle.

When `allowed_actions` includes `product_review`, send the current project `version` and one `decision` to `POST /api/projects/{id}/product_review`. Use `fix` to add a repair task, `rerun` to evaluate the same commit again, or `deliver` to approve an inconclusive result. The first two can include `guidance` of up to 16000 bytes. A stale version, a request to deliver a failed result or a changed checkout before repair returns HTTP 409.

## Improvement commands

Read `allowed_improvements` from the project response. Send one of those operations with the current `version` to `POST /api/projects/{id}/improve`. A stale version or unavailable operation returns 409. Refresh before deciding again.

```json
{
  "version": 12,
  "operation": "start",
  "settings": {
    "mission": "Reduce the steps to enter a task",
    "scope": "Task form and validation tests",
    "strategy": "simplify",
    "max_cycles": 2,
    "minutes": 1440,
    "automatic": false,
    "check": "npm ci && npm test"
  }
}
```

The latest cycle's `proposals` are in rank order. Open and deferred entries form the remaining backlog. Each `priority` is `high`, `medium` or `low`, or empty for older rankings. A nonzero `backlog_age` means the cycle reused a ranking from that many cycles ago. Its original critique and rationale are available in the earlier cycle. IDs stay stable across reused rankings, and the project version still guards every decision.

The `select`, `defer` and `dismiss` operations take a `proposal` ID from the current cycle. Use `text` for an edited brief, a decision reason or a new mission with `steer`. The [workflow](01-workflow.md#improvement-sessions) describes when the other controls apply.

Both entry points accept `minutes` from 1 to 43,200. Zero or an omitted value means no time limit and the response has `deadline: null`. The cycle limit (1–100) and per-turn timeout still apply.

When `allowed_improvements` includes `extend`, send `{"version": 12, "operation": "extend", "minutes": 1440}` to the improvement endpoint using the current project version. The positive whole minutes are added to the existing deadline and the current cycle's session duration, up to 43,200 minutes total. The current turn continues. A stale version or an expired deadline returns 409.

For timed sessions, the UI refreshes the project at the deadline even when the server sends no event. A discard confirmation expires on any version change. The next mission draft survives refreshes within one session and cycle.

The server checks the deadline again when it receives a selection or rerun. A late request returns 409 and leaves the current comparison available. The session's `blocked_by` value is empty or `deadline`. Use `stop_reason` for display. A cycle's `evaluation` records the evaluator's explanation and `reason` records the effective outcome or owner decision.

## Continuing a project

When `allowed_actions` includes `continue`, send the completed revision and a nonblank brief to `POST /api/projects/{id}/continue`. The response contains the same project in its new build. A stale revision, non-completed project, or changed checkout returns HTTP 409. A blank brief returns HTTP 400.

The project’s `builds` array is ordered oldest first and includes the current build. Each entry has a `number`, `brief`, `start_sha`, `end_sha`, `last_round`, `revision`, `last_task`, PR fields and `finished_at`. A candidate can have an end commit even after rejection. Use the project's `accepted` build number to identify the baseline. A new import starts with an empty `builds` array and `accepted` set to zero. Use revision zero to continue manually after an assessment with no design. Round, revision and task numbers are cumulative boundaries. The list and project detail report `tasks_total`, `tasks_finished` and `has_issues` for the active build while work is underway and for the accepted baseline between builds. An imported baseline has no tasks. Usage spans every build. PR details belong to the published build even if a later candidate was rejected. A run's `build` is zero for assessments before selection. Each task identifies its `build` and includes a `defects` list containing the ID, title, file and line of each open defect. History entries for rounds and revisions include the corresponding `planner` run when available.

## Project response

An excerpt; `web/src/api/types.ts` has every field:

```json
{
  "id": "0193...",
  "name": "Todo app",
  "brief": "...",
  "notes": "",
  "folder": "/Users/me/projectbuilder/projects/todo-app-3f9a1c2e",
  "source": { "kind": "git", "url": "...", "base_branch": "main", "work_branch": "projectbuilder/todo-app-3f9a1c2e" },
  "agents": { "planner": "simulated", "implementer": "simulated", "reviewer": "simulated" },
  "phase": "implementation",
  "run_state": "active",
  "error": "",
  "allowed_actions": ["pause", "cancel"],
  "recovery_pending": false,
  "tasks_total": 2,
  "tasks_finished": 1,
  "has_issues": false,
  "current_run": { "id": "...", "kind": "review", "agent": "simulated", "status": "running", "task": 2, "stage": "correctness", "iteration": 1, "not_before": null },
  "current_runs": [{ "id": "...", "kind": "review", "agent": "simulated", "status": "running", "task": 2, "stage": "correctness", "iteration": 1, "not_before": null }],
  "rounds": [],
  "revisions": [{ "number": 1, "decision": "approved", "...": "..." }],
  "build_reviews": [],
  "tasks": [{ "build": 1, "after_task": 0, "defects": [], "number": 1, "title": "Storage module", "status": "done", "stage": "correctness", "iteration": 1, "open_defects": 0, "open_cleanups": 0, "usage": { "...": "same shape as below" } }, { "number": 2, "...": "..." }],
  "usage": { "turns": 9, "duration_ms": 412000, "cost_usd": 1.84, "unknown_duration": 0, "unknown_cost": 1, "simulated": true, "estimated": false },
  "usage_by_role": { "planner": { "...": "same shape" } },
  "usage_by_agent": { "simulated": { "...": "same shape" } },
  "delivery": { "kind": "dry_run", "pr_url": "", "pr_title": "", "pr_body": "" }
}
```

`build_reviews` contains the full review after each completed set of tasks, including any owner-requested repairs. It has the same status, usage and findings fields as a task, with `number` zero and `after_task` identifying the last task covered. Build review runs have `task` zero and a review stage. History uses the same `after_task` identifier to group their iterations. Only numbered tasks count toward task progress.

`current_runs` lists all queued and running turns in creation order. `current_run` prefers the first running turn, then a queued turn without a hold, then a held turn. It is null when there are no open turns. For parallel build reviews, `review_complete` becomes true when the combined findings have committed. Until then, an empty findings list is provisional. The iteration’s `reviewer` and `additional_reviewers` contain all successful turns with their individual summaries. For compatibility `second_reviewer` also links to the first additional turn. Each finding includes its reviewer’s name in the body.

`usage` totals every turn, including failed and interrupted ones. `unknown_duration` and `unknown_cost` count the turns missing from each sum, `simulated` is true if any cost is simulated, and `estimated` if any is calculated from tokens. The project list includes the same totals. Each run has its own `started_at`, `finished_at`, `duration_ms`, `model`, token counts, `cost_usd` and `cost_source`.

`allowed_actions` comes from the same rules that check commands, so the UI never reimplements the workflow.

## Live updates

`GET /api/events` is a server-sent event stream covering all projects:

```
id: 412
data: {"project_id":"0193...","type":"task_reviewed"}
```

Messages say that something changed, not what the new value is, and the UI refetches what it is showing. This avoids a second way of delivering state that could disagree with the first.

After a disconnect, the browser sends the last id it saw, and the server replays newer events from the `events` table. Run status changes also create events. Logs are not streamed; the UI polls the log endpoint while a running log is open.

## Local security

The server has no login and starts processes on your machine, so other websites open in your browser must not be able to reach it:

- Listen on `127.0.0.1` only.
- Reject requests whose `Host` is not `localhost` or `127.0.0.1` with the right port. This blocks DNS rebinding.
- Reject changes with a foreign `Origin` or a content type other than `application/json`.
- Send no CORS headers.
