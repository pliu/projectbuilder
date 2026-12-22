package control

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// Meta describes the server.
type Meta struct {
	Reviews        routing.Reviews
	Agents         []agent.Status
	Defaults       project.Agents
	HasGitHubToken bool
}

// Meta returns what the form for new projects needs to know.
func (s *Service) Meta() Meta {
	return Meta{Reviews: routing.Real(), Agents: s.Agents.List(), Defaults: s.Defaults, HasGitHubToken: s.GitHubToken != ""}
}

// Run is a run with its task's number, which is 0 for planner turns.
type Run struct {
	project.Run
	TaskNumber int
}

func newRun(r project.Run, tasks []project.Task) Run {
	out := Run{Run: r}
	for _, t := range tasks {
		if t.ID == r.TaskID {
			out.TaskNumber = t.Number
		}
	}
	return out
}

// Summary is a project as shown in the list.
type Summary struct {
	project.Summary
	CurrentRun *Run // queued or running
}

// Projects returns all projects, most recently updated first.
func (s *Service) Projects(ctx context.Context) ([]Summary, error) {
	all, err := s.Store.ListProjects(ctx)
	var out []Summary
	for _, p := range all {
		summary := Summary{Summary: p}
		if r := p.CurrentRun; r != nil {
			summary.CurrentRun = &Run{Run: *r, TaskNumber: p.CurrentTask}
		}
		out = append(out, summary)
	}
	return out, err
}

// Project is everything about a project except its documents and history.
type Project struct {
	Reviews  routing.Reviews
	Spent    float64
	Unknown  bool
	Accepted int
	project.Project
	project.Progress
	RecoveryPending     bool
	Folder              string
	Builds              []project.Build
	AllowedActions      []project.ActionName
	AllowedImprovements []project.ImprovementOperation
	CurrentRun          *Run // queued or running
	CurrentRuns         []Run
	Rounds              []project.QuestionRound
	Revisions           []project.DesignRevision
	Tasks               []Task
	BuildReviews        []Task
	Usage               project.UsageReport
}

// Task is a task with what can be derived about it.
type Task struct {
	project.Task
	Build                     int
	Defects                   []project.Finding
	OpenDefects, OpenCleanups int
	Usage                     project.UsageTotals
}

// Project returns a project.
func (s *Service) Project(ctx context.Context, id string) (Project, error) {
	records, err := s.Store.Records(ctx, id)
	if err != nil {
		return Project{}, err
	}
	snapshot := records.Snapshot()
	p := Project{Reviews: routing.Resolve(s.Agents, snapshot.Project.Agents),
		Project: snapshot.Project, Builds: snapshot.PreviousBuilds, Folder: s.Workspace.ProjectDir(snapshot.Project),
		AllowedActions: project.AllowedActions(snapshot), AllowedImprovements: snapshot.AllowedImprovements(time.Now()),
	}
	if !p.ImportOnly() {
		p.Builds = append(p.Builds, snapshot.Build())
	}
	if p.State == project.StatePaused || p.State == project.StateFailed || p.Phase == project.PhaseCancelled {
		busy := s.Busy != nil && s.Busy(id)
		pending, err := s.Workspace.PendingReset(p.Project)
		p.RecoveryPending = busy || pending || err != nil
	}
	p.Progress = snapshot.Progress()
	runs := records.Runs
	accepted := snapshot.Accepted()
	p.Accepted = accepted.Number
	if p.Phase == project.PhaseCompleted {
		p.PRURL, p.PRTitle, p.PRBody = accepted.PRURL, accepted.PRTitle, accepted.PRBody
	}
	p.Spent, p.Unknown = p.Improvement.Spend(runs)
	var current *project.Run
	for _, r := range runs {
		if !r.Ended() {
			run := newRun(r, snapshot.Tasks)
			p.CurrentRuns = append(p.CurrentRuns, run)
			if r.PreferCurrent(current) {
				current = &r
				p.CurrentRun = &run
			}
		}
	}
	p.Usage = project.NewUsageReport(runs)
	for _, t := range snapshot.Tasks {
		p.Tasks = append(p.Tasks, newTask(snapshot, t, p.Usage))
	}
	for _, t := range snapshot.BuildReviews {
		p.BuildReviews = append(p.BuildReviews, newTask(snapshot, t, p.Usage))
	}
	p.Rounds, p.Revisions = records.Rounds, records.Revisions
	if len(p.Revisions) > 0 && slices.Contains(p.AllowedActions, project.ActionApprove) {
		r := &p.Revisions[len(p.Revisions)-1]
		r.Hashes = make([]string, len(r.Documents))
		for i, doc := range r.Documents {
			// A missing document must not hide the project or prevent feedback.
			if b, readErr := s.Workspace.ReadDesign(p.Project, snapshot.RevisionBuild(r.Number), *r, doc.Path); readErr == nil {
				r.Hashes[i] = workspace.DocumentHash(doc.Path, b)
			}
		}
	}
	return p, nil
}

