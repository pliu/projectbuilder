package control

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"

	"unicode/utf8"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// Meta describes the server.
type Meta struct {
	BuildReviewers []string // for projects with real agents
	Agents         []agent.Status
	Defaults       project.Agents
	HasGitHubToken bool
}

// Meta returns what the form for new projects needs to know.
func (s *Service) Meta() Meta {
	return Meta{BuildReviewers: routing.RealBuildReviewers(), Agents: s.Agents.List(), Defaults: s.Defaults, HasGitHubToken: s.GitHubToken != ""}
}

// Run is a run with its task's number, which is 0 for turns without one.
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

// Projects returns all projects, most recently updated first.
func (s *Service) Projects(ctx context.Context) ([]project.Summary, error) {
	return s.Store.ListProjects(ctx)
}

// Project is everything about a project except its documents and history.
type Project struct {
	BuildReviewers []string
	Spent          float64
	Unknown        bool
	Accepted       int
	project.Project
	project.Progress
	Stopping          bool // the current step has not ended yet
	Folder            string
	Builds            []project.Build
	AllowedActions    []project.ActionName
	AllowedOperations []project.WorkOperation
	CurrentRun        *Run // queued or running
	CurrentRuns       []Run
	Rounds            []project.QuestionRound
	Revisions         []project.DesignRevision
	Tasks             []Task
	BuildReviews      []Task
	Usage             project.UsageReport
}

// Task is a task with what can be derived about it.
type Task struct {
	project.Task
	Build        int
	Defects      []project.Finding // open
	OpenCleanups int
	Usage        project.UsageTotals
}

// Project returns a project.
func (s *Service) Project(ctx context.Context, id string) (Project, error) {
	records, err := s.Store.Records(ctx, id)
	if err != nil {
		return Project{}, err
	}
	snapshot := records.Snapshot()
	p := Project{BuildReviewers: routing.BuildReviewers(s.Agents, snapshot.Project.Agents.Reviewer),
		Project: snapshot.Project, Builds: snapshot.PreviousBuilds, Folder: s.Workspace.ProjectDir(snapshot.Project),
		AllowedActions: project.AllowedActions(snapshot), AllowedOperations: snapshot.AllowedOperations(),
	}
	if p.HasBuild() {
		p.Builds = append(p.Builds, snapshot.Build())
	}
	if p.State != project.StateActive && p.State != project.StateWaiting {
		p.Stopping = s.Busy != nil && s.Busy(id)
		if p.Stopping || len(records.Suspended()) == 0 {
			p.AllowedActions = slices.DeleteFunc(p.AllowedActions, func(a project.ActionName) bool { return a == project.ActionDiscardWork })
		}
	}
	p.Progress = snapshot.Progress()
	runs := records.Runs
	accepted := snapshot.Accepted()
	p.Accepted = accepted.Number
	if p.Phase == project.PhaseCompleted {
		p.PRURL, p.PRTitle, p.PRBody = accepted.PRURL, accepted.PRTitle, accepted.PRBody
	}
	p.Spent, p.Unknown = p.Work.Spend(runs)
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
			if b, readErr := s.Workspace.ReadDesign(p.Project, *r, doc.Path); readErr == nil {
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
	return s.DesignAt(ctx, id, revision, path, "")
}

// DesignAt serves the original or a reviewed snapshot even after a later build
// has replaced the candidate and its temporary Git checkpoints.
func (s *Service) DesignAt(ctx context.Context, id string, revision int, path, checkpoint string) (Document, error) {
	records, err := s.Store.Records(ctx, id)
	if err != nil {
		return Document{}, err
	}
	revisions := records.Revisions
	i := slices.IndexFunc(revisions, func(r project.DesignRevision) bool { return r.Number == revision })
	if i < 0 || !slices.ContainsFunc(revisions[i].Documents, func(d project.Document) bool { return d.Path == path }) {
		return Document{}, fmt.Errorf("document %q of revision %d: %w", path, revision, ErrNotFound)
	}
	if checkpoint != "" {
		for _, batch := range records.Project.Work.Batches {
			for _, v := range batch.Corrections {
				if v.Revision != revision || v.Checkpoint != checkpoint || v.State != project.CorrectionApproved {
					continue
				}
				for _, e := range v.Files {
					if e.File == path {
						b := []byte(e.Text)
						return Document{Text: b, Hash: workspace.DocumentHash(path, b)}, nil
					}
				}
			}
		}
		return Document{}, ErrNotFound
	}
	b, err := s.Workspace.ReadDesign(records.Project, revisions[i], path)
	if err != nil {
		return Document{}, missing(err)
	}
	return Document{Text: b, Hash: workspace.DocumentHash(path, b)}, nil
}

// History returns a project's exchanges, oldest first.
func (s *Service) History(ctx context.Context, id string) ([]project.HistoryEntry, error) {
	return s.Store.History(ctx, id)
}

// Runs returns a project's runs, newest first.
func (s *Service) Runs(ctx context.Context, id string) ([]Run, error) {
	records, err := s.Store.Records(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []Run
	for _, r := range slices.Backward(records.Runs) {
		out = append(out, newRun(r, records.Tasks))
	}
	return out, nil
}

// Events returns a project's timeline, newest first, starting before an event. A
// beforeID of 0 starts at the newest.
func (s *Service) Events(ctx context.Context, id string, beforeID int64, limit int) ([]project.Event, error) {
	return s.Store.ProjectEvents(ctx, id, beforeID, limit)
}

// EventsAfter returns events of all projects, oldest first.
func (s *Service) EventsAfter(ctx context.Context, afterID int64, limit int) ([]project.Event, error) {
	return s.Store.EventsAfter(ctx, afterID, limit)
}

// LastEventID returns the id of the newest event of any project, or 0.
func (s *Service) LastEventID(ctx context.Context) (int64, error) {
	return s.Store.LastEventID(ctx)
}

// Prompt returns the prompt that a run's agent got.
func (s *Service) Prompt(ctx context.Context, id string) (string, error) {
	folder, err := s.Store.RunFolder(ctx, id)
	if err != nil {
		return "", err
	}
	prompt, err := s.Workspace.RunDir(project.Project{DirName: folder}, id).Prompt()
	return string(prompt), missing(err)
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
