package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

// fakeHosting keeps pull requests in memory, one for each branch.
type fakeHosting struct {
	mu        sync.Mutex
	open      []hosting.PullRequest
	targetErr error
	nextErr   error // returned once
}

func (*fakeHosting) Name() string { return "fake" }
func (*fakeHosting) Match(url string) (hosting.Repo, bool) {
	return hosting.Repo{Owner: "o", Name: "r"}, true
}
func (*fakeHosting) CheckPush(context.Context, hosting.Repo) error { return nil }

func (h *fakeHosting) CheckTarget(context.Context, hosting.Repo, string, string) error {
	return h.targetErr
}
func (h *fakeHosting) OpenPR(_ context.Context, _ hosting.Repo, pr hosting.PullRequest) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.nextErr; err != nil {
		h.nextErr = nil
		return "", err
	}
	i := slices.IndexFunc(h.open, func(o hosting.PullRequest) bool { return o.Head == pr.Head })
	if i < 0 {
		i = len(h.open)
		h.open = append(h.open, pr)
	} else {
		h.open[i] = pr
	}
	return fmt.Sprintf("https://example.com/pr/%d", i+1), nil
}

// approved starts the engine and a project, and approves its first design.
func (b *bench) approved(d project.Draft, brief string) (id string) {
	b.Helper()
	b.start()
	id = b.createFrom(d, brief)
	b.untilDesign(id)
	b.command(id, project.Approve{Revision: 1})
	return id
}

// build runs a project from a brief until it needs a human after approval.
func (b *bench) build(d project.Draft, brief string) (string, project.Snapshot) {
	b.Helper()
	id := b.approved(d, brief)
	return id, b.settle(id)
}

var scratch = project.Draft{Source: project.SourceNew, Delivery: project.DeliveryNone}

func (b *bench) completed(s project.Snapshot, statuses ...project.TaskStatus) {
	b.Helper()
	if s.Project.Phase != project.PhaseCompleted {
		b.Fatalf("the project is %s in %s: %s", s.Project.State, s.Project.Phase, s.Project.Error)
	}
	var got []project.TaskStatus
	for _, t := range s.Tasks {
		got = append(got, t.Status)
	}
	if !slices.Equal(got, statuses) {
		b.Errorf("tasks are %v, want %v", got, statuses)
	}
}

// expectReviews checks the numbers of successful reviews of a task, and their order.
func (b *bench) expectReviews(task project.Task, correctness, cleanup int) {
	b.Helper()
	var want []string
	for i := range correctness {
		want = append(want, fmt.Sprintf("correctness %d", i+1))
	}
	for i := range cleanup {
		want = append(want, fmt.Sprintf("cleanup %d", i+1))
	}
	var got []string
	for _, r := range b.runs(task.ProjectID) {
		if r.Kind == project.RunReview && r.Status == succeeded && r.TaskID == task.ID {
			got = append(got, fmt.Sprintf("%s %d", r.Stage, r.Iteration))
		}
	}
	if !slices.Equal(got, want) {
		b.Errorf("task %d: reviews %v, want %v", task.Number, got, want)
	}
}

const done, issues = project.TaskDone, project.TaskDoneWithIssues

const allCommits = "Task 3: Finishing touches\nTask 2: Interface\nTask 1: Storage\nAdd the architecture of Todo app\nInitial commit"

func TestWholeProject(t *testing.T) {
	b := newBench(t)
	conversations := map[string][]string{} // the ids that each role and task resumed
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Task > 0 || h.BuildReview {
			k := fmt.Sprintf("%s %d", h.Kind, h.Task)
			if h.Kind == "review" {
				k += " " + h.Stage
			}
			conversations[k] = append(conversations[k], turn.SessionID)
			if !h.BuildReview && h.Iteration > 1 {
				if turn.SessionID == "" || len(turn.FullPrompt) <= len(turn.Prompt) || !strings.Contains(turn.Prompt, turn.OutputDir) || !strings.Contains(turn.FullPrompt, turn.OutputDir) {
					t.Errorf("%s round %d did not get a short follow-up with fallback", k, h.Iteration)
				}
			} else if turn.FullPrompt != "" {
				t.Errorf("%s got an unexpected short prompt", k)
			}
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "A todo list [sim:no-cost]")
	b.completed(s, done, done, done)
	total := project.NewUsageReport(b.runs(id)).Total
	if reviews := len(b.statuses(id, project.RunReview)); total.UnknownCost != reviews || total.CostUSD == 0 {
		t.Errorf("%d reviews, totals %+v", reviews, total)
	}
	b.expectReviews(s.Tasks[0], 1, 0)
	b.expectReviews(s.Tasks[1], 2, 0)
	b.expectReviews(s.Tasks[2], 3, 0)
	b.expectReviews(s.ReviewAfter(3), 1, 1)
	var found []int
	for _, task := range append(slices.Clone(s.Tasks), s.ReviewAfter(3)) {
		for i := range task.Stage.MaxIterations() {
			n := len(slices.DeleteFunc(slices.Clone(s.Findings), func(f project.Finding) bool { return f.TaskID != task.ID || f.Iteration != i+1 }))
			found = append(found, n)
		}
	}
	if want := []int{0, 0, 0, 1, 0, 0, 2, 1, 0, 0, 0, 0}; !slices.Equal(found, want) {
		t.Errorf("findings by task and round: %v, want %v", found, want)
	}
	b.expectCommitSubjects(id, "main", allCommits)
	b.expectClean(id)
	for _, task := range s.Tasks {
		if got := b.git(id, "show", "--format=", "--name-only", task.CommitSHA); got != fmt.Sprintf("simulated/task-%d.md", task.Number) {
			t.Errorf("task %d changed %s", task.Number, got)
		}
	}
	// Each conversation starts fresh and is then resumed.
	seen := map[string]bool{}
	for k, ids := range conversations {
		for i, session := range ids {
			if (session == "") != (i == 0) || i > 1 && session != ids[1] || i == 1 && seen[session] {
				t.Errorf("%s resumed %q", k, ids)
			}
			seen[session] = true
		}
	}
	if len(conversations) != 8 {
		t.Errorf("%d conversations", len(conversations))
	}
}

