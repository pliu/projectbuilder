# Improvement batches

## Commit-sized implementation plan

1. Replace session limits, automatic picking and reusable rankings with an ordered selection command. Preserve saved history and distinguish assisted and delegated decisions. Test invalid, duplicate and stale selections.
2. Give the planner and reviewer one integrated brief, an ordered task partition, dependency validation and a focused check before and after each item. Update simulated turns and test the agent contracts.
3. Execute one item at a time in the existing candidate checkout. Persist checkpoints and outcomes, roll back failed groups, block dependents and run the integrated reviews after the queue. Test restart and partial success.
4. Implement batch acceptance, bounded integration repairs, item feedback and adaptive design revisions. Test both modes and verification vetoes.
5. Support explicit publication and manual upstream sync. Test clean merges, conflict isolation and subsequent accepted baselines.
6. Expose the batch model and commands through the HTTP API and regenerate the TypeScript contract.
7. Replace session controls with selection, ordering, brief edits, progress, feedback and review in the web app. Cover the user journeys with browser tests.
8. Update owner and architecture documentation. Verify the Go packages, generated types, UI, browser flows and build.

## Invariants

One assessment offers up to ten proposals. Only an owner selection starts work. One batch owns one build and one disposable candidate. Schema 11 uses batch identifiers for persisted history and turn accounting. Never publish a candidate. Promotion fast-forwards a clean local accepted checkout. Reassessment uses that accepted version and always waits for a new selection. Skipped, failed and blocked items retain their explanations. A failed owner check, empty product diff or unresolved defect prevents promotion.
