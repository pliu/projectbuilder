# {{inline .Project}}: overview

This design was written by the simulated agent. It shows what a design looks like and is not meant to be built.

The brief:

{{quote .Brief}}

## Modules

| Module | Responsibility |
|---|---|
| [Interface](modules/interface.md) | Accepts requests and shows results |
| [Storage](modules/storage.md) | Keeps what has to last, if anything |

```mermaid
flowchart LR
    user([User]) --> interface
    subgraph app [{{label .Project}}]
        interface[Interface] --> storage[Storage]
    end
    storage -. if something has to last .-> disk[(Disk)]
```

## Interactions

The interface is the only module that uses the storage. These are the steps for the first requirement, "{{inline (index .Requirements 0)}}":

```mermaid
sequenceDiagram
    participant U as User
    participant I as Interface
    participant S as Storage
    U->>I: Request
    I->>I: Check the request
    opt Something has to last
        I->>S: Load and save
        S-->>I: Data
    end
    I-->>U: Result
```

## Behavior

{{inline .Project}} must do the following, according to the brief:
{{range $i, $r := .Requirements}}
- Requirement {{inc $i}}: {{inline $r}}
{{- end}}

In every case:

- An invalid request is rejected with an explanation and changes nothing.
- If there is something to save, it is saved before the result is shown.
- Where a question was left open, the simplest option was chosen.
{{- if .Comments}}

## Feedback

This revision takes these comments into account:
{{range .Comments}}
**{{if .Document}}On {{inline .Document}}{{else}}On the whole design{{end}}**

{{quote .Body}}
{{end}}
{{- end}}
