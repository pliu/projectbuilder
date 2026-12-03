# 014: UI: foundation, list and create

## Goal

A user can see all projects update live and create a new one.

## Context

- [06-ui.md](../docs/architecture/06-ui.md): Structure, Projects list, New project, Behavior
- [05-api.md](../docs/architecture/05-api.md): types and endpoints
- The backend is complete and can be run with simulated agents.

## Scope

Build:

- API client, query hooks and live updates
- App layout, light and dark themes and shared components: status, phase bar, time and cost, forms
- The list and create pages

Leave alone:

- The project page, beyond a simple placeholder showing name and status

## Expected behavior

- Projects that need the user come first, with the statuses in the document
- The list shows total time and cost, with unknown, estimated and simulated costs labeled
- The create form says what will happen at the end and updates as choices change
- Field errors appear beside their fields, and a draft survives a reload until submitted
- The create button can't be submitted twice
- A lost connection shows a notice, and data is refetched on reconnection

## Acceptance criteria

- Component tests cover every status, every cost form, form errors and drafts
- Changes made through the API appear in an open list without a reload
- Everything works by keyboard and at phone width

## Verification

```sh
make build && make test
cd web && npm run typecheck
```
