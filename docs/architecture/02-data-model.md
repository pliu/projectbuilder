# Data model

## What is stored where

| Data | Authoritative copy |
|---|---|
| Workflow state, questions, answers, design comments, findings, responses, run history | Database |
| Design and task documents | Files in the project folder; the database stores their names and order |
| Code and the approved design | The project's git repo |

Documents are files because agents read them directly and you may want to open or edit them yourself. An edit to a task document takes effect the next time a turn uses it.

## Project folder

```
~/projectbuilder/                       DATA_DIR
  projectbuilder.db
  lock                                  prevents two servers using one data dir
  projects/
    todo-app-3f9a1c2e/                  <slug>-<suffix>
      planner/                          temporary checkout for turns that don't work in candidate/, and for the verification command
      review-<agent>/                   temporary checkout for one build reviewer
      candidate/                        checkout that a build or an upstream sync works in
      check-<id>.png                    screenshots from the verification command
      reset-candidate                   only while the candidate has changes to undo; the commit to return to comes from the database
      repo/                             the owner's checkout of the accepted result
        docs/architecture/todo-app/     approved design, committed
      design/
        rev-001/                        every revision, including rejected ones
          overview.md
          modules/storage.md
        rev-002/
        approved-001/                   approved files for revision 1
        approved-002/                   approved files for revision 2
      tasks-001/                        tasks for build 1
        001-storage.md
        002-http-api.md
      tasks-002/                        tasks for build 2
      runs/
        <run id>/
          prompt.md                     exactly what the agent was sent
          output/                       where the agent writes its result
            result.json
          log.txt                       the agent's process output
```

The default data directory is outside the projectbuilder source tree on purpose. Agent CLIs read instruction files from parent directories, so nesting project folders here would feed projectbuilder's own instructions to them.

The slug is derived from the name at creation. Renaming a project does not move its folder or change its branch.

## Entities

```
project 1--* question_round 1--* question
        1--* design_revision 1--* design_document
                             1--* design_comment
        1--* task 1--* finding
        1--* run
        1--* previous_build
        1--* work_history (one per earlier batch)
        1--* event
```

## Schema

Ids are UUIDs stored as text. Times are UTC in RFC 3339 format. Enumerations are checked in Go and by `CHECK` constraints.

### projects