func TestFailureDirectives(t *testing.T) {
	t.Run("crash", func(t *testing.T) {
		b := newBench(t)
		id := b.approved(scratch, "[sim:crash]")
		b.untilFirstTask(id)
		if got := b.statuses(id, project.RunImplement); len(got) < 2 || got[0] != failed || slices.Contains(got[1:], failed) {
			t.Errorf("implementer turns: %v", got)
		}
	})
	t.Run("blocked", func(t *testing.T) {
		b := newBench(t)
		id, s := b.build(scratch, "[sim:blocked]")
		if s.Project.State != project.StateFailed || !strings.Contains(s.Project.Error, "blocked") || len(b.statuses(id, project.RunImplement)) != 1 {
			t.Fatalf("%s: %s", s.Project.State, s.Project.Error)
		}
		b.command(id, project.Retry{Guidance: "Go on."})
		b.untilFirstTask(id)
	})
	t.Run("limit", func(t *testing.T) {
		b := newBench(t)
		id := b.approved(scratch, "[sim:limit]")
		// Skip the 30 seconds.
		b.eventually("the next turn is held", func() bool {
			got := b.statuses(id, project.RunReview)
			return len(got) == 2 && got[0] == limited
		})
		if n := b.snapshot(id).Project.Attempt; n != 0 {
			t.Errorf("the limit counted as attempt %d", n)
		}
		if err := b.engine.LiftHold(t.Context(), simulated.Name); err != nil {
			t.Fatal(err)
		}
		b.untilFirstTask(id)
	})
}

// Undeclared edits fail the attempt. Reviewer changes are undone.
func TestForbiddenChanges(t *testing.T) {
	b := newBench(t)
	const overview = "docs/architecture/todo-app/overview.md"
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		var err error
		write := func(name, content string) {
			path := filepath.Join(turn.WorkDir, name)
			err = cmp.Or(err, os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644))
		}
		switch h.Kind {
		case "implement":
			if h.Task == 1 && h.Iteration == 1 && h.Attempt == 1 {
				write(overview, "changed")
				write("docs/architecture/todo-app/new.md", "added")
			}
			write(".gitignore", "ignored.txt\nignored.md\n")
			write("ignored.txt", "kept")
		case "review":
			// Ignored files, such as dependencies, stay for a task's reviewer.
			if _, statErr := os.Stat(filepath.Join(turn.WorkDir, "ignored.txt")); statErr != nil && !h.BuildReview {
				err = statErr
			}
			if b, readErr := os.ReadFile(filepath.Join(turn.WorkDir, overview)); readErr != nil || string(b) == "changed" {
				err = fmt.Errorf("the reviewer sees a changed design: %v", readErr)
			}
			const extra = "docs/architecture/todo-app/ignored.md"
			if _, statErr := os.Stat(filepath.Join(turn.WorkDir, extra)); statErr == nil {
				t.Errorf("the %s review of task %d sees what an earlier one added to the design", h.Stage, h.Task)
			}
			write(extra, "x")
			write("review.txt", "x")
			write(fmt.Sprintf("simulated/task-%d.md", h.Task), "rewritten by the reviewer")
		}
		if err != nil {
			return nil, err
		}
		return run(ctx, turn)
	}
	id, s := b.build(scratch, "x")
	b.completed(s, done, done, done)
	if got := b.statuses(id, project.RunImplement); len(got) < 2 || got[0] != failed || got[1] != succeeded {
		t.Fatalf("undeclared edit must retry: %v", got)
	}
	if got := b.git(id, "diff", "--name-only", s.Project.DesignCommit, "main"); got != ".gitignore\nsimulated/task-1.md\nsimulated/task-2.md\nsimulated/task-3.md" {
		t.Errorf("changed files: %s", got)
	}
	for _, task := range s.Tasks {
		if got := b.git(id, "show", fmt.Sprintf("main:simulated/task-%d.md", task.Number)); strings.Contains(got, "rewritten") {
			t.Errorf("a reviewer changed the result of task %d", task.Number)
		}
	}
}

// A task without changes adds no commit.
func TestNoChanges(t *testing.T) {
	b := newBench(t)
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		r, err := run(ctx, turn)
		if h.Kind == "implement" && h.Task == 2 {
			err = cmp.Or(err, os.Remove(filepath.Join(turn.WorkDir, "simulated/task-2.md")))
		}
		return r, err
	}
	id, s := b.build(scratch, "x")
	b.completed(s, done, done, done)
	b.expectCommitSubjects(id, "main", strings.Replace(allCommits, "Task 2: Interface\n", "", 1))
	if s.Tasks[1].CommitSHA != s.Tasks[0].CommitSHA {
		t.Errorf("task 2 has commit %s", s.Tasks[1].CommitSHA)
	}
}

// remote returns a bare repo and a draft that starts from it.
func remote(t *testing.T) (dir string, d project.Draft) {
	t.Helper()
	dir = t.TempDir()
	work := t.TempDir()
	makeRepo(t, work)
	runGit(t, work, "clone", "-q", "--bare", work, dir)
	return dir, project.Draft{Source: project.SourceGit, Delivery: project.DeliveryLocalBranch, RepoURL: dir, BaseBranch: "trunk"}
}

func branches(t *testing.T, dir string) string {
	t.Helper()
	return runGit(t, dir, "for-each-ref", "--format=%(refname:short) %(subject)")
}

