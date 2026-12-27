// Package storetest checks that a store.Store behaves as documented.
package storetest

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

// Run runs the suite. open returns a new, empty store for each test.
func Run(t *testing.T, open func(t *testing.T) store.Store) {
	for name, f := range map[string]func(*testing.T, store.Store){
		"RoundTrip":            testRoundTrip,
		"ReplacesExisting":     testReplacesExisting,
		"CommitVersion":        testCommitVersion,
		"CommitOtherProject":   testCommitOtherProject,
		"ConcurrentCommits":    testConcurrentCommits,
		"CommitIsAtomic":       testCommitIsAtomic,
		"UpdateDetails":        testUpdateDetails,
		"Usage":                testUsage,
		"UnknownUsage":         testUnknownUsage,
		"Totals":               testTotals,
		"ContinueBuild":        testContinueBuild,
		"Conversations":        testConversations,
		"InterruptOpenRuns":    testInterruptOpenRuns,
		"Recovery":             testRecovery,
		"List":                 testList,
		"ListBuildProgress":    testListBuildProgress,
		"ActiveProjects":       testActiveProjects,
		"Events":               testEvents,
		"EventTypes":           testEventTypes,
		"History":              testHistory,
		"NotFound":             testNotFound,
		"ProjectsAreSeparate":  testProjectsAreSeparate,
		"FolderNamesAreUnique": testFolderNamesAreUnique,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

// base is not in UTC and has nanoseconds, to check that times survive exactly.
var base = time.Date(2026, 12, 3, 23, 30, 0, 123456789, time.FixedZone("x", 9*3600))

func at(minutes int) time.Time { return base.Add(time.Duration(minutes) * time.Minute).UTC() }

// full returns a project in which every field is set.
func full(id string) project.Project {
	return project.Project{
		ID: id, Slug: "s", DirName: "dir-" + id, Details: project.Details{Name: "n", Notes: "no"}, Brief: "b",
		Source: project.SourceGit, RepoURL: "u", BaseBranch: "bb", BaseSHA: "sha", WorkBranch: "w", AcceptedBuild: 1, AcceptedSHA: "good",
		Agents: project.Agents{Planner: "p", Implementer: "i", Reviewer: "r"},
		Phase:  project.PhaseImplementation, State: project.StateActive, Error: "e", Guidance: "g", Attempt: 1, CurrentRevision: 2,
		DesignCommit: "d", Delivery: project.DeliveryPullRequest, PRURL: "pu", PRTitle: "pt", PRBody: "pb",
		Version: 7, CreatedBy: "me", CreatedAt: at(0), UpdatedAt: at(1), FinishedAt: at(2),
	}
}

func event(projectID string, t project.EventType, minute int) project.Event {
	return project.Event{ProjectID: projectID, Type: t, Message: string(t), Actor: "me", CreatedAt: at(minute), Task: 3}
}

func run(id, projectID string) project.Run {
	return project.Run{
		ID: id, ProjectID: projectID, Build: 1, Kind: project.RunPlan, Agent: "a", Status: project.RunQueued, CreatedAt: at(0),
		RunUsage: project.RunUsage{CostSource: project.CostUnknown},
	}
}

func create(t *testing.T, s store.Store, p project.Project) project.Project {
	t.Helper()
	ok(t, s.CreateProject(t.Context(), p, event(p.ID, project.EventCreated, 0)))
	return p
}

// change returns a change that only moves the project to the next version.
func change(p project.Project) project.Change {
	c := project.Change{BaseVersion: p.Version, Project: p}
	c.Project.Version++
	return c
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func get[T any](t *testing.T) func(v T, err error) T {
	return func(v T, err error) T {
		t.Helper()
		ok(t, err)
		return v
	}
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\ngot  %+v\nwant %+v", what, got, want)
	}
}

// complete fails if a field is zero, since a field that is not stored would
// then go unnoticed.
func complete(t *testing.T, v any) {
	t.Helper()
	var walk func(path string, v reflect.Value)
	walk = func(path string, v reflect.Value) {
		if v.IsZero() {
			t.Errorf("the fixture does not set %s", path)
			return
		}
		switch {
		case v.Type() == reflect.TypeFor[time.Time]():
		case v.Kind() == reflect.Pointer:
			walk(path, v.Elem())
		case v.Kind() == reflect.Struct:
			for i := range v.NumField() {
				walk(path+"."+v.Type().Field(i).Name, v.Field(i))
			}
		case v.Kind() == reflect.Slice:
			for i := range v.Len() {
				walk(fmt.Sprintf("%s[%d]", path, i), v.Index(i))
			}
		}
	}
	walk(reflect.TypeOf(v).Name(), reflect.ValueOf(v))
}

func fullTask(id, projectID string, number int) project.Task {
	return project.Task{
		ID: id, ProjectID: projectID, Number: number, Document: project.Document{Path: "p", Title: "t"}, Status: project.TaskReviewing,
		Stage: project.StageCleanup, Iteration: 2, BaseSHA: "b", PreviousCheckpointSHA: "before", CheckpointSHA: "c", CommitSHA: "co", ImplementerSummary: "s", RepairBrief: "fix",
		StartedAt: at(3), FinishedAt: at(4),
	}
}

func fullFinding(id, taskID string, st project.Stage, iteration int) project.Finding {
	return project.Finding{
		ID: id, TaskID: taskID, Stage: st, Iteration: iteration, Kind: project.KindDefect, Title: "t", Body: "b", File: "f", Line: 3,
		ResponseAction: project.ResponseDisputed, ResponseNote: "n",
	}
}

func testRoundTrip(t *testing.T, s store.Store) {
	ctx := t.Context()
	fixture := full("p")
	fixture.ProductReview = &project.ProductReview{Commit: "abc", Verdict: project.VerdictPass, Summary: "Tested", Evidence: []string{"Saved item"}}
	fixture.Improvement = &project.Improvement{
		Stage: project.ImprovementFinished, Batches: []project.Batch{}, Unpublished: []int{1},
		Operation: project.SyncUpstream, SyncTarget: "target",
	}
	p := create(t, s, fixture)
	complete(t, p)
	equal(t, "project", get[project.Snapshot](t)(s.Snapshot(ctx, "p")), project.Snapshot{Project: p})

	round := project.QuestionRound{
		ID: "r", ProjectID: "p", Number: 1, CreatedAt: at(1), AnsweredAt: at(2), AnsweredBy: "me",
		Questions: []project.Question{
			{ID: "q2", Text: "t", Why: "w", Options: []string{"a", `b "c"`}, Answer: "a"},
			{ID: "q1", Text: "t2", Why: "w2", Options: []string{"日本"}, Answer: "b"},
		},
	}
	revision := project.DesignRevision{
		ProjectID: "p", Number: 1, Summary: "s", CreatedAt: at(1), Decision: project.DecisionChangesRequested, DecidedBy: "me", DecidedAt: at(2),
		Hashes: []string{"b", "a"}, Documents: []project.Document{{Path: "b.md", Title: "B"}, {Path: "a.md", Title: "A"}},
		Comments: []project.Comment{
			{ID: "c2", Document: "a.md", Body: "x", ResponseAction: project.ResponseChanged, ResponseNote: "n", ResponseRevision: 2},
			{ID: "c1", Document: "b.md", Body: "y", ResponseAction: project.ResponseNotChanged, ResponseNote: "m", ResponseRevision: 2},
		},
	}
	tasks := []project.Task{fullTask("t2", "p", 1), fullTask("t1", "p", 2)}
	findings := []project.Finding{fullFinding("f2", "t2", project.StageCorrectness, 1), fullFinding("f1", "t2", project.StageCorrectness, 1)}
	complete(t, round)
	complete(t, revision)
	// Number and AfterTask are mutually exclusive. Exercise both row types.
	review := fullTask("review", "p", 0)
	review.AfterTask, review.FinalCorrectnessRound = 2, 3
	fields := review
	fields.Number = tasks[0].Number
	complete(t, fields)
	complete(t, findings[0])

	c := change(p)
	c.Round, c.Revisions, c.Tasks, c.Findings = &round, []project.DesignRevision{revision}, tasks, findings
	c.Tasks = append(c.Tasks, review)
	ok(t, s.Commit(ctx, "p", c))
	equal(t, "snapshot", get[project.Snapshot](t)(s.Snapshot(ctx, "p")), project.Snapshot{
		Project: c.Project, Round: &round, Revision: &revision, Tasks: tasks, BuildReviews: []project.Task{review}, Findings: findings,
	})
	equal(t, "rounds", get[project.Records](t)(s.Records(ctx, "p")).Rounds, []project.QuestionRound{round})
	equal(t, "revisions", get[[]project.DesignRevision](t)(s.Revisions(ctx, "p")), []project.DesignRevision{revision})

	r := project.Run{Session: "session", Batch: 2, Build: 1, OutputRunID: "original",
		ID: "run", ProjectID: "p", TaskID: "t1", Stage: project.StageCleanup, Iteration: 2, Kind: project.RunReview, Agent: "a",
		Status: project.RunSucceeded, NotBefore: at(1), Summary: "s", Error: "e", CreatedAt: at(1), StartedAt: at(2), FinishedAt: at(3),
		RunUsage: project.RunUsage{
			Duration: new(1500 * time.Millisecond), Model: "m", CostUSD: new(0.25), CostSource: project.CostCalculated,
			Tokens: &project.Tokens{Input: 1, CachedInput: 2, CacheWrite: 3, Output: 4},
		},
	}
	r.LimitedUntil = r.NotBefore
	complete(t, r)
	ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
	ok(t, s.RecordUsage(ctx, "run", r.RunUsage, project.Conversation{}))
	r.LimitedUntil = time.Time{} // only returned as NotBefore
	equal(t, "run", get[project.Run](t)(s.Run(ctx, "run")), r)
	equal(t, "run folder", get[string](t)(s.RunFolder(ctx, "run")), p.DirName)
	equal(t, "runs", get[[]project.Run](t)(s.Runs(ctx, "p")), []project.Run{r})
}

func testReplacesExisting(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	task := fullTask("t", "p", 1)
	round := project.QuestionRound{ID: "r", ProjectID: "p", Number: 1, CreatedAt: at(1), Questions: []project.Question{{ID: "q", Text: "?"}}}
	revision := project.DesignRevision{ProjectID: "p", Number: 1, CreatedAt: at(1), Decision: project.DecisionPending, Documents: []project.Document{{Path: "a", Title: "A"}}}
	finding := fullFinding("f", "t", project.StageCleanup, 1)
	finding.ResponseAction, finding.ResponseNote = "", ""
	c := change(p)
	c.Round, c.Revisions, c.Tasks, c.Findings = &round, []project.DesignRevision{revision}, []project.Task{task}, []project.Finding{finding}
	ok(t, s.Commit(ctx, "p", c))

	c = change(c.Project)
	c.Project.Phase, c.Project.State = project.PhaseCancelled, project.StateFinished
	answered := round
	answered.AnsweredAt, answered.AnsweredBy, answered.Questions = at(5), "me", []project.Question{{ID: "q", Text: "?", Answer: "!"}}
	revision.Decision, revision.Comments = project.DecisionChangesRequested, []project.Comment{{ID: "c", Body: "x"}}
	task.Status, task.Iteration = project.TaskDone, 3
	finding.ResponseAction, finding.ResponseNote = project.ResponseFixed, "done"
	c.Round, c.Revisions, c.Tasks, c.Findings = &answered, []project.DesignRevision{revision}, []project.Task{task}, []project.Finding{finding}
	ok(t, s.Commit(ctx, "p", c))
	equal(t, "snapshot", get[project.Snapshot](t)(s.Snapshot(ctx, "p")), project.Snapshot{
		Project: c.Project, Round: &answered, Revision: &revision, Tasks: []project.Task{task}, Findings: []project.Finding{finding},
	})
}

func testCommitVersion(t *testing.T, s store.Store) {
	p := create(t, s, full("p"))
	c := change(p)
	ok(t, s.Commit(t.Context(), "p", c))
	if err := s.Commit(t.Context(), "p", c); !errors.Is(err, store.ErrStale) {
		t.Errorf("repeated commit: %v", err)
	}
	if err := s.Commit(t.Context(), "nope", change(full("nope"))); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	same := change(c.Project)
	same.Project.Version--
	if err := s.Commit(t.Context(), "p", same); err == nil {
		t.Error("a change that keeps the version was accepted")
	}
}

func testCommitOtherProject(t *testing.T, s store.Store) {
	ctx := t.Context()
	a, b := create(t, s, full("a")), create(t, s, full("b"))
	setup := change(b)
	setup.Tasks = []project.Task{fullTask("tb", "b", 1)}
	setup.Round = &project.QuestionRound{ID: "qb", ProjectID: "b", Number: 1, CreatedAt: at(1), Questions: []project.Question{{ID: "q", Text: "?"}}}
	setup.Revisions = []project.DesignRevision{{ProjectID: "b", Number: 1, CreatedAt: at(1), Decision: project.DecisionPending, Comments: []project.Comment{{ID: "c"}}}}
	setup.Findings = []project.Finding{fullFinding("fb", "tb", project.StageCleanup, 1)}
	ok(t, s.Commit(ctx, "b", setup))
	ok(t, s.CreateRun(ctx, run("rb", "b"), event("b", project.EventRunChanged, 1)))
	before, other := get[project.Snapshot](t)(s.Snapshot(ctx, "a")), get[project.Snapshot](t)(s.Snapshot(ctx, "b"))
	foreign, stolen := run("rb", "b"), run("rb", "a")
	for name, edit := range map[string]func(c *project.Change){
		"project": func(c *project.Change) { c.Project.ID = "b" },
		"round": func(c *project.Change) {
			c.Round = &project.QuestionRound{ID: "r", ProjectID: "b", Number: 1, CreatedAt: at(1)}
		},
		"revision": func(c *project.Change) {
			c.Revisions = []project.DesignRevision{{ProjectID: "b", Number: 1, CreatedAt: at(1), Decision: project.DecisionPending}}
		},
		"task": func(c *project.Change) { c.Tasks = []project.Task{fullTask("t", "b", 2)} },
		"finding": func(c *project.Change) {
			c.Findings = []project.Finding{fullFinding("f", "tb", project.StageCleanup, 1)}
		},
		"run":   func(c *project.Change) { c.Run = &foreign },
		"event": func(c *project.Change) { c.Events = []project.Event{event("b", project.EventPaused, 1)} },

		// These claim to belong to a, but their ids are taken by records of b.
		"stolen task": func(c *project.Change) { c.Tasks = []project.Task{fullTask("tb", "a", 1)} },
		"stolen run":  func(c *project.Change) { c.Run = &stolen },
		"stolen round": func(c *project.Change) {
			c.Round = &project.QuestionRound{ID: "qb", ProjectID: "a", Number: 1, CreatedAt: at(1)}
		},
		"stolen question": func(c *project.Change) {
			c.Round = &project.QuestionRound{ID: "qa", ProjectID: "a", Number: 1, CreatedAt: at(1), Questions: []project.Question{{ID: "q"}}}
		},
		"stolen comment": func(c *project.Change) {
			c.Revisions = []project.DesignRevision{{ProjectID: "a", Number: 1, CreatedAt: at(1), Decision: project.DecisionPending, Comments: []project.Comment{{ID: "c"}}}}
		},
		"stolen finding": func(c *project.Change) {
			c.Tasks = []project.Task{fullTask("ta", "a", 1)}
			c.Findings = []project.Finding{fullFinding("fb", "ta", project.StageCleanup, 1)}
		},
	} {
		c := change(a)
		edit(&c)
		if err := s.Commit(ctx, "a", c); err == nil {
			t.Errorf("%s of another project was accepted", name)
		}
	}
	equal(t, "a", get[project.Snapshot](t)(s.Snapshot(ctx, "a")), before)
	equal(t, "b", get[project.Snapshot](t)(s.Snapshot(ctx, "b")), other)
	equal(t, "b's run", get[project.Run](t)(s.Run(ctx, "rb")), run("rb", "b"))

	events := len(get[[]project.Event](t)(s.EventsAfter(ctx, 0, 100)))
	changed := run("rb", "b")
	changed.Status, changed.Summary = project.RunFailed, "changed"
	foreignTask := run("foreign task", "a")
	foreignTask.Kind, foreignTask.TaskID, foreignTask.Stage, foreignTask.Iteration = project.RunReview, "tb", project.StageCleanup, 1
	for name, err := range map[string]error{
		"create project": s.CreateProject(ctx, full("c"), event("b", project.EventCreated, 1)),
		"create run":     s.CreateRun(ctx, run("new", "a"), event("b", project.EventRunChanged, 1)),
		"update run":     s.UpdateRun(ctx, changed, event("a", project.EventRunChanged, 1)),
		"steal run":      s.UpdateRun(ctx, run("rb", "a"), event("a", project.EventRunChanged, 1)),
		"run on a task":  s.CreateRun(ctx, foreignTask, event("a", project.EventRunChanged, 1)),
	} {
		if err == nil {
			t.Errorf("%s: a mix of two projects was accepted", name)
		}
	}
	if n := len(get[[]project.Event](t)(s.EventsAfter(ctx, 0, 100))); n != events {
		t.Errorf("rejected calls left %d events", n-events)
	}
	if _, err := s.Snapshot(ctx, "c"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a rejected call left a project: %v", err)
	}
	for _, id := range []string{"new", foreignTask.ID} {
		if _, err := s.Run(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a rejected call left run %q: %v", id, err)
		}
	}
	equal(t, "b's run after rejected updates", get[project.Run](t)(s.Run(ctx, "rb")), run("rb", "b"))
}

func testConcurrentCommits(t *testing.T, s store.Store) {
	p := create(t, s, full("p"))
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			c := change(p)
			c.Events = []project.Event{event("p", project.EventPaused, i)}
			errs[i] = s.Commit(t.Context(), "p", c)
		})
	}
	wg.Wait()
	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, store.ErrStale) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	events := get[[]project.Event](t)(s.EventsAfter(t.Context(), 0, 100))
	if succeeded != 1 || len(events) != 2 {
		t.Errorf("%d commits succeeded, %d events", succeeded, len(events))
	}
}