func newTask(s project.Snapshot, t project.Task, u project.UsageReport) Task {
	out := Task{Task: t, Build: s.TaskBuild(max(t.Number, t.AfterTask)), Usage: u.ByTask[t.ID]}
	for _, f := range s.OpenFindings(t) {
		if f.Kind == project.KindDefect {
			out.Defects = append(out.Defects, f)
			out.OpenDefects++
		} else {
			out.OpenCleanups++
		}
	}
	return out
}

// TaskDetails is a task with its document and everything its reviews found.
type TaskDetails struct {
	Task
	Document   string
	Iterations []project.TaskIteration // oldest first
}

// Task returns a project's task by number.
func (s *Service) Task(ctx context.Context, id string, number int) (TaskDetails, error) {
	r, err := s.Store.Records(ctx, id)
	if err != nil {
		return TaskDetails{}, err
	}
	snapshot := r.Snapshot()
	i := slices.IndexFunc(snapshot.Tasks, func(t project.Task) bool { return t.Number == number })
	if i < 0 {
		return TaskDetails{}, fmt.Errorf("task %d: %w", number, ErrNotFound)
	}
	t := TaskDetails{Task: newTask(snapshot, snapshot.Tasks[i], project.NewUsageReport(r.Runs))}
	t.Iterations = r.TaskIterations(t.ID)
	if t.IsRepair() {
		t.Document = t.RepairBrief
		return t, nil
	}
	document, err := s.Workspace.ReadTask(snapshot.Project, t.Build, t.Path)
	t.Document = string(document)
	return t, missing(err)
}

// Document carries the exact bytes and identity shown for approval.
type Document struct {
	Text []byte
	Hash string
}

// Design returns a document of a design revision.
func (s *Service) Design(ctx context.Context, id string, revision int, path string) (Document, error) {
	snapshot, err := s.Store.Snapshot(ctx, id)
	if err != nil {
		return Document{}, err
	}
	revisions, err := s.Store.Revisions(ctx, id)
	if err != nil {
		return Document{}, err
	}
	i := slices.IndexFunc(revisions, func(r project.DesignRevision) bool { return r.Number == revision })
	if i < 0 || !slices.ContainsFunc(revisions[i].Documents, func(d project.Document) bool { return d.Path == path }) {
		return Document{}, fmt.Errorf("document %q of revision %d: %w", path, revision, ErrNotFound)
	}
	b, err := s.Workspace.ReadDesign(snapshot.Project, snapshot.RevisionBuild(revision), revisions[i], path)
	if err != nil {
		return Document{}, missing(err)
	}
	return Document{Text: b, Hash: workspace.DocumentHash(path, b)}, nil
}

// History returns a project's exchanges, oldest first.
func (s *Service) History(ctx context.Context, id string) ([]project.HistoryEntry, error) {
	return ofProject(ctx, s, id, func() ([]project.HistoryEntry, error) { return s.Store.History(ctx, id) })
}