func TestDelivery(t *testing.T) {
	const untouched = "trunk Theirs"
	t.Run("local branch", func(t *testing.T) {
		b := newBench(t)
		dir, d := remote(t)
		_, s := b.build(d, "[sim:one-task]")
		b.completed(s, done)
		if got := branches(t, dir); got != untouched || len(b.hosting.open) > 0 || s.Project.PRTitle != "" {
			t.Errorf("branches %s, pull requests %v", got, b.hosting.open)
		}
	})
	t.Run("dry run", func(t *testing.T) {
		b := newBench(t)
		dir, d := remote(t)
		d.Delivery = project.DeliveryDryRun
		id, _ := b.build(d, "[sim:one-task]")
		s := b.operate(id, project.PublishWork)
		if got := branches(t, dir); got != untouched || len(b.hosting.open) > 0 {
			t.Errorf("branches %s, pull requests %v", got, b.hosting.open)
		}
		if p := s.Project; p.PRTitle != "Todo app" || p.PRBody == "" || p.PRURL != "" {
			t.Errorf("pull request %q %q %q", p.PRTitle, p.PRBody, p.PRURL)
		}
	})
	for _, c := range []struct {
		brief string
		draft bool
		// Finished tasks, with those that repair what the final check reported.
		tasks int
		// How many correctness and cleanup reviews the build has before that.
		reviews [2]int
	}{
		{"x", false, 1, [2]int{1, 1}},
		{"[sim:never-clean]", false, 1, [2]int{1, 3}},
		{"[sim:never-pass]", true, 6, [2]int{3, 1}},
		{"[sim:cleanup-breaks]", false, 2, [2]int{1, 3}},
	} {
		t.Run("pull request "+c.brief, func(t *testing.T) {
			b := newBench(t)
			dir, d := remote(t)
			d.Delivery = project.DeliveryPullRequest
			// Only here do the task's own reviews matter.
			brief, planned := c.brief+" [sim:one-task]", 1
			if c.brief == "[sim:never-pass]" {
				brief, planned = c.brief, 3
			}
			if c.brief == "x" {
				b.hosting.nextErr = errors.New("connection reset")
			}
			id, s := b.build(d, brief)
			if c.draft {
				if s.Project.State != project.StateWaiting || s.Project.Work.Current().Reason != "Unresolved defects" {
					t.Fatalf("accepted a build with defects: %+v", s.Project.Work.Current())
				}
				b.operate(id, project.AcceptBatch)
			}
			s = b.operate(id, project.PublishWork)
			b.completed(s, slices.Repeat([]project.TaskStatus{done}, c.tasks)...)
			p := s.Project
			if got := runGit(t, dir, "rev-parse", p.WorkBranch); got != s.Accepted().EndSHA || strings.Count(branches(t, dir), "\n") != 1 {
				t.Errorf("branches %s", branches(t, dir))
			}
			want := hosting.PullRequest{Title: p.PRTitle, Body: p.PRBody, Head: p.WorkBranch, Base: "trunk", Draft: c.draft}
			if len(b.hosting.open) != 1 || !reflect.DeepEqual(b.hosting.open[0], want) || p.PRURL != "https://example.com/pr/1" {
				t.Errorf("pull requests %+v, url %s", b.hosting.open, p.PRURL)
			}
			if c.draft != strings.Contains(p.PRBody, "Unresolved defects") {
				t.Errorf("body: %s", p.PRBody)
			}

			// Each loop ends with a response, also at its limit.
			review := s.ReviewAfter(planned)
			b.expectReviews(review, c.reviews[0], c.reviews[1])
			fixes := func(taskID string) (iterations []int) {
				for _, run := range b.runs(id) {
					if run.TaskID == taskID && run.Kind == project.RunImplement {
						iterations = append(iterations, run.Iteration)
					}
				}
				return iterations
			}
			if c.brief == "x" {
				return
			}
			if got := fixes(review.ID); !slices.Equal(got, []int{1, 2, 3}) {
				t.Errorf("build responses: %v", got)
			}
			if len(s.OpenFindings(review)) == 0 {
				t.Error("the open findings are gone")
			}
			if c.brief == "[sim:never-pass]" {
				b.expectReviews(s.Tasks[1], 3, 0)
				if got := fixes(s.Tasks[1].ID); !slices.Equal(got, []int{1, 2, 3, 4}) {
					t.Errorf("implementer turns of task 2: %v", got)
				}
			}
		})
	}
}

// crashingStore stops working around a write, as if the server had been killed.
// Each write of a turn's usage or a project's state is first tried with a crash
// before it, and then with one after it.
type crashingStore struct {
	store.Store
	mu      sync.Mutex
	dead    chan struct{} // closed by a crash
	version int           // of the project
	place   string        // of the crash
	*crashes
}

// crashes is what is known about all crashes so far.
type crashes struct {
	count    map[string]int // by the place in the code and the version
	recorded []project.Run  // when they returned, without a result
}

// around performs a write unless it must crash before it. It tells the write whether
// a crash follows.
func (c *crashingStore) around(place string, write func(crashes bool) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isDead() {
		return errDead
	}
	key := fmt.Sprint(place, c.version)
	c.count[key]++
	if c.count[key] > 1 {
		crashes := c.count[key] == 2
		if err := write(crashes); err != nil || !crashes {
			return err
		}
	}
	c.place = place
	close(c.dead)
	return errDead
}

var errDead = errors.New("the server has crashed")

func (c *crashingStore) isDead() bool {
	select {
	case <-c.dead:
		return true
	default:
		return false
	}
}

// hasCrashed waits for a write that is in progress.
func (c *crashingStore) hasCrashed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isDead()
}

func (c *crashingStore) Commit(ctx context.Context, id string, ch project.Change) error {
	return c.around("commit", func(bool) error { return c.Store.Commit(ctx, id, ch) })
}

func (c *crashingStore) RecordUsage(ctx context.Context, r project.Run) error {
	return c.around("usage", func(crashes bool) error {
		if crashes {
			c.recorded = append(c.recorded, r)
		}
		return c.Store.RecordUsage(ctx, r)
	})
}

func (c *crashingStore) Records(ctx context.Context, id string) (project.Records, error) {
	if c.isDead() {
		return project.Records{}, errDead
	}
	s, err := c.Store.Records(ctx, id)
	c.mu.Lock()
	c.version = s.Project.Version
	c.mu.Unlock()
	return s, err
}

func (c *crashingStore) UpdateRun(ctx context.Context, r project.Run, ev project.Event) error {
	if c.isDead() {
		return errDead
	}
	return c.Store.UpdateRun(ctx, r, ev)
}

