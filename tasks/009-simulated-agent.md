# 009: Simulated agent

## Goal

`internal/agent/simulated` plays every role realistically enough to run whole projects without a real agent.

## Context

- [04-agents.md](../docs/architecture/04-agents.md): Simulated agent
- Uses the header from task 007, and its output must pass the checks from task 008.

## Scope

Build:

- An `Agent` named `simulated`, with the default behavior and every directive in the document

Leave alone:

- Special cases for this agent anywhere else, apart from the delivery rule already in task 002

## Expected behavior

- It decides only from the prompt header and the files it is given, so it behaves the same after a restart
- It waits for `SIMULATED_DELAY`, writes some log lines during that time, and stops at once when cancelled
- Designs are written about the actual project name and brief, and include a flowchart and a sequence diagram
- Every comment and finding gets a response
- Tokens and costs are fixed per turn kind and marked `simulated`
- It writes only to the repo and the output directory

## Acceptance criteria

- Output for every turn kind passes the real checks from `roles`
- Each directive has a test
- The same header gives the same files every time
- Cancelling returns promptly with the conversation id

## Verification

```sh
go test ./internal/agent/simulated/... -race
```
