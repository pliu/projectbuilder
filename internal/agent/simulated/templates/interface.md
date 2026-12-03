# Interface

## Responsibility

Lets the user of {{inline .Project}} do what the brief asks for. It contains no data of its own.

## Interface

| Operation | Purpose |
|---|---|
{{- range $i, $r := .Requirements}}
| `operation{{inc $i}}` | {{inline $r}} |
{{- end}}

## Interactions

Each operation reads from the [storage](storage.md) at most once and writes to it at most once.

## Behavior

- An unknown operation shows the list above.
- An operation with invalid input shows what is wrong with it.
