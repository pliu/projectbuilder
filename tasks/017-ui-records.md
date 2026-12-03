# 017: UI: tasks, history, turns and activity

## Goal

A user can see everything that happened in a project, and what each turn took and cost.

## Context

- [06-ui.md](../docs/architecture/06-ui.md): Tabs, History, Time and cost
- [05-api.md](../docs/architecture/05-api.md): history, runs, log and events endpoints
- Uses the document component from task 016.

## Scope

Build:

- The Tasks, History, Turns and Activity tabs
- Run details with tokens, prompt, log and error

Leave alone:

- Changing anything from these tabs; exports; budgets

## Expected behavior

- Tasks show status, stage, iteration, time, cost, document, and each iteration's findings with responses, separated by stage
- History shows every question and answer, design comment and response, review finding and response, and retry, grouped by phase, with filters
- Turns has one row per agent turn with the documented columns, including failed and interrupted ones
- Running time counts up, and a running log follows new output without moving the page if the user has scrolled up
- The project total is the sum of all turns and is identical in the list, the header and the Turns tab
- Unknown costs are never shown as $0

## Acceptance criteria

- Component tests cover each tab, empty states, and totals with unknown, estimated and simulated costs
- With a finished simulated project, every exchange appears in History
- With `[sim:no-cost]`, totals read "at least" with the number of unknown turns
- A project with hundreds of events stays responsive

## Verification

```sh
make build && make test
```