// Runs returns a project's runs, newest first.
func (s *Service) Runs(ctx context.Context, id string) ([]Run, error) {
	runs, err := s.Store.Runs(ctx, id)
	if err != nil {
		return nil, err
	}
	// A run's task was created before the run and its number never changes.
	snapshot, err := s.Store.Snapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []Run
	for _, r := range slices.Backward(runs) {
		out = append(out, newRun(r, snapshot.Tasks))
	}
	return out, nil
}

// Events returns a project's timeline, newest first, starting before an event. A
// beforeID of 0 starts at the newest.
func (s *Service) Events(ctx context.Context, id string, beforeID int64, limit int) ([]project.Event, error) {
	return ofProject(ctx, s, id, func() ([]project.Event, error) { return s.Store.ProjectEvents(ctx, id, beforeID, limit) })
}

// ofProject reads a list that is also empty for a project that does not exist.
func ofProject[T any](ctx context.Context, s *Service, id string, read func() ([]T, error)) ([]T, error) {
	if _, err := s.Store.Snapshot(ctx, id); err != nil {
		return nil, err
	}
	return read()
}

// EventsAfter returns events of all projects, oldest first.
func (s *Service) EventsAfter(ctx context.Context, afterID int64, limit int) ([]project.Event, error) {
	return s.Store.EventsAfter(ctx, afterID, limit)
}

// LastEventID returns the id of the newest event of any project, or 0.
func (s *Service) LastEventID(ctx context.Context) (int64, error) {
	return s.Store.LastEventID(ctx)
}

// RunDetails is a run with the prompt that the agent got.
type RunDetails struct {
	Run
	Prompt string
}

// Run returns a run by id.
func (s *Service) Run(ctx context.Context, id string) (RunDetails, error) {
	run, snapshot, err := s.run(ctx, id)
	if err != nil {
		return RunDetails{}, err
	}
	prompt, err := s.Workspace.RunDir(snapshot.Project, id).Prompt()
	return RunDetails{Run: newRun(run, snapshot.Tasks), Prompt: string(prompt)}, missing(err)
}

func (s *Service) run(ctx context.Context, id string) (project.Run, project.Snapshot, error) {
	run, err := s.Store.Run(ctx, id)
	if err != nil {
		return run, project.Snapshot{}, err
	}
	snapshot, err := s.Store.Snapshot(ctx, run.ProjectID)
	return run, snapshot, err
}

// maxLogPart is how much of a log is returned at once.
const maxLogPart = 256 << 10

// Log returns a part of a run's log from an offset, and the offset to continue
// from. The part is empty if there is nothing new yet.
func (s *Service) Log(ctx context.Context, id string, offset int64) (text []byte, next int64, err error) {
	if offset < 0 {
		return nil, 0, &project.InvalidError{Fields: map[string]string{"offset": "can't be negative"}}
	}
	folder, err := s.Store.RunFolder(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	log, err := s.Workspace.OpenLog(project.Project{DirName: folder}, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil // the agent has not started
	}
	if err != nil {
		return nil, 0, err
	}
	defer log.Close()
	if _, err := log.Seek(offset, io.SeekStart); err != nil {
		return nil, 0, err
	}
	text, err = io.ReadAll(io.LimitReader(log, maxLogPart))
	text = wholeCharacters(text)
	return text, offset + int64(len(text)), err
}

// wholeCharacters leaves out a character at the end whose last bytes are missing.
func wholeCharacters(b []byte) []byte {
	for n := 1; n < utf8.UTFMax && n <= len(b); n++ {
		if i := len(b) - n; utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}

func (s *Service) Screenshot(ctx context.Context, id, name string) ([]byte, error) {
	snapshot, err := s.Store.Snapshot(ctx, id)
	if err != nil {
		return nil, missing(err)
	}
	data, err := s.Workspace.ReadScreenshot(snapshot.Project, name)
	return data, missing(err)
}
