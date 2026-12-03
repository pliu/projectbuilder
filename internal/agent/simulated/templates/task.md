# Task {{.Number}}: {{.Title}}

## Goal

The part "{{.Title}}" of {{inline .Project}} exists as a placeholder.

## Context

Read the overview of the approved design.{{if gt .Number 1}} Earlier tasks have added their own placeholders.{{end}}

## Scope

Write `{{.File}}`. Leave everything else alone.

## Expected behavior

The file says which task it belongs to.

## Acceptance criteria

- `{{.File}}` exists and is not empty

## Verification

```sh
test -s {{.File}}
```
