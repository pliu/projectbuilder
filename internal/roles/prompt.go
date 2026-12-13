// Package roles defines what planners, implementers and reviewers are asked for
// and what they must return. It works the same for every agent.
package roles

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/markdown"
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

var templates = template.Must(template.New("").Funcs(template.FuncMap{"quote": markdown.Quote, "oneline": markdown.OneLine}).
	Parse(templateText))

// promptData is what the templates see.
type promptData struct {
	Header          string
	Project         project.Project
	Guidance        string
	Existing        bool // there is already code to study
	Previous        project.Build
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
	previous := in.Snapshot.Previous()
	d := promptData{
		Project: p, Guidance: p.Guidance, Existing: p.Source == project.SourceGit || previous.Number > 0, Previous: previous,
		Output: in.OutputDir, DesignDir: in.DesignDir, TaskFile: in.TaskFile,
	}
	h := agent.Header{
		Project: p.Name, Brief: markdown.Shorten(p.Brief, 500), Revision: p.CurrentRevision, Guidance: p.Guidance != "",
		Directives: agent.Directives(p.Brief), PreviousTasks: previous.LastTask, PreviousRevision: previous.Revision,
	}

	kind := in.Action.RunKind()
	name := string(kind)
	h.Kind = name
	switch in.Action.Kind {
	case project.RunPlanner:
		d.planning(in, &h)
	case project.DoBreakdown:
	case project.DoImplement, project.DoReview:
		t, err := currentTask(in.Action, in.Snapshot)
		if err != nil {
			return "", err
		}
		d.Task, d.Findings, d.Cleanup = t, in.Snapshot.FindingsToAddress(t), t.Stage == project.StageCleanup
		h.Task, h.Stage, h.Iteration = t.Number, string(t.Stage), t.Iteration
		if in.Action.Kind == project.DoImplement {
			for _, f := range d.Findings {
				h.Findings = append(h.Findings, f.ID)
			}
		} else if d.Cleanup {
			name = "cleanup"
			d.LaterCleanup = t.Iteration > 1
			d.OpenDefects = slices.DeleteFunc(in.Snapshot.OpenFindings(t), func(f project.Finding) bool { return f.Stage == t.Stage })
		}
	default:
		return "", fmt.Errorf("%s is not carried out by an agent", in.Action.Kind)
	}

	h.Attempt = 1
	for _, r := range in.Runs {
		if r.Kind != kind || r.TaskID != in.Action.TaskID || r.Stage != d.Task.Stage || r.Iteration != d.Task.Iteration || !r.Ended() {
			continue
		}
		d.Repeated = d.Repeated || !r.StartedAt.IsZero()
		switch r.Status {
		case project.RunSucceeded:
			h.Attempt, h.Limited, d.Repeated, d.Problems = 1, false, false, ""
		case project.RunFailed:
			h.Attempt++
			d.Problems = outputProblems(r.Error)
		case project.RunLimited:
			h.Limited = true
		}
	}
	d.Header = h.String()
	var b strings.Builder
	err := templates.ExecuteTemplate(&b, name, d)
	return b.String(), err
}

func (d *promptData) planning(in Input, h *agent.Header) {
	for _, r := range in.Rounds {
		if d.Previous.Number == 0 || r.Number > d.Previous.LastRound {
			d.Rounds = append(d.Rounds, r)
		}
	}
	h.Round = len(d.Rounds)
	if d.Previous.Number > 0 && d.Project.CurrentRevision == d.Previous.Revision {
		return
	}
	d.Revision = in.Snapshot.Revision
	if d.Revision == nil {
		return
	}
	for _, c := range d.Revision.Comments {
		h.Comments = append(h.Comments, agent.HeaderComment{ID: c.ID, Document: c.Document, Body: c.Body})
	}
	for _, r := range in.Revisions {
		if r.Number == d.Revision.Number || r.Number <= d.Previous.Revision {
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
