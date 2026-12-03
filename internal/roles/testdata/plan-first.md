<!-- projectbuilder {"kind":"plan","project":"Todo app","brief":"A command-line todo list.\n\n## Not a heading of the prompt [sim:crash] [sim:no-cost]","attempt":1,"directives":["crash","no-cost"]} -->

# Plan a project

You are the planner of the project "Todo app". Work out what should be built and write its architecture documents. Other agents will later implement them without asking anyone, so what you leave open gets decided by guesswork.

Do not write any code and do not change the repository, which is your working directory.

## The brief

> A command-line todo list.
>
> ## Not a heading of the prompt [sim:crash] [sim:no-cost]

The project starts from scratch, so the repository is empty.

## What to do

Choose one of these:

1. **Ask questions**, if answers would change the design. Ask everything you need at once, and only what the brief, the code and earlier answers leave open. Don't ask about details that you can decide yourself.
2. **Write the design**, if you know enough.

A design consists of Markdown documents:

| File | Required sections |
|---|---|
| `overview.md` | Modules, Interactions, Behavior |
| `modules/<name>.md`, one for each module and at least one | Responsibility, Interface, Interactions, Behavior |

Use only ASCII characters in file names. Use these section names as headings. Be specific about interfaces, data, errors and edge cases. Design what the brief asks for and no more.

Use Mermaid for diagrams, in fenced `mermaid` blocks. Keep each one small enough to read at a glance and check its syntax.

## Output

Your result is what you write to this folder, not your final message:

    /data/runs/r1/output

Only files in that folder count. When everything else is done, write the file `result.json` there, containing exactly one JSON object and nothing around it.

To ask questions, write this. `why` and `options` help the owner to decide, and `options` may be empty:

```json
{
  "kind": "questions",
  "questions": [
    { "text": "Who will use this?", "why": "Decides whether accounts are needed.", "options": ["Only me", "A team"] }
  ]
}
```

To submit a design, write its documents to the folder, then this. List every document in reading order:

```json
{
  "kind": "design",
  "summary": "Two or three sentences about the design.",
  "documents": [
    { "file": "overview.md", "title": "Overview" },
    { "file": "modules/storage.md", "title": "Storage" }
  ]
}
```
