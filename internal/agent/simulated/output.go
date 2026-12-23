package simulated

import (
	"cmp"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
)

// written is what a turn leaves behind.
type written struct {
	result  object            // result.json
	output  map[string]string // other files in the output directory
	repo    map[string]string // files in the repo
	message string
}

type object map[string]any

// write saves the files. result.json comes last, as agents are told to do.
func (w written) write(t agent.Turn) error {
	result, err := json.Marshal(w.result)
	if err != nil {
		return err
	}
	return errors.Join(
		writeFiles(t.WorkDir, w.repo),
		writeFiles(t.OutputDir, w.output),
		writeFiles(t.OutputDir, map[string]string{"result.json": string(result) + "\n"}),
	)
}

// writeFiles writes files below dir and nowhere else. Existing files are replaced
// and not opened, since they could be links or pipes.
func writeFiles(dir string, files map[string]string) error {
	if len(files) == 0 {
		return nil
	}
	root, err := safefile.OpenDir(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, content := range files {
		if err := safefile.NoLinks(root, path.Dir(name)); err != nil {
			return err
		}
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := safefile.Create(root, name, []byte(content)); err != nil {
			return err
		}
	}
	return nil
}

//go:embed templates
var templateFiles embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{"quote": markdown.Quote, "inline": inline, "label": label, "inc": func(i int) int { return i + 1 }}).ParseFS(templateFiles, "templates/*.md"))

// render fills in a document. The templates are part of the program and tested,
// so an error is a bug.
func render(name string, data any) string {
	var b strings.Builder
	if err := templates.ExecuteTemplate(&b, name, data); err != nil {
		panic(err)
	}
	return b.String()
}

// inline returns text that is displayed literally within a line of Markdown.
func inline(s string) string { return markdown.Escape(shorten(s, 200)) }

var notLabel = regexp.MustCompile(`[^\pL\pN ]+`)

// label returns text that can be used in a diagram.
func label(s string) string {
	return cmp.Or(shorten(notLabel.ReplaceAllString(s, " "), 40), "Project")
}

// shorten puts text on one line of at most n characters.
func shorten(s string, n int) string { return markdown.Shorten(markdown.OneLine(s), n) }

// design is what the design templates see.
type design struct {
	Header
	Requirements []string // from the brief
}

var sentenceEnd = regexp.MustCompile(`[.!?]\s+|\n+`)

// These keep the overview below the 1 MB that a document can have.
const (
	maxRequirements = 5
	maxQuoted       = 100_000 // characters of all comments together
)

func newDesign(h Header) design {
	d := design{Header: h}
	for _, line := range sentenceEnd.Split(WithoutDirectives(h.Brief), -1) {
		if line = strings.Trim(line, " \t\r.#-*"); line != "" && len(d.Requirements) < maxRequirements {
			d.Requirements = append(d.Requirements, line)
		}
	}
	if d.Requirements == nil {
		d.Requirements = []string{"Do what its name says"}
	}
	d.Comments = slices.Clone(h.Comments)
	for i, c := range d.Comments {
		d.Comments[i].Body = markdown.Shorten(c.Body, max(1, maxQuoted/len(d.Comments)))
	}
	return d
}

func document(file, title string) object { return object{"file": file, "title": title} }

func plan(h Header) written {
	if h.Batch > 0 && !directed(h, "questions") {
		h.Round = 2
	}
	if h.Revision == h.PreviousRevision && h.Round == 0 {
		return written{message: "Asked three questions", result: object{"kind": "questions", "questions": []object{
			{"text": "Who will use " + shorten(h.Project, 200) + "?", "why": "This decides whether accounts and permissions are needed.", "options": []string{"Only me", "A small team", "Anyone"}},
			{"text": "Where should its data be kept?", "why": "Storage shapes most of the design and is hard to change later.", "options": []string{"In local files", "In SQLite", "On a server"}},
			{"text": "Is there anything it must not do?", "why": "Knowing the limits keeps the design small.", "options": []string{}},
		}}}
	}
	if h.Revision == h.PreviousRevision && h.Round == 1 {
		return written{message: "Asked a follow-up question", result: object{"kind": "questions", "questions": []object{
			{"text": "How much data should it be able to handle?", "why": "Your answers leave open whether everything fits in memory.", "options": []string{"Up to a thousand entries", "Millions of entries"}},
		}}}
	}
	summary := "A simulated design for " + shorten(h.Project, 200) + " with an interface module and a storage module."
	responses := []object{}
	for i, c := range h.Comments {
		action, note := "changed", "See \"Feedback\" in the overview."
		if i == 1 {
			action, note = "not_changed", "The design already covers this, so the simulated planner left it as it was."
		}
		responses = append(responses, object{"comment_id": c.ID, "action": action, "note": note})
	}
	if len(responses) > 0 {
		summary += " This revision responds to the comments on the last one."
	}
	documents, output, d := []object{}, map[string]string{}, newDesign(h)
	for _, doc := range []struct{ file, title string }{
		{"overview.md", "Overview"}, {"modules/interface.md", "Interface"}, {"modules/storage.md", "Storage"},
	} {
		documents = append(documents, document(doc.file, doc.title))
		output[doc.file] = render(path.Base(doc.file), d)
	}
	return written{message: "Wrote the design", output: output, result: object{
		"kind": "design", "dependencies": make([][]int, h.Items), "summary": summary, "documents": documents, "responses": responses,
	}}
}