func testCommitIsAtomic(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	ok(t, s.CreateRun(ctx, run("run", "p"), event("p", project.EventRunChanged, 1)))
	before := get[project.Snapshot](t)(s.Snapshot(ctx, "p"))

	c := change(p)
	c.Project.Error = "changed"
	c.Round = &project.QuestionRound{ID: "r", ProjectID: "p", Number: 1, CreatedAt: at(1)}
	c.Revisions = []project.DesignRevision{{ProjectID: "p", Number: 1, CreatedAt: at(1), Decision: project.DecisionPending}}
	c.Tasks = []project.Task{fullTask("t", "p", 1)}
	c.Findings = []project.Finding{fullFinding("f", "t", project.StageCleanup, 1)}
	finished := run("run", "p")
	finished.Status, finished.Summary, finished.StartedAt, finished.FinishedAt = project.RunSucceeded, "done", at(1), at(2)
	c.Run = &finished
	// The last record to be written is not valid.
	c.Events = []project.Event{event("p", project.EventPaused, 1), event("p", "no such type", 1)}
	if err := s.Commit(ctx, "p", c); err == nil {
		t.Fatal("the commit should fail")
	}
	equal(t, "snapshot", get[project.Snapshot](t)(s.Snapshot(ctx, "p")), before)
	equal(t, "run", get[project.Run](t)(s.Run(ctx, "run")), run("run", "p"))
	if n := len(get[[]project.Event](t)(s.EventsAfter(ctx, 0, 100))); n != 2 {
		t.Errorf("%d events, want 2", n)
	}
	c.Events = c.Events[:1]
	ok(t, s.Commit(ctx, "p", c))
	equal(t, "finished run", get[project.Run](t)(s.Run(ctx, "run")), finished)
}

