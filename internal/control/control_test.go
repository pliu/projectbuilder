package control

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/store/sqlite"
	"github.com/pliu/projectbuilder/internal/workspace"
)

type namedAgent struct {
	agent.Agent
	name      string
	available bool
}

func (a namedAgent) Name() string                   { return a.name }
func (a namedAgent) Available(context.Context) bool { return a.available }

// fakeHosting is GitHub without the requests.
type fakeHosting struct {
	*hosting.GitHub
	checkErr error
}

func (h *fakeHosting) CheckPush(_ context.Context, r hosting.Repo) error {
	if r != (hosting.Repo{Owner: "o", Name: "r"}) {
		return fmt.Errorf("asked about %v", r)
	}
	return h.checkErr
}
func (*fakeHosting) CheckTarget(context.Context, hosting.Repo, string, string) error { return nil }
func (*fakeHosting) OpenPR(context.Context, hosting.Repo, hosting.PullRequest) (string, error) {
	return "", errors.New("not expected")
}

type bench struct {
	*testing.T
	*Service
	hosting *fakeHosting
	calls   []string // of the engine
}

func newBench(t *testing.T) *bench {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	agents, err := agent.NewRegistry(nil, simulated.New(0), namedAgent{name: "real", available: true}, namedAgent{name: "broken"})
	if err != nil {
		t.Fatal(err)
	}
	agents.Refresh(t.Context())
	github, err := hosting.NewGitHub("")
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{T: t, hosting: &fakeHosting{GitHub: github}}
	b.Service = New(Deps{
		Store: db, Workspace: workspace.NewDisk(dir), Agents: agents, Hosting: b.hosting, Defaults: project.Agents{Planner: "real"},
		Wake:      func(id string) { b.call("wake", id) },
		Interrupt: func(id string) { b.call("interrupt", id) },
	})
	b.probe = func(ctx context.Context, src gitops.Source) (gitops.RemoteInfo, error) {
		if strings.HasPrefix(src.URL, "https://") {
			return gitops.RemoteInfo{DefaultBranch: "main", Branches: []string{"dev", "main"}}, nil
		}
		return gitops.Probe(ctx, src)
	}
	return b
}

// call records a call of the engine, with the state that is stored by then.
func (b *bench) call(name, id string) {
	s, err := b.Store.Snapshot(b.Context(), id)
	if err != nil {
		b.Errorf("%s before the project is saved: %v", name, err)
	}
	b.calls = append(b.calls, fmt.Sprintf("%s %s", name, s.Project.State))
}

func valid() NewProject {
	return NewProject{Draft: project.Draft{
		Details: project.Details{Name: "Todo app", Notes: "mine"}, Work: project.WorkSettings{Mission: "A todo list"}, Source: project.SourceNew,
		Agents: project.Agents{Planner: "real", Implementer: "real", Reviewer: "real"},
	}}
}

func (b *bench) create() string {
	b.Helper()
	id, err := b.Create(b.Context(), valid())
	if err != nil {
		b.Fatal(err)
	}
	b.calls = nil
	return id
}

func (b *bench) get(id string) Project {
	b.Helper()
	p, err := b.Project(b.Context(), id)
	if err != nil {
		b.Fatal(err)
	}
	return p
}

// advance does what the engine would do next, with the given result.
func (b *bench) advance(id string, r project.Result) {
	b.Helper()
	s, err := b.Store.Snapshot(b.Context(), id)
	if err != nil {
		b.Fatal(err)
	}
	a, o := project.Next(s), project.Outcome{Now: time.Now(), Result: r}
	if a.IsTurn() {
		run := project.NewRun(s, a, time.Now())
		run.StartedAt = time.Now()
		if err := b.Store.CreateRun(b.Context(), run, project.Event{ProjectID: id, Type: project.EventRunChanged, CreatedAt: time.Now()}); err != nil {
			b.Fatal(err)
		}
		cost, d := 0.5, time.Second
		if err := b.Store.RecordUsage(b.Context(), project.Run{ID: run.ID, RunUsage: project.RunUsage{Duration: &d, CostUSD: &cost, CostSource: project.CostReported}}); err != nil {
			b.Fatal(err)
		}
		o.Run = &run
	}
	c, err := project.Advance(s, a, o)
	if err == nil {
		err = b.Store.Commit(b.Context(), id, c)
	}
	if err != nil {
		b.Fatal(err)
	}
}

// prepare sets up the repo and takes the first build to its planner.
func (b *bench) prepare(id string) {
	b.Helper()
	p := b.get(id).Project
	if err := b.Workspace.Create(p); err != nil {
		b.Fatal(err)
	}
	sha, err := gitops.Init(b.Context(), b.Workspace.RepoDir(p))
	if err != nil {
		b.Fatal(err)
	}
	b.advance(id, project.RepoPrepared{BaseSHA: sha})
	b.advance(id, project.WorkResult{Action: project.MeasureBaseline})
}

func (b *bench) asking() string {
	b.Helper()
	id := b.create()
	b.prepare(id)
	b.advance(id, project.QuestionsAsked{Questions: []project.Question{{Text: "Who?"}, {Text: "When?"}}})
	return id
}

func (b *bench) write(path, content string) {
	b.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
		b.Fatal(err)
	}
}

func (b *bench) approve(ctx context.Context, id string) error {
	p, err := b.Project(b.Context(), id)
	if err != nil {
		return err
	}
	return b.Do(ctx, id, project.Approve{Revision: 1, Hashes: p.Revisions[0].Hashes})
}

