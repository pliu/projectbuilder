# 016: UI: documents, diagrams and design review

## Goal

A user can read designs with working Mermaid diagrams, comment on documents, and approve or request changes.

## Context

- [06-ui.md](../docs/architecture/06-ui.md): Design review, Documents and diagrams
- [05-api.md](../docs/architecture/05-api.md): feedback format
- Extends the project page from task 015.

## Scope

Build:

- A safe Markdown component with tables and highlighted code
- A Mermaid component
- The Design tab: revisions, documents, comments, responses, approve and request changes

Leave alone:

- Comments on selected passages

## Expected behavior

- Mermaid is bundled, loaded only when needed and uses `strict` security
- Diagrams follow the theme, scroll when wide, open full screen with zoom, and can show their source
- A broken diagram shows its source and error without affecting the page, and the error can be added to a draft comment
- Raw HTML is not rendered, remote images are not loaded, and links to other documents in the design open within the tab
- Comments are drafts until sent together, and survive reloads
- Approving with unsent comments asks first
- From revision 2, earlier comments appear with the planner's responses
- A newer revision is loaded with a notice, and drafts are kept as documented

## Acceptance criteria

- A real browser check shows that flowchart, sequence, class, state and entity diagrams are drawn in both themes
- Tests cover a broken diagram beside a working one, and a script in Markdown and in a diagram
- Tests cover adding, editing, removing and sending comments, and a revision change with drafts
- The whole review can be done by keyboard

## Verification

```sh
make build && make test
```