func testUpdateDetails(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	c := change(p) // an engine's step that began before the edit
	c.Project.UpdatedAt = time.Now().UTC()
	before := time.Now()
	edit := event("p", project.EventDetailsChanged, 1)
	ok(t, s.UpdateDetails(ctx, "p", project.Details{Name: "new", Notes: ""}, edit))
	last := get[[]project.Event](t)(s.ProjectEvents(ctx, "p", 0, 1))[0]
	edit.ID = last.ID
	equal(t, "event", last, edit)
	edited := get[project.Snapshot](t)(s.Snapshot(ctx, "p")).Project
	if edited.UpdatedAt.Before(before) || edited.UpdatedAt.After(time.Now()) || edited.Version != p.Version {
		t.Errorf("edited at %v, version %d", edited.UpdatedAt, edited.Version)
	}
	ok(t, s.Commit(ctx, "p", c))
	want := c.Project
	want.Details, want.UpdatedAt = project.Details{Name: "new"}, edited.UpdatedAt // the later of the two
	equal(t, "project", get[project.Snapshot](t)(s.Snapshot(ctx, "p")).Project, want)
	if err := s.UpdateDetails(ctx, "nope", project.Details{}, event("nope", project.EventDetailsChanged, 1)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
}

// testUsage checks that usage is kept whatever else happens to the run and the
// project.
func testUsage(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	r := run("run", "p")
	ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
	r.Status, r.StartedAt = project.RunRunning, at(1)
	ok(t, s.UpdateRun(ctx, r, event("p", project.EventRunChanged, 1)))

	c := change(p)
	c.Project.Phase, c.Project.State = project.PhaseCancelled, project.StateFinished
	ok(t, s.Commit(ctx, "p", c))
	u := project.RunUsage{Duration: new(time.Minute), CostUSD: new(0.5), CostSource: project.CostReported}

	// The end of a usage limit is saved with the rest, and otherwise left alone.
	limited := u
	limited.LimitedUntil = at(5)
	for _, u := range []project.RunUsage{limited, u} {
		ok(t, s.RecordUsage(ctx, "run", u, project.Conversation{}))
		if got := get[project.Run](t)(s.Run(ctx, "run")); !got.NotBefore.Equal(at(5)) {
			t.Errorf("held until %v", got.NotBefore)
		}
	}

	// r still has no usage, as in an engine that keeps its own copy.
	r.Status, r.FinishedAt = project.RunInterrupted, at(2)
	ok(t, s.UpdateRun(ctx, r, event("p", project.EventRunChanged, 1)))
	c = change(c.Project)
	c.Run = &r
	ok(t, s.Commit(ctx, "p", c))
	r.RunUsage = u
	equal(t, "run", get[project.Run](t)(s.Run(ctx, "run")), r)
}

func testUnknownUsage(t *testing.T, s store.Store) {
	ctx := t.Context()
	create(t, s, full("p"))
	zero := project.RunUsage{Duration: new(time.Duration(0)), CostUSD: new(0.0), CostSource: project.CostReported, Tokens: &project.Tokens{}}
	for id, u := range map[string]project.RunUsage{"unknown": {}, "zero": zero} {
		r := run(id, "p")
		r.Status, r.StartedAt = project.RunFailed, at(1)
		ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
		ok(t, s.RecordUsage(ctx, id, u, project.Conversation{}))
	}
	equal(t, "zero", get[project.Run](t)(s.Run(ctx, "zero")).RunUsage, zero)
	equal(t, "unknown", get[project.Run](t)(s.Run(ctx, "unknown")).RunUsage, project.RunUsage{CostSource: project.CostUnknown})
	u := get[[]project.Summary](t)(s.ListProjects(ctx))[0].Usage
	equal(t, "totals", u, project.UsageTotals{Turns: 2, UnknownDuration: 1, UnknownCost: 1})
}

func testTotals(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	c := change(p)
	c.Tasks = []project.Task{fullTask("t", "p", 1)}
	ok(t, s.Commit(ctx, "p", c))
	add := func(id string, kind project.RunKind, st project.Stage, agent string, status project.RunStatus, cost *float64, source project.CostSource) {
		r := run(id, "p")
		r.Kind, r.Stage, r.Agent, r.Status, r.StartedAt = kind, st, agent, status, at(1)
		if st != "" {
			r.TaskID, r.Iteration = "t", 1
		}
		ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
		ok(t, s.RecordUsage(ctx, id, project.RunUsage{Duration: new(time.Second), CostUSD: cost, CostSource: source}, project.Conversation{}))
	}
	add("1", project.RunPlan, "", "a", project.RunSucceeded, new(0.5), project.CostReported)
	add("2", project.RunImplement, project.StageCorrectness, "a", project.RunFailed, new(0.25), project.CostSimulated)
	add("3", project.RunReview, project.StageCorrectness, "b", project.RunLimited, nil, project.CostUnknown)
	add("4", project.RunReview, project.StageCleanup, "b", project.RunInterrupted, new(1.0), project.CostCalculated)
	// Open turns and queued attempts interrupted before launch must not count.
	add("5", project.RunPlan, "", "b", project.RunRunning, new(99.0), project.CostReported)
	neverStarted := run("6", "p")
	neverStarted.Status = project.RunInterrupted
	ok(t, s.CreateRun(ctx, neverStarted, event("p", project.EventRunChanged, 1)))

	want := project.UsageTotals{Turns: 4, Duration: 4 * time.Second, CostUSD: 1.75, UnknownCost: 1, Simulated: true, Estimated: true}
	equal(t, "list", get[[]project.Summary](t)(s.ListProjects(ctx))[0].Usage, want)
	one := func(cost float64) project.UsageTotals {
		return project.UsageTotals{Turns: 1, Duration: time.Second, CostUSD: cost}
	}
	simulated, limited, estimated := one(0.25), one(0), one(1)
	simulated.Simulated, limited.UnknownCost, estimated.Estimated = true, 1, true
	equal(t, "report", project.NewUsageReport(get[[]project.Run](t)(s.Runs(ctx, "p"))), project.UsageReport{
		Total: want,
		ByRole: map[project.Role]project.UsageTotals{
			project.RolePlanner: one(0.5), project.RoleImplementer: simulated, project.RoleReviewer: limited, project.RoleCleanupReviewer: estimated,
		},
		ByAgent: map[string]project.UsageTotals{
			"a": {Turns: 2, Duration: 2 * time.Second, CostUSD: 0.75, Simulated: true},
			"b": {Turns: 2, Duration: 2 * time.Second, CostUSD: 1, UnknownCost: 1, Estimated: true},
		},
		ByTask: map[string]project.UsageTotals{"t": {Turns: 3, Duration: 3 * time.Second, CostUSD: 1.25, UnknownCost: 1, Simulated: true, Estimated: true}},
	})
	// Fractional costs expose any rounding differences between list and detail.
	for i := range 10 {
		add(fmt.Sprintf("fraction%d", i), project.RunPlan, "", "a", project.RunSucceeded, new(0.1), project.CostReported)
	}
	report := project.NewUsageReport(get[[]project.Run](t)(s.Runs(ctx, "p")))
	equal(t, "fractional totals", get[[]project.Summary](t)(s.ListProjects(ctx))[0].Usage, report.Total)
}

func testContinueBuild(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	r := run("plan", p.ID)
	ok(t, s.CreateRun(ctx, r, event(p.ID, project.EventRunChanged, 1)))
	planner := project.Conversation{ConversationKey: r.Conversation(), Agent: r.Agent, SessionID: "old", ResumeState: "totals"}
	returned := project.RunUsage{Duration: new(time.Second)}
	ok(t, s.RecordUsage(ctx, r.ID, returned, planner))

	b := project.Build{Number: 1, Brief: p.Brief, StartSHA: p.BaseSHA, EndSHA: "done",
		LastRound: 3, Revision: p.CurrentRevision, LastTask: 4, PRURL: p.PRURL, PRTitle: p.PRTitle, PRBody: p.PRBody, FinishedAt: p.FinishedAt}
	c := change(p)
	c.Archive = &b
	c.Project.Brief, c.Project.BaseSHA = "next", b.EndSHA
	c.Project.PRURL, c.Project.PRTitle, c.Project.PRBody = "", "", ""
	c.Project.FinishedAt = time.Time{}
	c.Events = []project.Event{event(p.ID, "invalid", 3)}
	if err := s.Commit(ctx, p.ID, c); err == nil {
		t.Fatal("accepted invalid event")
	}
	equal(t, "rolled back build", get[project.Snapshot](t)(s.Snapshot(ctx, p.ID)), project.Snapshot{Project: p})
	equal(t, "rolled back planner", get[project.Conversation](t)(s.Conversation(ctx, r.Conversation())), planner)

	c.Events[0] = event(p.ID, project.EventContinued, 3)
	ok(t, s.Commit(ctx, p.ID, c))
	equal(t, "continued", get[project.Snapshot](t)(s.Snapshot(ctx, p.ID)), project.Snapshot{Project: c.Project, PreviousBuilds: []project.Build{b}})
	next := r.Conversation()
	next.Build++
	// A cancelled turn may still report its cost after the next brief has started.
	ok(t, s.RecordUsage(ctx, r.ID, returned, planner))
	if _, err := s.Conversation(ctx, next); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("planner session carried over: %v", err)
	}
}