func (b *bench) reviewing() string {
	b.Helper()
	id := b.create()
	b.prepare(id)
	b.advance(id, project.DesignWritten{Summary: "S", Documents: []project.Document{{Path: "overview.md", Title: "Overview"}, {Path: "modules/a.md", Title: "A"}}})
	dir := b.Workspace.DesignDir(b.get(id).Project, 1)
	b.write(filepath.Join(dir, "overview.md"), "# Overview")
	b.write(filepath.Join(dir, "modules/a.md"), "# A")
	return id
}

// building returns a project whose design is committed, so that it has a candidate.
func (b *bench) building() string {
	b.Helper()
	id := b.reviewing()
	if err := b.approve(b.Context(), id); err != nil {
		b.Fatal(err)
	}
	b.advance(id, project.DesignPublished{Commit: "b"})
	b.calls = nil
	return id
}

func (b *bench) equalCalls(want ...string) {
	b.Helper()
	if !slices.Equal(b.calls, want) {
		b.Errorf("engine calls: %v, want %v", b.calls, want)
	}
}

func localRepo(t *testing.T, commit bool) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "trunk")
	if commit {
		run("-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x")
		run("branch", "other")
	}
	return dir
}

func TestCreate(t *testing.T) {
	path := localRepo(t, true)
	for name, c := range map[string]struct {
		change           func(*NewProject)
		delivery         project.DeliveryKind
		url, base        string
		checkErr         error // only fatal if a pull request will be opened
		deliverSimulated bool
	}{
		"new":            {func(n *NewProject) { n.RepoURL = "ignored" }, project.DeliveryNone, "", "", hosting.ErrNoToken, false},
		"GitHub":         {func(n *NewProject) { n.RepoURL = " https://github.com/o/r " }, project.DeliveryLocalBranch, "https://github.com/o/r", "main", hosting.ErrNoToken, false},
		"GitHub, branch": {func(n *NewProject) { n.RepoURL, n.BaseBranch, n.PullRequest = "https://github.com/o/r", " dev ", true }, project.DeliveryPullRequest, "https://github.com/o/r", "dev", nil, false},
		"simulated": {func(n *NewProject) { n.RepoURL, n.Agents.Reviewer = "https://github.com/o/r", simulated.Name },
			project.DeliveryDryRun, "https://github.com/o/r", "main", hosting.ErrNoToken, false},
		"simulated delivery": {func(n *NewProject) {
			n.RepoURL, n.Agents.Reviewer, n.PullRequest = "https://github.com/o/r", simulated.Name, true
		},
			project.DeliveryPullRequest, "https://github.com/o/r", "main", nil, true},
		"other URL, simulated": {func(n *NewProject) { n.RepoURL, n.Agents.Reviewer = "https://example.com/o/r", simulated.Name },
			project.DeliveryLocalBranch, "https://example.com/o/r", "main", hosting.ErrNoToken, false},
		"other URL":   {func(n *NewProject) { n.RepoURL = "https://example.com/o/r" }, project.DeliveryLocalBranch, "https://example.com/o/r", "main", hosting.ErrNoToken, false},
		"path":        {func(n *NewProject) { n.RepoURL = path }, project.DeliveryLocalBranch, path, "trunk", hosting.ErrNoToken, false},
		"path, other": {func(n *NewProject) { n.RepoURL, n.BaseBranch = path, "other" }, project.DeliveryLocalBranch, path, "other", hosting.ErrNoToken, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.hosting.checkErr, b.AllowTestDelivery = c.checkErr, c.deliverSimulated
			n := valid()
			if c.url != "" {
				n.Source = project.SourceGit
			}
			c.change(&n)
			id, err := b.Create(t.Context(), n)
			if err != nil {
				t.Fatal(err)
			}
			p := b.get(id)
			if p.Delivery != c.delivery || p.RepoURL != c.url || p.BaseBranch != c.base || p.Notes != "mine" {
				t.Errorf("got %+v", p.Project)
			}
			b.equalCalls("wake active")
			if events, err := b.Events(t.Context(), id, 0, 10); err != nil || len(events) != 1 || events[0].Actor != actor {
				t.Errorf("events %+v, %v", events, err)
			}
		})
	}
}

func TestGitHubLocalDelivery(t *testing.T) {
	b := newBench(t)
	b.hosting.checkErr = hosting.ErrReadOnly
	b.probe = gitops.Probe
	// Exercise Git's own configuration without contacting GitHub.
	dir := localRepo(t, true)
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, fmt.Appendf(nil, "[url %q]\n insteadOf = https://github.com/o/r\n insteadOf = git@github.com:o/r.git\n", dir), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	for _, url := range []string{"https://github.com/o/r", "git@github.com:o/r.git"} {
		n := valid()
		n.Source, n.RepoURL = project.SourceGit, url
		kind, repo := b.Preview(n)
		if kind != project.DeliveryLocalBranch || repo != "o/r" {
			t.Fatalf("preview %q %q", kind, repo)
		}
		n.ExpectedDelivery = kind
		id, err := b.Create(t.Context(), n)
		if err != nil {
			t.Fatal(err)
		}
		p := b.get(id)
		if p.Delivery != kind || p.BaseBranch != "trunk" || p.RepoURL != url {
			t.Fatalf("saved project %+v", p.Project)
		}
		n.PullRequest = true
		if _, err := b.Create(t.Context(), n); !errors.Is(err, project.ErrConflict) {
			t.Fatalf("stale local preview: %v", err)
		}
	}
}

