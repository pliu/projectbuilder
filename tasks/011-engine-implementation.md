# 011: Engine: review loop, delivery and recovery

## Goal

The engine implements, reviews, finalizes and delivers, and survives being stopped at any point.

## Context

- [01-workflow.md](../docs/architecture/01-workflow.md): Implementation, Delivery, Restart
- [02-data-model.md](../docs/architecture/02-data-model.md): Crash safety
- Extends task 010.

## Scope

Build:

- The actions `StartTask`, `RunImplementer`, `RunReviewer`, `FinalizeTask`, `StartDelivery` and `Deliver`
- Recovery tests with a way to stop the engine at chosen points

Leave alone:

- Resuming an interrupted turn midway; rebasing on a changed base branch

## Expected behavior

- The repo is reset to the checkpoint before every implementer and reviewer turn, and after every reviewer turn
- The approved design directory is restored before each checkpoint
- Conversations continue within a task and start fresh for the next
- Each finished task is one commit; a task without changes adds none
- Delivery follows the Delivery table; a dry run stores the title and body and contacts nothing
- Correctness and cleanup run as two stages with separate reviewer conversations
- Unresolved defects from either stage make the pull request a draft that lists them

## Acceptance criteria

- A default simulated project completes with tasks passing correctness on iterations 1, 2 and 3, task 2 cleaned up on iteration 2, and one commit per task
- `[sim:never-pass]` stops at five iterations, keeps its findings, still gets its cleanup review, and continues to task 3
- `[sim:never-clean]` stops at three cleanup reviews and ends as `done`; `[sim:cleanup-breaks]` ends as `done_with_issues`
- `[sim:crash]`, `[sim:blocked]`, `[sim:limit]` and `[sim:no-cost]` behave as documented
- A test agent that edits files as reviewer, or changes the approved design, has those changes undone
- With `ALLOW_SIMULATED_DELIVERY`, a local bare repo and a fake provider, the branch is pushed and one pull request is opened
- Stopping before and after every commit point, then restarting, gives the same final repo content and no duplicated findings, commits or pull requests

## Verification

```sh
go test ./internal/engine/... -race -count=3 -timeout=30m
```
