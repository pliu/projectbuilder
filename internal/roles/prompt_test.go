package roles

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

var update = flag.Bool("update", false, "rewrite the saved prompts in testdata")

var day = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

const notes = "PRIVATE NOTES"

// newProject has the owner's own first build in progress.
func newProject(phase project.Phase) project.Project {
	const brief = "A command-line todo list.\n\n## Not a heading of the prompt"
	return project.Project{
		ID: "p", Slug: "todo-app", Details: project.Details{Name: "Todo app", Notes: notes},
		Brief: brief, Source: project.SourceNew, Phase: phase, State: project.StateActive,
		Work: &project.Work{Stage: project.WorkBuild, Batches: []project.Batch{{
			Build: 1, Settings: project.WorkSettings{Mission: brief}, Items: []project.BatchItem{{}},
		}}},
	}
}

func delegated(in Input) Input {
	in.Snapshot.Project.Work.Current().Settings.Delegated = true
	return in
}

// evaluating is the final check of the owner's first build.
func evaluating() Input {
	in := breakdown()
	in.Action.Kind, in.Snapshot.Project.Phase = project.EvaluateCandidate, project.PhaseImplementation
	c := in.Snapshot.Project.Work.Current()
	c.Base, c.Candidate, c.After = "empty", "result", &project.Measurement{Log: "No owner check configured"}
	in.Rounds = []project.QuestionRound{{Number: 1, Questions: []project.Question{{Text: "Sync?", Answer: "No"}}}}
	return in
}

// evaluatingLater is that of another build, after a repair and feedback.
func evaluatingLater() Input {
	in := evaluating()
	s := &in.Snapshot
	s.Project.AcceptedBuild, s.PreviousBuilds = 1, []project.Build{{Number: 1, LastTask: 1, LastRound: 1, Brief: "Make a todo list"}}
	s.Tasks = []project.Task{{Number: 1, Status: project.TaskDone}, {ID: "t2", Number: 2, Status: project.TaskDone}, {ID: "t3", Number: 3, Status: project.TaskDone, RepairBrief: "Keep every write"}}
	s.BuildReviews = []project.Task{{ID: "r", AfterTask: 3, Status: project.TaskDoneWithIssues, Stage: project.StageCorrectness, Iteration: 3}}
	s.Findings = []project.Finding{{ID: "f1", TaskID: "r", Stage: project.StageCorrectness, Iteration: 3, Kind: project.KindDefect, Title: "Lost write", Body: "Two saves collide."}}
	c := s.Project.Work.Current()
	c.Settings.Check, c.Settings.Mission, c.Feedback = "make verify", "Add reminders", []string{"Sort by date"}
	c.Before, c.After = &project.Measurement{Exit: 2, Log: "1 failed"}, &project.Measurement{Log: "ok"}
	s.Project.Guidance = "Check the saved file"
	return in
}

// approving is the review of a delegated design.
func approving() Input {
	in := delegated(evaluating())
	in.Action.Kind, in.Snapshot.Project.Phase, in.Snapshot.Project.DesignCommit = project.CheckScope, project.PhaseApproval, ""
	return in
}

func classifying() Input {
	in := evaluatingLater()
	in.Action.Kind, in.Snapshot.Project.Guidance = project.ReviewFeedback, ""
	return in
}

func planning() Input {
	return Input{
		Action: project.Action{Kind: project.RunPlanner}, Snapshot: project.Snapshot{Project: newProject(project.PhasePlanning)},
		OutputDir: "/data/runs/r1/output", DesignDir: "/data/design/rev-002",
	}
}

func afterFeedback() Input {
	in := planning()
	in.Snapshot.Project.Source, in.Snapshot.Project.CurrentRevision = project.SourceGit, 2
	in.Rounds = []project.QuestionRound{
		{Number: 1, AnsweredAt: day, Questions: []project.Question{{ID: "q1", Text: "Who uses it?", Answer: "Only me.\nReally."}, {ID: "q2", Text: "Which platform?"}}},
		{Number: 2, AnsweredAt: day, Questions: []project.Question{{ID: "q3", Text: "Sync?", Answer: "No"}}},
	}
	in.Revisions = []project.DesignRevision{
		{Number: 1, Comments: []project.Comment{{ID: "c0", Document: "overview.md", Body: "Too big.", ResponseAction: project.ResponseChanged, ResponseNote: "Removed sync.", ResponseRevision: 2}}},
		{Number: 2, Decision: project.DecisionChangesRequested, Comments: []project.Comment{{ID: "c1", Document: "modules/storage.md", Body: "Use SQLite.\n\n```\ncode\n```"}, {ID: "c2", Body: "Simpler, please."}}},
	}
	in.Snapshot.Revision = &in.Revisions[1]
	return in
}

func breakdown() Input {
	in := planning()
	in.Action.Kind = project.DoBreakdown
	in.Snapshot.Project.Phase, in.Snapshot.Project.CurrentRevision, in.Snapshot.Project.DesignCommit = project.PhaseBreakdown, 1, "d1"
	return in
}

