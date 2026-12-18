# Implementation plan for continuous project improvement

Implemented on `self-improving` · [Using the feature](../README.md#improve-a-completed-project)

You can also [start from an existing repository](../README.md#improve-an-existing-repository).
The imported commit serves as the baseline until a build is accepted.

The plan below records the rollout and acceptance criteria. The implementation
stores session and cycle history as a versioned part of the project row in
SQLite, with separate run links for accounting. Every assessment, ranking,
scope review and evaluation starts a fresh conversation. For browser evidence,
the owner supplies the journey as a check command and can save its screenshot
to `$PB_SCREENSHOT`.

Give ProjectBuilder a mission, an allowed scope and a limit. It inspects the
working product, picks one useful change, builds it and compares the result
with the last accepted version. Only improvements that pass the comparison
become the starting point for another cycle. An assessment can end the
session without changing any code.

## First release

Ship **one assisted cycle** first. The owner chooses a proposal, answers any
planner questions, reviews the design and sees the before/after evidence
before accepting the change. The project stays usable at its original commit
throughout. Then add automatic repetition and optional delegated approval.
Existing projects and **Continue building** keep their current behavior when
no session is active.

For example, give a finance app the mission “Make entering transactions on
a phone faster without removing validation.” The critic reproduces a six-step
entry flow. The selected proposal targets four or fewer steps, with the same
validation and no duplicate submissions. Run the same journey against both
commits. A four-step flow that saves twice fails. If the journey cannot run,
show the missing evidence and wait for a decision.

## Workflow

```mermaid
flowchart TD
    A[Completed project] --> B[Inspect accepted commit]
    B --> C{Worthwhile proposal?}
    C -->|No| Z[Finish and report]
    C -->|Yes| D[Select proposal and freeze checks]
    D --> E[Continue in a candidate checkout]
    E --> F[Plan, approve, implement and review]
    F --> G[Compare baseline and candidate]
    G --> H{Decision}
    H -->|Pass and approved| I[Promote verified commit]
    H -->|Fail| J[Keep baseline and record rejection]
    H -->|Inconclusive| K[Wait for owner or retry evaluation]
    K -->|Rerun| G
    K -->|Decline| J
    K -->|Owner verifies subjective criteria| H
    I --> L{Another cycle allowed?}
    J --> L
    L -->|Yes| B
    L -->|No| Z
```

Use the existing project worker, versioned store commits and pure
`Next` / `Advance` decisions. Persist each transition. Do not start a
second worker, timer loop or recursive HTTP client for the same project.

## Implementation sequence

### 1. Define the session and its history

In [internal/project](../internal/project) add these records to the snapshot
and change model. Add migration 005 and matching reads and writes in
[internal/store/sqlite](../internal/store/sqlite).

| Record | Persisted information |
| --- | --- |
| Session | Project, mission, strategy, scope, approval mode, limits, status, accepted build and SHA, stop reason |
| Cycle | Session and sequence number, mission version, baseline, selected proposal, optional build number, candidate SHA, stage, decision and reason |
| Proposal | Stable ID, problem, evidence, expected benefit, scope, effort, priority, status and rejection reason |
| Evaluation | Frozen criteria and check versions, both SHAs, observations per criterion, regressions, artifact references and verdict |

Allow one live session per project. Link every turn to its cycle, including
inspection, planning, retries and evaluation. Extend SQLite constraints for
new run kinds, roles and events. Keep old rows valid. Update startup recovery
so a runnable assessment on a completed project wakes after a restart.

Keep the session stage separate from the project's build phase. Before
starting a build, let the session drive inspection, selection and baseline
checks. During a build, let the existing workflow drive the project until
the last task finishes. The session then owns evaluation and promotion.
Check session ownership in both allowed actions and command validation.
Persist the cycle decision, build outcome and next stage in one versioned
change. Use session ID and cycle number to reject late results.

Keep two concepts separate in [build.go](../internal/project/build.go).
The latest attempt determines numbering for builds, rounds, revisions and
tasks. The latest accepted build supplies the code, brief and design used
for continuation. Record an attempt's outcome even if it stopped before
creating a task. Keep rejected attempts visible in history. Treat existing
completed builds as accepted.

**Done when** an old database upgrades, duplicate starts conflict, and a
rejected attempt followed by a manual continuation preserves both the
accepted baseline and unique history links.

### 2. Ship an assessment that can stop without making changes

Add **Assess project** beside **Continue building** in
[ActionPanel.tsx](../web/src/project/ActionPanel.tsx). Start with a mission,
allowed scope and strategy. Offer Balanced, Polish, Expand, Harden, Optimize
and Simplify as prioritization preferences. Only propose features when the
owner allows expansion.

Add two structured turns through [internal/roles](../internal/roles) and
[turn.go](../internal/engine/turn.go). Use the existing agent selections.

1. The **critic** uses the reviewer in a fresh conversation and disposable
   checkout. Inspect the accepted design, code, unresolved findings and
   runnable product. Record observed behavior, reproduction steps and
   evidence. Label anything that could not be exercised.
2. The **product manager** uses the planner to merge findings into the
   backlog, rank them by mission fit, impact, confidence and effort, and
   recommend one proposal or explain why to stop. Revisit dismissed items
   only with new evidence. Let the owner select, edit, defer or dismiss.

Validate structured output and referenced IDs. Scope conversation reuse to
the cycle and role. Keep private project notes out of prompts. Return
assessment results via the control service, HTTP API and existing event
stream. Regenerate the TypeScript types with `make generate`.

**Done when** the simulator can produce a ranked backlog or a justified
no-op. Neither path creates a build, changes the work branch or contacts
hosting. This is the first independently useful milestone.

### 3. Run the selected proposal as a local candidate

Generate a brief with the problem, exclusions, target behavior, required
regression checks and evidence to collect. Freeze the criteria and collect
baseline results before implementation. Bind selection to the session,
cycle, proposal version and accepted SHA. Reject stale submissions.

- Factor the continuation transition out of [apply.go](../internal/project/apply.go)
  and share the clean-checkout and frozen approval logic in
  [control.go](../internal/control/control.go). Keep the existing question,
  design feedback, breakdown, implementation and review paths.
- Create a separate local clone at the accepted SHA. Route candidate Git
  operations, design publication and recovery markers to it through
  [internal/workspace](../internal/workspace). Keep the accepted checkout
  untouched. Reject competing manual continuations while a session owns
  the project.
- In [next.go](../internal/project/next.go), route a finished candidate to
  evaluation before `StartDelivery`. Read its final task commit using the
  existing saved-commit logic. `Build().EndSHA` is populated only after
  completion today. Guard the delivery action itself against unaccepted work.

**Done when** restarting during implementation recovers the candidate,
the original checkout stays unchanged and even a GitHub-backed candidate
produces zero pushes or PR updates.

### 4. Evaluate, promote or discard

Use a fresh **evaluator** conversation on the reviewer agent. Run the same
checks on clean copies of both commits with the same fixtures and environment.
Keep the check definitions outside the candidate's editable tree. Start
with repeatable tests and measured commands. Add browser journeys and
paired screenshots for visual workflows. Store exit status, measurements,
logs and bounded artifact links with each criterion.

| Evidence | Decision |
| --- | --- |
| Target met, required checks pass and no open candidate defects | Eligible for acceptance |
| Target missed, new regression or unresolved candidate defect | Reject and record why |
| Missing, inconsistent or subjective evidence | Wait for owner review or a rerun |

The server runs the frozen checks with timeouts and records their results
independently of the evaluator. An agent verdict cannot override a
failed check. Assisted mode shows the owner the diff and evidence before
promotion. A rejection leaves the baseline in place and records the attempt.
Finish a rejected or discarded build with its own outcome and return the
project to a continuable state. Adapt the current last-task requirement
in `Apply(Continue)` to validate the accepted build even after an abandoned
planning round. Preserve the most recently published PR metadata separately
from the last attempted build.

For promotion, persist the intended old and new SHAs, import the verified
commit and confirm it descends from the baseline. Recheck the original
branch, SHA and checkout cleanliness before fast-forwarding. If the owner
edited the checkout, pause without resetting it. On restart, reconcile a
pending promotion against both SHAs before updating the accepted build
pointer. Any unexpected state requires review.

**Done when** acceptance advances exactly once, rejection preserves the
baseline, and a crash between Git and SQLite writes cannot cause a second
promotion or erase local edits. This completes the first assisted release.

### 5. Automate repetition and add controls

Add **Improve automatically** with an explicit choice of approval mode.
Default to assisted. For delegated approval, record the owner's scope and
limits, validate the proposed change against them and record system
decisions separately from human approvals. Use the same content hashes and
frozen design mechanism. Escalate unanswered material questions, scope
changes and uncertain verdicts. Keep unattended work limited to trusted
projects and explain the existing unsandboxed agent permissions.

- Count each selected attempt, including rejected ones. Stop on no useful
  proposal, cycle limit, deadline, exhausted spending allowance or two
  consecutive rejections. Never create an empty continuation.
- Check limits before every paid turn. Include failed and interrupted runs.
  Pause on unknown cost when a dollar limit is set. Explain that post-turn
  accounting allows the last turn to exceed the threshold.
- Show the current cycle, mission, backlog, spend, accepted SHA, evidence
  and stop reason in Overview. Reuse pause/resume. Apply **Steer** to the
  next assessment. **Stop after cycle** finishes the current decision.
  **Discard and stop** abandons the candidate and leaves the accepted
  project available for normal continuation.
- Keep accepted changes local during the session. Offer **Publish accepted
  changes** at the end for GitHub projects. Summarize all accepted builds
  since the last publication, preserve manual PR edits and retain dry-run
  rules. Retry publication against the recorded SHA without rerunning a
  cycle. Show any unpublished commits before a later manual build can
  deliver them.

**Done when** two accepted cycles use successive baselines, a rejected cycle
never becomes the next baseline, and stopping always leaves a clear history
and a usable project.

## Release checks

Extend [the simulator](../internal/agent/simulated) with deterministic
assessment, rejection, inconclusive and no-op results. Use temporary local
repositories, a fake clock and fake hosting. Cover version conflicts,
interrupted promotions, exhausted budgets, stale approvals and restart at
each new boundary in Go tests.

Add browser scenarios in [web/e2e](../web/e2e) for an assisted cycle,
automatic acceptance followed by rejection, steering, stopping and a
subsequent manual continuation. Assert the resulting Git history and
publication calls as well as the UI. Run `make generate`, `make test`,
`make lint` and `make e2e`. Document the controls, local delivery policy
and cost limitations in the README before enabling the feature.
