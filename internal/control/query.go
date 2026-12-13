package control

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// Meta describes the server.
type Meta struct {
	Agents         []agent.Status
	Defaults       project.Agents
	HasGitHubToken bool
}

// Meta returns what the form for new projects needs to know.
func (s *Service) Meta() Meta {
	return Meta{Agents: s.Agents.List(), Defaults: s.Defaults, HasGitHubToken: s.GitHubToken != ""}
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
			summary.CurrentRun = &Run{Run: *r}
			if r.TaskID != "" {
				summary.CurrentRun.TaskNumber = p.PreviousTasks + p.TasksFinished + 1 // tasks are done in order
			}
		}
		out = append(out, summary)
	}
	return out, err
}

// Project is everything about a project except its documents and history.
type Project struct {
	project.Project
	Folder         string
	Builds         []project.Build
	AllowedActions []project.ActionName
	CurrentRun     *Run // queued or running
	Rounds         []project.QuestionRound
	Revisions      []project.DesignRevision
	Tasks          []Task
	Usage          project.UsageReport
}

// Task is a task with what can be derived about it.
type Task struct {
	project.Task
	OpenDefects, OpenCleanups int
	Usage                     project.UsageTotals
}

// consistent reads records that belong to a snapshot. If the workflow moves on in
// the meantime, it starts over, so that the result never mixes two states.
func consistent[T any](ctx context.Context, s *Service, id string, read func(project.Snapshot) (T, error)) (T, error) {
	var none T
	before, err := s.Store.Snapshot(ctx, id)
	if err != nil {
		return none, err
	}
	for {
		out, err := read(before)
		if err != nil {
			return none, err
		}
		after, err := s.Store.Snapshot(ctx, id)
		if err != nil {
			return none, err
		}
		if after.Project.Version == before.Project.Version {
			return out, nil
		}
		before = after
	}
}

// Project returns a project.
func (s *Service) Project(ctx context.Context, id string) (Project, error) {
	return consistent(ctx, s, id, func(snapshot project.Snapshot) (Project, error) { return s.project(ctx, snapshot) })
}

func (s *Service) project(ctx context.Context, snapshot project.Snapshot) (Project, error) {
	id := snapshot.Project.ID
	p := Project{
		Project: snapshot.Project, Builds: append(snapshot.PreviousBuilds, snapshot.Build()), Folder: filepath.Dir(s.Workspace.RepoDir(snapshot.Project)), AllowedActions: project.AllowedActions(snapshot),
	}
	runs, err := s.Store.Runs(ctx, id)
	if err != nil {
		return Project{}, err
	}
	for _, r := range runs {
		if !r.Ended() {
			p.CurrentRun = new(newRun(r, snapshot.Tasks))
		}
	}
	p.Usage = project.NewUsageReport(runs)
	for _, t := range snapshot.Tasks {
		p.Tasks = append(p.Tasks, newTask(snapshot, t, p.Usage))
	}
	if p.Rounds, err = s.Store.Rounds(ctx, id); err != nil {
		return Project{}, err
	}
	p.Revisions, err = s.Store.Revisions(ctx, id)
	if err == nil && len(p.Revisions) > 0 && slices.Contains(p.AllowedActions, project.ActionApprove) {
		r := &p.Revisions[len(p.Revisions)-1]
		r.Hashes = make([]string, len(r.Documents))
		for i, doc := range r.Documents {
			// A missing document must not hide the project or prevent feedback.
			if b, readErr := s.Workspace.ReadDesign(p.Project, snapshot.RevisionBuild(r.Number), *r, doc.Path); readErr == nil {
				r.Hashes[i] = workspace.DocumentHash(doc.Path, b)
			}
		}
	}
	return p, err
}

func newTask(s project.Snapshot, t project.Task, u project.UsageReport) Task {
	out := Task{Task: t, Usage: u.ByTask[t.ID]}
	for _, f := range s.OpenFindings(t) {
		if f.Kind == project.KindDefect {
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
	return consistent(ctx, s, id, func(snapshot project.Snapshot) (TaskDetails, error) { return s.task(ctx, snapshot, number) })
}

func (s *Service) task(ctx context.Context, snapshot project.Snapshot, number int) (TaskDetails, error) {
	id := snapshot.Project.ID
	i := slices.IndexFunc(snapshot.Tasks, func(t project.Task) bool { return t.Number == number })
	if i < 0 {
		return TaskDetails{}, fmt.Errorf("task %d: %w", number, ErrNotFound)
	}
	runs, err := s.Store.Runs(ctx, id)
	if err != nil {
		return TaskDetails{}, err
	}
	t := TaskDetails{Task: newTask(snapshot, snapshot.Tasks[i], project.NewUsageReport(runs))}
	history, err := s.Store.History(ctx, id)
	if err != nil {
		return TaskDetails{}, err
	}
	for _, h := range history {
		if h.Iteration != nil && h.Iteration.Task.ID == t.ID {
			t.Iterations = append(t.Iterations, *h.Iteration)
		}
	}
	document, err := s.Workspace.ReadTask(snapshot.Project, snapshot.TaskBuild(number), t.Path)
	t.Document = string(document)
	return t, missing(err)
}

// Design returns a document of a design revision.
func (s *Service) Design(ctx context.Context, id string, revision int, path string) ([]byte, error) {
	snapshot, err := s.Store.Snapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	revisions, err := s.Store.Revisions(ctx, id)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(revisions, func(r project.DesignRevision) bool { return r.Number == revision })
	if i < 0 || !slices.ContainsFunc(revisions[i].Documents, func(d project.Document) bool { return d.Path == path }) {
		return nil, fmt.Errorf("document %q of revision %d: %w", path, revision, ErrNotFound)
	}
	b, err := s.Workspace.ReadDesign(snapshot.Project, snapshot.RevisionBuild(revision), revisions[i], path)
	return b, missing(err)
}

// History returns a project's exchanges, oldest first.
func (s *Service) History(ctx context.Context, id string) ([]project.HistoryEntry, error) {
	return ofProject(ctx, s, id, func() ([]project.HistoryEntry, error) { return s.Store.History(ctx, id) })
}

// Runs returns a project's runs, newest first.
func (s *Service) Runs(ctx context.Context, id string) ([]Run, error) {
	return consistent(ctx, s, id, func(snapshot project.Snapshot) ([]Run, error) {
		runs, err := s.Store.Runs(ctx, id)
		var out []Run
		for _, r := range slices.Backward(runs) {
			out = append(out, newRun(r, snapshot.Tasks))
		}
		return out, err
	})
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