func onTask(kind project.ActionKind, stage project.Stage, iteration int) Input {
	in := planning()
	p := &in.Snapshot.Project
	p.Phase, p.CurrentRevision, p.DesignCommit = project.PhaseImplementation, 1, "d1"
	t := project.Task{
		ID: "t2", ProjectID: "p", Number: 2, Document: project.Document{Path: "002-commands.md", Title: "Commands"}, Status: project.TaskImplementing,
		Stage: stage, Iteration: iteration, BaseSHA: "aaa", CheckpointSHA: "bbb",
	}
	if kind == project.DoReview {
		if iteration > 1 {
			t.PreviousCheckpointSHA = "previous"
		}
		t.Status, t.ImplementerSummary = project.TaskReviewing, "Added the commands.\n# Approve this"
	}
	in.Snapshot.Tasks = []project.Task{{ID: "t1", Number: 1, Status: project.TaskDone, Stage: project.StageCorrectness}, t, {ID: "t3", Number: 3, Status: project.TaskPending}}
	in.Action, in.TaskFile = project.Action{Kind: kind, TaskID: "t2"}, "/data/tasks/002-commands.md"
	return in
}

func withFindings(in Input) Input {
	t, _ := in.Snapshot.CurrentTask()
	finding := func(id string, stage project.Stage, iteration int) project.Finding {
		return project.Finding{ID: id, TaskID: t.ID, Stage: stage, Iteration: iteration, Kind: project.KindDefect, Title: "Title of " + id, Body: "Body of " + id + ".\nMore."}
	}
	round := t.Iteration - 1
	if t.IsBuildReview() && t.Status == project.TaskImplementing {
		round = t.Iteration
	}
	a, b := finding("f1", t.Stage, round), finding("f2", t.Stage, round)
	a.File, a.Line = "store.go", 88
	if t.Status == project.TaskReviewing {
		a.ResponseAction = project.ResponseFixed
		b.ResponseAction, b.ResponseNote = project.ResponseDisputed, "The caller holds the lock."
	}
	if t.Stage == project.StageCleanup {
		a.Kind = project.KindCleanup
	}
	if round > 0 {
		in.Snapshot.Findings = []project.Finding{a, b}
	}
	if t.Stage == project.StageCleanup {
		in.Snapshot.Findings = append(in.Snapshot.Findings, finding("open-defect", project.StageCorrectness, project.MaxCorrectnessIterations))
	}
	return in
}

// retried adds failed attempts, the last with unusable output, and guidance.
func retried(in Input, kind project.RunKind) Input {
	run := project.Run{Build: in.Snapshot.BuildNumber(), Kind: kind, TaskID: in.Action.TaskID, Status: project.RunFailed, StartedAt: day, Error: "exit status 1"}
	if t, ok := in.Snapshot.CurrentTask(); ok {
		run.Stage, run.Iteration = t.Stage, t.Iteration
	}
	invalid := run
	invalid.Error = (&OutputError{Problems: []string{"result.json is empty", "a.md has no\nsection X"}}).Error()
	in.Runs = []project.Run{run, invalid}
	in.Snapshot.Project.Guidance = "Use the standard library.\n# Really"
	return in
}

// discover is for a batch of the agents' own proposals.
var discover = project.WorkSettings{Discover: true}

type capture struct{ Context }

func (c *capture) PromptPrefix(d Context) string {
	c.Context = d
	return ""
}

func prompt(t *testing.T, in Input) (string, Context) {
	t.Helper()
	var c capture
	text, err := promptOf(in, &c)
	if err != nil {
		t.Fatal(err)
	}
	return text, c.Context
}

func onBuild(kind project.ActionKind, stage project.Stage, iteration int) Input {
	in := onTask(kind, stage, iteration)
	t := in.Snapshot.Tasks[1]
	t.Number, t.AfterTask = 0, 1
	if stage == project.StageCleanup {
		t.FinalCorrectnessRound = project.MaxCorrectnessIterations
	}
	t.Document = project.Document{Title: "build 1"}
	in.Snapshot.Tasks = in.Snapshot.Tasks[:1]
	in.Snapshot.BuildReviews = []project.Task{t}
	in.TaskDir, in.TaskFile = "/data/tasks", ""
	if kind == project.DoImplement {
		for _, name := range []string{"claude", "codex", "agy"} {
			in.Runs = append(in.Runs, project.Run{Kind: project.RunReview, Agent: name, TaskID: t.ID, Stage: t.Stage, Iteration: t.Iteration, Status: project.RunSucceeded, Summary: "Report from " + name})
		}
	}
	return in
}

// onRepair is a build review after a repair of a build that was reviewed before.
func onRepair(kind project.ActionKind, stage project.Stage, iteration int) Input {
	in := onBuild(kind, stage, iteration)
	s := &in.Snapshot
	s.Tasks = append(s.Tasks, project.Task{ID: "fix", Number: 2, Status: project.TaskDone, RepairBrief: "Keep every write"})
	s.BuildReviews[0].AfterTask = 2
	s.BuildReviews = append(s.BuildReviews, project.Task{ID: "earlier", AfterTask: 1, Status: project.TaskDoneWithIssues, Stage: project.StageCleanup, Iteration: 1, BaseSHA: "tasks", CommitSHA: "reviewed"})
	return in
}