func TestCreateProblems(t *testing.T) {
	path, empty := localRepo(t, true), localRepo(t, false)
	git := func(url, base string) func(*NewProject) {
		return func(n *NewProject) {
			n.Source, n.RepoURL, n.BaseBranch, n.PullRequest = project.SourceGit, url, base, true
		}
	}
	const github = "https://github.com/o/r"
	for name, c := range map[string]struct {
		change   func(*NewProject)
		probeErr error
		pushErr  error
		branches []string
		want     map[string]string
	}{
		"nothing given": {change: func(n *NewProject) { *n = NewProject{} }, want: map[string]string{
			"name": "required", "work.mission": "required", "source.kind": "must be", "agents.planner": "required", "agents.implementer": "required", "agents.reviewer": "required",
		}},
		"everything wrong": {change: func(n *NewProject) {
			git("https://github.com/o/r", "gone")(n)
			n.Name, n.Agents = " ", project.Agents{Planner: "nobody", Implementer: "broken", Reviewer: "real"}
		}, pushErr: hosting.ErrReadOnly, want: map[string]string{
			"name": "required", "agents.planner": `no agent named "nobody"`, "agents.implementer": "broken is not available",
			"source.base_branch": `no branch named "gone"`, "source.url": "no write access",
		}},
		"no URL":               {change: git("", ""), want: map[string]string{"source.url": "required"}},
		"bad URL":              {change: git("ftp://x", ""), want: map[string]string{"source.url": "only https, ssh and local paths are supported"}},
		"missing path":         {change: git(path+"/gone", ""), want: map[string]string{"source.url": "does not exist"}},
		"empty repo":           {change: git(empty, ""), want: map[string]string{"source.url": "no commits"}},
		"missing base":         {change: git(path, "gone"), want: map[string]string{"source.base_branch": `no branch named "gone"`}},
		"base is the folder":   {change: git(path, "ProjectBuilder"), branches: []string{"ProjectBuilder"}, want: map[string]string{"source.base_branch": "new branches start with"}},
		"branch is the folder": {change: git(github, "main"), branches: []string{"main", "projectbuilder"}, want: map[string]string{"source.url": "can't be pushed"}},
		"home folder":          {change: git("~/code/x", ""), want: map[string]string{"source.url": "which starts with /"}},
		"user in the URL":      {change: git("https://me@bitbucket.org/t/r.git", ""), probeErr: fmt.Errorf("%w: the URL must not contain credentials", gitops.ErrInvalidSource), want: map[string]string{"source.url": "must not contain credentials"}},
		"private repo":         {change: git(github, ""), probeErr: gitops.ErrAccess, want: map[string]string{"source.url": "without a sign-in prompt"}},
		"network":              {change: git(github, ""), probeErr: errors.New("no route to host"), want: map[string]string{"source.url": "can't be reached: no route to host"}},
		"slow":                 {change: git(github, ""), probeErr: fmt.Errorf("x: %w", context.DeadlineExceeded), want: map[string]string{"source.url": "in time"}},
		"no token":             {change: git(github, ""), pushErr: hosting.ErrNoToken, want: map[string]string{"source.url": "GITHUB_TOKEN is not set"}},
		"bad token":            {change: git(github, ""), pushErr: hosting.ErrBadToken, want: map[string]string{"source.url": "rejected"}},
		"read-only":            {change: git(github, ""), pushErr: hosting.ErrReadOnly, want: map[string]string{"source.url": "no write access"}},
		"unknown agent":        {change: func(n *NewProject) { n.Agents.Reviewer = "Real" }, want: map[string]string{"agents.reviewer": `no agent named "Real"`}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.hosting.checkErr = c.pushErr
			if c.probeErr != nil || c.branches != nil {
				b.probe = func(context.Context, gitops.Source) (gitops.RemoteInfo, error) {
					return gitops.RemoteInfo{Branches: c.branches}, c.probeErr
				}
			}
			n := valid()
			c.change(&n)
			_, err := b.Create(t.Context(), n)
			invalid, ok := errors.AsType[*project.InvalidError](err)
			if !ok {
				t.Fatalf("got %v", err)
			}
			if len(invalid.Fields) != len(c.want) {
				t.Errorf("got problems %v", invalid.Fields)
			}
			for field, message := range c.want {
				if !strings.Contains(invalid.Fields[field], message) {
					t.Errorf("%s: %q does not contain %q", field, invalid.Fields[field], message)
				}
			}
			if all, err := b.Projects(t.Context()); err != nil || len(all) > 0 || len(b.calls) > 0 {
				t.Errorf("created %v, %v, %v", all, b.calls, err)
			}
		})
	}
}

func TestUnusableDefaultBranch(t *testing.T) {
	for name, want := range map[string]string{"": "is required", "hidden": `no branch named "hidden"`} {
		b := newBench(t)
		b.probe = func(context.Context, gitops.Source) (gitops.RemoteInfo, error) {
			return gitops.RemoteInfo{DefaultBranch: name, Branches: []string{"a"}}, nil
		}
		n := valid()
		n.Source, n.RepoURL = project.SourceGit, "https://example.com/r"
		if _, err := b.Create(t.Context(), n); err == nil || !strings.Contains(err.Error(), "source.base_branch") || !strings.Contains(err.Error(), want) {
			t.Errorf("default %q: got %v", name, err)
		}
	}
}

