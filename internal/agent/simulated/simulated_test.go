package simulated

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// simulation runs a project with the real workflow rules, prompts and output
// checks, but without a store or git.
type simulation struct {
	t         *testing.T
	workspace workspace.Disk
	rep       string
	snapshot  project.Snapshot
	rounds    []project.QuestionRound
	revs      []project.DesignRevision
	runs      []project.Run
	now       time.Time
}

func newSimulation(t *testing.T, brief string) *simulation {
	t.Helper()
	p, _, err := project.New(project.Draft{
		Details: project.Details{Name: "Todo app"}, Brief: brief, Source: project.SourceNew,
		Agents: project.Agents{Planner: Name, Implementer: Name, Reviewer: Name},
	}, "local", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	s := &simulation{t: t, workspace: workspace.NewDisk(t.TempDir()), snapshot: project.Snapshot{Project: p}, now: time.Unix(0, 0)}
	s.rep = s.workspace.RepoDir(p)
	if err := os.MkdirAll(s.rep, 0o755); err != nil {
		t.Fatal(err)
	}
	return s
}

func upsert[T any](list *[]T, v T, same func(T) bool) {
	if i := slices.IndexFunc(*list, same); i >= 0 {
		(*list)[i] = v
	} else {
		*list = append(*list, v)
	}
}

func (s *simulation) apply(c project.Change, err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
	s.snapshot.Project = c.Project
	if c.Round != nil {
		upsert(&s.rounds, *c.Round, func(r project.QuestionRound) bool { return r.ID == c.Round.ID })
		s.snapshot.Round = c.Round
	}
	for _, r := range c.Revisions {
		upsert(&s.revs, r, func(o project.DesignRevision) bool { return o.Number == r.Number })
		s.snapshot.Revision = &r
	}
	for _, t := range c.Tasks {
		upsert(&s.snapshot.Tasks, t, func(o project.Task) bool { return o.ID == t.ID })
	}
	for _, f := range c.Findings {
		upsert(&s.snapshot.Findings, f, func(o project.Finding) bool { return o.ID == f.ID })
	}
	if c.Run != nil {
		s.runs = append(s.runs, *c.Run)
	}
}

func (s *simulation) command(r project.Request) {
	s.t.Helper()
	s.apply(project.Apply(s.snapshot, project.Command{Actor: "local", Now: s.now, Request: r}))
}

// step performs the next action.
func (s *simulation) step(a project.Action) {
	s.t.Helper()
	s.now = s.now.Add(time.Minute)
	o := project.Outcome{Now: s.now}
	switch a.Kind {
	case project.PrepareRepo:
		o.Result = project.RepoPrepared{BaseSHA: "base"}
	case project.PublishDesign:
		o.Result = project.DesignPublished{Commit: "design"}
	case project.StartTask:
		o.Result = project.TaskStarted{BaseSHA: "start"}
	case project.FinalizeTask:
		o.Result = project.TaskFinalized{Commit: "task"}
	case project.StartDelivery:
		o.Result = project.DeliveryStarted{}
	case project.Deliver:
		o.Result = project.Delivered{}
	default:
		o.Run, o.Result = s.turn(a)
	}
	s.apply(project.Advance(s.snapshot, a, o))
}

func (s *simulation) turn(a project.Action) (*project.Run, project.Result) {
	s.t.Helper()
	run := new(project.NewRun(s.snapshot, a, s.now))
	run.StartedAt = s.now
	dir := s.workspace.RunDir(s.snapshot.Project, run.ID)
	output := dir.Output()
	if err := os.MkdirAll(output, 0o755); err != nil {
		s.t.Fatal(err)
	}
	prompt, err := roles.Prompt(roles.Input{Action: a, Snapshot: s.snapshot, Rounds: s.rounds, Revisions: s.revs, Runs: s.runs, OutputDir: output})
	if err != nil {
		s.t.Fatal(err)
	}
	var log bytes.Buffer
	r, err := New(0).Run(s.t.Context(), agent.Turn{WorkDir: s.rep, OutputDir: output, Prompt: prompt, Log: &log})
	if r == nil || r.SessionID == "" || log.Len() == 0 {
		s.t.Fatalf("%s: result %+v, error %v, log %q", run.Kind, r, err, log.String())
	}
	run.CostUSD, run.CostSource = r.CostUSD, project.CostSource(r.CostSource)
	if r.Usage != nil {
		run.Tokens = &project.Tokens{Input: r.Usage.InputTokens, CachedInput: r.Usage.CachedInputTokens, CacheWrite: r.Usage.CacheWriteTokens, Output: r.Usage.OutputTokens}
	}
	if limit, ok := errors.AsType[*agent.LimitError](err); ok {
		return run, project.Failed{Kind: project.FailureLimited, Message: err.Error(), RetryAt: limit.RetryAt}
	}
	if err != nil {
		return run, project.Failed{Kind: project.FailureRetryable, Message: err.Error()}
	}
	result, err := roles.ReadOutput(a, s.snapshot, dir.Files().Read)
	if _, ok := errors.AsType[*roles.OutputError](err); ok {
		return run, project.Failed{Kind: project.FailureRetryable, Message: err.Error()}
	}
	if err != nil {
		s.t.Fatal(err)
	}
	if done, ok := result.(project.Implemented); ok {
		done.CheckpointSHA = "checkpoint"
		result = done
	}
	return run, result
}

// run continues until a human is needed.
func (s *simulation) run() {
	s.t.Helper()
	for range 200 {
		a := project.Next(s.snapshot)
		if a.Kind == project.Wait {
			return
		}
		s.step(a)
	}
	s.t.Fatal("the project does not end")
}

// approveAndRun approves the first design and continues until a human is needed.
func (s *simulation) approveAndRun() {
	s.t.Helper()
	s.untilDesign()
	s.command(project.Approve{Revision: s.snapshot.Revision.Number})
	s.run()
}

// untilDesign answers all questions.
func (s *simulation) untilDesign() {
	s.t.Helper()
	s.run()
	for s.snapshot.Project.Phase == project.PhasePlanning {
		s.command(project.SubmitAnswers{Round: s.snapshot.Round.Number})
		s.run()
	}
}

// reviews returns how many findings each review of a task had.
func (s *simulation) reviews(task int, stage project.Stage) []int {
	t := s.snapshot.Tasks[task-1]
	var out []int
	for _, r := range s.runs {
		if r.TaskID == t.ID && r.Stage == stage && r.Kind == project.RunReview && r.Status == project.RunSucceeded {
			n := 0
			for _, f := range s.snapshot.Findings {
				if f.TaskID == t.ID && f.Stage == stage && f.Iteration == r.Iteration {
					n++
				}
			}
			out = append(out, n)
		}
	}
	return out
}

func (s *simulation) expect(correctness, cleanup [3][]int, statuses ...project.TaskStatus) {
	s.t.Helper()
	if s.snapshot.Project.Phase != project.PhaseCompleted {
		s.t.Fatalf("the project is %s in %s: %s", s.snapshot.Project.State, s.snapshot.Project.Phase, s.snapshot.Project.Error)
	}
	for i, t := range s.snapshot.Tasks {
		if got := s.reviews(i+1, project.StageCorrectness); !slices.Equal(got, correctness[i]) {
			s.t.Errorf("task %d: correctness reviews found %v, want %v", i+1, got, correctness[i])
		}
		if got := s.reviews(i+1, project.StageCleanup); !slices.Equal(got, cleanup[i]) {
			s.t.Errorf("task %d: cleanup reviews found %v, want %v", i+1, got, cleanup[i])
		}
		if t.Status != statuses[i] {
			s.t.Errorf("task %d is %s, want %s", i+1, t.Status, statuses[i])
		}
	}
}

const done, issues = project.TaskDone, project.TaskDoneWithIssues

var (
	correct = [3][]int{{0}, {1, 0}, {2, 1, 0}}
	clean   = [3][]int{{0}, {1, 0}, {0}}
)

func TestDefaultProject(t *testing.T) {
	s := newSimulation(t, "A todo list.\n\nWith `code`.")
	s.run()
	if n := len(s.snapshot.Round.Questions); n != 3 {
		t.Errorf("%d questions at first", n)
	}
	s.command(project.SubmitAnswers{Round: 1})
	s.run()
	if n := len(s.snapshot.Round.Questions); n != 1 || s.snapshot.Round.Number != 2 {
		t.Errorf("%d follow-up questions in round %d", n, s.snapshot.Round.Number)
	}
	s.command(project.SubmitAnswers{Round: 2})
	s.run()
	if s.snapshot.Revision == nil || len(s.snapshot.Revision.Documents) != 3 {
		t.Fatalf("design: %+v", s.snapshot.Revision)
	}
	first := s.outputOf(s.runs[len(s.runs)-1], "overview.md")
	for _, want := range []string{"Todo app", "> A todo list.\n>\n> With `code`.", "```mermaid\nflowchart", "```mermaid\nsequenceDiagram"} {
		if !strings.Contains(first, want) {
			t.Errorf("the overview does not contain %q", want)
		}
	}

	s.command(project.RequestChanges{Revision: 1, Comments: []project.NewComment{
		{Document: "overview.md", Body: "Too big.\nReally."}, {Body: "Use Rust."}, {Body: "Thanks."},
	}})
	s.run()
	second := s.outputOf(s.runs[len(s.runs)-1], "overview.md")
	var actions []project.ResponseAction
	for _, c := range s.revs[0].Comments {
		actions = append(actions, c.ResponseAction)
		if !strings.Contains(second, strings.ReplaceAll(c.Body, "\n", "\n> ")) {
			t.Errorf("the revision does not quote %q", c.Body)
		}
	}
	if want := []project.ResponseAction{project.ResponseChanged, project.ResponseNotChanged, project.ResponseChanged}; !slices.Equal(actions, want) {
		t.Errorf("responses: %v", actions)
	}

	s.command(project.Approve{Revision: 2})
	s.run()
	s.expect(correct, clean, done, done, done)
	same := map[project.RunKind]project.Run{}
	for _, r := range s.runs {
		if r.CostUSD == nil || *r.CostUSD <= 0 || r.CostSource != project.CostSimulated || r.Tokens == nil {
			t.Fatalf("%s: usage %+v", r.Kind, r.RunUsage)
		}
		if first, ok := same[r.Kind]; ok && (*first.CostUSD != *r.CostUSD || *first.Tokens != *r.Tokens) {
			t.Errorf("%s: usage %+v and then %+v", r.Kind, first.RunUsage, r.RunUsage)
		}
		same[r.Kind] = r
	}
	// The second task's cleanup has done what its review asked for.
	const repeated = "There is no code in it"
	f := files(t, s.rep)
	if strings.Contains(f[placeholder(2)], repeated) || !strings.Contains(f[placeholder(1)], repeated) {
		t.Errorf("placeholders: %q", f)
	}
	if got := slices.Sorted(maps.Keys(f)); !slices.Equal(got, []string{"simulated/task-1.md", "simulated/task-2.md", "simulated/task-3.md"}) {
		t.Errorf("files in the repo: %v", got)
	}
}

func (s *simulation) outputOf(r project.Run, name string) string {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.workspace.RunDir(s.snapshot.Project, r.ID).Output(), name))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		out[name] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReviewDirectives(t *testing.T) {
	for directive, c := range map[string]struct {
		correctness, cleanup [3][]int
		statuses             []project.TaskStatus
	}{
		"never-pass":     {[3][]int{{0}, {1, 1, 1, 1, 1}, {2, 1, 0}}, clean, []project.TaskStatus{done, issues, done}},
		"never-clean":    {correct, [3][]int{{1, 1, 1}, {1, 0}, {0}}, []project.TaskStatus{done, done, done}},
		"cleanup-breaks": {correct, [3][]int{{0}, {1, 1, 1}, {0}}, []project.TaskStatus{done, issues, done}},
	} {
		t.Run(directive, func(t *testing.T) {
			s := newSimulation(t, "Something [sim:"+directive+"]")
			s.approveAndRun()
			s.expect(c.correctness, c.cleanup, c.statuses...)
			for name, content := range files(t, s.rep) {
				if broken := directive == "cleanup-breaks" && name == placeholder(2); broken != (content == "") {
					t.Errorf("%s contains %q", name, content)
				}
			}
		})
	}
}