// stoppedReview returns a stopped bench where a human has ended a review that had
// changed the repo, and where undoing that has failed.
func stoppedReview(t *testing.T, request project.Request) (b *bench, id string) {
	b = newBench(t)
	reviewing := make(chan string)
	var reviewed atomic.Bool
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "review" || reviewed.Swap(true) {
			return run(ctx, turn)
		}
		err := os.WriteFile(filepath.Join(turn.WorkDir, "simulated/task-1.md"), []byte("edited by the reviewer"), 0o644)
		reviewing <- turn.WorkDir
		<-ctx.Done()
		return nil, cmp.Or(err, ctx.Err())
	}
	id = b.approved(scratch, "x [sim:one-task]")
	dir := <-reviewing
	b.rename(dir, dir+".away")
	b.command(id, request)
	b.eventually("the review has ended", func() bool { return b.lastRun(id).Ended() })
	b.stop()
	b.rename(dir+".away", dir)
	if runGit(t, b.candidateDir(id), "status", "--porcelain") == "" {
		t.Fatal("the edit has no effect")
	}
	return b, id
}

func (b *bench) rename(from, to string) {
	b.Helper()
	if err := os.Rename(from, to); err != nil {
		b.Fatal(err)
	}
}

// expectClean checks that nothing is left to commit.
func (b *bench) expectClean(id string) {
	b.Helper()
	for _, dir := range []string{b.repoDir(id), b.candidateDir(id)} {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			continue // there is no candidate yet
		}
		if got := runGit(b.T, dir, "status", "--porcelain"); got != "" {
			b.Errorf("left in %s: %s", dir, got)
		}
	}
}

// expectNowhere checks that a file is in neither of the project's lasting checkouts.
func (b *bench) expectNowhere(id, name string) {
	b.Helper()
	p := b.snapshot(id).Project
	for _, dir := range []string{b.workspace.CandidateDir(p), b.workspace.RepoDir(p)} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			b.Errorf("%s in %s: %v", name, dir, err)
		}
	}
}

// savedDir is the checkout with the project's saved commit.
func (b *bench) savedDir(id string) string { return b.workspace.SavedDir(b.snapshot(id).Project) }

// repoDir is the owner's checkout.
func (b *bench) repoDir(id string) string { return b.workspace.RepoDir(b.snapshot(id).Project) }

// candidateDir is the checkout in which builds are made.
func (b *bench) candidateDir(id string) string {
	return b.workspace.CandidateDir(b.snapshot(id).Project)
}

func (b *bench) lastRun(id string) project.Run {
	b.Helper()
	runs := b.runs(id)
	return runs[len(runs)-1]
}

// startWithout starts the engine while the project's checkout is not there.
func (b *bench) startWithout(id string) {
	b.Helper()
	dir := b.candidateDir(id)
	b.rename(dir, dir+".away")
	b.restart()
	b.start()
	b.rename(dir+".away", dir)
}

// Undoing a review is tried at each start until it succeeds.
func TestReviewIsUndoneLater(t *testing.T) {
	b, id := stoppedReview(t, project.Pause{})
	b.startWithout(id)
	if r := b.lastRun(id); r.Status != interrupted {
		t.Errorf("the review is %s", r.Status)
	}
	b.stopAndRestart()
	b.expectClean(id)
}

// A review that could not be undone no longer matters once work has continued.
func TestOldReviewIsNotUndone(t *testing.T) {
	b, id := stoppedReview(t, project.Pause{})
	b.startWithout(id)
	b.command(id, project.Resume{})
	b.completed(b.settle(id), done)
	b.stopAndRestart()
	b.expectCommitSubjects(id, "main", "Task 1: Storage\nAdd the architecture of Todo app\nInitial commit")
}

