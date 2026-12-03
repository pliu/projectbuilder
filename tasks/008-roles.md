# 008: Role prompts and output checks

## Goal

`internal/roles` builds the prompt for each kind of turn and turns an output directory into a checked result.

## Context

- [04-agents.md](../docs/architecture/04-agents.md): Results are files, Prompts, Role contracts
- Uses types from tasks 002 and 007.

## Scope

Build:

- Embedded templates for plan, breakdown, implement, correctness review and cleanup review
- A parser and checks for each result type
- Pull request title and body text

Leave alone:

- Running agents, copying files and changing state

## Expected behavior

- Each prompt is complete without earlier conversation, names the exact output paths and shows the expected JSON
- Prompts include retry guidance, earlier output problems and the notice that the repo was reset, but only when they apply
- Project notes never appear in a prompt
- The planner is asked for Mermaid diagrams and for a response to every comment
- All problems in an output are reported together, in words an agent can act on
- Required sections are found at any heading level, ignoring case, and not inside code fences
- Output files are read without following links and with a size limit
- The pull request body lists tasks and unresolved defects, but not cleanup suggestions, and stays within GitHub's length limit

## Acceptance criteria

- Saved-output tests cover each prompt in first, later-iteration and retry forms
- Each check in the role contracts has a passing and a failing test
- Missing, empty and malformed `result.json` files each give a clear problem

## Verification

```sh
go test ./internal/roles/...
```
