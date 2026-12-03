# Storage

## Responsibility

Keeps the data of {{inline .Project}} and is the only module that reads or writes it. It holds whatever these requirements need to last, which can be nothing:
{{range .Requirements}}
- {{inline .}}
{{- end}}

## Interface

```go
type Storage interface {
	Load(key string) ([]byte, error)
	Save(key string, value []byte) error
}
```

## Interactions

Used by the [interface](interface.md). Uses nothing but the file system.

## Behavior

```mermaid
flowchart TD
    change[Change] --> temp[Write a temporary file]
    temp --> ok{Written?}
    ok -- yes --> rename[Replace the old file]
    ok -- no --> keep[Keep the old file and report the error]
```

- Loading something that was never saved returns a "not found" error.
- Two changes at the same time happen one after the other.