// statuses returns the outcomes of a step's attempts.
func (s *simulation) statuses(kind project.RunKind) []project.RunStatus {
	var out []project.RunStatus
	for _, r := range s.runs {
		if r.Kind == kind {
			out = append(out, r.Status)
		}
	}
	return out
}

func TestFailureDirectives(t *testing.T) {
	const ok, failed, limited = project.RunSucceeded, project.RunFailed, project.RunLimited
	t.Run("crash", func(t *testing.T) {
		s := newSimulation(t, "[sim:crash]")
		s.approveAndRun()
		s.expect(correct, clean, done, done, done)
		if got := s.statuses(project.RunImplement); !slices.Equal(got, []project.RunStatus{failed, ok, ok, ok, ok, ok, ok, ok}) {
			t.Errorf("implementer turns: %v", got)
		}
	})
	t.Run("limit", func(t *testing.T) {
		s := newSimulation(t, "[sim:limit]")
		s.approveAndRun()
		s.expect(correct, clean, done, done, done)
		got := s.statuses(project.RunReview)
		i := slices.Index(got, limited)
		if i != 0 || slices.Contains(got[1:], limited) {
			t.Fatalf("reviews: %v", got)
		}
		for _, r := range s.runs {
			if r.Status == limited {
				if wait := time.Until(r.NotBefore); wait < 25*time.Second || wait > 30*time.Second {
					t.Errorf("the limit resets in %v", wait)
				}
			}
		}
	})
	for _, guidance := range []string{"", "Try harder."} {
		t.Run("invalid, guidance "+guidance, func(t *testing.T) {
			s := newSimulation(t, "[sim:invalid]")
			s.approveAndRun()
			if p := s.snapshot.Project; p.State != project.StateFailed || p.Phase != project.PhaseBreakdown || !strings.Contains(p.Error, `"002-missing.md"`) {
				t.Fatalf("%s in %s: %s", p.State, p.Phase, p.Error)
			}
			s.command(project.Retry{Guidance: guidance})
			s.run()
			s.expect(correct, clean, done, done, done)
			if got := s.statuses(project.RunBreakdown); !slices.Equal(got, []project.RunStatus{failed, failed, failed, ok}) {
				t.Errorf("breakdown turns: %v", got)
			}
		})
	}
	t.Run("blocked", func(t *testing.T) {
		s := newSimulation(t, "[sim:blocked] [sim:never-clean]")
		s.approveAndRun()
		for _, guidance := range []string{"", "Go on."} {
			if p := s.snapshot.Project; p.State != project.StateFailed || !strings.Contains(p.Error, "blocked") {
				t.Fatalf("%s: %s", p.State, p.Error)
			}
			s.command(project.Retry{Guidance: guidance})
			s.run()
		}
		s.expect(correct, [3][]int{{1, 1, 1}, {1, 0}, {0}}, done, done, done)
	})
	t.Run("no-cost", func(t *testing.T) {
		s := newSimulation(t, "[sim:no-cost]")
		s.approveAndRun()
		s.expect(correct, clean, done, done, done)
		for _, r := range s.runs {
			if unknown := r.CostUSD == nil && r.Tokens == nil && r.CostSource == project.CostUnknown; unknown != (r.Kind == project.RunReview) {
				t.Errorf("%s has cost %v from %s", r.Kind, r.CostUSD, r.CostSource)
			}
		}
	})
}