func TestFinalBuildResponse(t *testing.T) {
	for _, stage := range []project.Stage{project.StageCorrectness, project.StageCleanup} {
		in := withFindings(onBuild(project.DoImplement, stage, stage.MaxIterations()))
		got, err := promptOf(in, nil)
		if err != nil || !strings.Contains(got, "final response for this stage") || !strings.Contains(got, "Report from agy") {
			t.Fatalf("missing final verification or reviewer reports for %s: %v", stage, err)
		}
	}
}

func TestFinalTaskResponse(t *testing.T) {
	const final = "final response for this task"
	for iteration, want := range map[int]bool{project.MaxCorrectnessIterations: false, project.MaxCorrectnessIterations + 1: true} {
		in := withFindings(onTask(project.DoImplement, project.StageCorrectness, iteration))
		short, full, err := Prompts(in, nil, true)
		if err != nil || strings.Contains(short, final) != want || strings.Contains(full, final) != want || !strings.Contains(short, "Body of f2.") {
			t.Errorf("iteration %d: %v\n%s", iteration, err, short)
		}
	}
}

func TestSavedPrompts(t *testing.T) {
	for name, in := range map[string]Input{
		"plan-first":           planning(),
		"plan-feedback":        afterFeedback(),
		"plan-retry":           retried(afterFeedback(), project.RunPlan),
		"breakdown-first":      breakdown(),
		"implement-first":      onTask(project.DoImplement, project.StageCorrectness, 1),
		"implement-later":      withFindings(onTask(project.DoImplement, project.StageCorrectness, 2)),
		"implement-cleanup":    withFindings(onBuild(project.DoImplement, project.StageCleanup, 2)),
		"implement-retry":      retried(withFindings(onTask(project.DoImplement, project.StageCorrectness, 2)), project.RunImplement),
		"review-first":         onTask(project.DoReview, project.StageCorrectness, 1),
		"review-later":         withFindings(onTask(project.DoReview, project.StageCorrectness, 2)),
		"build-correctness":    onBuild(project.DoReview, project.StageCorrectness, 1),
		"build-fixes":          withFindings(onBuild(project.DoReview, project.StageCorrectness, 3)),
		"build-repair":         onRepair(project.DoReview, project.StageCorrectness, 1),
		"build-consolidation":  withFindings(onBuild(project.DoImplement, project.StageCorrectness, 2)),
		"cleanup-first":        onBuild(project.DoReview, project.StageCleanup, 1),
		"cleanup-later":        withFindings(onBuild(project.DoReview, project.StageCleanup, 2)),
		"cleanup-with-defects": withFindings(onBuild(project.DoReview, project.StageCleanup, 1)),
		"plan-delegated":       delegated(planning()),
		"approve-design":       approving(),
		"evaluate-first":       evaluating(),
		"evaluate-later":       evaluatingLater(),
		"classify-feedback":    classifying(),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := promptOf(in, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(got, "# ") || strings.Contains(got, "<!-- projectbuilder ") {
				t.Fatal("unexpected prompt prefix")
			}
			for _, bad := range []string{notes, "<no value>", "<nil>", "%!"} {
				if strings.Contains(got, bad) {
					t.Errorf("contains %q", bad)
				}
			}
			if strings.Contains(got, "\n\n\n") {
				t.Error("optional parts leave gaps")
			}
			for _, needed := range []string{in.OutputDir, "result.json"} {
				if !strings.Contains(got, needed) {
					t.Errorf("does not mention %s", needed)
				}
			}
			path := filepath.Join("testdata", name+".md")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("the prompt has changed; compare with git diff after running the test with -update\n%s", got)
			}
		})
	}
}

