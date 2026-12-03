# 007: Agent interface, registry and pricing

## Goal

`internal/agent` defines how any coding agent is run, and `agent/pricing` turns tokens into cost.

## Context

- [04-agents.md](../docs/architecture/04-agents.md): Agent interface, Time and cost, Adding a real agent
- `/Users/pengliu/code/codey/internal/agent` is the reference. Copy and adapt; it can't be imported.

## Scope

Build:

- `Agent`, `Turn`, `Result`, `Usage`, `CostSource` and `LimitError`
- The header block placed at the top of prompts, with functions to write and read it
- The registry, with availability refreshed every minute
- `agent/pricing`: price tables from codey's Codex and agy adapters, model name matching, and conversion of running totals to one turn's usage

Leave alone:

- Adapters for real CLIs, and the simulated agent

## Expected behavior

- Duplicate or empty agent names, or an unknown default, stop startup
- Slow availability checks run in parallel and don't block reads
- `LimitError` is found even when wrapped
- An unknown model gives an unknown cost, never zero
- A baseline from another conversation is ignored
- Counters that go backwards never produce negative usage
- The header survives a round trip even if it contains Markdown fences or comment markers

## Acceptance criteria

- Pricing tests cover each token type, dated model names, effort suffixes and unknown models
- A failed turn followed by a resumed one counts every token once
- Registry tests pass with the race detector

## Verification

```sh
go test ./internal/agent/... -race
```
