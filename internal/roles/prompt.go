// Package roles defines what planners, implementers and reviewers are asked for
// and what they must return. It works the same for every agent.
package roles

import (
	"embed"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
)

// Input is everything a prompt is made from.
type Input struct {
	ResumingQuota bool // a matching session was selected before rendering
	Retained      bool // checkout and output survived the interruption
	Action        project.Action
	Snapshot      project.Snapshot
	Rounds        []project.QuestionRound  // current build, for planning and evaluation
	Revisions     []project.DesignRevision // current build, for planning
	Runs          []project.Run            // earlier attempts in creation order

	// Absolute paths.
	OutputDir string // where the agent writes its result
	DesignDir string // the latest revision's documents, for planning
	TaskDir   string // documents for the entire build
	TaskFile  string // the task's document, for work on a task
}

//go:embed templates/*.md
var templateFiles embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{
	"quote":        markdown.Quote,
	"oneline":      markdown.OneLine,
	"maxProposals": func() int { return maxProposals },
}).
	ParseFS(templateFiles, "templates/*.md"))

// Prefixer optionally adds agent-specific context to a rendered prompt.
type Prefixer interface {
	PromptPrefix(Context) string
}

// Context contains the current turn's data after selecting the relevant
// build, task and earlier attempts.
type Context struct {
	Repairs         []string
	Imported        bool // no accepted design yet
	Discovery       string
	Baseline        *project.Batch
	Improvement     string
	Kind            project.RunKind
	Attempt         int
	Limited         bool
	ResumingQuota   bool
	Retained        bool
	Project         project.Project
	Guidance        string
	Existing        bool // there is already code to study
	Previous        project.Build
	Repeated        bool   // an earlier attempt worked in the repo
	Problems        string // with the last output
	Output          string
	DesignDir       string
	TaskFile        string
	TaskDir         string
	Rounds          []project.QuestionRound
	Revision        *project.DesignRevision // the one that got comments
	ApprovedDocs    []project.Document      // distinguishes the design from imported references
	EarlierComments []earlierComment
	Task            project.Task
	Reports         []project.Run     // independent build review summaries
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
	prompt, _, err := Prompts(in, prefixer, false)
	return prompt, err
}