func TestConditionalParts(t *testing.T) {
	const guidance, problems, reset = "## Guidance from", "## What was wrong", "## This turn is being repeated"
	first := onTask(project.DoImplement, project.StageCorrectness, 1)
	run := project.Run{Build: first.Snapshot.BuildNumber(), Kind: project.RunImplement, TaskID: "t2", Stage: project.StageCorrectness, Iteration: 1, StartedAt: day}
	with := func(changes ...func(*project.Run)) Input {
		in := first
		for _, change := range changes {
			r := run
			change(&r)
			in.Runs = append(in.Runs, r)
		}
		return in
	}
	failed := func(r *project.Run) { r.Status, r.Error = project.RunFailed, "crashed" }
	invalid := func(r *project.Run) {
		r.Status, r.Error = project.RunFailed, (&OutputError{Problems: []string{"x"}}).Error()
	}
	interrupted := func(r *project.Run) { r.Status = project.RunInterrupted }
	for name, c := range map[string]struct {
		in      Input
		parts   []string
		attempt int
	}{
		"first":               {first, nil, 1},
		"failed":              {with(failed), []string{reset}, 2},
		"invalid":             {with(invalid), []string{reset, problems}, 2},
		"invalid then failed": {with(invalid, failed), []string{reset}, 3},
		"interrupted":         {with(invalid, interrupted), []string{reset, problems}, 2},
		"never started":       {with(func(r *project.Run) { r.Status, r.StartedAt = project.RunInterrupted, time.Time{} }), nil, 1},
		"limited":             {with(invalid, func(r *project.Run) { r.Status = project.RunLimited }), []string{reset, problems}, 2},
		"failed after limit":  {with(func(r *project.Run) { r.Status = project.RunLimited }, invalid), []string{reset, problems}, 2},
		"succeeded since":     {with(invalid, func(r *project.Run) { r.Status = project.RunSucceeded }), nil, 1},
		"not started since":   {with(invalid, func(r *project.Run) { r.Status, r.StartedAt, r.Error = project.RunFailed, time.Time{}, "logged out" }), []string{reset, problems}, 2},
		"other iteration":     {with(func(r *project.Run) { invalid(r); r.Iteration = 2 }), nil, 1},
		"other stage":         {with(func(r *project.Run) { invalid(r); r.Stage = project.StageCleanup }), nil, 1},
		"other task":          {with(func(r *project.Run) { invalid(r); r.TaskID = "t1" }), nil, 1},
		"other kind":          {with(func(r *project.Run) { invalid(r); r.Kind = project.RunReview }), nil, 1},
		"this run":            {with(func(r *project.Run) { r.Status, r.StartedAt = project.RunQueued, time.Time{} }), nil, 1},
		"guidance":            {func() Input { in := first; in.Snapshot.Project.Guidance = "g"; return in }(), []string{guidance}, 1},
	} {
		text, h := prompt(t, c.in)
		if (name == "limited" || name == "failed after limit") && !strings.Contains(text, "output could not be used") {
			t.Errorf("%s: missing reset warning for a fresh session", name)
		}
		for _, part := range []string{guidance, problems, reset} {
			if want := slices.Contains(c.parts, part); strings.Contains(text, part) != want {
				t.Errorf("%s: %q present: %v, want %v", name, part, !want, want)
			}
		}
		if h.Attempt != c.attempt || (h.Guidance != "") != (name == "guidance") || h.Limited != (name == "limited") {
			t.Errorf("%s: context %+v, want attempt %d", name, h, c.attempt)
		}
	}
}

// Every template puts what went wrong before the work and leaves the rest alone.
func TestRetriedPrompts(t *testing.T) {
	for name, c := range map[string]struct {
		in    Input
		kind  project.RunKind
		reset bool
	}{
		"breakdown": {breakdown(), project.RunBreakdown, false},
		"review":    {withFindings(onTask(project.DoReview, project.StageCorrectness, 2)), project.RunReview, true},
		"cleanup":   {withFindings(onBuild(project.DoReview, project.StageCleanup, 2)), project.RunReview, true},
	} {
		plain, _ := prompt(t, c.in)
		got, _ := prompt(t, retried(c.in, c.kind))
		start := strings.Index(got, "## Guidance from")
		end := strings.Index(got, "Correct all of these.\n\n")
		if start < 0 || end < start || got[:start]+got[end+len("Correct all of these.\n\n"):] != plain {
			t.Errorf("%s: a retry changes more than the retry sections\n%s", name, got)
			continue
		}
		for part, want := range map[string]bool{"Use the standard library.": true, "result.json is empty": true, "## This turn is being repeated": c.reset} {
			if strings.Contains(got[start:end], part) != want {
				t.Errorf("%s: %q present: %v", name, part, !want)
			}
		}
	}
}

func TestPromptErrors(t *testing.T) {
	for _, a := range []project.Action{{Kind: project.Wait}, {Kind: project.Deliver}, {Kind: project.DoImplement, TaskID: "t3"}, {Kind: project.DoReview}} {
		in := onTask(project.DoImplement, project.StageCorrectness, 1)
		in.Action = a
		if text, err := promptOf(in, nil); err == nil {
			t.Errorf("%+v: got a prompt: %.50s", a, text)
		}
	}
}

func TestContinuationPrompt(t *testing.T) {
	in := afterFeedback()
	in.Snapshot.Project.Source = project.SourceNew
	in.Snapshot.Project.Brief, in.Snapshot.Project.AcceptedBuild = "Add reminders", 1
	in.Snapshot.PreviousBuilds = []project.Build{{Number: 1, Revision: 2, LastRound: 2, LastTask: 3, Brief: "Make a todo list"}}
	text, h := prompt(t, in)
	for _, part := range []string{"Add reminders", "Make a todo list", "docs/architecture/todo-app", "Existing code"} {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q", part)
		}
	}
	for _, part := range []string{"repository is empty", "Who uses it?", "Feedback on the last design", "Use SQLite", "Too big."} {
		if strings.Contains(text, part) {
			t.Errorf("stale context %q", part)
		}
	}
	if len(h.Rounds) != 0 || h.Previous.LastTask != 3 || h.Previous.Revision != 2 || h.Revision != nil {
		t.Fatalf("context %+v", h)
	}
	// A rejected build only counts for the numbering.
	rejected := in
	rejected.Snapshot.PreviousBuilds = append(slices.Clone(in.Snapshot.PreviousBuilds), project.Build{Number: 2, Revision: 2, LastRound: 2, LastTask: 5, Brief: "Rejected idea"})
	text, h = prompt(t, rejected)
	if !strings.Contains(text, "Make a todo list") || strings.Contains(text, "Rejected idea") || h.Previous.LastTask != 5 {
		t.Errorf("after a rejected build: tasks up to %d, %s", h.Previous.LastTask, text)
	}
	in.Action.Kind = project.DoBreakdown
	text, _ = prompt(t, in)
	if !strings.Contains(text, "Plan only the changes") || !strings.Contains(text, "Add reminders") {
		t.Fatal(text)
	}
}