func TestRecovery(t *testing.T) {
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest

	t.Parallel()
	plain := newSerialBench(t)
	wantID, _ := plain.build(d, "[sim:cleanup-breaks]")
	want := plain.operate(wantID, project.PublishWork)
	plain.completed(want, done, done, done, done) // the last one repairs what the final check reported

	b := newSerialBench(t)
	all := &crashes{count: map[string]int{}}
	var current *crashingStore
	// What a lost turn leaves in the repo must be gone when the next one starts.
	const stray, tracked = "partial.txt", "docs/architecture/todo-app/overview.md"
	edit := func(repo string) {
		for _, name := range []string{stray, tracked} {
			file := filepath.Join(repo, name)
			if _, err := os.Stat(filepath.Dir(file)); err != nil {
				continue // there is no design yet
			}
			if err := os.WriteFile(file, []byte("partial"), 0o644); err != nil {
				t.Error(err)
			}
		}
	}
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Task > 0 || h.BuildReview {
			_, err := os.Stat(filepath.Join(turn.WorkDir, stray))
			text, readErr := os.ReadFile(filepath.Join(turn.WorkDir, tracked))
			if err == nil || readErr != nil || string(text) == "partial" {
				t.Errorf("the %s turn of task %d starts with the changes of an earlier one", h.Kind, h.Task)
			}
		}
		return run(ctx, turn)
	}
	restart := func() {
		current = &crashingStore{Store: b.store, dead: make(chan struct{}), crashes: all}
		b.restart(func(e *Engine) { e.Store = current })
		b.start()
	}
	restart()
	id := b.createFrom(d, "[sim:cleanup-breaks]")
	n := 0
	for {
		s := b.snapshot(id)
		if s.Project.State == project.StateFinished && len(s.Project.Work.Unpublished) == 0 && !current.hasCrashed() {
			break // also after a restart
		}
		switch {
		case s.Project.State == project.StateFinished && len(s.Project.Work.Unpublished) > 0:
			b.command(id, project.Operate{Operation: project.PublishWork})
		case s.Project.State == project.StateFinished:
		case s.Project.State == project.StateWaiting && s.Project.Phase == project.PhasePlanning:
			b.command(id, project.SubmitAnswers{Round: s.Round.Number})
		case s.Project.State == project.StateWaiting:
			b.command(id, project.Approve{Revision: 1})
		case s.Project.State != project.StateActive:
			t.Fatalf("the project is %s in %s: %s", s.Project.State, s.Project.Phase, s.Project.Error)
		}
		select {
		case <-current.dead:
		case <-time.After(3 * time.Minute):
			t.Fatal("nothing happens")
		}
		b.stop()
		if current.place == "usage" {
			// The implementer and the task reviewer work in this checkout. A
			// hard crash leaves their reset marker, even if the test's graceful
			// shutdown already removed it.
			r, state := b.lastRun(id), b.snapshot(id)
			if task, _ := state.CurrentTask(); r.Kind == project.RunImplement || r.Kind == project.RunReview && !task.IsBuildReview() {
				if err := b.workspace.MarkReset(state.Project); err != nil {
					t.Fatal(err)
				}
				edit(b.workspace.CandidateDir(state.Project))
			}
		}
		restart()
		n++
	}
	got := b.snapshot(id)
	b.completed(got, done, done, done, done)
	if got.ReviewAfter(3).Status != issues || got.FinalReview().Status != done {
		t.Error("lost the build defect after recovery")
	}
	if n < 100 || len(all.recorded) < 20 {
		t.Errorf("only %d crashes, %d of them after saving the usage", n, len(all.recorded))
	}
	after := b.runs(id)
	for _, want := range all.recorded {
		r := after[slices.IndexFunc(after, func(r project.Run) bool { return r.ID == want.ID })]
		if r.Status != interrupted || r.Duration == nil || r.Tokens == nil || *r.Tokens != *want.Tokens ||
			r.CostUSD == nil || *r.CostUSD != *want.CostUSD {
			t.Errorf("after a crash, run %+v lost its usage", r)
		}
		if r.Conversation != want.Conversation {
			t.Errorf("after a crash, the conversation is %+v instead of %+v", r.Conversation, want.Conversation)
		}
	}

	tree := func(b *bench, s project.Snapshot) string {
		return b.git(s.Project.ID, "log", "--format=%s %T", s.Project.WorkBranch)
	}
	if g, w := tree(b, got), tree(plain, want); g != w {
		t.Errorf("commits after crashes:\n%s\nwithout:\n%s", g, w)
	}
	findings := func(s project.Snapshot) []string {
		var out []string
		for _, f := range s.Findings {
			i := slices.IndexFunc(s.Tasks, func(t project.Task) bool { return t.ID == f.TaskID })
			out = append(out, fmt.Sprintf("%d %s %d %s %s", i+1, f.Stage, f.Iteration, f.Title, f.ResponseAction))
		}
		slices.Sort(out) // the stored order of tasks depends on their ids
		return out
	}
	if g, w := findings(got), findings(want); !slices.Equal(g, w) {
		t.Errorf("findings after crashes:\n%q\nwithout:\n%q", g, w)
	}
	if len(b.hosting.open) != 1 || got.Project.PRURL == "" {
		t.Errorf("pull requests: %v", b.hosting.open)
	}
	if got := branches(t, dir); strings.Count(got, "Task 4: Address the final check") != 2 { // one for each project
		t.Errorf("branches: %s", got)
	}
}

func TestImplementationSurvivesQuotaRestart(t *testing.T) {
	b := newBench(t)
	var calls int
	var output string
	usage := "usage"
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "implement" || h.Task != 1 {
			return run(ctx, turn)
		}
		calls++
		file := filepath.Join(turn.WorkDir, "draft.txt")
		switch calls {
		case 1:
			output = turn.OutputDir
			if err := os.WriteFile(file, []byte("unfinished"), 0600); err != nil {
				return nil, err
			}
			return &agent.Result{SessionID: "author", ResumeState: "usage"}, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Hour)}
		case 2, 3, 4:
			if data, e := os.ReadFile(file); e != nil || string(data) != "unfinished" || turn.SessionID != "author" || turn.OutputDir != output || turn.ResumeState != usage || !strings.HasSuffix(turn.Prompt, "Continue.") {
				t.Error("lost unfinished work or usage baseline")
			}
			// Without a new total, the last one still counts.
			if state := map[int]string{2: "", 3: "later usage"}; calls < 4 {
				usage = cmp.Or(state[calls], usage)
				return &agent.Result{SessionID: "author", ResumeState: state[calls]}, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Millisecond)}
			}
		}
		return run(ctx, turn)
	}
	id := b.approved(scratch, "Keep unfinished changes")
	b.eventually("implementation suspended", func() bool {
		r := b.lastRun(id)
		return r.Kind == project.RunImplement && r.Status == project.RunQueued && !r.NotBefore.IsZero()
	})
	before := b.lastRun(id)
	b.stopAndRestart()
	b.eventually("still suspended", func() bool {
		r := b.lastRun(id)
		return r.ID != before.ID && r.NotBefore.Equal(before.NotBefore)
	})
	if err := b.engine.LiftHold(t.Context(), simulated.Name); err != nil {
		t.Fatal(err)
	}
	task := b.untilFirstTask(id)
	if calls != 4 || b.git(id, "show", task.CommitSHA+":draft.txt") != "unfinished" {
		t.Error("missing resumed edit")
	}
}

