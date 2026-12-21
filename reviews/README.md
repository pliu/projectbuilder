# Review records

Claude implements each task and Codex reviews it. Each file here holds every review round for one task: Codex's findings as written, and Claude's response to each (fixed, or disputed with a reason).

`final.md` is the review of the whole repo after all tasks, by Codex and Claude. `decisions.md` is the review of the changes that the owner approved after it. `real-agents.md` is the review of the adapters for Claude Code and Codex.

The [design and correctness audit](audit.md) covers the application at `e278e09` and records the fixes. Its ten reproductions now run as regression tests.

The [21 December audit](2026-12-21-audit.md) covers verification, approval, improvement budgets, review context and worker history at `95a7f07`. The follow-up summarizes the fixes. Reproduction patches in this directory target the commits named in their reports. The maintained tests live alongside the code.