func TestCommands(t *testing.T) {
	ctx := t.Context()
	answers := func(b *bench, id string) map[string]string {
		p, err := b.Project(ctx, id)
		if err != nil {
			return nil // for an unknown project
		}
		return map[string]string{p.Rounds[0].Questions[0].ID: "Me"}
	}
	for name, c := range map[string]struct {
		state   func(*bench) string
		command func(*bench, string) error
		invalid func(*bench, string) error
		event   project.EventType
		calls   []string
		want    project.RunState
	}{
		"answers": {(*bench).asking, func(b *bench, id string) error {
			return b.Do(ctx, id, project.SubmitAnswers{Round: 1, Answers: answers(b, id)})
		},
			func(b *bench, id string) error {
				return b.Do(ctx, id, project.SubmitAnswers{Round: 1, Answers: map[string]string{"unknown": "x"}})
			},
			project.EventAnswered, []string{"wake active"}, project.StateActive},
		"approve": {(*bench).reviewing, func(b *bench, id string) error { return b.approve(ctx, id) }, nil,
			project.EventApproved, []string{"wake active"}, project.StateActive},
		"feedback": {(*bench).reviewing, func(b *bench, id string) error {
			return b.Do(ctx, id, project.RequestChanges{Revision: 1, Comments: []project.NewComment{{Document: "modules/a.md", Body: "x"}, {Body: "y"}}})
		}, func(b *bench, id string) error {
			return b.Do(ctx, id, project.RequestChanges{Revision: 1, Comments: []project.NewComment{{Document: "gone.md", Body: "x"}}})
		}, project.EventChangesRequested, []string{"wake active"}, project.StateActive},
		"pause": {(*bench).create, func(b *bench, id string) error { return b.Do(ctx, id, project.Pause{}) }, nil,
			project.EventPaused, []string{"interrupt paused", "wake paused"}, project.StatePaused},
		"resume": {func(b *bench) string {
			id := b.create()
			if err := b.Do(ctx, id, project.Pause{}); err != nil {
				b.Fatal(err)
			}
			b.calls = nil
			return id
		}, func(b *bench, id string) error { return b.Do(ctx, id, project.Resume{}) }, nil, project.EventResumed, []string{"wake active"}, project.StateActive},
		"retry": {func(b *bench) string {
			id := b.create()
			b.advance(id, project.Failed{Kind: project.FailureFatal, Message: "x"})
			return id
		}, func(b *bench, id string) error { return b.Do(ctx, id, project.Retry{Guidance: "try this"}) }, nil, project.EventRetried, []string{"wake active"}, project.StateActive},
		"cancel": {(*bench).create, func(b *bench, id string) error { return b.Do(ctx, id, project.Cancel{}) }, nil,
			project.EventCancelled, []string{"interrupt finished", "wake finished"}, project.StateFinished},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			id := c.state(b)
			if c.invalid != nil {
				if _, ok := errors.AsType[*project.InvalidError](c.invalid(b, id)); !ok {
					t.Error("invalid input was accepted")
				}
			}
			b.equalCalls()
			if err := c.command(b, id); err != nil {
				t.Fatal(err)
			}
			if got := b.get(id).State; got != c.want {
				t.Errorf("the project is %s", got)
			}
			b.equalCalls(c.calls...)
			events, err := b.Events(ctx, id, 0, 1)
			if err != nil || events[0].Type != c.event || events[0].Actor != actor {
				t.Errorf("events %+v, %v", events, err)
			}
			// The same command no longer applies.
			b.calls = nil
			if err := c.command(b, id); !errors.Is(err, project.ErrConflict) {
				t.Errorf("repeated: %v", err)
			}
			b.equalCalls()
			if err := c.command(b, id+"x"); !errors.Is(err, ErrNotFound) {
				t.Errorf("unknown project: %v", err)
			}
		})
	}
	b := newBench(t)
	id := b.reviewing()
	if err := b.Do(t.Context(), id, project.Approve{Revision: 2, Hashes: nil}); !errors.Is(err, project.ErrConflict) {
		t.Errorf("another revision: %v", err)
	}
	if err := b.Do(t.Context(), id, project.Approve{Revision: 1, Hashes: b.get(id).Revisions[0].Hashes}); err != nil {
		t.Fatal(err)
	}
	if r := b.get(id).Revisions[0]; r.DecidedBy != "local" {
		t.Errorf("decided by %q", r.DecidedBy)
	}
}

// racingStore lets the engine change the project just before a commit.
type racingStore struct {
	store.Store
	before func()
}

func (r *racingStore) Commit(ctx context.Context, id string, c project.Change) error {
	if f := r.before; f != nil {
		r.before = nil
		f()
	}
	return r.Store.Commit(ctx, id, c)
}