// The repo can hold the only copy of the owner's files. A build works elsewhere and changes
// the repo only once, when it is finished.
func TestRepoIsTheOwners(t *testing.T) {
	b := newBench(t)
	_, d := remote(t)
	addFile(t, d, ".gitignore", ".env\n")
	b.start()
	id := b.createFrom(d, "[sim:one-task]")
	base := b.untilDesign(id).Project.BaseSHA
	repo := b.repoDir(id)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "secret")
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if _, err := os.Stat(filepath.Join(turn.WorkDir, ".env")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the %s turn sees the owner's settings: %v", h.Kind, err)
		}
		if got := runGit(t, repo, "rev-parse", "HEAD"); got != base {
			t.Errorf("the repo is at %s during the %s turn", got, h.Kind)
		}
		if h.Kind == "implement" && h.Task == 1 {
			write("mine.txt", "mine") // the owner begins to work
		}
		return run(ctx, turn)
	}
	b.command(id, project.Approve{Revision: 1})
	failed := b.expect(id, project.PhaseImplementation, project.StateFailed)
	if !strings.Contains(failed.Project.Error, "mine.txt") || runGit(t, repo, "rev-parse", "HEAD") != base {
		t.Fatalf("finished beside the owner's work: %s", failed.Project.Error)
	}
	if err := os.Rename(filepath.Join(repo, "mine.txt"), filepath.Join(t.TempDir(), "mine.txt")); err != nil {
		t.Fatal(err)
	}
	b.command(id, project.Retry{})
	s := b.expect(id, project.PhaseCompleted, project.StateFinished)
	b.completed(s, done)
	if got := runGit(t, repo, "rev-parse", "HEAD"); got != s.Accepted().EndSHA || got == base {
		t.Errorf("the repo is at %s", got)
	}
	if got, err := os.ReadFile(filepath.Join(repo, ".env")); err != nil || string(got) != "secret" {
		t.Errorf("the owner's settings contain %q: %v", got, err)
	}
}

// discard waits until the turn has stopped, like the button in the UI.
func (b *bench) discard(id string) {
	b.Helper()
	b.eventually("the turn has stopped", func() bool { return !b.engine.Busy(id) })
	s := b.control()
	if err := s.Do(b.Context(), id, project.DiscardWork{Version: b.snapshot(id).Project.Version}); err != nil {
		b.Fatal(err)
	}
	b.eventually("the work is discarded", func() bool { return !b.engine.Busy(id) })
}

const interruption = "You were interrupted, and any commands you had running were stopped. Continue."

// A turn that a pause or a shutdown stops goes on in its session and checkout.
func TestInterruptedTurnContinues(t *testing.T) {
	stops := map[string]func(b *bench, id string){
		"pause": func(b *bench, id string) {
			b.command(id, project.Pause{})
			b.eventually("paused", func() bool { return !b.engine.Busy(id) })
			b.command(id, project.Resume{})
		},
		"quick resume": func(b *bench, id string) {
			b.command(id, project.Pause{})
			b.command(id, project.Resume{})
		},
		"shutdown": func(b *bench, _ string) { b.stopAndRestart() },
		"shutdown while paused": func(b *bench, id string) {
			b.command(id, project.Pause{})
			b.eventually("paused", func() bool { return !b.engine.Busy(id) })
			b.stopAndRestart()
			b.command(id, project.Resume{})
		},
		"pause during shutdown": func(b *bench, id string) {
			b.command(id, project.Pause{})
			b.stopAndRestart()
			b.command(id, project.Resume{})
		},
	}
	for _, kind := range []string{"plan", "breakdown", "implement", "review", "evaluate"} {
		for name, stop := range stops {
			if kind != "implement" && name != "pause" && name != "shutdown" {
				continue // the ways to stop don't depend on the kind of turn
			}
			t.Run(kind+"/"+name, func(t *testing.T) {
				b := newBench(t)
				working := make(chan struct{})
				var first agent.Turn
				calls := 0
				b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
					if h.Kind != kind || h.BuildReview || calls == 2 {
						return run(ctx, turn)
					}
					file, lock := filepath.Join(turn.WorkDir, "partial.txt"), filepath.Join(turn.WorkDir, ".git/index.lock")
					if calls++; calls == 1 {
						first = turn
						err := errors.Join(turn.OnSession("session"), os.WriteFile(file, nil, 0o600), os.WriteFile(lock, nil, 0o600),
							os.WriteFile(filepath.Join(turn.OutputDir, "notes"), nil, 0o600))
						close(working)
						<-ctx.Done()
						return &agent.Result{SessionID: "session", ResumeState: "usage"}, cmp.Or(err, ctx.Err())
					}
					if turn.SessionID != "session" || turn.ResumeState != "usage" || turn.OutputDir != first.OutputDir || turn.WorkDir != first.WorkDir || !strings.HasSuffix(turn.Prompt, interruption) {
						t.Errorf("did not continue: session %q, output %s, prompt %q", turn.SessionID, turn.OutputDir, turn.Prompt)
					}
					for _, name := range []string{file, filepath.Join(turn.OutputDir, "notes")} {
						if _, err := os.Stat(name); err != nil {
							t.Errorf("lost unfinished work: %v", err)
						}
					}
					if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("the lock of a stopped command is still there: %v", err)
					}
					return run(ctx, turn)
				}
				b.start()
				id := b.create("Continue after an interruption" + map[bool]string{true: " [sim:one-task]"}[kind == "evaluate"])
				if kind != "plan" {
					b.untilDesign(id)
					b.command(id, project.Approve{Revision: 1})
				}
				<-working
				stop(b, id)
				switch kind {
				case "plan":
					b.untilDesign(id)
				case "breakdown":
					b.untilTasks(id)
					b.stop()
				case "evaluate":
					b.completed(b.settle(id), done)
					b.expectClean(id)
				default:
					task := b.untilFirstTask(id)
					files := b.git(id, "show", "--name-only", "--format=", task.CommitSHA)
					if strings.Contains(files, "partial.txt") != (kind == "implement") {
						t.Errorf("the task changed %s", files)
					}
				}
				if calls != 2 {
					t.Errorf("got %d calls", calls)
				}
			})
		}
	}
}

// interruptedImplementer returns a project whose first implementer has left a file in
// the checkout. The hook gets the later turns on the task.
func interruptedImplementer(t *testing.T, next func(call int, turn agent.Turn)) (b *bench, id string) {
	b = newBench(t)
	working := make(chan struct{})
	calls := 0
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "implement" || h.Task != 1 {
			return run(ctx, turn)
		}
		if calls++; calls > 1 {
			next(calls, turn)
			return run(ctx, turn)
		}
		err := errors.Join(turn.OnSession("author"), os.WriteFile(filepath.Join(turn.WorkDir, "partial.txt"), nil, 0o600))
		close(working)
		<-ctx.Done()
		return &agent.Result{SessionID: "author"}, cmp.Or(err, ctx.Err())
	}
	id = b.approved(scratch, "Stop the implementer")
	<-working
	return b, id
}