| Column | Notes |
|---|---|
| `id`, `slug`, `dir_name` | Fixed at creation |
| `name`, `notes` | Editable at any time |
| `brief` | What to build; the planner's starting point |
| `source_kind` | `new` or `git` |
| `repo_url`, `base_branch`, `base_sha`, `work_branch` | `repo_url` is empty for `new` |
| `planner_agent`, `implementer_agent`, `reviewer_agent` | Agent names, fixed at creation |
| `phase`, `run_state` | See [01-workflow.md](01-workflow.md#state) |
| `error` | Why it is `failed`; empty otherwise |
| `guidance` | Retry instructions, kept until an agent turn succeeds or the batch or operation ends |
| `attempt` | Failed attempts at the current action; reset on success and on retry |
| `current_revision` | 0 until a design exists |
| `design_commit` | Set when the approved design is committed |
| `delivery_kind` | `none`, `local_branch`, `dry_run` or `pull_request`; decided at creation |
| `pr_url`, `pr_title`, `pr_body` | Title and body are also filled in by a dry run |
| `state_version` | Increases with every workflow change; see below |
| `accepted_build`, `accepted_sha` | The result the next build starts from. Build 0 is the imported repository. A sync changes only the commit |
| `created_at`, `updated_at`, `finished_at` | |
| `work` | Current stage, latest batch and project routing for inspections and feedback |

New projects store `planner_triage: true` in `work`. The reviewer inspects first. The planner inspects second, merges proposals and classifies feedback on the finished build. Projects without this field keep the original order and the reviewer handles feedback.

### work_history

Every [piece of work](01-workflow.md#pieces-of-work) is a batch. Its `settings` say who chose the work (`discover`), the brief or direction (`mission`), the `scope`, whether it is `delegated`, and the verification command (`check`). Its `items` carry the numbers of their first and last task, their status and whether feedback has removed them. A brief of the owner is a batch with a single item and number 0. Discovered work also keeps its ranked `proposals`. A project has a batch from its creation on, which holds the first settings during `setup`.

Each row holds an earlier batch in full, including its comparison. The project ID and ordinal identify the row. Archiving a batch and starting the next are atomic.

### question_rounds and questions

- `question_rounds`: `id`, `project_id`, `number`, `created_at`, `answered_at`
- `questions`: `id`, `round_id`, `position`, `text`, `why`, `options` (JSON list, may be empty), `answer` (empty means "use your judgment")

### previous_builds

Starting another build archives the last one here. Each row holds its number, brief, start and end commit IDs, last question round, approved revision, last task, PR fields and completion time. Build numbers start at 1. The current build uses the project’s brief and base SHA. Its end SHA is the final reviewed commit, including any build review fixes.

The transaction that starts a follow-up build archives the previous build, changes the workflow state and appends a `continued` event. Existing questions, revisions, tasks, findings, runs and events keep their IDs. Their numbers identify the build through the archived boundaries. Each build has its own task directory and frozen design. Every build uses a separate candidate checkout until its result is promoted.

### Design corrections

The current batch in `projects.work` keeps a chronological `corrections` list. It moves to `work_history` with the batch. Each proposal records the revision, task or build review, stage, iteration, participants, timestamps, reasons, owner decision and Git references. Each changed document has a server-generated diff from the preceding checkpoint, a cumulative diff from the design commit and the proposed text. These survive task squashing and candidate replacement. Only approved versions supply current document text.

While a proposal awaits review or an owner decision, `pending_implementation` holds the implementation result. Approval applies it and records the decision in the same transaction. Rejection or discard clears it. Existing batches without these fields have no corrections.

### design_revisions, design_documents and design_comments

- `design_revisions`: `project_id`, `number`, `summary`, `created_at`, `decision` (`pending`, `approved` or `changes_requested`), `decided_by`, `decided_at`, `approved_hashes`
- `design_documents`: `project_id`, `revision`, `position`, `path`, `title`
- `design_comments`: `id`, `project_id`, `revision`, `position`, `document_path` (empty means the whole design), `body`, `response_action` (`changed`, `not_changed` or empty), `response_note`, `response_revision`

`approved_hashes` holds an ordered JSON array of SHA-256 digests. Each hash covers the document path, a zero byte and the file contents. The workspace verifies the frozen copy before publication and when displaying an approved document.

Comments belong to the revision they were written about. The response is filled in when the next revision is accepted, and `response_revision` says which one that was.

### tasks

The table stores numbered tasks and build reviews. A build review has number 0 and records its last covered task in `after_task`, so it does not consume a task number. The API exposes reviews separately. A repair task gets a new number and a new review, preserving earlier results.

| Column | Notes |
|---|---|
| `id`, `project_id`, `number`, `title`, `path` | `number` sets the order |
| `after_task` | Last task that a build review covers; 0 for numbered tasks |
| `repair_brief` | Inline instructions for a repair task, which has an empty path |
| `status` | `pending`, `implementing`, `reviewing`, `finalizing`, `done` or `done_with_issues` |
| `stage` | `correctness` for numbered tasks. Build reviews progress from `correctness` to `cleanup`. A review of a repair ends after `correctness` |
| `iteration` | 0 before the task starts, then 1 to 3 within each stage. A numbered task shows 4 while the implementer responds to its third review |
| `final_correctness_round` | Last correctness round when a build review enters cleanup. Otherwise zero |
| `base_sha` | Commit the task started from |
| `previous_checkpoint_sha` | Preceding checkpoint for reviews of the latest fixes, including fixes that made no edits |
| `checkpoint_sha` | Last saved commit; what the candidate is reset to |
| `commit_sha` | The squashed commit, once finished; `base_sha` if the task changed nothing |
| `implementer_summary` | From the latest implementer turn, for the reviewer. Earlier ones are kept in `runs.summary` |

### findings

`id`, `task_id`, `stage`, `iteration`, `kind` (`defect` or `cleanup`), `position`, `title`, `body`, `file`, `line`, `response_action` (`fixed`, `disputed` or empty), `response_note`

Reviewers reassess the previous round's findings and responses. After a build review stage, only unanswered or disputed findings from the final review remain open. Earlier rounds stay in history.

### runs

One row per agent attempt.

| Column | Notes |
|---|---|
| `id`, `project_id`, `task_id`, `stage`, `iteration` | The last three are empty for planner runs |
| `output_run_id` | The attempt that owns the output directory. An attempt that continues a suspended turn keeps the original ID. |
| `kind` | `plan`, `breakdown`, `implement`, `review`, `inspect`, `scope`, `feedback`, or `evaluate` (the final check). |
| `build`, `session`, `batch` | Owner of the run. `batch` is zero for work that the owner described. Inspections have build number zero |
| `agent` | Name of the agent used |
| `status` | `queued`, `running`, `succeeded`, `failed`, `limited`, `interrupted` |
| `not_before` | When the agent can work again, if the run is waiting for a usage limit or met one. Cleared when a waiting run starts; otherwise kept, so that the hold survives a restart. Lifting a hold moves later times to the present |
| `summary`, `error` | |
| `created_at`, `started_at`, `finished_at` | `started_at` is when the agent started, so time spent queued is not counted |
| `duration_ms` | Time the agent ran; empty if unknown |
| `model` | Model that ran, or the one assumed for pricing |
| `input_tokens`, `cached_input_tokens`, `cache_write_tokens`, `output_tokens` | No token is counted in two columns; empty if not reported |
| `cost_usd` | Empty if unknown, which is different from zero |
| `cost_source` | `reported`, `calculated`, `simulated` or `unknown` |
| `session_id`, `resume_state` | Agent session and its usage accounting state; empty if there is none to continue or the owner has discarded the turn |

Costs are fixed when the turn ends, so later price changes don't alter history. Task and project totals are summed from runs when read and are not stored. A total also says how many turns have an unknown time or cost, and whether it includes calculated or simulated costs.

The engine writes the session ID as soon as it is available and saves the final values with usage. Before resuming a turn after a usage limit, a pause or a shutdown, it checks the run’s agent, build, batch, kind, task, stage and iteration, and the commit of the checkout.

A role that shares context across turns continues the session of its latest turn that returned, including failed attempts, in the same build and task. Independent turns start fresh, unless they continue a suspended attempt at the same turn. Some agents report running totals for a conversation, and `resume_state` holds the last total seen. Skipping it after a failure would count that turn twice.

### events

`id` (increasing integer), `project_id`, `type`, `message`, `actor` (`system` or a user), `created_at`, `task` (number of the task being worked on, or 0; always 0 for changes of a run or of the name and notes)

An append-only timeline, written in the same transaction as the change it describes. It drives the activity view and live updates. The event for a retry contains the full guidance text, since `projects.guidance` is cleared after use. State is never rebuilt from it.

## History view

The history shown in the UI is assembled from `question_rounds`, `design_revisions`, `design_comments`, `findings`, `runs`, and the events for failures and retries, ordered by time. Each successful planning turn commits a question round or design revision and the corresponding event together. History pairs successful planning turns in creation order with those events in ID order before sorting for display.

## Concurrent changes

A human can pause or discard while a turn is finishing. Every workflow change therefore states the `state_version` it was based on, and fails if the stored one differs. When the engine loses that race, it discards the turn's result and reloads the project.

Edits to the name and notes do not touch `state_version`, so typing a note can never discard an agent's work. If they change anything, they add an event in the same transaction.

## Crash safety

When an agent turn returns, successfully or not, its time, tokens, cost and conversation are saved at once, in their own transaction and without a `state_version` check. They are kept even if the output is invalid or the result is discarded.

Then, if it succeeded:

1. Validate its output.
2. Write files or commits to fixed, predictable locations.
3. In one transaction: save the results, update the state, mark the run `succeeded` and add an event.

If the server itself dies during a turn, that turn's time and cost are unknown and are shown that way.

A crash before step 3 leaves the old state, and repeating the action overwrites whatever step 2 left. Squashing a task is also repeatable, because it always starts from `base_sha`.

## Database initialization

The server initializes an empty database in one transaction using [schema.sql](../../internal/store/sqlite/schema.sql). It reopens databases with the current schema version and refuses all others. SQLite uses WAL mode and enforces foreign keys.
