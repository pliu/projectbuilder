# 015: UI: project page and actions

## Goal

A user can follow a project, answer its questions and control it.

## Context

- [06-ui.md](../docs/architecture/06-ui.md): Project page, Question form, Behavior
- Extends the foundation from task 014.

## Scope

Build:

- The header, action panel and tab navigation, with tabs in the URL
- The question form
- The Overview tab with editable notes
- Pause, resume, retry with guidance and cancel

Leave alone:

- The Design, Tasks, History, Turns and Activity tabs. Until task 016 the review panel can link to a placeholder

## Expected behavior

- Buttons come from `allowed_actions` only
- The panel covers every state in the document, including held by a limit, dry run and completed with issues
- Choosing a suggested option fills an editable box; blanks are sent as "let the planner decide"
- Live updates never overwrite a field being edited
- A conflict refetches and explains what changed
- Cancel is confirmed within the page, without a browser dialog

## Acceptance criteria

- Component tests cover the panel in every state, and the question form
- Answer drafts survive a reload and are cleared once sent
- A simulated project can be taken to design review, paused, resumed and cancelled in the browser

## Verification

```sh
make build && make test
```