func (b *bench) hasPartialWork(id string) bool {
	_, err := os.Stat(filepath.Join(b.savedDir(id), "partial.txt"))
	return err == nil
}

func TestDiscardWork(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%t", restart), func(t *testing.T) {
			calls := 0
			b, id := interruptedImplementer(t, func(call int, turn agent.Turn) {
				calls = call
				if turn.SessionID != "" || strings.HasSuffix(turn.Prompt, "Continue.") {
					t.Errorf("continued discarded work in session %q", turn.SessionID)
				}
				if _, err := os.Stat(filepath.Join(turn.WorkDir, "partial.txt")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("kept discarded work: %v", err)
				}
			})
			b.command(id, project.Pause{})
			b.eventually("paused", func() bool { return !b.engine.Busy(id) })
			if !b.hasPartialWork(id) {
				t.Error("the pause discarded unfinished work")
			}
			b.discard(id)
			b.expectClean(id)
			if s := b.snapshot(id).Project.State; s != project.StatePaused {
				t.Errorf("the project is %s", s)
			}
			if restart {
				b.stopAndRestart()
			}
			b.command(id, project.Resume{})
			b.untilFirstTask(id)
			if calls != 2 {
				t.Errorf("got %d calls", calls)
			}
		})
	}
}

func TestDiscardedBuildLosesPausedWork(t *testing.T) {
	b, id := interruptedImplementer(t, func(int, agent.Turn) { t.Error("worked on a discarded build") })
	b.command(id, project.Pause{})
	b.eventually("paused", func() bool { return !b.engine.Busy(id) })
	b.command(id, discardBuild)
	b.eventually("discarded", func() bool { return !b.engine.Busy(id) })
	if p, err := b.control().Project(t.Context(), id); err != nil || slices.Contains(p.AllowedActions, project.ActionDiscardWork) || p.Stopping {
		t.Errorf("kept the unfinished work: %v", err)
	}
}

// A killed server leaves no end of the turn. Something that it started could still be
// working, so the turn starts over.
func TestKilledTurnStartsOver(t *testing.T) {
	var b *bench
	b, id := interruptedImplementer(t, func(_ int, turn agent.Turn) {
		if strings.HasSuffix(turn.Prompt, "Continue.") {
			t.Error("continued after the server was killed")
		}
		if _, err := os.Stat(filepath.Join(turn.WorkDir, "partial.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("kept the work of a killed turn: %v", err)
		}
	})
	b.stop()
	r := b.lastRun(id)
	r.Status, r.FinishedAt = project.RunRunning, time.Time{}
	if err := b.store.UpdateRun(t.Context(), r, runEvent(r)); err != nil {
		t.Fatal(err)
	}
	if !b.hasPartialWork(id) {
		t.Fatal("there is nothing to undo")
	}
	b.restart()
	b.start()
	b.untilFirstTask(id)
}

// Pausing while a turn waits for a usage limit keeps what the limit suspended.
func TestPauseDuringHold(t *testing.T) {
	b := newBench(t)
	calls := 0
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "implement" || h.Task != 1 {
			return run(ctx, turn)
		}
		file := filepath.Join(turn.WorkDir, "draft.txt")
		if calls++; calls == 1 {
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				return nil, err
			}
			return &agent.Result{SessionID: "author"}, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Hour)}
		}
		if _, err := os.Stat(file); err != nil || turn.SessionID != "author" || !strings.HasSuffix(turn.Prompt, "Continue.") || strings.Contains(turn.Prompt, interruption) {
			t.Errorf("did not continue after the limit in session %q: %v", turn.SessionID, err)
		}
		return run(ctx, turn)
	}
	id := b.approved(scratch, "Pause a waiting turn")
	held := func() bool {
		r := b.lastRun(id)
		return r.Kind == project.RunImplement && r.Status == project.RunQueued && !r.NotBefore.IsZero()
	}
	for range 2 {
		b.eventually("implementation suspended", held)
		b.command(id, project.Pause{})
		b.eventually("paused", func() bool { return !b.engine.Busy(id) })
		b.command(id, project.Resume{})
	}
	b.eventually("queued again", held)
	if err := b.engine.LiftHold(t.Context(), simulated.Name); err != nil {
		t.Fatal(err)
	}
	b.untilFirstTask(id)
	if calls != 2 {
		t.Errorf("got %d calls", calls)
	}
}

// Only the attempt that a limit stopped is continued. One that failed is repeated.
func TestFailureAfterQuotaRetry(t *testing.T) {
	b := newBench(t)
	calls := 0
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "implement" || h.Task != 1 {
			return run(ctx, turn)
		}
		switch calls++; calls {
		case 1:
			return &agent.Result{SessionID: "author"}, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Millisecond)}
		case 2:
			return nil, errors.New("crashed") // without saying in which session
		}
		if turn.SessionID != "author" || strings.Contains(turn.Prompt, "usage limit") || !strings.Contains(turn.Prompt, "An earlier attempt at this turn did not finish") {
			t.Errorf("wrong reason for the retry in session %q:\n%s", turn.SessionID, turn.Prompt)
		}
		return run(ctx, turn)
	}
	b.untilFirstTask(b.approved(scratch, "Fail after a limit"))
	if calls != 3 {
		t.Errorf("got %d calls", calls)
	}
}

// The CLI rejects the saved session, starts over and meets a limit before it has
// assigned another. There is nothing to continue.
func TestLimitBeforeReplacementSession(t *testing.T) {
	b := newBench(t)
	calls := 0
	var output string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind != "implement" || h.Task != 1 {
			return run(ctx, turn)
		}
		limit := &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Millisecond)}
		file := filepath.Join(turn.WorkDir, "partial.txt")
		switch calls++; calls {
		case 1:
			output = turn.OutputDir
			return &agent.Result{SessionID: "gone"}, limit
		case 2:
			if err := errors.Join(turn.OnSession(turn.SessionID), os.WriteFile(file, nil, 0600)); err != nil {
				return nil, err
			}
			turn.StartFresh()
			return &agent.Result{SessionID: turn.SessionID}, limit
		}
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) || turn.SessionID != "" || turn.OutputDir == output || strings.HasSuffix(turn.Prompt, "Continue.") {
			t.Errorf("continued work without a session, or in %q: %v", turn.SessionID, err)
		}
		return run(ctx, turn)
	}
	b.untilFirstTask(b.approved(scratch, "Lose the session"))
	if calls != 3 {
		t.Errorf("got %d calls", calls)
	}
}

