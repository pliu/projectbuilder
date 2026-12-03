// Package roles defines what planners, implementers and reviewers are asked for
// and what they must return. It works the same for every agent.
package roles

import (
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/project"
)

// Input is everything a prompt is made from.
type Input struct {
	Action    project.Action
	Snapshot  project.Snapshot
	Rounds    []project.QuestionRound  // all, for planning
	Revisions []project.DesignRevision // all, for planning
	Runs      []project.Run            // all, in the order they were created

	// Absolute paths.
	OutputDir string // where the agent writes its result
	DesignDir string // the latest revision's documents, for planning
	TaskFile  string // the task's document, for work on a task
}

//go:embed templates/prompts.md
var templateText string

var templates = template.Must(template.New("").Funcs(template.FuncMap{"quote": quote, "oneline": oneline}).
	Parse(templateText))

// promptData is what the templates see.
type promptData struct {
	Header          string
	Project         project.Project
	Guidance        string
	Existing        bool   // the project started from a repo
	Repeated        bool   // an earlier attempt worked in the repo
	Problems        string // with the last output
	Output          string
	DesignDir       string
	TaskFile        string
	Rounds          []project.QuestionRound
	Revision        *project.DesignRevision // the one that got comments
	EarlierComments []earlierComment
	Task            project.Task
	Findings        []project.Finding // from the last review
	OpenDefects     []project.Finding // from the correctness stage, for the cleanup review
	Cleanup         bool
	LaterCleanup    bool // some cleanup has been done already
}

type earlierComment struct {
	Revision int
	project.Comment
}

// Prompt returns the prompt for an agent's turn. It does not depend on the agent
// remembering anything.
func Prompt(in Input) (string, error) {
	p := in.Snapshot.Project
	d := promptData{
		Project: p, Guidance: p.Guidance, Existing: p.Source == project.SourceGit,
		Output: in.OutputDir, DesignDir: in.DesignDir, TaskFile: in.TaskFile,
	}
	h := agent.Header{
		Project: p.Name, Brief: shorten(p.Brief, 500), Revision: p.CurrentRevision, Guidance: p.Guidance != "",
		Directives: directives(p.Brief),
	}

	// This is the run that the prompt is for, as far as it is known.
	run := project.Run{TaskID: in.Action.TaskID}
	var name string
	switch in.Action.Kind {
	case project.RunPlanner:
		name, run.Kind = "plan", project.RunPlan
		d.planning(in, &h)
	case project.DoBreakdown:
		name, run.Kind = "breakdown", project.RunBreakdown
	case project.DoImplement, project.DoReview:
		t, err := currentTask(in.Action, in.Snapshot)
		if err != nil {
			return "", err
		}
		d.Task, d.Findings, d.Cleanup = t, in.Snapshot.FindingsToAddress(t), t.Stage == project.StageCleanup
		h.Task, h.Stage, h.Iteration = t.Number, string(t.Stage), t.Iteration
		run.Stage, run.Iteration = t.Stage, t.Iteration
		switch {
		case in.Action.Kind == project.DoImplement:
			name, run.Kind = "implement", project.RunImplement
			for _, f := range d.Findings {
				h.Findings = append(h.Findings, f.ID)
			}
		case d.Cleanup:
			name, run.Kind = "cleanup", project.RunReview
			d.LaterCleanup = t.Iteration > 1
			d.OpenDefects = slices.DeleteFunc(in.Snapshot.OpenFindings(t), func(f project.Finding) bool { return f.Stage == t.Stage })
		default:
			name, run.Kind = "review", project.RunReview
		}
	default:
		return "", fmt.Errorf("%s is not carried out by an agent", in.Action.Kind)
	}

	h.Kind = string(run.Kind)
	h.Attempt = 1
	for _, r := range in.Runs {
		if r.Kind != run.Kind || r.TaskID != run.TaskID || r.Stage != run.Stage || r.Iteration != run.Iteration || !r.Ended() {
			continue
		}
		if r.Status == project.RunSucceeded {
			h.Attempt, d.Repeated, d.Problems = 1, false, ""
			continue
		}
		d.Repeated = d.Repeated || !r.StartedAt.IsZero()
		if r.Status != project.RunInterrupted {
			h.Attempt++
			d.Problems = outputProblems(r.Error)
		}
	}
	d.Header = h.String()
	var b strings.Builder
	err := templates.ExecuteTemplate(&b, name, d)
	return b.String(), err
}

func (d *promptData) planning(in Input, h *agent.Header) {
	for _, r := range in.Rounds {
		if !r.AnsweredAt.IsZero() {
			d.Rounds = append(d.Rounds, r)
		}
	}
	h.Round = len(d.Rounds)
	d.Revision = in.Snapshot.Revision
	if d.Revision == nil {
		return
	}
	for _, c := range d.Revision.Comments {
		h.Comments = append(h.Comments, agent.HeaderComment{ID: c.ID, Document: c.Document, Body: c.Body})
	}
	for _, r := range in.Revisions {
		if r.Number == d.Revision.Number {
			continue
		}
		for _, c := range r.Comments {
			d.EarlierComments = append(d.EarlierComments, earlierComment{Revision: r.Number, Comment: c})
		}
	}
}

// currentTask returns the task that an action is about.
func currentTask(a project.Action, s project.Snapshot) (project.Task, error) {
	t, ok := s.CurrentTask()
	if !ok || t.ID != a.TaskID {
		return t, fmt.Errorf("task %s is not the current one", a.TaskID)
	}
	return t, nil
}

var directive = regexp.MustCompile(`\[sim:([a-z-]+)\]`)

// directives returns the instructions to the simulated agent in a brief.
func directives(brief string) []string {
	var out []string
	for _, m := range directive.FindAllStringSubmatch(brief, -1) {
		out = append(out, m[1])
	}
	return out
}

// quote turns text from elsewhere into a Markdown quotation, so that it can't be
// mistaken for, or affect, the text around it.
func quote(s string) string {
	lines := strings.Split(strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight("> "+line, " ")
	}
	return strings.Join(lines, "\n")
}

func oneline(s string) string { return strings.Join(strings.Fields(s), " ") }

// shorten limits text to n characters.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}