func testConversations(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	create(t, s, full("other"))
	c := change(p)
	c.Tasks = []project.Task{fullTask("t", "p", 1)}
	ok(t, s.Commit(ctx, "p", c))
	ok(t, s.CreateRun(ctx, run("plan", "p"), event("p", project.EventRunChanged, 1)))
	for _, agent := range []string{"a", "b"} {
		r := run(agent, "p")
		r.Kind, r.TaskID, r.Stage, r.Iteration, r.Agent = project.RunReview, "t", project.StageCorrectness, 1, agent
		ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
	}
	key := project.ConversationKey{ProjectID: "p", Build: 1, Role: project.RoleReviewer, TaskID: "t"}
	if _, err := s.Conversation(ctx, key); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no conversation yet: %v", err)
	}
	planner := project.Conversation{ConversationKey: project.ConversationKey{ProjectID: "p", Build: 1, Role: project.RolePlanner}, Agent: "a", SessionID: "s0"}
	first := project.Conversation{ConversationKey: key, Agent: "a", SessionID: "s1", ResumeState: "r1"}
	second := project.Conversation{ConversationKey: key, Agent: "b", SessionID: "s2", ResumeState: "r2"}
	lost := project.Conversation{ConversationKey: key, Agent: "b"} // the agent returned no session id
	for _, v := range []struct {
		run string
		c   project.Conversation
	}{{"plan", planner}, {"a", first}, {"b", second}, {"b", lost}} {
		ok(t, s.RecordUsage(ctx, v.run, project.RunUsage{Duration: new(time.Second)}, v.c))
	}
	// Turns that never returned, or that must stay separate, are not continued.
	for _, id := range []string{"killed", "independent"} {
		r := run(id, "p")
		r.Kind, r.TaskID, r.Stage, r.Iteration, r.Status = project.RunReview, "t", project.StageCorrectness, 1, project.RunRunning
		ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
		v := project.Conversation{ConversationKey: r.Conversation(), Agent: r.Agent, SessionID: id, Independent: id == "independent"}
		ok(t, s.RecordSession(ctx, id, v))
		if v.Independent {
			ok(t, s.RecordUsage(ctx, id, project.RunUsage{Duration: new(time.Second)}, v))
		}
	}
	foreign := planner
	foreign.ProjectID, foreign.SessionID = "other", "x"
	if err := s.RecordUsage(ctx, "plan", project.RunUsage{Model: "kept?"}, foreign); err == nil {
		t.Error("a run wrote another project's conversation")
	}
	if m := get[project.Run](t)(s.Run(ctx, "plan")).Model; m != "" {
		t.Errorf("the rejected call saved model %q", m)
	}
	second.SessionID, second.ResumeState = "", "" // the agent rejected it in the end
	equal(t, "conversation", get[project.Conversation](t)(s.Conversation(ctx, key)), second)
	if get[project.Conversation](t)(s.RunConversation(ctx, "b")).Paused {
		t.Error("paused without a pause")
	}
	equal(t, "planner", get[project.Conversation](t)(s.Conversation(ctx, planner.ConversationKey)), planner)
	other := key
	other.Role = project.RoleCleanupReviewer
	if _, err := s.Conversation(ctx, other); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another role: %v", err)
	}
}