func TestNames(t *testing.T) {
	if Name != project.SimulatedAgent || New(0).Name() != Name || !New(0).Available(t.Context()) {
		t.Error("the agent has the wrong name or is not available")
	}
}

func newTurn(t *testing.T, h roles.Header) agent.Turn {
	return agent.Turn{WorkDir: t.TempDir(), OutputDir: t.TempDir(), Prompt: h.String() + "\n", Log: &bytes.Buffer{}}
}

func TestSameHeaderSameFiles(t *testing.T) {
	for kind := range turns {
		h := roles.Header{Kind: kind, Project: "P", Brief: "B", Round: 2, Revision: 1, Task: 2, Stage: "correctness", Iteration: 1, Attempt: 1,
			Findings: []string{"f1", "f2"}, Comments: []roles.HeaderComment{{ID: "c1", Body: "x"}}}
		var all []map[string]string
		for range 2 {
			turn := newTurn(t, h)
			turn.SessionID = "known"
			r, err := New(0).Run(t.Context(), turn)
			if err != nil || r.SessionID != "known" {
				t.Fatal(r, err)
			}
			all = append(all, files(t, turn.OutputDir), files(t, turn.WorkDir))
		}
		if len(all[0]) == 0 || !reflect.DeepEqual(all[:2], all[2:]) {
			t.Errorf("%s: got %v and then %v", kind, all[:2], all[2:])
		}
	}
}

func TestDelayAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := roles.Header{Kind: "implement", Task: 1, Stage: "correctness", Iteration: 1, Attempt: 1}
		start := time.Now()
		if _, err := New(2*time.Second).Run(t.Context(), newTurn(t, h)); err != nil || time.Since(start) != 2*time.Second {
			t.Errorf("took %v: %v", time.Since(start), err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start = time.Now()
		turn := newTurn(t, h)
		r, err := New(time.Hour).Run(ctx, turn)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second || r == nil || r.SessionID == "" || r.CostUSD == nil {
			t.Errorf("after %v: %+v, %v", time.Since(start), r, err)
		}
		if n := len(files(t, turn.OutputDir)) + len(files(t, turn.WorkDir)); n > 0 {
			t.Errorf("a cancelled turn wrote %d files", n)
		}
		if turn.Log.(*bytes.Buffer).Len() == 0 {
			t.Error("nothing was logged")
		}
	})
}

func TestBadTurns(t *testing.T) {
	turn := newTurn(t, roles.Header{Kind: "dance"})
	turn.SessionID = "known"
	if r, err := New(0).Run(t.Context(), turn); err == nil || r == nil || r.SessionID != "known" {
		t.Errorf("unknown kind: %+v, %v", r, err)
	}
	turn.Prompt = "Hello"
	if r, err := New(0).Run(t.Context(), turn); err == nil || r == nil || r.SessionID != "known" {
		t.Errorf("no header: %+v, %v", r, err)
	}
}