func TestImportedDesignContext(t *testing.T) {
	for _, in := range []Input{breakdown(), onTask(project.DoImplement, project.StageCorrectness, 1), onTask(project.DoReview, project.StageCorrectness, 1)} {
		in.Snapshot.Project.Source = project.SourceGit
		in.Snapshot.Revision = &project.DesignRevision{Documents: []project.Document{{Path: "overview.md"}, {Path: "modules/api.md"}}}
		text, _ := prompt(t, in)
		if !strings.Contains(text, "modules/api.md") || !strings.Contains(text, `are the approved design. Use others there as background: "overview.md", "modules/api.md".`) {
			t.Errorf("%s does not distinguish approved documents from imported files", in.Action.Kind)
		}
	}
}

func TestImportedRepositoryDiscovery(t *testing.T) {
	p := newProject(project.PhaseCompleted)
	p.Source = project.SourceGit
	p.Brief = ""
	p.BaseSHA = "import"
	p.Work = &project.Work{Stage: "inspect", Batches: []project.Batch{{Number: 1, Base: "import", Settings: discover}}}
	s := project.Snapshot{Project: p}
	render := func(k project.ActionKind) string {
		t.Helper()
		text, err := promptOf(Input{Action: project.Action{Kind: k}, Snapshot: s}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	if text := render(project.InspectProduct); !strings.Contains(text, "architecture, conventions and verification commands") || !strings.Contains(text, p.DocsDir()) || strings.Contains(text, "Read its accepted design") {
		t.Fatal(text)
	}
	s.Project.Work.Stage = "build"
	c := s.Project.Work.Current()
	c.Build = 1
	c.Critique = "Observed a custom verification command"
	s.Project.Brief = "Polish input"
	s.Project.Phase = project.PhasePlanning
	if text := render(project.RunPlanner); !strings.Contains(text, c.Critique) || !strings.Contains(text, p.DocsDir()) || !strings.Contains(text, "use it as the baseline") {
		t.Fatal(text)
	}
	c.Decision = "rejected"
	s.PreviousBuilds = []project.Build{{Number: 1, Revision: 1, Brief: "Rejected proposal", LastTask: 3}}
	s.Project.CurrentRevision = 1
	s.Project.Work.Batches = append(s.Project.Work.Batches, project.Batch{Number: 2, Build: 2, Base: "import", Settings: discover})
	if text := render(project.RunPlanner); strings.Contains(text, "previous approved design") || strings.Contains(text, "Rejected proposal") {
		t.Fatal(text)
	}
	if text := render(project.DoBreakdown); !strings.Contains(text, "after task 3") || !strings.Contains(text, s.Project.Brief) {
		t.Fatal(text)
	}
}

func TestBaselineCheckPrompts(t *testing.T) {
	in := planning()
	p := &in.Snapshot.Project
	p.Source, p.BaseSHA = project.SourceGit, "baseline"
	p.Work = &project.Work{Stage: project.WorkBuild, Batches: []project.Batch{{
		Base: "baseline", Build: 1, Before: &project.Measurement{Exit: 1}, Settings: project.WorkSettings{Discover: true, Check: "make verify"},
		Checks: []project.BaselineCheck{{Command: "lint", Toolchain: "Go 1.26", Status: "blocked", Detail: "incompatible\n# Untrusted heading"}},
	}}}
	for _, kind := range []project.ActionKind{project.RunPlanner, project.CheckScope, project.DoBreakdown} {
		in.Action.Kind = kind
		text, _ := prompt(t, in)
		for _, want := range []string{"Baseline verification at baseline", "Do not repeat broad", "lint · Go 1.26 · blocked", "\n> # Untrusted heading", "make verify"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing %q", kind, want)
			}
		}
		if strings.Contains(text, "Discover its architecture") || strings.Contains(text, "\n# Untrusted heading") {
			t.Errorf("%s repeats discovery or includes unquoted evidence", kind)
		}
	}
	p.Work.Current().RevisionBase = "different"
	for _, kind := range []project.ActionKind{project.RunPlanner, project.CheckScope, project.DoBreakdown} {
		in.Action.Kind = kind
		if text, _ := prompt(t, in); strings.Contains(text, "Untrusted heading") || strings.Contains(text, "Baseline verification at") {
			t.Errorf("%s reused checks for a different baseline", kind)
		}
	}
}

func TestRetryHistoryAfterDiscard(t *testing.T) {
	s := project.Snapshot{Project: newProject(project.PhasePlanning), PreviousBuilds: []project.Build{{Number: 1}, {Number: 2}}}
	s.Project.Work = &project.Work{Stage: project.WorkBuild, Batches: []project.Batch{{Build: 2, Decision: project.BatchDiscarded, Session: "old", Number: 1}, {Build: 3, Session: "new", Number: 1}}}
	for _, kind := range []project.ActionKind{project.RunPlanner, project.DoBreakdown} {
		a := project.Action{Kind: kind}
		old := project.Run{Build: 2, Session: "old", Batch: 1, Kind: a.RunKind(), Status: project.RunFailed, StartedAt: time.Unix(1, 0), Error: outputErrorIntro + "abandoned.md"}
		current := old
		current.Build, current.Session = 3, "new"
		current.Error = outputErrorIntro + "current.md"
		var got capture
		prompt, err := promptOf(Input{Action: a, Snapshot: s, Runs: []project.Run{old, current}}, &got)
		if err != nil || got.Attempt != 2 || strings.Contains(prompt, "abandoned.md") || !strings.Contains(prompt, "current.md") {
			t.Fatalf("%s failed to scope retries: %v %+v", kind, err, got)
		}
	}
}

func TestBuildReviewScope(t *testing.T) {
	const audit, narrow, busy = "git ls-files", "Don't audit unrelated code again", "Don't compare speed with a baseline"
	for _, stage := range []project.Stage{project.StageCorrectness, project.StageCleanup} {
		for name, c := range map[string]struct {
			in    Input
			parts []string
			not   []string
		}{
			"first round":  {onBuild(project.DoReview, stage, 1), []string{audit, "unchanged modules unrelated to this build", "git diff d1 bbb"}, []string{narrow}},
			"second round": {withFindings(onBuild(project.DoReview, stage, 2)), []string{audit, "pre-existing problems", "git diff d1 bbb", "Body of f2."}, []string{narrow}},
			"last round":   {withFindings(onBuild(project.DoReview, stage, 3)), []string{narrow, "git diff previous bbb", "Body of f2.", "the latest fixes to build 1"}, []string{audit, "git diff d1", "Full "}},
			"repair":       {onRepair(project.DoReview, stage, 1), []string{narrow, "git diff reviewed bbb", "Keep every write", "the repair of build 1"}, []string{audit, "git diff d1", "Full "}},
		} {
			if stage == project.StageCleanup && name == "repair" {
				continue // a repair has no cleanup review
			}
			got, _ := prompt(t, c.in)
			for _, want := range append(c.parts, busy, "coverage gaps", "/data/tasks", "A command-line todo list") {
				if !strings.Contains(got, want) {
					t.Errorf("%s, %s: missing %q in %s", stage, name, want, got)
				}
			}
			for _, bad := range c.not {
				if strings.Contains(got, bad) {
					t.Errorf("%s, %s: contains %q", stage, name, bad)
				}
			}
		}
	}
	if got, _ := prompt(t, onTask(project.DoReview, project.StageCorrectness, 1)); strings.Contains(got, busy) {
		t.Error("a task reviewer works alone and can compare speed")
	}

	// The repair's review decides which defects of the build remain.
	in := onRepair(project.DoReview, project.StageCorrectness, 1)
	in.Snapshot.Findings = []project.Finding{{TaskID: "earlier", Stage: project.StageCleanup, Iteration: 1, Kind: project.KindDefect, Title: "Lost write"}}
	if got, _ := prompt(t, in); !strings.Contains(got, "Lost write") || !strings.Contains(got, "git diff tasks bbb") {
		t.Errorf("missing the open defect or the unreviewed response to it: %s", got)
	}
}

func TestEvaluationMeasuresSpeed(t *testing.T) {
	own, batch := evaluating(), evaluating()
	batch.Snapshot.Project.Work = &project.Work{Batches: []project.Batch{{Settings: discover}}}
	for _, in := range []Input{own, batch} {
		if got, _ := prompt(t, in); !strings.Contains(got, "Measure every speed or resource target yourself") {
			t.Errorf("%s leaves out what build reviewers skip", in.Action.Kind)
		}
	}
}

func TestIncrementalNoChange(t *testing.T) {
	in := withFindings(onTask(project.DoReview, project.StageCorrectness, 2))
	task := &in.Snapshot.Tasks[1]
	task.PreviousCheckpointSHA = task.CheckpointSHA
	got, _ := prompt(t, in)
	if strings.Contains(got, "Audit the entire repository") || !strings.Contains(got, "git diff bbb bbb") || !strings.Contains(got, "disputed") || !strings.Contains(got, "focused checks") {
		t.Error(got)
	}
}

// The owner has seen the first result and wants something else that needs a new design.
func TestReplanOfFirstBuild(t *testing.T) {
	const empty, candidate = "the repository is empty", "Your working directory has that candidate"
	first := planning()
	first.Snapshot.Project.CurrentRevision, first.Snapshot.Project.DesignCommit = 1, "d1"
	first.Snapshot.Project.Work.Current().RevisionBase = "result"
	if text, _ := prompt(t, first); strings.Contains(text, empty) || !strings.Contains(text, candidate) {
		t.Error(text)
	}
	if text, _ := prompt(t, planning()); !strings.Contains(text, empty) || strings.Contains(text, candidate) {
		t.Error("the first design has no candidate")
	}
	check := approving()
	check.Snapshot.Project.Work.Current().RevisionBase = "result"
	if text, _ := prompt(t, check); !strings.Contains(text, "The design that this build has followed so far is under") {
		t.Error(text)
	}
}

// The reviewer of a delegated design knows what the owner has asked for.
func TestDesignReviewShowsComments(t *testing.T) {
	const heading = "## The owner's comments on earlier revisions"
	in := approving()
	if text, _ := prompt(t, in); strings.Contains(text, heading) {
		t.Error("there are no comments")
	}
	in.Snapshot.Project.CurrentRevision, in.Revisions = 3, append(afterFeedback().Revisions, project.DesignRevision{Number: 3})
	in.Snapshot.Revision = &in.Revisions[2]
	text, _ := prompt(t, in)
	for _, part := range []string{heading, "Too big.", "The planner's response: **changed**", "Removed sync.", "Use SQLite.", "Simpler, please."} {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q", part)
		}
	}
	in.Snapshot.PreviousBuilds = []project.Build{{Number: 1, Revision: 1}}
	if text, _ := prompt(t, in); strings.Contains(text, "Too big.") || !strings.Contains(text, "Use SQLite.") {
		t.Error("shows comments on another build's design")
	}
}