func testInterruptOpenRuns(t *testing.T, s store.Store) {
	ctx := t.Context()
	create(t, s, full("p"))
	statuses := []project.RunStatus{
		project.RunQueued, project.RunRunning, project.RunSucceeded, project.RunFailed, project.RunLimited, project.RunInterrupted,
	}
	for _, st := range statuses {
		r := run(string(st), "p")
		r.Status = st
		ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, 1)))
	}
	ok(t, s.InterruptOpenRuns(ctx))
	for _, st := range statuses {
		want := st
		if st == project.RunQueued || st == project.RunRunning {
			want = project.RunInterrupted
		}
		if got := get[project.Run](t)(s.Run(ctx, string(st))).Status; got != want {
			t.Errorf("%s became %s", st, got)
		}
	}
	// One event for each of the two, after those of their creation.
	events := get[[]project.Event](t)(s.ProjectEvents(ctx, "p", 0, 100))
	if len(events) != 1+len(statuses)+2 {
		t.Fatalf("%d events", len(events))
	}
	for _, e := range events[:2] {
		if e.Type != project.EventRunChanged || e.Actor != project.ActorSystem {
			t.Errorf("event %+v", e)
		}
	}
	ok(t, s.InterruptOpenRuns(ctx))
	equal(t, "nothing left", len(get[[]project.Event](t)(s.ProjectEvents(ctx, "p", 0, 100))), len(events))
}

