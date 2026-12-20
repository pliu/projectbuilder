// Package roles defines what planners, implementers and reviewers are asked for
// and what they must return. It works the same for every agent.
package roles

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"text/template"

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

// Prefixer optionally adds agent-specific context to a rendered prompt.
type Prefixer interface {
	PromptPrefix(Context) string
}

// Context contains the current turn's data after selecting the relevant
// build, task and earlier attempts.
type Context struct {
	Repaired        bool
	Imported        bool // no accepted design yet
	Discovery       string
	Improvement     string
	Kind            project.RunKind
	Attempt         int
	Limited         bool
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
func Prompt(in Input, prefixer Prefixer) (string, error) {
	p := in.Snapshot.Project
	p.Notes = "" // private even when an agent supplies its own prefix
	previous := in.Snapshot.Previous()
	acceptedPrevious := in.Snapshot.AcceptedPrevious()
	previous.Brief = acceptedPrevious.Brief
	d := Context{
		Kind: in.Action.RunKind(), Attempt: 1,
		Project: p, Guidance: p.Guidance, Existing: p.Source == project.SourceGit || previous.Number > 0, Previous: previous,
		Output: in.OutputDir, DesignDir: in.DesignDir, TaskFile: in.TaskFile,
	}
	d.Imported = p.Source == project.SourceGit && p.Improvement != nil && acceptedPrevious.Number == 0
	if d.Imported && p.Candidate() {
		d.Discovery = p.Improvement.Current().Critique
	}
	name := string(d.Kind)
	switch in.Action.Kind {
	case project.EvaluateProduct:
		name = "product"
		d.Project.ProductReview = nil
		d.Project.Improvement = nil
		d.planning(in)
		for _, t := range in.Snapshot.BuildTasks() {
			if t.RepairBrief != "" {
				d.Repaired = true
			}
			d.OpenDefects = append(d.OpenDefects, in.Snapshot.OpenFindings(t)...)
		}
	case project.InspectProduct, project.RankProposals, project.CheckScope, project.EvaluateCandidate:
		i := p.Improvement
		c := *i.Current()
		// Keep reruns independent of the previous evaluator's conclusion.
		c.Verdict, c.Evidence, c.Reason, c.Evaluation = "", nil, "", ""
		if c.Rerun != nil {
			c.After, c.Rerun = c.Rerun, nil
		}
		accepted := in.Snapshot.Accepted()
		d.Imported = accepted.Number == 0
		var history []project.Proposal
		for _, old := range slices.Backward(i.Cycles[:len(i.Cycles)-1]) {
			history = append(history, old.Proposals...)
			if len(history) >= 20 {
				break
			}
		}
		var defects []project.Finding
		for _, t := range in.Snapshot.Tasks {
			if in.Snapshot.TaskBuild(t.Number) == accepted.Number {
				defects = append(defects, in.Snapshot.OpenFindings(t)...)
			}
		}
		data, err := json.Marshal(map[string]any{"cycle": c, "recent_backlog": history, "open_findings": defects, "accepted_brief": accepted.Brief})
		if err != nil {
			return "", err
		}
		d.Improvement = string(data)
	case project.RunPlanner:
		d.planning(in)
	case project.DoBreakdown:
	case project.DoImplement, project.DoReview:
		t, err := currentTask(in.Action, in.Snapshot)
		if err != nil {
			return "", err
		}
		d.Task, d.Findings, d.Cleanup = t, in.Snapshot.FindingsToAddress(t), t.Stage == project.StageCleanup
		if in.Action.Kind == project.DoReview && d.Cleanup {
			name = "cleanup"
			d.LaterCleanup = t.Iteration > 1
			d.OpenDefects = slices.DeleteFunc(in.Snapshot.OpenFindings(t), func(f project.Finding) bool { return f.Stage == t.Stage })
		}
	default:
		return "", fmt.Errorf("%s is not carried out by an agent", in.Action.Kind)
	}

	for _, r := range in.Runs {
		if in.Action.Kind == project.EvaluateProduct && (r.Session != "" || r.Build != in.Snapshot.BuildNumber()) {
			continue
		}
		if i := p.Improvement; i.Live() && (r.Session != i.Current().Session || r.Cycle != i.Current().Number) {
			continue
		}
		if r.Kind != d.Kind || r.TaskID != in.Action.TaskID || r.Stage != d.Task.Stage || r.Iteration != d.Task.Iteration || !r.Ended() {
			continue
		}
		d.Repeated = d.Repeated || !r.StartedAt.IsZero()
		switch r.Status {
		case project.RunSucceeded:
			d.Attempt, d.Limited, d.Repeated, d.Problems = 1, false, false, ""
		case project.RunFailed:
			d.Attempt++
			d.Problems = outputProblems(r.Error)
		case project.RunLimited:
			d.Limited = true
		}
	}
	var b strings.Builder
	if prefixer != nil {
		b.WriteString(prefixer.PromptPrefix(d))
	}
	err := templates.ExecuteTemplate(&b, name, d)
	return b.String(), err
}

func (d *Context) planning(in Input) {
	for _, r := range in.Rounds {
		if d.Previous.Number == 0 || r.Number > d.Previous.LastRound {
			d.Rounds = append(d.Rounds, r)
		}
	}
	if d.Previous.Number > 0 && d.Project.CurrentRevision == d.Previous.Revision {
		return
	}
	d.Revision = in.Snapshot.Revision
	if d.Revision == nil {
		return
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
