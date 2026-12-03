# 018: End-to-end check and user guide

## Goal

The complete application is proven in a real browser, and a new user can run it from the README.

## Context

- [README.md](../docs/architecture/README.md): decisions and known limits
- [06-ui.md](../docs/architecture/06-ui.md): Testing
- All features exist. Fix defects found here in the code they belong to.

## Scope

Build:

- Playwright tests that start the real binary with a temporary data directory
- `make e2e`
- A root `README.md`: what it does, requirements, running, configuration, a first project, simulated directives, where files are, security limits, and how to add an agent
- Corrections wherever the architecture documents and the code differ

Leave alone:

- Real agent adapters and new features

## Expected behavior

- The main test creates a project, answers questions, comments on a document, requests changes, reads the responses, approves and reaches completion
- It checks that diagrams are drawn, that a broken one falls back to its source, that History has every exchange, and that the turn costs add up to the project total
- Other tests cover an existing local repo, a pause and resume, a blocked task retried with guidance, and a server restart during implementation
- Tests don't use the network or the user's data directory

## Acceptance criteria

- `make e2e` passes three times in a row
- Following the README from a fresh checkout gives a running app
- Every variable in `internal/config` is in the README, with the same default
- A real GitHub repo used with simulated agents ends in a dry run, and nothing is pushed

## Verification

```sh
make build && make test && make lint && make e2e
```
