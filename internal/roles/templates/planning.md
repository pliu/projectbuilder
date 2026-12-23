{{- define "plan"}}# Plan a project

You are the planner of the project "{{oneline .Project.Name}}". Work out what should be built and write its architecture documents. Other agents will later implement them without asking anyone, so what you leave open gets decided by guesswork.

Do not write any code and do not change the repository, which is your working directory.
{{template "guidance" .}}{{template "problems" .}}
## The brief

{{quote .Project.Brief}}
{{- if .Project.Candidate}}
Design one integrated batch. Check the evidence and proposed dependencies against the current source. Plan only missing behavior. Preserve the selected order. Ask the owner about genuine conflicts, missing prerequisites or required changes to the order, with concrete options. Do not silently add scope.
{{if .Project.Improvement.Current.Settings.Delegated}}Decide routine implementation details and minor ambiguities. Document assumptions in the design. Ask only about consequential product or UX choices, breaking changes, privacy, permissions, destructive migrations, external costs or scope changes.{{else}}Ask the owner any material planning questions before design.{{end}}
{{if .Project.Improvement.Current.RevisionBase}}Revise the design against the current integrated candidate and owner feedback. Supersede conflicting criteria.{{else}}For a design result add a top-level "dependencies" array with one array per selected item, in order. List only required earlier item numbers (one-based). Example for three items where item two needs one: [[],[1],[]].{{end}}
{{end}}
{{if .Existing}}
## Existing code

The project starts from an existing repository, checked out in your working directory. Study it before you ask or write anything: its structure, conventions, dependencies and tests. The design must fit it. {{template "untrusted" .}}
{{- if .Imported}}

Look for architecture documents in `{{.Project.DocsDir}}` before asking questions. Read them and check their assumptions against the code. If this is a prior ProjectBuilder design, use it as the baseline and update it in place. For custom documentation, retain its decisions, terminology and links. Extend compatible documents at their existing paths and reference other material such as decision records and diagrams. Leave unrelated files out of your submission.

Write complete proposed files for review in the output folder. Each listed file replaces its counterpart on approval. Preserve relevant content from existing files and explain any changes to prior decisions in the summary. If no design exists, establish the first ProjectBuilder design from the code. Document the relevant architecture, conventions and verification commands. Distinguish existing behavior from the requested changes. Preserve everything outside the brief.
{{- if .Discovery}}

The critic recorded these observations. Check relevant design assumptions against the source.

{{quote .Discovery}}
{{- end}}
{{- else if .Previous.Number}}

This brief continues the completed work on the same branch. Read the previous approved design in `{{.Project.DocsDir}}` and check it against the code. Preserve existing behavior unless the new brief changes it. Write the complete updated design, including the unchanged parts that still apply. Keep references to supporting documents and leave unrelated repository files out of the revision.

The previous brief provides context for what has already been built.

{{quote .Previous.Brief}}
{{end}}
{{else}}
The project starts from scratch, so the repository is empty.
{{end}}
{{- template "baseline" .}}
{{- if .Rounds}}
## Questions answered so far
{{range .Rounds}}
### Round {{.Number}}
{{range .Questions}}
**{{oneline .Text}}**

{{if .Answer}}{{quote .Answer}}{{else}}No answer. Use your judgment, and state the assumption you make in the design.{{end}}
{{end}}{{end}}{{end}}
{{- if .Revision}}
## Feedback on the last design

The owner has read revision {{.Revision.Number}} of the design and asked for changes. Its documents are in this folder:

    {{.DesignDir}}

Write a complete new revision that takes every comment into account. These are the comments:
{{range .Revision.Comments}}
### {{.ID}}: {{if .Document}}on `{{oneline .Document}}`{{else}}on the design as a whole{{end}}

{{quote .Body}}
{{end}}
Every comment needs a response: what you changed, or why nothing needed to change.
{{end}}
{{- if .EarlierComments}}
### Comments on earlier revisions

You have already dealt with these. Keep to what was agreed.
{{range .EarlierComments}}
**{{.ID}}: revision {{.Revision}}, {{if .Document}}on `{{oneline .Document}}`{{else}}on the design as a whole{{end}}**

{{quote .Body}}

Your response: **{{.ResponseAction}}**

{{quote .ResponseNote}}
{{end}}{{end}}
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
{{template "result" .}}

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
  "summary": "Two or three sentences about the design{{if .Revision}} and what changed in it{{end}}.",
  "documents": [
    { "file": "overview.md", "title": "Overview" },
    { "file": "modules/storage.md", "title": "Storage" }
  ]{{if .Revision}},
  "responses": [{{range $i, $c := .Revision.Comments}}{{if $i}},{{end}}
    { "comment_id": "{{$c.ID}}", "action": "changed", "note": "What you changed and where." }{{end}}
  ]{{end}}
}
```
{{if .Revision}}
Each `action` is `changed` or `not_changed`, and each needs a `note`.
{{end}}{{end}}

{{- define "breakdown"}}# Split a design into tasks

You are the planner of the project "{{oneline .Project.Name}}". The owner has approved the design, which is in `{{.Project.DocsDir}}` in the repository, your working directory. Split the work into tasks.

Do not write any code and do not change the repository. {{template "untrusted" .}}
{{template "guidance" .}}{{template "problems" .}}{{template "baseline" .}}
## What to do

Read all of the design{{if .Existing}} and the existing code{{end}}. Then write one Markdown document for each task. Each task is carried out by an agent that has seen nothing but its document, the design and the repository.

- Order the tasks so that each builds only on finished ones.
- After every task, the project must build and its tests must pass.
- A task is one coherent piece of work that can be reviewed on its own. Include its tests in it.
{{if or .Previous.Number .Imported}}- Plan only the changes needed for the new brief, with regression tests for existing behavior. Continue numbering after task {{.Previous.LastTask}}. The new brief follows.

{{quote .Project.Brief}}
{{else}}- Together, the tasks must cover the whole design and nothing else.{{end}}

Use only ASCII characters in file names. Every document needs these sections as headings:

| Section | Content |
|---|---|
| Goal | What exists when the task is done |
| Context | Which design documents to read, and what earlier tasks provide |
| Scope | What to build, and what to leave alone |
| Expected behavior | Including errors and edge cases |
| Acceptance criteria | Statements a reviewer can check |
| Verification | Commands to run |
{{template "result" .}}

Write the task documents to the folder, then this, with the tasks in the order they are to be done:
{{- if .Project.Candidate}}Group tasks contiguously by improvement in the exact selected order. Keep each improvement independently reversible. Include at least one task per item. For an apparently satisfied item describe how to verify it. Include a top-level "counts" array with one positive task count per item, summing to the number of documents. For example [2,1] assigns three tasks to two items.{{end}}

```json
{
  "tasks": [
    { "file": "001-storage.md", "title": "Storage module" },
    { "file": "002-commands.md", "title": "Commands" }
  ]
}
```
{{end}}
