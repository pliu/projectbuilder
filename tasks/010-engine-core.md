# 010: Engine: turns, planning and breakdown

## Goal

`internal/engine` runs projects from setup until tasks exist, with concurrency, limits, accounting and failures handled.

## Context

- [03-backend.md](../docs/architecture/03-backend.md): engine
- [01-workflow.md](../docs/architecture/01-workflow.md): Setup to Breakdown, Failures
- [02-data-model.md](../docs/architecture/02-data-model.md): Crash safety
- Uses all packages from tasks 002 to 009.

## Scope

Build:

- `New`, `Start`, `Wake`, `Interrupt`, `Stop` and the per-project worker
- The per-agent gate
- The shared sequence for an agent turn
- The actions `PrepareRepo`, `RunPlanner`, `PublishDesign` and `RunBreakdown`

Leave alone:

- Implementation and delivery actions, which are task 011; HTTP

## Expected behavior

- At most one worker runs per project, and no wake is ever lost
- Time is measured around the agent call only
- Usage is saved before output is checked, and kept when the result is discarded
- A usage limit holds every project on that agent, marks the turn `limited` and continues by itself
- Automatic retries wait briefly, longer the second time, and stop waiting on interrupt
- A panic in an action fails that project only
- Pausing or cancelling stops the turn and marks it `interrupted`
- `Stop` returns within its deadline

## Acceptance criteria

- With the simulated agent, a project goes through questions, design, comments, a second design, approval and breakdown
- The approved design is committed in the repo, and the rejected revision is not in git history
- `[sim:invalid]` fails after three attempts, with the check problems in the later prompts, and recovers on retry
- Pausing during a turn keeps its usage and discards its result
- Two projects on one agent respect `MAX_CONCURRENCY`
- All tests pass repeatedly with the race detector

## Verification

```sh
go test ./internal/engine/... -race -count=5
```