var taskTitles = []string{"Storage", "Interface", "Finishing touches"}

func breakdown(h Header) written {
	// Any later attempt is one that a human asked for.
	if directed(h, "invalid") && h.Attempt <= project.MaxAttempts {
		return written{message: "Wrote an invalid breakdown, as [sim:invalid] asks", result: object{
			"tasks": []object{document("001-incomplete.md", "Incomplete"), document("002-missing.md", "Missing")},
		}, output: map[string]string{"001-incomplete.md": "# Incomplete\n\n## Goal\n\nShow what happens after invalid output.\n"}}
	}
	w := written{message: "Split the design into tasks", output: map[string]string{}}
	tasks := []object{}
	counts := make([]int, h.Items)
	for i := range max(len(taskTitles), h.Items) {
		title := taskTitles[i%len(taskTitles)]
		if h.Items > 0 {
			counts[min(i, h.Items-1)]++
		}
		n := h.PreviousTasks + i + 1
		file := fmt.Sprintf("%03d-%s.md", n, strings.ReplaceAll(strings.ToLower(title), " ", "-"))
		tasks = append(tasks, document(file, title))
		w.output[file] = render("task.md", map[string]any{"Number": n, "Title": title, "Project": h.Project, "File": placeholder(n)})
	}
	w.result = object{"tasks": tasks, "counts": counts}
	return w
}

// placeholder is the file that a task creates in the repo.
func placeholder(task int) string { return fmt.Sprintf("simulated/task-%d.md", task) }

func implement(h Header) written {
	// Guidance is only given until the turn succeeds, so later turns don't need it.
	if h.Task-h.PreviousTasks == 1 && h.Stage == "correctness" && h.Iteration == 1 && directed(h, "blocked") && !h.Guidance {
		return written{message: "Blocked, as [sim:blocked] asks", result: object{
			"kind": "blocked", "reason": "The simulated agent needs advice, as [sim:blocked] asks. Retry with any guidance to continue.",
		}}
	}
	responses := []object{}
	for i, id := range h.Findings {
		action, note := "fixed", "Updated the placeholder file."
		// Persistent simulated failures stay open even after the final response.
		if i == 1 || h.BuildReview && (directed(h, "never-pass") || directed(h, "never-clean") || directed(h, "cleanup-breaks")) {
			action, note = "disputed", "The simulated implementer thinks that this is fine as it is."
		}
		responses = append(responses, object{"finding_id": id, "action": action, "note": note})
	}
	if h.BuildReview {
		w := written{message: "Responded to the build review", result: object{"kind": "done", "summary": "Rechecked the integrated placeholders.", "responses": responses}}
		if h.Stage == "cleanup" && directed(h, "cleanup-breaks") {
			w.repo = map[string]string{placeholder(h.PreviousTasks + 2): ""}
		}
		return w
	}
	summary := fmt.Sprintf("Wrote a placeholder for task %d.", h.Task)
	if len(h.Findings) > 0 {
		summary = fmt.Sprintf("Updated the placeholder for task %d after %s review %d.", h.Task, h.Stage, h.Iteration-1)
	}
	content := render("placeholder.md", h)
	return written{message: summary,
		result: object{"kind": "done", "summary": summary, "responses": responses},
		repo:   map[string]string{placeholder(h.Task): content},
	}
}