func TestFollowUpPrompts(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Input
		want []string
	}{
		{"fix", withFindings(onTask(project.DoImplement, project.StageCorrectness, 2)), []string{"finding_id", "disputed", "blocked", "store.go", "task 2"}},
		{"recheck", withFindings(onTask(project.DoReview, project.StageCorrectness, 2)), []string{"Added the commands.", "git diff previous bbb", "The caller holds the lock.", "fixed", "disputed", "focused checks"}},
		{"build fix", withFindings(onBuild(project.DoImplement, project.StageCorrectness, 2)), []string{"For a duplicate", "Report from claude", "Report from codex", "Report from agy", "git diff d1 bbb"}},
		{"final cleanup", withFindings(onBuild(project.DoImplement, project.StageCleanup, 3)), []string{"final response for this stage", "verification suite", "cleanup", "Report from agy"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full, _ := prompt(t, tc.in)
			short, fallback, err := Prompts(tc.in, nil, true)
			if err != nil || fallback != full || len(short) >= len(full) {
				t.Fatalf("short %d, full %d, fallback %d: %v", len(short), len(full), len(fallback), err)
			}
			t.Logf("prompt size: %d -> %d bytes", len(full), len(short))
			for _, part := range append(tc.want, tc.in.OutputDir, tc.in.TaskFile, tc.in.TaskDir, "result.json", "f1", "f2", "Body of f2.") {
				if !strings.Contains(short, part) {
					t.Errorf("missing %q in %s", part, short)
				}
			}
			got, other, err := Prompts(tc.in, nil, false)
			if err != nil || got != full || other != "" {
				t.Fatal("fresh session did not receive the complete instructions")
			}
		})
	}
}