func TestConversationLookup(t *testing.T) {
	const review, plan = project.RunReview, project.RunPlan
	at := func(n int) time.Time { return time.Unix(int64(n), 0) }
	attempt := func(kind project.RunKind, status project.RunStatus, session string) project.Run {
		r := project.Run{Kind: kind, TaskID: "t", Agent: "a", Build: 1, Iteration: 2, Status: status, StartedAt: at(1), FinishedAt: at(2), Conversation: project.Conversation{SessionID: session}}
		r.Duration = new(time.Second)
		if status == project.RunLimited {
			r.NotBefore = at(2)
		}
		return r
	}
	with := func(r project.Run, change func(*project.Run)) project.Run { change(&r); return r }
	unreturned := func(r *project.Run) { r.Duration, r.FinishedAt = nil, time.Time{} }
	unfinished := func(r *project.Run) { r.FinishedAt = time.Time{} } // its server was killed
	queued := func(r *project.Run) { r.Duration, r.StartedAt = nil, time.Time{} }
	before := func(r *project.Run) { r.Iteration = 1 }
	limit := attempt(review, project.RunLimited, "s")
	for name, c := range map[string]struct {
		runs        []project.Run // those without an output folder continue the first one's
		session     string
		suspended   bool
		retained    bool
		independent bool
	}{
		"first turn":                      {},
		"earlier round":                   {runs: []project.Run{with(attempt(review, project.RunSucceeded, "s"), before)}, session: "s"},
		"other role":                      {runs: []project.Run{attempt(project.RunImplement, project.RunSucceeded, "s")}},
		"independent":                     {runs: []project.Run{with(attempt(review, project.RunSucceeded, "s"), before)}, independent: true},
		"failed":                          {runs: []project.Run{attempt(review, project.RunFailed, "s")}, session: "s"},
		"killed":                          {runs: []project.Run{with(attempt(review, project.RunInterrupted, "s"), unreturned)}},
		"limit":                           {runs: []project.Run{limit}, session: "s", suspended: true, retained: true},
		"independent limit":               {runs: []project.Run{limit}, session: "s", suspended: true, retained: true, independent: true},
		"limit of a plan":                 {runs: []project.Run{attempt(plan, project.RunLimited, "s")}},
		"limit without id":                {runs: []project.Run{attempt(review, project.RunLimited, "")}},
		"interrupted retry":               {runs: []project.Run{limit, attempt(review, project.RunInterrupted, "s")}, session: "s", suspended: true, retained: true},
		"replaced session":                {runs: []project.Run{limit, attempt(review, project.RunInterrupted, "new")}, session: "new", suspended: true, retained: true},
		"queued retry":                    {runs: []project.Run{limit, with(attempt(review, project.RunInterrupted, ""), queued)}, session: "s", suspended: true, retained: true},
		"rejected session":                {runs: []project.Run{limit, attempt(review, project.RunInterrupted, "")}},
		"rejected, then limit":            {runs: []project.Run{limit, attempt(review, project.RunLimited, "")}},
		"independent, failed after limit": {runs: []project.Run{limit, attempt(review, project.RunFailed, "s")}, independent: true},
		"failed after limit":              {runs: []project.Run{limit, attempt(review, project.RunFailed, "s")}, session: "s"},
		"reset since":                     {runs: []project.Run{limit, with(with(attempt(review, project.RunInterrupted, ""), queued), func(r *project.Run) { r.OutputRunID = "own" })}, session: "s", suspended: true},
		"stopped":                         {runs: []project.Run{attempt(review, project.RunInterrupted, "s")}, session: "s", suspended: true, retained: true},
		"stopped, independent":            {runs: []project.Run{attempt(review, project.RunInterrupted, "s")}, session: "s", suspended: true, retained: true, independent: true},
		"stopped, then killed":            {runs: []project.Run{attempt(review, project.RunInterrupted, "s"), with(attempt(review, project.RunInterrupted, "s"), unreturned)}},
		"limit, then killed":              {runs: []project.Run{limit, with(attempt(review, project.RunInterrupted, "s"), unreturned)}},
		"killed in a later round":         {runs: []project.Run{with(attempt(review, project.RunSucceeded, "s"), before), with(attempt(review, project.RunInterrupted, "s"), unreturned)}},
		"never started":                   {runs: []project.Run{with(attempt(review, project.RunSucceeded, "s"), before), with(attempt(review, project.RunInterrupted, ""), queued)}, session: "s"},
		"killed when saving":              {runs: []project.Run{with(attempt(review, project.RunInterrupted, "s"), unfinished)}, session: "s"},
		"discarded":                       {runs: []project.Run{with(attempt(review, project.RunSucceeded, "s"), before), attempt(review, project.RunInterrupted, "")}},
	} {
		t.Run(name, func(t *testing.T) {
			a := &action{Action: project.Action{Kind: project.DoReview}}
			for i, r := range c.runs {
				r.CreatedAt, r.OutputRunID = at(10*i), cmp.Or(r.OutputRunID, "first")
				a.runs = append(a.runs, r)
			}
			if c.independent {
				a.reviewer = "a"
			}
			run := attempt(review, project.RunQueued, "")
			got, suspended := a.conversation(&run)
			if got.SessionID != c.session || (suspended != nil) != c.suspended || (run.OutputRunID != "") != c.retained {
				t.Errorf("session %q, suspended %t, output %q", got.SessionID, suspended != nil, run.OutputRunID)
			}
		})
	}
}