func TestCommandRaces(t *testing.T) {
	b := newBench(t)
	id := b.create()
	inner := b.Store
	race := func(r project.Result) {
		b.Store = &racingStore{Store: inner, before: func() { b.advance(id, r) }}
	}
	race(project.RepoPrepared{BaseSHA: "a"})
	if err := b.Do(t.Context(), id, project.Pause{}); err != nil {
		t.Fatal(err)
	}
	if p := b.get(id); p.State != project.StatePaused || p.Phase != project.PhaseCompleted {
		t.Errorf("the project is %s in %s", p.State, p.Phase)
	}
	if err := b.Do(t.Context(), id, project.Resume{}); err != nil {
		t.Fatal(err)
	}
	b.Store = inner
	b.advance(id, project.WorkResult{Action: project.MeasureBaseline})
	b.calls = nil
	race(project.QuestionsAsked{Questions: []project.Question{{Text: "Q"}}})
	if err := b.Do(t.Context(), id, project.Pause{}); !errors.Is(err, project.ErrConflict) {
		t.Errorf("got %v", err)
	}
	b.equalCalls()
}

// A resume must not overtake the interrupt of the pause before it.
func TestCommandsReachTheEngineInOrder(t *testing.T) {
	b := newBench(t)
	id := b.create()
	resumed := make(chan error, 1)
	interrupt := b.Interrupt
	b.Interrupt = func(id string) {
		go func() { resumed <- b.Do(t.Context(), id, project.Resume{}) }()
		select {
		case err := <-resumed:
			t.Errorf("resumed before the interrupt: %v", err)
			resumed <- err
		case <-time.After(50 * time.Millisecond):
		}
		interrupt(id)
	}
	if err := b.Do(t.Context(), id, project.Pause{}); err != nil {
		t.Fatal(err)
	}
	if err := <-resumed; err != nil {
		t.Fatal(err)
	}
	b.equalCalls("interrupt paused", "wake paused", "wake active")
}

// readingStore lets the engine change the project while a query reads it.
type readingStore struct {
	store.Store
	during func()
}

func (r *readingStore) Records(ctx context.Context, id string) (project.Records, error) {
	records, err := r.Store.Records(ctx, id)
	if f := r.during; f != nil {
		r.during = nil
		f()
	}
	return records, err
}

func TestQueriesDoNotMixStates(t *testing.T) {
	b := newBench(t)
	id := b.create()
	b.prepare(id)
	b.Store = &readingStore{Store: b.Store, during: func() {
		b.advance(id, project.QuestionsAsked{Questions: []project.Question{{Text: "Q"}}})
	}}
	before := b.get(id)
	if before.State != project.StateActive || len(before.Rounds) != 0 || before.Usage.Total.Turns != 0 || slices.Contains(before.AllowedActions, project.ActionAnswers) {
		t.Fatalf("mixed project state before the commit: %+v", before)
	}
	p := b.get(id)
	if p.State != project.StateWaiting || len(p.Rounds) != 1 || p.Usage.Total.Turns != 1 || !slices.Contains(p.AllowedActions, project.ActionAnswers) {
		t.Errorf("the project is %s with %d rounds, %+v and %v", p.State, len(p.Rounds), p.Usage.Total, p.AllowedActions)
	}
}