func testRecovery(t *testing.T, s store.Store) {
	ctx := t.Context()
	active := create(t, s, full("active"))
	done := full("done")
	done.Phase, done.State = project.PhaseCompleted, project.StateFinished
	create(t, s, done)
	for i, v := range []struct {
		id, agent string
		until     time.Time
	}{{"done", "a", at(8)}, {"active", "a", at(4)}, {"active", "b", at(5)}, {"active", "c", time.Time{}}} {
		r := run(fmt.Sprint(i), v.id)
		r.Agent, r.NotBefore = v.agent, v.until
		if v.id == "done" {
			r.Status = project.RunLimited
		}
		ok(t, s.CreateRun(ctx, r, event(v.id, project.EventRunChanged, 1)))
	}
	ok(t, s.InterruptOpenRuns(ctx))
	projects, holds, err := s.Recovery(ctx)
	ok(t, err)
	equal(t, "reset candidates", projects, []project.Project{active})
	equal(t, "holds", holds, map[string]time.Time{"a": at(8), "b": at(5)})
}

func testList(t *testing.T, s store.Store) {
	ctx := t.Context()
	old, recent := full("old"), full("recent")
	recent.UpdatedAt = at(1).Add(time.Nanosecond)
	create(t, s, recent)
	create(t, s, old)

	c := change(old)
	c.Tasks = []project.Task{fullTask("1", "old", 1), fullTask("2", "old", 2), fullTask("3", "old", 3)}
	c.Tasks[0].Status, c.Tasks[1].Status = project.TaskDone, project.TaskDone
	review := fullTask("review", "old", 0)
	review.AfterTask, review.Status = 2, project.TaskDoneWithIssues
	c.Tasks = append(c.Tasks, review)
	ok(t, s.Commit(ctx, "old", c))
	for i, cost := range []*float64{new(1.0), nil} {
		r := run(fmt.Sprint("run", i), "old")
		r.Status, r.StartedAt = project.RunInterrupted, at(1)
		ok(t, s.CreateRun(ctx, r, event("old", project.EventRunChanged, 1)))
		ok(t, s.RecordUsage(ctx, r.ID, project.RunUsage{Duration: new(time.Second), CostUSD: cost, CostSource: project.CostSimulated}, project.Conversation{}))
	}
	current := run("current", "old")
	current.NotBefore = at(9)
	current.TaskID = "2"
	ok(t, s.CreateRun(ctx, current, event("old", project.EventRunChanged, 1)))

	equal(t, "list", get[[]project.Summary](t)(s.ListProjects(ctx)), []project.Summary{
		{Project: recent},
		{Project: c.Project, Progress: project.Progress{TasksTotal: 3, TasksFinished: 2, HasIssues: true}, CurrentRun: &current,
			Usage: project.UsageTotals{Turns: 2, Duration: 2 * time.Second, CostUSD: 1, UnknownCost: 1, Simulated: true}},
	})
}