// Prompts builds the invocation and its optional full fallback from the same
// snapshot. Only the first string is sent when the CLI resumes successfully.
func Prompts(in Input, prefixer Prefixer, hasSession bool) (string, string, error) {
	p := in.Snapshot.Project
	p.Notes = "" // private even when an agent supplies its own prefix
	previous := in.Snapshot.Previous()
	acceptedPrevious := in.Snapshot.AcceptedPrevious()
	previous.Brief = acceptedPrevious.Brief
	d := Context{
		Kind: in.Action.RunKind(), Attempt: 1, ResumingQuota: in.ResumingQuota, Retained: in.Retained,
		Project: p, Guidance: p.Guidance, Existing: p.Source == project.SourceGit || previous.Number > 0, Previous: previous,
		Output: in.OutputDir, DesignDir: in.DesignDir, TaskFile: in.TaskFile, TaskDir: in.TaskDir,
	}
	d.Imported = p.Source == project.SourceGit && acceptedPrevious.Number == 0
	if p.Source == project.SourceGit && p.DesignCommit != "" && in.Snapshot.Revision != nil &&
		in.Action.Kind != project.InspectProduct {
		d.ApprovedDocs = in.Snapshot.Revision.Documents
	}
	d.Baseline = p.PlanningBaseline(in.Action.Kind)
	if d.Imported && in.Action.Kind == project.RunPlanner && d.Baseline != nil {
		d.Discovery = d.Baseline.Critique
	}
	name := string(d.Kind)
	switch in.Action.Kind {
	case project.EvaluateProduct:
		name = "product"
		d.Project.ProductReview = nil
		d.Project.Improvement = nil
		d.ownerAnswers(in)
		d.repairs(in.Snapshot)
		d.OpenDefects = in.Snapshot.BuildDefects()
	case project.EvaluateItem, project.ReviewFeedback, project.InspectProduct, project.CheckScope, project.EvaluateCandidate:
		if in.Action.Kind == project.EvaluateItem || in.Action.Kind == project.ReviewFeedback {
			name = string(in.Action.Kind)
		}
		if in.Action.Kind != project.InspectProduct {
			d.ownerAnswers(in)
		}
		if err := d.improvementContext(in.Snapshot); err != nil {
			return "", "", err
		}
	case project.RunPlanner:
		d.ownerAnswers(in)
		d.planning(in)
	case project.DoBreakdown:
	case project.DoImplement, project.DoReview:
		t, err := currentTask(in.Action, in.Snapshot)
		if err != nil {
			return "", "", err
		}
		d.Task, d.Findings, d.Cleanup = t, in.Snapshot.FindingsToAddress(t), t.Stage == project.StageCleanup
		if t.IsBuildReview() {
			d.repairs(in.Snapshot)
			d.ownerAnswers(in)
			if in.Action.Kind == project.DoImplement {
				for _, r := range in.Runs {
					if r.TaskID == t.ID && r.Kind == project.RunReview && r.Stage == t.Stage && r.Iteration == t.Iteration && r.Status == project.RunSucceeded {
						d.Reports = append(d.Reports, r)
					}
				}
			}
			if in.Action.Kind == project.DoReview && !d.Cleanup && t.Iteration == 1 {
				d.OpenDefects = in.Snapshot.BuildDefects()
			}
		}
		if in.Action.Kind == project.DoReview && d.Cleanup {
			name = "cleanup"
			d.LaterCleanup = t.Iteration > 1
			d.OpenDefects = slices.DeleteFunc(in.Snapshot.OpenFindings(t), func(f project.Finding) bool { return f.Stage == t.Stage })
		}
	default:
		return "", "", fmt.Errorf("%s is not carried out by an agent", in.Action.Kind)
	}

	d.retryHistory(in)
	var b strings.Builder
	if prefixer != nil {
		b.WriteString(prefixer.PromptPrefix(d))
	}
	prefix := b.String()
	if p.Candidate() && (d.Kind == project.RunImplement || d.Kind == project.RunReview) {
		c := p.Improvement.Current()
		b.WriteString("## Batch boundaries\n")
		for n, it := range c.Items {
			fmt.Fprintf(&b, "Item %d (%s) · %s\n", n+1, it.Status, markdown.OneLine(c.ItemProposal(it).Title))
			if it.Status == "building" {
				b.WriteString(markdown.Quote(it.Summary) + "\n")
			}
		}
		b.WriteString("Do not implement or restore failed, blocked, stale or unselected work. Treat the approved design as a plan. Respect the owner revisions below.\n")
		for _, f := range c.Feedback {
			b.WriteString(markdown.Quote(f) + "\n")
		}
	}
	// Candidate boundaries and owner feedback apply to both versions.
	preamble := b.String()
	if err := templates.ExecuteTemplate(&b, name, d); err != nil {
		return "", "", err
	}
	full := b.String()
	if !hasSession {
		return full, "", nil
	}
	if in.Retained {
		// Guidance can arrive after the suspension, so the session may lack it.
		b.Reset()
		b.WriteString(prefix)
		if err := templates.ExecuteTemplate(&b, "continue", d); err != nil {
			return "", "", err
		}
		return b.String(), full, nil
	}
	short := d.followUp()
	if short == "" {
		return full, "", nil
	}
	b.Reset()
	b.WriteString(preamble)
	if err := templates.ExecuteTemplate(&b, short, d); err != nil {
		return "", "", err
	}
	return b.String(), full, nil
}

// During the same stage, only fixes and incremental task reviews inherit
// the previous round's instructions. Retries need the full recovery guidance.
func (d Context) followUp() string {
	if d.ResumingQuota || d.Repeated || d.Guidance != "" || d.Task.Iteration < 2 || len(d.Findings) == 0 {
		return ""
	}
	switch d.Kind {
	case project.RunImplement:
		return "fix"
	case project.RunReview:
		if d.Task.Incremental() && d.Task.PreviousCheckpointSHA != "" {
			return "recheck"
		}
	}
	return ""
}

func (d *Context) repairs(s project.Snapshot) {
	for _, t := range s.BuildTasks() {
		if t.IsRepair() {
			d.Repairs = append(d.Repairs, t.RepairBrief)
		}
	}
}

func (d *Context) planning(in Input) {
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

func (d *Context) ownerAnswers(in Input) {
	for _, r := range in.Rounds {
		if d.Previous.Number == 0 || r.Number > d.Previous.LastRound {
			d.Rounds = append(d.Rounds, r)
		}
	}
}

func (d *Context) retryHistory(in Input) {
	for _, r := range in.Runs {
		if !in.Snapshot.OwnsAttempt(r) {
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
			d.Limited = false
			d.Attempt++
			d.Problems = outputProblems(r.Error)
		case project.RunLimited:
			d.Limited = true
		case project.RunInterrupted:
			// A shutdown can fall between saving the quota hold and finishing the run.
			if !r.StartedAt.IsZero() && !r.NotBefore.IsZero() {
				d.Limited = true
			}
		}
	}
}