func review(h Header) written {
	if h.BuildReview {
		h.Task = h.PreviousTasks + 2
	}
	n := h.Task - h.PreviousTasks
	if n > 3 {
		n = 1
	} // owner-requested repair after the three simulated tasks
	findings := []object{}
	report := func(kind, title, body string) {
		f := object{"title": title, "body": body, "file": placeholder(h.Task), "line": 1}
		if h.Stage == "cleanup" {
			f["kind"] = kind
		}
		findings = append(findings, f)
	}
	if h.Stage == "cleanup" {
		switch {
		case directed(h, "never-clean"):
			report("cleanup", "The placeholder repeats itself", "It is still longer than it needs to be, as [sim:never-clean] asks. Say everything once.")
		case directed(h, "cleanup-breaks") && h.Iteration == 1:
			report("cleanup", "The placeholder could be shorter", "Two sentences say the same thing. Keep the first.")
		case directed(h, "cleanup-breaks"):
			report("defect", "The cleanup broke the placeholder", "The file is empty, so the task's verification fails, as [sim:cleanup-breaks] asks.")
		}
	} else if (!h.BuildReview && h.Iteration < n) || n == 2 && directed(h, "never-pass") {
		report("defect", "The last change is out of date", fmt.Sprintf("The placeholder must say that it was changed in iteration %d.", h.Iteration+1))
		if n == 3 && h.Iteration == 1 {
			report("defect", "The wording is unclear", "It isn't obvious that this file is a placeholder.")
		}
	}
	summary := "The simulated reviewer found nothing to fix."
	if len(findings) > 0 {
		summary = "The simulated reviewer found something to fix."
	}
	return written{message: summary, result: object{"summary": summary, "findings": findings}}
}

func assessment(h Header) written {
	v := object{"summary": "The simulated workflow can be simplified."}
	switch h.Kind {
	case "inspect":
		proposals := []object{{"title": fmt.Sprintf("Simplify workflow %d", h.Batch), "priority": "high", "rationale": "Every user encounters this extra step on every task.", "evidence": fmt.Sprintf("An extra simulated step is required after task %d.", h.PreviousTasks), "benefit": "Fewer steps", "effort": "small", "criteria": []string{"Remove one step"}}}
		if directed(h, "backlog") {
			proposals = append(proposals, object{"title": "Improve keyboard navigation", "priority": "medium", "rationale": "This improves an optional navigation path with little effort.", "evidence": "Navigation needs a mouse.", "benefit": "Faster navigation", "effort": "small", "criteria": []string{"Navigate with the keyboard"}})
		}
		v["proposals"] = proposals
		if directed(h, "no-op") {
			v["proposals"] = []object{}
			v["summary"] = "No useful change remains."
		}
	case "scope", "evaluate":
		if h.Product {
			v["verdict"] = "pass"
			v["summary"] = "The simulated product matches the approved design."
			v["evidence"] = []string{"Simulated the main journey across all tasks."}
			if !h.Repaired && directed(h, "product-fail") {
				v["verdict"] = "fail"
				v["summary"] = "The simulated workflow loses saved changes."
				v["evidence"] = []string{"Saved an item and reopened it. The item was missing."}
			} else if !h.Repaired && directed(h, "product-inconclusive") {
				v["verdict"] = "inconclusive"
				v["summary"] = "The simulated journey needs owner verification."
				v["evidence"] = []string{"Could not verify the final step."}
			}
			break
		}
		v["verdict"] = "pass"
		v["summary"] = "The change meets the goal."
		evidence := make([]string, max(1, h.Criteria))
		for n := range evidence {
			evidence[n] = fmt.Sprintf("Simulated observation for criterion %d.", n+1)
		}
		v["evidence"] = evidence
		if h.Kind == "scope" && directed(h, "scope") {
			v["verdict"] = "inconclusive"
			v["summary"] = "Review the proposed scope."
		}
		if h.Kind == "evaluate" {
			switch project.ImprovementStage(h.BatchStage) {
			case project.ImprovementCheck:
				v["disposition"] = "ready"
			case project.ImprovementFeedback:
				v["disposition"] = "revise"
			case project.ImprovementEvaluate:
				v["verify"] = "Open the simulated task files and check the requested behavior."
			}

			if directed(h, "reject") || (directed(h, "reject-second") && h.Batch == 2) {
				v["verdict"] = "fail"
				v["summary"] = "The simulated journey regressed."
			}
			if project.ImprovementStage(h.BatchStage) == project.ImprovementEvaluate && directed(h, "inconclusive") {
				v["verdict"] = "inconclusive"
				v["summary"] = "The result needs owner review."
			}
		}
	}
	return written{result: v, message: v["summary"].(string)}
}