func testListBuildProgress(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	c := change(p)
	c.Tasks = []project.Task{fullTask("one", p.ID, 1), fullTask("two", p.ID, 2), fullTask("three", p.ID, 3)}
	for i := range c.Tasks {
		c.Tasks[i].Status = project.TaskDone
	}
	// Two rejected builds follow the accepted one, including one with open issues
	// whose batch has moved into archived history.
	review := fullTask("review", p.ID, 0)
	review.AfterTask, review.Status = 1, project.TaskDone
	c.Tasks = append(c.Tasks, review)
	c.Archive = &project.Build{Number: 1, LastTask: 1, Revision: 1, FinishedAt: at(2)}
	ok(t, s.Commit(ctx, p.ID, c))
	c = change(c.Project)
	rejected := fullTask("rejected", p.ID, 0)
	rejected.AfterTask, rejected.Status = 2, project.TaskDoneWithIssues
	c.Tasks = append(c.Tasks, rejected)
	c.Archive = &project.Build{Number: 2, LastTask: 2, Revision: 2, FinishedAt: at(3)}
	c.Project.Phase, c.Project.State = project.PhaseCompleted, project.StateFinished
	c.Project.Improvement = &project.Improvement{Stage: project.ImprovementFinished, Batches: []project.Batch{
		{Number: 1, Build: 2, Decision: project.BatchRejected},
		{Number: 2, Build: 3, Decision: project.BatchRejected},
	}}
	ok(t, s.Commit(ctx, p.ID, c))
	details := get[project.Snapshot](t)(s.Snapshot(ctx, p.ID))
	equal(t, "accepted build", details.Progress(), project.Progress{TasksTotal: 1, TasksFinished: 1})
	equal(t, "list", get[[]project.Summary](t)(s.ListProjects(ctx))[0].Progress, details.Progress())
}

func testActiveProjects(t *testing.T, s store.Store) {
	for i, st := range []project.RunState{project.StateActive, project.StateWaiting, project.StatePaused, project.StateFailed, project.StateFinished, project.StateActive} {
		p := full(fmt.Sprint(i))
		p.State = st
		create(t, s, p)
	}
	equal(t, "active", get[[]string](t)(s.ActiveProjectIDs(t.Context())), []string{"0", "5"})
}

func testEvents(t *testing.T, s store.Store) {
	equal(t, "empty timeline", get[int64](t)(s.LastEventID(t.Context())), int64(0))
	ctx := t.Context()
	p := create(t, s, full("p"))
	create(t, s, full("other"))
	c := change(p)
	c.Events = []project.Event{event("p", project.EventPaused, 2), event("p", project.EventResumed, 3)}
	ok(t, s.Commit(ctx, "p", c))

	all := get[[]project.Event](t)(s.EventsAfter(ctx, 0, 100))
	want := []project.Event{
		event("p", project.EventCreated, 0), event("other", project.EventCreated, 0),
		event("p", project.EventPaused, 2), event("p", project.EventResumed, 3),
	}
	if len(all) != len(want) {
		t.Fatalf("%d events, want %d", len(all), len(want))
	}
	for i := range want {
		if i > 0 && all[i].ID <= all[i-1].ID {
			t.Errorf("ids do not increase: %d, %d", all[i-1].ID, all[i].ID)
		}
		want[i].ID = all[i].ID
	}
	complete(t, all[0])
	equal(t, "all", all, want)
	equal(t, "last event", get[int64](t)(s.LastEventID(ctx)), all[len(all)-1].ID)
	equal(t, "after", get[[]project.Event](t)(s.EventsAfter(ctx, all[0].ID, 2)), want[1:3])
	equal(t, "newest", get[[]project.Event](t)(s.ProjectEvents(ctx, "p", 0, 2)), []project.Event{want[3], want[2]})
	equal(t, "older", get[[]project.Event](t)(s.ProjectEvents(ctx, "p", want[2].ID, 2)), []project.Event{want[0]})
}

func testEventTypes(t *testing.T, s store.Store) {
	create(t, s, full("p"))
	for i, typ := range []project.EventType{
		project.EventCreated, project.EventRepoReady, project.EventQuestionsAsked, project.EventAnswered, project.EventDesignReady, project.EventChangesRequested, project.EventApproved, project.EventDesignPublished, project.EventTasksReady, project.EventTaskStarted, project.EventTaskImplemented, project.EventTaskReviewed, project.EventTaskFinished, project.EventDeliveryStarted, project.EventProductReview, project.EventCompleted, project.EventPaused, project.EventResumed, project.EventAttemptFailed, project.EventLimited, project.EventFailed, project.EventRetried, project.EventCancelled, project.EventRunChanged, project.EventDetailsChanged,
	} {
		ok(t, s.CreateRun(t.Context(), run(fmt.Sprint(i), "p"), event("p", typ, i)))
	}
	if err := s.CreateRun(t.Context(), run("x", "p"), event("p", "pausd", 1)); err == nil {
		t.Error("an unknown event type was accepted")
	}
}