func TestLinkedFolders(t *testing.T) {
	plan := newTurn(t, roles.Header{Kind: "plan"})
	plan.OutputDir = filepath.Join(t.TempDir(), "output")
	implement := newTurn(t, roles.Header{Kind: "implement", Task: 1})
	outside := t.TempDir()
	inside := filepath.Join(implement.WorkDir, "other")
	if err := errors.Join(os.Symlink(outside, plan.OutputDir), os.Mkdir(inside, 0o755), os.Symlink("other", filepath.Join(implement.WorkDir, "simulated"))); err != nil {
		t.Fatal(err)
	}
	for _, turn := range []agent.Turn{plan, implement} {
		if _, err := New(0).Run(t.Context(), turn); err == nil {
			t.Error("wrote through a link")
		}
	}
	if n := len(files(t, outside)) + len(files(t, inside)); n > 0 {
		t.Errorf("%d files are in the wrong place", n)
	}
}

func TestReplacesSpecialFiles(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, plant := range map[string]func(string) error{
		"hard link": func(path string) error { return os.Link(outside, path) },
		"link":      func(path string) error { return os.Symlink(outside, path) },
		"pipe":      func(path string) error { return syscall.Mkfifo(path, 0o644) },
	} {
		turn := newTurn(t, roles.Header{Kind: "implement", Task: 1})
		path := filepath.Join(turn.WorkDir, placeholder(1))
		if err := errors.Join(os.Mkdir(filepath.Dir(path), 0o755), plant(path)); err != nil {
			t.Fatal(err)
		}
		if _, err := New(0).Run(t.Context(), turn); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			t.Errorf("%s: %v, %v", name, info, err)
		}
		if got, err := os.ReadFile(outside); err != nil || string(got) != "mine" {
			t.Errorf("%s: the outside file is %q, %v", name, got, err)
		}
	}
}

// Whatever the user writes, the output must pass the checks.
func TestDifficultInput(t *testing.T) {
	s := newSimulation(t, "Convert images to WebP. Keep <!-- the\n\n```\n| originals! # Really? `x`")
	s.snapshot.Project.Name = "Image\n~~~~\n```converter [x] \"y\""
	s.untilDesign()
	for name, want := range map[string]string{
		"overview.md": "- Requirement 1: Convert images to WebP\n", "modules/interface.md": "Convert images to WebP |", "modules/storage.md": "- Convert images to WebP\n",
	} {
		if got := s.outputOf(s.runs[len(s.runs)-1], name); !strings.Contains(got, want) {
			t.Errorf("%s does not mention the brief: %s", name, got)
		}
	}
	comments := []project.NewComment{{Body: "```\nopen"}}
	for range 5000 {
		comments = append(comments, project.NewComment{Document: "modules/interface.md", Body: strings.Repeat("😀\n", 50)})
	}
	s.command(project.RequestChanges{Revision: 1, Comments: comments})
	s.run()
	if s.snapshot.Project.CurrentRevision != 2 || s.snapshot.Project.State != project.StateWaiting {
		t.Fatalf("%s: %.500s", s.snapshot.Project.State, s.snapshot.Project.Error)
	}
	s.command(project.Approve{Revision: 2})
	s.run()
	s.expect(correct, clean, done, done, done)
}