func TestUpdateDetails(t *testing.T) {
	b := newBench(t)
	id := b.create()
	version := b.get(id).Version
	for _, c := range []struct {
		edit        Edit
		name, notes string
		event       string // if anything changes
	}{
		{Edit{Name: new(" New name ")}, "New name", "mine", "Renamed from “Todo app” to “New name”"},
		{Edit{Notes: new("")}, "New name", "", "Notes edited"},
		{Edit{Name: new("A"), Notes: new("B")}, "A", "B", "Renamed from “New name” to “A”. Notes edited"},
		{Edit{}, "A", "B", ""},
		{Edit{Name: new("A "), Notes: new("B")}, "A", "B", ""},
	} {
		before, err := b.LastEventID(t.Context())
		if err := cmp.Or(err, b.UpdateDetails(t.Context(), id, c.edit)); err != nil {
			t.Fatal(err)
		}
		var got string
		events, err := b.EventsAfter(t.Context(), before, 10)
		for _, e := range events {
			got += e.Message
			if e.Type != project.EventDetailsChanged || e.Actor != actor {
				t.Errorf("got %+v", e)
			}
		}
		if err != nil || got != c.event {
			t.Errorf("recorded %q, %v; want %q", got, err, c.event)
		}
		if p := b.get(id); p.Name != c.name || p.Notes != c.notes || p.Version != version {
			t.Errorf("got %q, %q", p.Name, p.Notes)
		}
	}
	if _, ok := errors.AsType[*project.InvalidError](b.UpdateDetails(t.Context(), id, Edit{Name: new(" ")})); !ok {
		t.Error("an empty name was accepted")
	}
	if err := b.UpdateDetails(t.Context(), "x", Edit{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	b.equalCalls()
}

func TestQueries(t *testing.T) {
	ctx := t.Context()
	b := newBench(t)
	id := b.reviewing()
	if text, err := b.Design(ctx, id, 1, "overview.md"); err != nil || string(text.Text) != "# Overview" {
		t.Errorf("design: %q, %v", text, err)
	}
	if err := b.Do(ctx, id, project.Approve{Revision: 1, Hashes: b.get(id).Revisions[0].Hashes}); err != nil {
		t.Fatal(err)
	}
	b.advance(id, project.DesignPublished{Commit: "d"})
	b.advance(id, project.TasksWritten{Tasks: []project.Document{{Path: "001.md", Title: "One"}, {Path: "002.md", Title: "Two"}}})
	b.write(b.Workspace.TaskFile(b.get(id).Project, 1, "001.md"), "# One")
	b.advance(id, project.TaskStarted{})
	b.advance(id, project.Implemented{Summary: "I", CheckpointSHA: "c"})
	b.advance(id, project.Reviewed{Summary: "R", Findings: []project.Finding{{Title: "F", Body: "B"}}})

	p := b.get(id)
	if len(p.Rounds) != 0 || len(p.Revisions) != 1 || len(p.Tasks) != 2 || p.CurrentRun != nil || !slices.Equal(p.AllowedActions, []project.ActionName{project.ActionPause}) {
		t.Errorf("got %+v", p)
	}
	if p.Usage.Total.Turns != 4 || p.Usage.Total.CostUSD != 2 || p.Tasks[0].Usage.Turns != 2 || len(p.Tasks[0].Defects) != 1 || p.Tasks[0].OpenCleanups != 0 || p.Tasks[1].Usage.Turns != 0 {
		t.Errorf("usage %+v, tasks %+v", p.Usage, p.Tasks)
	}
	if !strings.HasSuffix(p.Folder, "projects/"+p.DirName) {
		t.Errorf("folder %s", p.Folder)
	}

	task, err := b.Service.Task(ctx, id, 1)
	if err != nil || task.Document != "# One" || len(task.Iterations) != 1 || len(task.Iterations[0].Findings) != 1 || len(task.Defects) != 1 || task.Usage.Turns != 2 {
		t.Errorf("task %+v, %v", task, err)
	}
	if err := os.Remove(b.Workspace.TaskFile(p.Project, 1, "001.md")); err != nil {
		t.Fatal(err)
	}
	if defects := b.get(id).Tasks[0].Defects; len(defects) != 1 || defects[0].Title != "F" {
		t.Fatalf("missing document hid defects: %+v", defects)
	}
	runs, err := b.Runs(ctx, id)
	if err != nil || len(runs) != 4 || runs[0].Kind != project.RunReview || runs[0].TaskNumber != 1 || runs[3].TaskNumber != 0 || runs[3].Kind != project.RunPlan {
		t.Errorf("runs %+v, %v", runs, err)
	}
	if h, err := b.History(ctx, id); err != nil || len(h) != 2 || h[0].Revision == nil || h[1].Iteration == nil {
		t.Errorf("history %+v, %v", h, err)
	}
	events, err := b.Events(ctx, id, 0, 100)
	if err != nil || len(events) < 8 {
		t.Fatalf("events %+v, %v", events, err)
	}
	last, err := b.LastEventID(ctx)
	if err != nil || last != events[0].ID {
		t.Errorf("last event %d, %v", last, err)
	}
	if older, err := b.Events(ctx, id, events[1].ID, 2); err != nil || len(older) != 2 || older[0].ID != events[2].ID {
		t.Errorf("older events %+v, %v", older, err)
	}
	if newer, err := b.EventsAfter(ctx, events[2].ID, 5); err != nil || len(newer) != 2 || newer[1].ID != last {
		t.Errorf("newer events %+v, %v", newer, err)
	}
	if all, err := b.Projects(ctx); err != nil || len(all) != 1 || all[0].TasksTotal != 2 {
		t.Errorf("projects %+v, %v", all, err)
	}

	run := runs[0]
	if err := b.Workspace.Create(p.Project); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Workspace.NewRun(p.Project, run.Run, "the prompt"); err != nil {
		t.Fatal(err)
	}
	if prompt, err := b.Service.Prompt(ctx, run.ID); err != nil || prompt != "the prompt" {
		t.Errorf("prompt %q, %v", prompt, err)
	}

	for name, err := range map[string]error{
		"project":       second(b.Project(ctx, "x")),
		"task":          second(b.Service.Task(ctx, id, 3)),
		"task text":     second(b.Service.Task(ctx, id, 2)),
		"task, project": second(b.Service.Task(ctx, "x", 1)),
		"document":      second(b.Design(ctx, id, 1, "gone.md")),

		"revision": second(b.Design(ctx, id, 2, "overview.md")),
		"design":   second(b.Design(ctx, "x", 1, "overview.md")),
		"history":  second(b.History(ctx, "x")),
		"runs":     second(b.Runs(ctx, "x")),
		"events":   second(b.Events(ctx, "x", 0, 1)),
		"prompt":   second(b.Service.Prompt(ctx, "x")),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("missing %s: %v", name, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestMeta(t *testing.T) {
	b := newBench(t)
	m := b.Meta()
	want := []agent.Status{{Name: "broken"}, {Name: "real", Available: true}, {Name: simulated.Name, Available: true, TestOnly: true}}
	if !slices.Equal(m.Agents, want) || m.Defaults.Planner != "real" || m.HasGitHubToken {
		t.Errorf("got %+v", m)
	}
	b.GitHubToken = "x"
	if !b.Meta().HasGitHubToken {
		t.Error("the token is not reported")
	}
}

func TestCurrentRunAndLog(t *testing.T) {
	ctx := t.Context()
	b := newBench(t)
	id := b.create()
	b.prepare(id)
	s, err := b.Store.Snapshot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	run := project.NewRun(s, project.Next(s), time.Now())
	if err := b.Store.CreateRun(ctx, run, project.Event{ProjectID: id, Type: project.EventRunChanged, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := b.get(id).CurrentRun; got == nil || got.ID != run.ID {
		t.Errorf("current run %+v", got)
	}
	expect := func(offset int64, text string, next int64) {
		t.Helper()
		if got, n, err := b.Log(ctx, run.ID, offset); err != nil || string(got) != text || n != next {
			t.Errorf("from %d: got %q, %d, %v", offset, got, n, err)
		}
	}
	expect(0, "", 0)
	log := filepath.Join(b.get(id).Folder, "runs", run.ID, "log.txt")
	b.write(log, "äb\xe2\x82") // the last character is incomplete
	expect(0, "äb", 3)
	expect(3, "", 3)
	b.write(log, "äb€")
	expect(3, "€", 6)
	expect(100, "", 100)
	b.write(log, strings.Repeat("x", maxLogPart)+"y")
	expect(maxLogPart, "y", maxLogPart+1)
	if got, next, err := b.Log(ctx, run.ID, 0); err != nil || len(got) != maxLogPart || next != maxLogPart {
		t.Errorf("long log: %d, %d, %v", len(got), next, err)
	}
	if _, _, err := b.Log(ctx, run.ID, -1); err == nil {
		t.Error("a negative offset was accepted")
	}
	if _, _, err := b.Log(ctx, "x", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown run: %v", err)
	}
}

func TestApprovalUsesReviewedBytes(t *testing.T) {
	b := newBench(t)
	id := b.reviewing()
	p := b.get(id)
	doc := "overview.md"
	file := filepath.Join(b.Workspace.DesignDir(p.Project, 1), doc)
	b.write(file, "edited")
	if err := b.Do(t.Context(), id, project.Approve{Revision: 1, Hashes: p.Revisions[0].Hashes}); !errors.Is(err, project.ErrConflict) || !strings.Contains(err.Error(), doc) {
		t.Fatalf("stale approval: %v", err)
	}
	b.equalCalls()
	if err := b.approve(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	b.write(file, "changed after approval")
	p = b.get(id)
	r := p.Revisions[0]
	if got, err := b.Design(t.Context(), id, 1, doc); err != nil || string(got.Text) != "edited" {
		t.Fatalf("reader got %q, %v", got, err)
	}
	if err := b.Workspace.PublishDesign(p.Project, r); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(b.Workspace.CandidateDir(p.Project), p.DocsDir(), doc)); err != nil || string(got) != "edited" {
		t.Fatalf("published %q, %v", got, err)
	}
	b.write(filepath.Join(p.Folder, "design", "approved-001", doc), "tampered")
	if err := b.Workspace.PublishDesign(p.Project, r); !errors.Is(err, project.ErrConflict) {
		t.Errorf("published modified copy: %v", err)
	}
}

func TestMissingReviewDocument(t *testing.T) {
	b := newBench(t)
	id := b.reviewing()
	p := b.get(id)
	if err := os.Remove(filepath.Join(b.Workspace.DesignDir(p.Project, 1), "overview.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Design(t.Context(), id, 1, "overview.md"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing document: %v", err)
	}
	if err := b.approve(t.Context(), id); !errors.Is(err, project.ErrConflict) {
		t.Fatalf("missing document approval: %v", err)
	}
}

func TestDeliveryPreview(t *testing.T) {
	b := newBench(t)
	b.probe = func(context.Context, gitops.Source) (gitops.RemoteInfo, error) {
		t.Fatal("unexpected remote probe")
		return gitops.RemoteInfo{}, nil
	}
	n := valid()
	n.Source, n.RepoURL, n.PullRequest = project.SourceGit, " https://github.com/o/r.git ", true
	for _, agents := range []project.Agents{
		{Planner: simulated.Name, Implementer: "real", Reviewer: "real"},
		{Planner: "real", Implementer: simulated.Name, Reviewer: "real"},
		{Planner: "real", Implementer: "real", Reviewer: simulated.Name},
	} {
		n.Agents = agents
		for _, allow := range []bool{false, true} {
			b.AllowTestDelivery = allow
			kind, repo := b.Preview(n)
			want := project.DeliveryDryRun
			if allow {
				want = project.DeliveryPullRequest
			}
			if kind != want || repo != "o/r" {
				t.Fatalf("preview %q %q", kind, repo)
			}
			n.ExpectedDelivery = kind
			b.AllowTestDelivery = !allow
			if _, err := b.Create(t.Context(), n); !errors.Is(err, project.ErrConflict) {
				t.Fatalf("changed delivery: %v", err)
			}
		}
	}
	b.equalCalls()
}

// Only these two store methods are available to live cursor and log reads.
// A workflow or project-list query here would scale with unrelated history.
type liveReads struct {
	store.Store
	db               store.Store
	cursors, folders int
}

func (s *liveReads) LastEventID(ctx context.Context) (int64, error) {
	s.cursors++
	return s.db.LastEventID(ctx)
}

func (s *liveReads) RunFolder(ctx context.Context, id string) (string, error) {
	s.folders++
	return s.db.RunFolder(ctx, id)
}

func TestLiveReadCounts(t *testing.T) {
	b := newBench(t)
	ctx := t.Context()
	for range 4 {
		id := b.reviewing()
		records, err := b.Store.Records(ctx, id)
		runs := records.Runs
		if err != nil || len(runs) == 0 {
			t.Fatalf("runs: %v, %v", runs, err)
		}
		db := &liveReads{db: b.Store}
		b.Store = db
		if n, err := b.LastEventID(ctx); err != nil || n == 0 {
			t.Fatalf("cursor %d: %v", n, err)
		}
		if _, _, err := b.Log(ctx, runs[0].ID, 0); err != nil {
			t.Fatal(err)
		}
		b.Store = db.db
		if db.cursors != 1 || db.folders != 1 {
			t.Fatalf("read counts: %d cursors, %d folders", db.cursors, db.folders)
		}
	}
}

func TestStoppingNotice(t *testing.T) {
	b := newBench(t)
	id := b.building()
	if err := b.Do(t.Context(), id, project.Operate{Version: b.get(id).Version, Operation: project.DiscardBatch}); err != nil {
		t.Fatal(err)
	}
	p := b.get(id)
	if p.Stopping {
		t.Fatal("nothing is running")
	}
	b.Busy = func(string) bool { return true }
	if !b.get(id).Stopping {
		t.Fatal("worker still stopping")
	}
}

// A paused project keeps the work of a suspended turn until its owner discards it.
func TestDiscardWork(t *testing.T) {
	b := newBench(t)
	id := b.building()
	if err := b.Do(t.Context(), id, project.Pause{}); err != nil {
		t.Fatal(err)
	}
	offered := func() bool { return slices.Contains(b.get(id).AllowedActions, project.ActionDiscardWork) }
	if err := b.Do(t.Context(), id, project.DiscardWork{Version: b.get(id).Version}); offered() || !errors.Is(err, project.ErrConflict) {
		t.Errorf("without unfinished work: %v", err)
	}

	snapshot, err := b.Store.Snapshot(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	run := project.NewRun(snapshot, project.Action{Kind: project.DoBreakdown}, time.Now())
	event := project.Event{ProjectID: id, Type: project.EventRunChanged, CreatedAt: time.Now()}
	run.Status, run.StartedAt, run.FinishedAt = project.RunInterrupted, time.Now(), time.Now()
	if err := errors.Join(b.Store.CreateRun(t.Context(), run, event), b.Store.UpdateRun(t.Context(), run, event),
		b.Store.RecordUsage(t.Context(), project.Run{ID: run.ID, RunUsage: project.RunUsage{Duration: new(time.Second), CostSource: project.CostUnknown}, Conversation: project.Conversation{SessionID: "s"}}),
		b.Workspace.Create(snapshot.Project)); err != nil {
		t.Fatal(err)
	}
	if p := b.get(id); !offered() {
		t.Errorf("with unfinished work: actions %v", p.AllowedActions)
	}
	b.Busy = func(string) bool { return true }
	if err := b.Do(t.Context(), id, project.DiscardWork{Version: b.get(id).Version}); offered() || !errors.Is(err, project.ErrConflict) {
		t.Errorf("while the agent is stopping: %v", err)
	}
	b.Busy = nil
	if err := b.Do(t.Context(), id, project.DiscardWork{Version: b.get(id).Version - 1}); !offered() || !errors.Is(err, project.ErrConflict) {
		t.Errorf("confirmed in an outdated page: %v", err)
	}
	if err := b.Do(t.Context(), id, project.DiscardWork{Version: b.get(id).Version}); err != nil {
		t.Fatal(err)
	}
	if p := b.get(id); offered() || p.State != project.StatePaused {
		t.Errorf("after discarding: %s, actions %v", p.State, p.AllowedActions)
	}
}

func TestParallelActivityIsConsistent(t *testing.T) {
	for _, heldFirst := range []bool{true, false} {
		b := newBench(t)
		id := b.create()
		ctx := t.Context()
		now := time.Now()
		for _, held := range []bool{heldFirst, !heldFirst} {
			r := project.Run{ID: project.NewID(), ProjectID: id, Agent: "working", Kind: project.RunReview, Status: project.RunRunning, CreatedAt: now, StartedAt: now}
			if held {
				r.Agent, r.Status, r.NotBefore, r.StartedAt = "held", project.RunQueued, now.Add(time.Hour), time.Time{}
			}
			if err := b.Store.CreateRun(ctx, r, project.Event{ProjectID: id, Type: project.EventRunChanged, CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		list, err := b.Projects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		detail := b.get(id)
		if len(detail.CurrentRuns) != 2 || list[0].CurrentRun.Agent != "working" || list[0].CurrentRun.ID != detail.CurrentRun.ID {
			t.Fatalf("inconsistent activity: %+v, %+v", list[0].CurrentRun, detail.CurrentRun)
		}
	}
}

// Giving up a build that may already be in the repo would leave the project out of step.
func TestNoDiscardIfTheRepoCannotBeRead(t *testing.T) {
	b := newBench(t)
	p := project.Project{ID: "p", DirName: "todo", WorkBranch: "main"}
	repo := b.Workspace.RepoDir(p)
	if err := os.MkdirAll(filepath.Dir(repo), 0o755); err != nil {
		t.Fatal(err)
	}
	base, err := gitops.Init(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	guard := func(sha string) error { return b.guardRepo(t.Context(), p, project.RepoGuard{Before: sha}) }
	if err := guard(strings.Repeat("1", 40)); err != nil {
		t.Errorf("not promoted: %v", err)
	}
	if err := guard(base); !errors.Is(err, project.ErrConflict) || !strings.Contains(err.Error(), "already has") {
		t.Errorf("promoted: %v", err)
	}
	if err := os.Symlink("config", filepath.Join(repo, ".git/link")); err != nil {
		t.Fatal(err)
	}
	if err := guard(strings.Repeat("1", 40)); !errors.Is(err, project.ErrConflict) || !strings.Contains(err.Error(), "can't tell") {
		t.Errorf("unreadable: %v", err)
	}
}