func testHistory(t *testing.T, s store.Store) {
	ctx := t.Context()
	p := create(t, s, full("p"))
	round := project.QuestionRound{ID: "r", ProjectID: "p", Number: 1, CreatedAt: at(1), AnsweredAt: at(40), Questions: []project.Question{{ID: "q", Text: "?", Answer: "!"}}}
	revision := project.DesignRevision{
		ProjectID: "p", Number: 1, CreatedAt: at(2), Decision: project.DecisionChangesRequested,
		Comments: []project.Comment{{ID: "c", Body: "x", ResponseAction: project.ResponseChanged, ResponseNote: "ok", ResponseRevision: 2}},
	}
	task := fullTask("t", "p", 1)
	defect, dup := fullFinding("f1", "t", project.StageCorrectness, 1), fullFinding("f2", "t", project.StageCleanup, 1)
	defect2 := fullFinding("f3", "t", project.StageCorrectness, 2)
	dup.Kind = project.KindCleanup
	c := change(p)
	c.Round, c.Revisions, c.Tasks, c.Findings = &round, []project.DesignRevision{revision}, []project.Task{task}, []project.Finding{defect}
	failed, retried := event("p", project.EventFailed, 12), event("p", project.EventRetried, 13)
	c.Events = []project.Event{event("p", project.EventPaused, 5), failed, retried}
	ok(t, s.Commit(ctx, "p", c))
	for _, f := range []project.Finding{dup, defect2} {
		c = change(c.Project)
		c.Findings = []project.Finding{f}
		ok(t, s.Commit(ctx, "p", c))
	}

	runs := map[string]project.Run{}
	add := func(id string, kind project.RunKind, st project.Stage, iteration int, status project.RunStatus, finished int) {
		r := run(id, "p")
		r.Kind, r.TaskID, r.Stage, r.Iteration, r.Status, r.FinishedAt, r.Summary = kind, "t", st, iteration, status, at(finished), id
		ok(t, s.CreateRun(ctx, r, event("p", project.EventRunChanged, finished)))
		runs[id] = r
	}
	add("impl-failed", project.RunImplement, project.StageCorrectness, 1, project.RunFailed, 9)
	add("impl", project.RunImplement, project.StageCorrectness, 1, project.RunSucceeded, 10)
	add("review", project.RunReview, project.StageCorrectness, 1, project.RunSucceeded, 11)
	add("impl2", project.RunImplement, project.StageCorrectness, 2, project.RunSucceeded, 14)
	add("review2", project.RunReview, project.StageCorrectness, 2, project.RunSucceeded, 15)
	add("clean", project.RunReview, project.StageCleanup, 1, project.RunSucceeded, 16)

	got := get[[]project.HistoryEntry](t)(s.History(ctx, "p"))
	for _, e := range got {
		if e.Event != nil {
			e.Event.ID = 0
		}
	}
	equal(t, "history", got, []project.HistoryEntry{
		{At: at(1), Round: &round},
		{At: at(2), Revision: &revision},
		{At: at(10), Iteration: &project.TaskIteration{ReviewComplete: true, Task: task, Stage: project.StageCorrectness, Iteration: 1,
			Implementer: new(runs["impl"]), Reviewers: []project.Run{runs["review"]}, Findings: []project.Finding{defect}}},
		{At: at(12), Event: &failed},
		{At: at(13), Event: &retried},
		{At: at(14), Iteration: &project.TaskIteration{ReviewComplete: true, Task: task, Stage: project.StageCorrectness, Iteration: 2,
			Implementer: new(runs["impl2"]), Reviewers: []project.Run{runs["review2"]}, Findings: []project.Finding{defect2}}},
		{At: at(16), Iteration: &project.TaskIteration{ReviewComplete: true, Task: task, Stage: project.StageCleanup, Iteration: 1,
			Reviewers: []project.Run{runs["clean"]}, Findings: []project.Finding{dup}}},
	})
	equal(t, "findings", get[project.Records](t)(s.Records(ctx, "p")).Findings, []project.Finding{defect, defect2, dup})
}

func testNotFound(t *testing.T, s store.Store) {
	ctx := t.Context()
	for name, f := range map[string]func() error{
		"snapshot":   func() error { _, err := s.Snapshot(ctx, "x"); return err },
		"run":        func() error { _, err := s.Run(ctx, "x"); return err },
		"update run": func() error { return s.UpdateRun(ctx, run("x", "p"), event("p", project.EventRunChanged, 1)) },
		"usage":      func() error { return s.RecordUsage(ctx, "x", project.RunUsage{}, project.Conversation{}) },
	} {
		if err := f(); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func testProjectsAreSeparate(t *testing.T, s store.Store) {
	ctx := t.Context()
	for _, id := range []string{"a", "b"} {
		p := create(t, s, full(id))
		c := change(p)
		c.Round = &project.QuestionRound{ID: "r" + id, ProjectID: id, Number: 1, CreatedAt: at(1)}
		c.Revisions = []project.DesignRevision{{ProjectID: id, Number: 1, CreatedAt: at(1), Decision: project.DecisionPending}}
		c.Tasks = []project.Task{fullTask("t"+id, id, 1)}
		c.Findings = []project.Finding{fullFinding("f"+id, "t"+id, project.StageCleanup, 1)}
		ok(t, s.Commit(ctx, id, c))
		ok(t, s.CreateRun(ctx, run("run"+id, id), event(id, project.EventRunChanged, 1)))
	}
	snap := get[project.Snapshot](t)(s.Snapshot(ctx, "a"))
	if snap.Round.ID != "ra" || len(snap.Tasks) != 1 || len(snap.Findings) != 1 || snap.Findings[0].ID != "fa" {
		t.Errorf("snapshot has records of another project: %+v", snap)
	}
	runs := get[[]project.Run](t)(s.Runs(ctx, "a"))
	if len(runs) != 1 || runs[0].ID != "runa" {
		t.Errorf("runs: %+v", runs)
	}
	if h := get[[]project.HistoryEntry](t)(s.History(ctx, "a")); len(h) != 2 {
		t.Errorf("history: %+v", h)
	}
}

func testFolderNamesAreUnique(t *testing.T, s store.Store) {
	a, b := full("a"), full("b")
	b.DirName = a.DirName
	create(t, s, a)
	if err := s.CreateProject(t.Context(), b, event("b", project.EventCreated, 0)); err == nil {
		t.Error("two projects share a folder")
	}
	if n := len(get[[]project.Summary](t)(s.ListProjects(t.Context()))); n != 1 {
		t.Errorf("%d projects", n)
	}
}