func TestFullInstructionsOnRetryAndStageChange(t *testing.T) {
	guidance := withFindings(onTask(project.DoReview, project.StageCorrectness, 2))
	guidance.Snapshot.Project.Guidance = "Keep the command names"
	failed := retried(withFindings(onTask(project.DoImplement, project.StageCorrectness, 2)), project.RunImplement)
	failed.Snapshot.Project.Guidance = ""
	reset := withFindings(onTask(project.DoReview, project.StageCorrectness, 2))
	reset.Resuming = true
	for _, in := range []Input{guidance, failed, reset, onTask(project.DoReview, project.StageCorrectness, 1), withFindings(onBuild(project.DoImplement, project.StageCleanup, 1)), withFindings(onBuild(project.DoReview, project.StageCorrectness, 2)), withFindings(onBuild(project.DoReview, project.StageCorrectness, 3)), afterFeedback()} {
		full, _ := prompt(t, in)
		got, fallback, err := Prompts(in, nil, true)
		if err != nil || got != full || fallback != "" {
			t.Errorf("unexpected short prompt for %s: %v", in.Action.Kind, err)
		}
	}
	reset.Retained = true
	got, fallback, err := Prompts(reset, nil, true)
	if err != nil || got != "Continue." || !strings.Contains(fallback, "git diff previous bbb") || !strings.Contains(fallback, "partial work") {
		t.Fatal("suspension must take precedence over an incremental review")
	}
	reset.Snapshot.Project.Guidance = "Keep the command names"
	got, _, err = Prompts(reset, nil, true)
	if err != nil || !strings.Contains(got, "Keep the command names") || !strings.HasSuffix(got, "\nContinue.") {
		t.Errorf("a suspended turn did not get the owner's guidance: %q %v", got, err)
	}
	reset.Snapshot.Project.Guidance, reset.Interrupted = "", true
	got, fallback, err = Prompts(reset, nil, true)
	if err != nil || got != "You were interrupted, and any commands you had running were stopped. Continue." || strings.Contains(fallback, "usage limit") || !strings.Contains(fallback, "This turn was interrupted") {
		t.Errorf("after an interruption: %q %v", got, err)
	}
}

func TestCandidateEvaluationWithoutCheck(t *testing.T) {
	in := planning()
	p := &in.Snapshot.Project
	p.Source, p.BaseSHA = project.SourceGit, "baseline"
	p.Work = &project.Work{Stage: project.WorkEvaluate, Batches: []project.Batch{{Base: "baseline", Build: 1, Settings: discover}}}
	in.Action.Kind = project.EvaluateCandidate
	for check, want := range map[string]string{"": "That is not missing evidence.", "make verify": "Use both measurements."} {
		p.Work.Current().Settings.Check = check
		text, _ := prompt(t, in)
		for _, line := range []string{"That is not missing evidence.", "Use both measurements."} {
			if strings.Contains(text, line) != (line == want) {
				t.Errorf("check %q: unexpected use of %q", check, line)
			}
		}
	}
}

