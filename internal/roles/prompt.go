// Package roles defines what planners, implementers and reviewers are asked for
// and what they must return. It works the same for every agent.
package roles

import (
	"embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
)

// Input is everything a prompt is made from.
type Input struct {
	Resuming    bool // the session of a suspended attempt continues
	Interrupted bool // it was stopped by a pause or shutdown and not by a usage limit
	Retained    bool // checkout and output survived the interruption
	// EarlierPrompt is the file with the instructions of a suspended attempt, if its
	// session may not have received them.
	EarlierPrompt string
	Action        project.Action
	Snapshot      project.Snapshot
	Agent         string                   // that gets the prompt
	Rounds        []project.QuestionRound  // of all builds
	Revisions     []project.DesignRevision // of all builds
	Runs          []project.Run            // all earlier ones, in creation order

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

var gaps = regexp.MustCompile(`\n{3,}`)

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
	Batch           *project.Batch // the work in progress
	BatchJSON       string         // JSON about a batch of the agents' own proposals
	FirstReport     string         // the inspection to merge, for the second one
	Kind            project.RunKind
	Attempt         int
	Limited         bool
	Resuming        bool
	Interrupted     bool
	Retained        bool
	EarlierPrompt   string
	Project         project.Project
	Guidance        string
	Existing        bool // there is already code to study
	Previous        project.Build
	AcceptedBrief   string // of the build whose result is in the repository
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
	Scope           project.ReviewScope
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

// Prompts builds the prompt for an agent's turn and its optional full fallback from the same
// snapshot. Only the first string is sent when the CLI resumes successfully.
func Prompts(in Input, prefixer Prefixer, hasSession bool) (string, string, error) {
	p := in.Snapshot.Project
	p.Notes = "" // private even when an agent supplies its own prefix
	previous := in.Snapshot.Previous()
	accepted := in.Snapshot.Accepted()
	d := Context{
		Kind: in.Action.RunKind(), Attempt: 1, Resuming: in.Resuming, Interrupted: in.Interrupted, Retained: in.Retained, EarlierPrompt: in.EarlierPrompt,
		Project: p, Guidance: p.Guidance, Existing: !p.Blank(), Batch: p.Work.Current(), Previous: previous, AcceptedBrief: accepted.Brief,
		Output: in.OutputDir, DesignDir: in.DesignDir, TaskFile: in.TaskFile, TaskDir: in.TaskDir,
	}
	d.Imported = p.Source == project.SourceGit && accepted.Number == 0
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
	case project.ReviewFeedback, project.InspectProduct, project.CheckScope, project.EvaluateCandidate:
		if in.Action.Kind != project.InspectProduct {
			d.ownerAnswers(in)
		}
		if in.Action.Kind == project.EvaluateCandidate {
			d.repairs(in.Snapshot)
		}
		if in.Action.Kind == project.CheckScope {
			d.earlierComments(in)
		}
		if !d.Batch.Settings.Discover {
			if in.Action.Kind == project.EvaluateCandidate {
				d.OpenDefects = in.Snapshot.BuildDefects()
			}
		} else if err := d.describeBatch(in.Snapshot); err != nil {
			return "", "", err
		}
	case project.RunPlanner:
		d.ownerAnswers(in)
		d.planning(in)
	case project.DoBreakdown:
	case project.DoImplement, project.DoReview, project.ReviewCorrection:
		t, err := currentTask(in.Action, in.Snapshot)
		if err != nil {
			return "", "", err
		}
		d.Scope = in.Snapshot.ReviewScope(t)
		d.Task, d.Findings, d.Cleanup = t, in.Snapshot.FindingsToAddress(t), t.Stage == project.StageCleanup
		if in.Action.Kind == project.ReviewCorrection {
			name = "correction"
			if d.Batch.Settings.Discover {
				if err := d.describeBatch(in.Snapshot); err != nil {
					return "", "", err
				}
			}
			if !t.IsBuildReview() {
				d.ownerAnswers(in)
			}
		}
		if t.IsBuildReview() {
			d.repairs(in.Snapshot)
			d.ownerAnswers(in)
			if in.Action.Kind == project.DoImplement {
				d.Reports = t.CurrentReviews(in.Runs)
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
	prefix := ""
	if prefixer != nil {
		prefix = prefixer.PromptPrefix(d)
	}
	render := func(name string) (string, error) {
		var b strings.Builder
		err := templates.ExecuteTemplate(&b, name, d)
		// Optional parts leave gaps. Quoted text has no blank lines.
		return prefix + gaps.ReplaceAllString(b.String(), "\n\n"), err
	}
	full, err := render(name)
	if err != nil {
		return "", "", err
	}
	if !hasSession {
		return full, "", nil
	}
	if in.Retained {
		// Guidance can arrive after the suspension, so the session may lack it.
		short, err := render("continue")
		return short, full, err
	}
	if name = d.followUp(); name == "" {
		return full, "", nil
	}
	short, err := render(name)
	return short, full, err
}

// During the same stage, only fixes and incremental task reviews inherit
// the previous round's instructions. Retries need the full recovery guidance.
func (d Context) followUp() string {
	if d.Resuming || d.Repeated || d.Guidance != "" || d.Task.Iteration < 2 || len(d.Findings) == 0 {
		return ""
	}
	switch d.Kind {
	case project.RunImplement:
		return "fix"
	case project.RunReview:
		if d.Scope.Fixes && !d.Task.IsBuildReview() {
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
	// An approved revision is in the repository instead, with nothing to respond to.
	if r := in.Snapshot.BuildRevision(); r != nil && r.Decision == project.DecisionChangesRequested {
		d.Revision = r
	}
	d.earlierComments(in)
}

// earlierComments collects what the owner has said about this build's designs, except about the
// one that is to be revised.
func (d *Context) earlierComments(in Input) {
	for _, r := range in.Revisions {
		if r.Number <= d.Previous.Revision || (d.Revision != nil && r.Number == d.Revision.Number) {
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
		if r.Kind == project.RunReview && r.Agent != in.Agent {
			continue // several agents review a build at the same time
		}
		if r.Kind != d.Kind || r.TaskID != in.Action.TaskID || r.Stage != d.Task.Stage || r.Iteration != d.Task.Iteration || !r.Ended() {
			continue
		}
		if r.StartedAt.IsZero() {
			continue // its agent has done nothing
		}
		d.Repeated = true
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
			d.Limited = d.Limited || r.MetLimit()
		}
	}
}