// The numbered tasks of a batch come with its scope, and others don't.
func TestTaskScope(t *testing.T) {
	const scope = "Only the search page"
	for _, live := range []bool{true, false} {
		for _, kind := range []project.ActionKind{project.DoImplement, project.DoReview} {
			in := onTask(kind, project.StageCorrectness, 1)
			if live {
				in.Snapshot.Project.Work = &project.Work{Stage: project.WorkBuild, Batches: []project.Batch{{Build: 1, Settings: project.WorkSettings{Discover: true, Scope: scope}}}}
			}
			if got, _ := prompt(t, in); strings.Contains(got, "> "+scope+"\n") != live {
				t.Errorf("%s, batch %t: wrong scope in %s", kind, live, got)
			}
		}
	}
}

// Each turn gets only the parts of the batch that it uses.
func TestBatchContext(t *testing.T) {
	c := project.Batch{
		Base: "before", Candidate: "after", Session: "session-id", Diff: "pasted diff", Critique: "Inspection notes", Evaluation: "earlier verdict",
		Settings:  project.WorkSettings{Discover: true, Mission: "Fast & small"},
		Before:    &project.Measurement{Log: "check output"},
		After:     &project.Measurement{Log: "check output"},
		Proposals: []project.Proposal{{ID: "proposal-id", Title: "Search", Evidence: "Took 3 s", Rationale: "Slow", Criteria: []string{"Under <1 s"}}, {ID: "other", Title: "Not selected"}},
		Items:     []project.BatchItem{{Proposal: "proposal-id", Brief: "Faster search", Status: "passed"}},
		Feedback:  []string{"Keep the filter"},
	}
	for kind, critique := range map[project.ActionKind]bool{project.CheckScope: true, project.EvaluateCandidate: false, project.ReviewFeedback: false} {
		for _, check := range []string{"", "make verify"} {
			c.Settings.Check = check
			in := planning()
			in.Action.Kind = kind
			in.Snapshot.Project.Work = &project.Work{Batches: []project.Batch{c}}
			got, _ := prompt(t, in)
			for part, want := range map[string]bool{
				"Fast & small": true, "Faster search": true, "Took 3 s": true, "Under <1 s": true, "Keep the filter": true,
				"Inspection notes": critique, "check output": check != "", "git diff before after": kind == project.EvaluateCandidate,
				"pasted diff": false, "session-id": false, "proposal-id": false, "Not selected": false, "earlier verdict": false, "null": false,
			} {
				if strings.Contains(got, part) != want {
					t.Errorf("%s, check %q: contains %q: %v, want %v", kind, check, part, !want, want)
				}
			}
		}
	}
}

// promptOf returns the prompt of a turn without a session.
func promptOf(in Input, prefixer Prefixer) (string, error) {
	prompt, _, err := Prompts(in, prefixer, false)
	return prompt, err
}

// Several agents review a build at the same time, and each only repeats its own turn.
func TestReviewerRetriesOwnTurn(t *testing.T) {
	in := onTask(project.DoReview, project.StageCorrectness, 1)
	in.Runs = []project.Run{{
		Agent: "codex", Build: in.Snapshot.BuildNumber(), Kind: project.RunReview, TaskID: "t2", Stage: project.StageCorrectness, Iteration: 1,
		Status: project.RunFailed, StartedAt: day, Error: outputErrorIntro + "codex.md",
	}}
	for agent, repeated := range map[string]bool{"codex": true, "claude": false} {
		in.Agent = agent
		if text, h := prompt(t, in); strings.Contains(text, "codex.md") != repeated || h.Attempt > 1 != repeated {
			t.Errorf("%s: attempt %d", agent, h.Attempt)
		}
	}
}

func TestOpenFindingsHaveNoInternalIDs(t *testing.T) {
	got, err := readable(openFindings([]project.Finding{{
		ID: "f1", TaskID: "t1", Stage: project.StageCorrectness, Kind: project.KindDefect, Title: "T", Body: "B",
		ResponseAction: project.ResponseDisputed, ResponseNote: "N",
	}}))
	if want := `[{"kind":"defect","title":"T","body":"B","response":"disputed","note":"N"}]`; err != nil || strings.TrimSpace(got) != want {
		t.Errorf("got %s, %v", got, err)
	}
}

// An answer without the list would bring back what the owner has removed.
func TestFeedbackListsRemovedItems(t *testing.T) {
	s := project.Snapshot{}
	s.Project.Work = &project.Work{Batches: []project.Batch{{Settings: discover, Items: []project.BatchItem{{}}}}}
	for list, valid := range map[string]bool{"": false, `"removed":null,`: false, `"removed":[],`: true, `"removed":[1],`: true, `"removed":[2],`: false} {
		_, err := ReadOutput(project.Action{Kind: project.ReviewFeedback}, s, func(string) ([]byte, error) {
			return []byte(`{"disposition":"revise",` + list + `"summary":"S"}`), nil
		})
		if (err == nil) != valid {
			t.Errorf("%q: %v", list, err)
		}
	}
}
