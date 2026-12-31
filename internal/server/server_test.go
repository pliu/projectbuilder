package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/engine"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/store/sqlite"
	"github.com/pliu/projectbuilder/internal/testgit"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func TestMain(m *testing.M) {
	testgit.UseDirectGit()
	pollInterval = 5 * time.Millisecond
	m.Run()
}

// bench is a complete backend behind a real HTTP server.
type bench struct {
	*testing.T
	engine    *engine.Engine
	url, port string
	handler   http.Handler
	store     *brokenStore
	log       bytes.Buffer // read it only after the request that writes it
	shutdown  context.CancelFunc
}

// brokenStore fails to list projects on request.
type brokenStore struct {
	store.Store
	err error
}

func (b *brokenStore) ListProjects(ctx context.Context) ([]project.Summary, error) {
	if b.err != nil {
		return nil, b.err
	}
	return b.Store.ListProjects(ctx)
}

// newBench starts the server, and the engine too if run is set.
func newBench(t *testing.T, run bool) *bench {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	agents, err := agent.NewRegistry(nil, simulated.New(0))
	if err != nil {
		t.Fatal(err)
	}
	agents.Refresh(t.Context())
	github, err := hosting.NewGitHub("")
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{T: t, store: &brokenStore{Store: db}}
	disk := workspace.NewDisk(dir)
	eng := engine.New(engine.Deps{
		Store: db, Workspace: disk, Agents: agents, Hosting: github, Log: slog.New(slog.DiscardHandler),
		AgentTimeout: time.Minute, CheckTimeout: time.Minute, MaxConcurrency: 2, LimitCooldown: time.Hour,
	})
	b.engine = eng
	if run {
		if err := eng.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := eng.Stop(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var done context.Context
	done, b.shutdown = context.WithCancel(context.Background())
	port := ln.Addr().(*net.TCPAddr).Port
	b.port, b.url = strconv.Itoa(port), "http://"+ln.Addr().String()
	b.handler = New(Deps{
		Control: control.New(control.Deps{
			Store: b.store, Workspace: disk, Agents: agents, Hosting: github, Wake: eng.Wake, Interrupt: eng.Interrupt, LiftHold: eng.LiftHold,
			Defaults: project.Agents{Planner: simulated.Name, Implementer: simulated.Name, Reviewer: simulated.Name},
		}),
		UI:  fstest.MapFS{"index.html": {Data: []byte("<title>app</title>")}, "assets/app-1a.js": {Data: []byte("console.log(1)")}},
		Log: slog.New(slog.NewTextHandler(&b.log, nil)), Port: port, Done: done.Done(),
	})
	srv := &http.Server{Handler: b.handler}
	go srv.Serve(ln)
	t.Cleanup(func() {
		b.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return b
}

// do sends a request and returns the response with its body.
func (b *bench) do(method, path, body string, header ...string) (*http.Response, string) {
	b.Helper()
	r, err := http.NewRequestWithContext(b.Context(), method, b.url+path, strings.NewReader(body))
	if err != nil {
		b.Fatal(err)
	}
	if method != http.MethodGet {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(header); i += 2 {
		if header[i] == "Host" {
			r.Host = header[i+1]
		}
		r.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		b.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		b.Fatal(err)
	}
	return resp, string(text)
}

// call expects a status and decodes the JSON answer into out.
func (b *bench) call(method, path string, body any, status int, out any) {
	b.Helper()
	text, err := json.Marshal(body)
	if err != nil {
		b.Fatal(err)
	}
	resp, answer := b.do(method, path, string(text))
	if resp.StatusCode != status {
		b.Fatalf("%s %s: got %d %s", method, path, resp.StatusCode, answer)
	}
	if t := resp.Header.Get("Content-Type"); t != "application/json" || strings.Contains(answer, "[null") {
		b.Errorf("%s %s: got %s as %s", method, path, answer, t)
	}
	d := json.NewDecoder(strings.NewReader(answer))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		b.Errorf("%s %s: %v", method, path, err)
	}
}

func get[T any](b *bench, path string) (out T) {
	b.Helper()
	b.call("GET", path, nil, 200, &out)
	return out
}

func (b *bench) post(path string, body any) (out Project) {
	b.Helper()
	b.call("POST", path, body, 200, &out)
	return out
}

func (b *bench) fails(method, path string, body any, status int, code string) ErrorDetails {
	b.Helper()
	var out ErrorResponse
	b.call(method, path, body, status, &out)
	if out.Error.Code != code || out.Error.Message == "" || out.Error.Fields == nil {
		b.Errorf("%s %s: got %+v", method, path, out.Error)
	}
	return out.Error
}

func (b *bench) create(brief string) Project {
	b.Helper()
	var p Project
	b.call("POST", "/api/projects", request(brief), 201, &p)
	return p
}

func request(brief string) CreateProjectRequest {
	return CreateProjectRequest{
		Name: "Todo app", Work: WorkSettings{Mission: brief}, Notes: "mine", Source: SourceRequest{Kind: project.SourceNew},
		Agents: Agents{Planner: simulated.Name, Implementer: simulated.Name, Reviewer: simulated.Name},
	}
}

// settle waits until the project needs a human.
func (b *bench) settle(id string) Project {
	b.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if b.engine.Busy(id) {
			continue
		}
		if p := get[Project](b, "/api/projects/"+id); p.RunState != project.StateActive {
			return p
		}
	}
	b.Fatal("the project takes too long")
	return Project{}
}

// connect opens a stream of live events, and returns the id that it starts after.
func (b *bench) connect(lastID string) (start string, body io.ReadCloser, lines *bufio.Scanner) {
	b.Helper()
	r, err := http.NewRequestWithContext(b.Context(), "GET", b.url+"/api/events", nil)
	if err != nil {
		b.Fatal(err)
	}
	if lastID != "" {
		r.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		b.Fatal(err)
	}
	if t := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || t != "text/event-stream" {
		b.Fatalf("got %d, %s", resp.StatusCode, t)
	}
	lines = bufio.NewScanner(resp.Body)
	lines.Scan()
	start, ok := strings.CutPrefix(lines.Text(), "id: ")
	// Browsers only remember the id once an empty line has followed.
	if !ok || !lines.Scan() || lines.Text() != "" {
		b.Fatalf("the stream starts with %q, %q", start, lines.Text())
	}
	return start, resp.Body, lines
}

// stream reads live events until the test ends.
func (b *bench) stream(lastID string) <-chan message {
	b.Helper()
	_, body, lines := b.connect(lastID)
	out := make(chan message, 1000)
	go func() {
		defer body.Close()
		defer close(out)
		var m message
		for lines.Scan() {
			field, value, _ := strings.Cut(lines.Text(), ": ")
			switch field {
			case "id":
				m.id = value
			case "data":
				_ = json.Unmarshal([]byte(value), &m.LiveEvent)
				out <- m
			case "":
				if value == "keep-alive" {
					out <- message{}
				}
			}
		}
	}()
	return out
}

type message struct {
	id string
	LiveEvent
}

func (b *bench) receive(from <-chan message) message {
	b.Helper()
	select {
	case m, ok := <-from:
		if !ok {
			b.Fatal("the stream ended")
		}
		return m
	case <-time.After(10 * time.Second):
		b.Fatal("no event")
	}
	return message{}
}

func TestWholeProject(t *testing.T) {
	b := newBench(t, true)
	live := b.stream("")
	p := b.create("Build a todo list")
	base := "/api/projects/" + p.ID
	if p.Name != "Todo app" || p.Notes != "mine" || p.Delivery.Kind != project.DeliveryNone || p.Source.WorkBranch != "main" || !strings.Contains(p.Folder, "/projects/todo-app-") {
		t.Errorf("created %+v", p)
	}
	if m := b.receive(live); m.ProjectID != p.ID || m.Type != project.EventCreated {
		t.Errorf("first event %+v", m)
	}

	for p = b.settle(p.ID); p.Phase == project.PhasePlanning; p = b.settle(p.ID) {
		if !slices.Contains(p.AllowedActions, project.ActionAnswers) {
			t.Fatalf("allowed: %v", p.AllowedActions)
		}
		round := p.Rounds[len(p.Rounds)-1]
		body := AnswersRequest{Round: round.Number, Answers: map[string]string{round.Questions[0].ID: "Me"}}
		b.post(base+"/answers", body)
		b.fails("POST", base+"/answers", body, 409, "conflict")
	}
	document := p.Revisions[0].Documents[1].Path
	if p.Phase != project.PhaseApproval || len(p.Rounds) == 0 || p.Rounds[0].Questions[0].Answer != "Me" || p.Rounds[0].AnsweredAt == nil {
		t.Fatalf("got %+v", p)
	}
	resp, text := b.do("GET", base+"/designs/1/"+document, "")
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") || resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(text, "# ") {
		t.Errorf("document: %d %v %s", resp.StatusCode, resp.Header, text)
	}

	b.post(base+"/feedback", FeedbackRequest{Revision: 1, Comments: []CommentRequest{{Document: document, Body: "Use SQLite"}, {Body: "Simplify"}}})
	p = b.settle(p.ID)
	if len(p.Revisions) != 2 || p.Revisions[0].Decision != project.DecisionChangesRequested || len(p.Revisions[0].Comments) != 2 {
		t.Fatalf("revisions %+v", p.Revisions)
	}
	for _, c := range p.Revisions[0].Comments {
		if c.ResponseAction == "" || c.ResponseNote == "" || c.ResponseRevision != 2 {
			t.Errorf("comment %+v", c)
		}
	}
	b.fails("POST", base+"/approve", ApproveRequest{Revision: 1}, 409, "conflict")
	b.fails("POST", base+"/approve", ApproveRequest{Revision: 2}, 409, "conflict")
	b.post(base+"/approve", ApproveRequest{Revision: 2, Hashes: p.Revisions[1].Hashes})
	p = b.settle(p.ID)
	if p.Phase != project.PhaseCompleted || len(p.Builds) != 1 || p.Builds[0].FinishedAt == nil || len(p.Tasks) != 3 || p.CurrentRun != nil || len(p.AllowedActions) != 0 || !slices.Equal(p.AllowedOperations, []project.WorkOperation{project.StartWork}) {
		t.Fatalf("got %+v", p)
	}

	// Totals agree everywhere.
	runs := get[[]Run](b, base+"/runs")
	var cost float64
	for _, r := range runs {
		if r.CostUSD == nil || r.DurationMS == nil || r.StartedAt == nil || r.InputTokens == nil {
			t.Fatalf("run %+v", r)
		}
		cost += *r.CostUSD
	}
	if p.Usage.Turns != len(runs) || !p.Usage.Simulated || p.Usage.CostUSD < cost-1e-6 || p.Usage.CostUSD > cost+1e-6 || p.UsageByAgent[simulated.Name] != p.Usage || p.UsageByRole["planner"].Turns == 0 {
		t.Errorf("usage %+v of %d runs for %v", p.Usage, len(runs), cost)
	}
	list := get[[]ProjectSummary](b, "/api/projects")
	if len(list) != 1 || list[0].Usage != p.Usage || list[0].TasksTotal != 3 || list[0].TasksFinished != 3 || list[0].HasIssues {
		t.Errorf("list %+v", list)
	}

	if len(p.BuildReviews) != 1 || p.BuildReviews[0].AfterTask != 3 || p.BuildReviews[0].Stage != project.StageCleanup || p.BuildReviews[0].Usage.Turns != 2 {
		t.Fatalf("build reviews %+v", p.BuildReviews)
	}
	task := get[TaskDetails](b, base+"/tasks/2")
	if task.Number != 2 || task.Document == "" || task.Commit == "" || len(task.Iterations) != 2 || task.Usage.Turns == 0 {
		t.Errorf("task %+v", task)
	}
	if i := task.Iterations[0]; i.Stage != project.StageCorrectness || i.Implementer == nil || len(i.Reviewers) != 1 || len(i.Findings) == 0 || i.Findings[0].ResponseAction == "" {
		t.Errorf("iteration %+v", i)
	}
	history := get[[]HistoryEntry](b, base+"/history")
	if history[0].Round == nil || !slices.ContainsFunc(history, func(h HistoryEntry) bool { return h.Revision != nil }) || history[len(history)-1].Iteration == nil {
		t.Errorf("history %+v", history)
	}

	if got := get[RunDetails](b, "/api/runs/"+runs[0].ID); got.Prompt == "" {
		t.Error("no prompt")
	}
	run := runs[0]
	if run.Task != 0 || run.Kind != project.RunEvaluate || run.Build != 1 || p.Work.Batches[0].Candidate != p.Tasks[len(p.Tasks)-1].Commit || p.Work.Batches[0].Verdict != project.VerdictPass {
		t.Errorf("run %+v", run)
	}
	resp, log := b.do("GET", "/api/runs/"+run.ID+"/log", "")
	if next := resp.Header.Get("X-Next-Offset"); log == "" || next != strconv.Itoa(len(log)) || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("log %q, next %s", log, next)
	}
	if _, rest := b.do("GET", "/api/runs/"+run.ID+"/log?offset=3", ""); rest != log[3:] {
		t.Errorf("the rest of the log is %q", rest)
	}

	// The timeline, page by page, is what was streamed.
	var events []Event
	for page := get[[]Event](b, base+"/events"); len(page) > 0; {
		events = append(events, page...)
		page = get[[]Event](b, fmt.Sprintf("%s/events?before=%d", base, page[len(page)-1].ID))
	}
	slices.Reverse(events)
	for _, e := range events[1:] {
		if m := b.receive(live); m.id != strconv.FormatInt(e.ID, 10) || m.Type != e.Type {
			t.Fatalf("streamed %+v instead of %+v", m, e)
		}
	}
}

func TestActions(t *testing.T) {
	b := newBench(t, false)
	p := b.create("x")
	base := "/api/projects/" + p.ID
	if p := b.post(base+"/pause", struct{}{}); p.RunState != project.StatePaused {
		t.Errorf("paused: %s", p.RunState)
	}
	if p := b.post(base+"/resume", struct{}{}); p.RunState != project.StateActive {
		t.Errorf("resumed: %s", p.RunState)
	}
	// Retry needs a failure.
	s, err := b.store.Snapshot(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := project.Advance(s, project.Next(s), project.Outcome{Now: time.Now(), Result: project.Failed{Kind: project.FailureFatal, Message: "Broken."}})
	if err == nil {
		err = b.store.Commit(t.Context(), p.ID, c)
	}
	if err != nil {
		t.Fatal(err)
	}
	if p := get[Project](b, base); p.Error != "Broken." || p.RunState != project.StateFailed {
		t.Errorf("failed: %+v", p)
	}
	if p := b.post(base+"/retry", RetryRequest{Guidance: "Try this"}); p.RunState != project.StateActive || p.Error != "" {
		t.Errorf("retried: %+v", p)
	}

	var edited Project
	b.call("PATCH", base, map[string]string{"notes": "new"}, 200, &edited)
	if edited.Name != "Todo app" || edited.Notes != "new" {
		t.Errorf("edited: %+v", edited)
	}
	if e := b.fails("PATCH", base, map[string]string{"name": " "}, 400, "invalid"); e.Fields["name"] == "" {
		t.Errorf("got %+v", e)
	}

	if p := b.post(base+"/cancel", struct{}{}); p.Phase != project.PhaseCancelled {
		t.Errorf("cancelled: %s", p.Phase)
	}
	for _, name := range []string{"answers", "approve", "feedback", "pause", "resume", "discard_work", "retry", "cancel", "work"} {
		b.fails("POST", base+"/"+name, struct{}{}, 409, "conflict")
		b.fails("POST", "/api/projects/x/"+name, struct{}{}, 404, "not_found")
	}
}

func TestDesignLeftToTheOwner(t *testing.T) {
	t.Parallel()
	b := newBench(t, true)
	req := request("Save notes [sim:scope]")
	req.Work.Delegated = true
	var p Project
	b.call("POST", "/api/projects", req, 201, &p)
	for p = b.settle(p.ID); p.Phase == project.PhasePlanning; p = b.settle(p.ID) {
		b.post("/api/projects/"+p.ID+"/answers", AnswersRequest{Round: len(p.Rounds)})
	}
	if p.Phase != project.PhaseApproval || p.Work.Batches[0].Escalation != "Review the proposed scope." {
		t.Errorf("%s %s: %+v", p.Phase, p.Error, p.Work.Batches[0])
	}
}

func TestLiftHold(t *testing.T) {
	b := newBench(t, false)
	p := b.create("x")
	r := project.Run{ID: "r", ProjectID: p.ID, Build: 1, Kind: project.RunPlan, Agent: simulated.Name, Status: project.RunQueued,
		CreatedAt: time.Now(), NotBefore: time.Now().Add(time.Hour)}
	if err := b.store.CreateRun(t.Context(), r, project.Event{ProjectID: p.ID, Type: project.EventRunChanged, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	path := "/api/agents/" + simulated.Name + "/lift-hold"
	if resp, _ := b.do("POST", path, "null"); resp.StatusCode != 400 {
		t.Errorf("without an object: %d", resp.StatusCode)
	}
	b.fails("POST", "/api/agents/x/lift-hold", struct{}{}, 404, "not_found")
	if until := get[Project](b, "/api/projects/"+p.ID).CurrentRun.NotBefore; until == nil || !until.After(time.Now()) {
		t.Errorf("held until %v before the hold is lifted", until)
	}
	for range 2 { // it does no harm if there is no hold anymore
		b.call("POST", path, struct{}{}, 200, &struct{}{})
	}
	if until := get[Project](b, "/api/projects/"+p.ID).CurrentRun.NotBefore; until == nil || until.After(time.Now()) {
		t.Errorf("held until %v", until)
	}
}

func TestMetaAndEmptyLists(t *testing.T) {
	b := newBench(t, false)
	m := get[Meta](b, "/api/meta")
	if len(m.Agents) != 1 || m.Agents[0] != (AgentStatus{Name: simulated.Name, Available: true, TestOnly: true}) || m.Defaults.Planner != simulated.Name || m.HasGitHubToken {
		t.Errorf("got %+v", m)
	}
	if _, text := b.do("GET", "/api/projects", ""); text != "[]\n" {
		t.Errorf("no projects: %s", text)
	}
	p := b.create("x")
	_, text := b.do("GET", "/api/projects/"+p.ID, "")
	for _, list := range []string{"rounds", "revisions", "tasks"} {
		if !strings.Contains(text, `"`+list+`":[]`) {
			t.Errorf("%s: %s", list, text)
		}
	}
	for _, path := range []string{"runs", "history"} {
		if _, text := b.do("GET", "/api/projects/"+p.ID+"/"+path, ""); text != "[]\n" {
			t.Errorf("%s: %s", path, text)
		}
	}
}

func TestErrors(t *testing.T) {
	b := newBench(t, false)
	p := b.create("x")
	base := "/api/projects/" + p.ID
	for _, path := range []string{
		"/api/projects/x", "/api/projects/x/runs", "/api/projects/x/history", "/api/projects/x/events", base + "/tasks/1", base + "/tasks/x",
		base + "/designs/1/overview.md", base + "/designs/x/overview.md", "/api/runs/x", "/api/runs/x/log", "/api/unknown", "/api/",
	} {
		b.fails("GET", path, nil, 404, "not_found")
	}
	b.fails("DELETE", base, nil, 404, "not_found")
	// The body of a GET request is not read, not even for parameters.
	form := "--b\r\nContent-Disposition: form-data; name=\"before\"\r\n\r\nx\r\n--b--\r\n"
	if resp, _ := b.do("GET", base+"/events", form, "Content-Type", "multipart/form-data; boundary=b"); resp.StatusCode != 200 {
		t.Errorf("a GET request with a form: %d", resp.StatusCode)
	}
	for path, field := range map[string]string{base + "/events?before=x": "before", "/api/runs/x/log?offset=-1": "offset"} {
		if e := b.fails("GET", path, nil, 400, "invalid"); e.Fields[field] == "" {
			t.Errorf("%s: %+v", path, e)
		}
	}
	if e := b.fails("POST", "/api/projects", struct{}{}, 400, "invalid"); e.Fields["name"] == "" || e.Fields["source.kind"] == "" || e.Fields["agents.planner"] == "" {
		t.Errorf("got %+v", e)
	}
	for body, message := range map[string]string{
		``: "empty", `{`: "unexpected EOF", `{} {}`: "follows", `{"nme": "x"}`: `unknown field "nme"`, `{"name": 1}`: "number",
		`{"notes": "` + strings.Repeat("x", maxBody) + `"}`: "larger than 8 MB",
	} {
		resp, text := b.do("POST", "/api/projects", body)
		var e ErrorResponse
		if err := json.Unmarshal([]byte(text), &e); err != nil || resp.StatusCode != 400 || e.Error.Code != "invalid" || !strings.Contains(e.Error.Message, message) {
			t.Errorf("%.20s: %d %s", body, resp.StatusCode, text)
		}
	}
	for _, body := range []string{"null", "[]", "1"} {
		for _, name := range []string{"pause", "cancel"} {
			if resp, text := b.do("POST", base+"/"+name, body); resp.StatusCode != 400 {
				t.Errorf("%s with %s: %d %s", name, body, resp.StatusCode, text)
			}
		}
	}
	if s := get[Project](b, base).RunState; s != project.StateActive {
		t.Errorf("the project is %s", s)
	}

	b.store.err = errors.New("secret detail")
	if e := b.fails("GET", "/api/projects", nil, 500, "internal"); strings.Contains(e.Message, "secret") {
		t.Errorf("got %+v", e)
	}
	if !strings.Contains(b.log.String(), "secret detail") {
		t.Errorf("logged %s", b.log.String())
	}
}

func TestGuard(t *testing.T) {
	b := newBench(t, false)
	body, err := json.Marshal(request("x"))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		method string
		header []string
		status int
	}{
		"plain":          {"POST", nil, 201},
		"own origin":     {"POST", []string{"Origin", b.url}, 201},
		"localhost":      {"POST", []string{"Host", "localhost:" + b.port, "Origin", "http://localhost:" + b.port}, 201},
		"charset":        {"POST", []string{"Content-Type", "application/json; charset=utf-8"}, 201},
		"read":           {"GET", nil, 200},
		"foreign host":   {"GET", []string{"Host", "evil.example:" + b.port}, 403},
		"similar host":   {"GET", []string{"Host", "localhost.evil.example:" + b.port}, 403},
		"other port":     {"GET", []string{"Host", "localhost:1"}, 403},
		"no port":        {"GET", []string{"Host", "localhost"}, 403},
		"foreign origin": {"POST", []string{"Origin", "http://evil.example"}, 403},
		"null origin":    {"POST", []string{"Origin", "null"}, 403},
		"other service":  {"POST", []string{"Origin", "http://localhost:1"}, 403},
		"form":           {"POST", []string{"Content-Type", "application/x-www-form-urlencoded"}, 403},
		"text":           {"POST", []string{"Content-Type", "text/plain"}, 403},
		"no type":        {"POST", []string{"Content-Type", ""}, 403},
	} {
		resp, text := b.do(c.method, "/api/projects", string(body), c.header...)
		if resp.StatusCode != c.status || (c.status == 403) != strings.Contains(text, `"code":"forbidden"`) {
			t.Errorf("%s: got %d %s", name, resp.StatusCode, text)
		}
		for h := range resp.Header {
			if strings.HasPrefix(h, "Access-Control-") {
				t.Errorf("%s: sent %s", name, h)
			}
		}
	}
	if resp, text := b.do("GET", "/api/meta", "", "Host", "evil.example"); resp.StatusCode != 403 || !strings.Contains(text, `"code":"forbidden"`) {
		t.Errorf("meta: got %d %s", resp.StatusCode, text)
	}
}

func TestLiveEvents(t *testing.T) {
	b := newBench(t, false)
	p := b.create("x")
	live := b.stream("") // starts from now
	// This one loses the connection before the first event.
	start, lost, _ := b.connect("")
	lost.Close()
	b.post("/api/projects/"+p.ID+"/pause", struct{}{})
	paused := b.receive(live)
	if paused.Type != project.EventPaused || paused.ProjectID != p.ID {
		t.Errorf("got %+v", paused)
	}
	// Nothing that happens while disconnected is missed, however much.
	var want []project.EventType
	for range 120 {
		b.post("/api/projects/"+p.ID+"/resume", struct{}{})
		b.post("/api/projects/"+p.ID+"/pause", struct{}{})
		want = append(want, project.EventResumed, project.EventPaused)
	}
	for _, c := range []struct {
		id   string
		want []project.EventType
	}{{paused.id, want}, {start, append([]project.EventType{project.EventPaused}, want...)}} {
		again := b.stream(c.id)
		for i, w := range c.want {
			if m := b.receive(again); m.Type != w {
				t.Fatalf("event %d after %s is %+v", i, c.id, m)
			}
		}
	}
	// An id from another database doesn't make the stream wait for it.
	other := b.stream("999999")
	b.create("y")
	if m := b.receive(other); m.Type != project.EventCreated {
		t.Errorf("got %+v", m)
	}
	if resp, _ := b.do("GET", "/api/events", "", "Last-Event-ID", "x"); resp.StatusCode != 400 {
		t.Errorf("a bad id: %d", resp.StatusCode)
	}
	// This would wait for the end of a stream.
	if resp, _ := b.do("HEAD", "/api/events", ""); resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("HEAD: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := b.do("GET", "/api/meta", ""); resp.StatusCode != 200 {
		t.Errorf("after HEAD: %d", resp.StatusCode)
	}
}

// stuckWriter is a connection to a browser that has stopped reading.
type stuckWriter struct {
	http.ResponseWriter
	writing, expired chan struct{}
}

func (s *stuckWriter) Write([]byte) (int, error) {
	close(s.writing)
	<-s.expired
	return 0, os.ErrDeadlineExceeded
}

func (s *stuckWriter) SetWriteDeadline(t time.Time) error {
	if !t.After(time.Now()) {
		close(s.expired)
	}
	return nil
}

func TestShutdownEndsStuckStream(t *testing.T) {
	b := newBench(t, false)
	r := httptest.NewRequest("GET", b.url+"/api/events", nil)
	w := &stuckWriter{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		b.handler.ServeHTTP(w, r)
	}()
	<-w.writing
	b.shutdown()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the stream is still waiting for the browser")
	}
}

func TestKeepAlive(t *testing.T) {
	old := keepAlive
	keepAlive = 10 * time.Millisecond
	t.Cleanup(func() { keepAlive = old })
	b := newBench(t, false)
	live := b.stream("")
	for range 2 {
		if m := b.receive(live); m.id != "" {
			t.Errorf("got %+v", m)
		}
	}
	// An open stream ends with the server. The cleanup checks that it can stop.
	b.shutdown()
	for range live {
	}
}

func TestUI(t *testing.T) {
	b := newBench(t, false)
	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", 200, "<title>app</title>"},
		{"/index.html", 200, "<title>app</title>"},
		{"/projects/x", 200, "<title>app</title>"},
		{"/projects/v1.2", 200, "<title>app</title>"},
		{"/assets/app-1a.js", 200, "console.log(1)"},
		{"/assets/missing.js", 404, ""},
	} {
		resp, text := b.do("GET", tc.path, "")
		if resp.StatusCode != tc.status || !strings.Contains(text, tc.body) || tc.status == 404 && strings.Contains(text, "<title>") {
			t.Errorf("%s: got %d %q", tc.path, resp.StatusCode, text)
		}
		if tc.path == "/" && !strings.Contains(resp.Header.Get("Content-Security-Policy"), "img-src 'self' data:;") {
			t.Errorf("headers %v", resp.Header)
		}
	}
	if resp, _ := b.do("POST", "/", "{}"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /: got %d", resp.StatusCode)
	}
}

func TestUINotBuilt(t *testing.T) {
	w := httptest.NewRecorder()
	uiHandler(fstest.MapFS{".gitkeep": {}}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "make build") {
		t.Errorf("got %d %q", w.Code, w.Body)
	}
}

func TestDeliveryPreview(t *testing.T) {
	b := newBench(t, false)
	req := request("x")
	req.Source = SourceRequest{Kind: project.SourceGit, URL: "https://github.com/o/r.git"}
	var preview DeliveryPreview
	b.call("POST", "/api/delivery-preview", req, 200, &preview)
	if preview.Kind != project.DeliveryDryRun || preview.Repository != "o/r" {
		t.Fatalf("preview %+v", preview)
	}
	req.Agents = Agents{Planner: "claude", Implementer: "claude", Reviewer: "codex"}
	b.call("POST", "/api/delivery-preview", req, 200, &preview)
	if preview.Kind != project.DeliveryLocalBranch || preview.Repository != "o/r" {
		t.Fatalf("local preview %+v", preview)
	}
	req.PullRequest = true
	b.call("POST", "/api/delivery-preview", req, 200, &preview)
	if preview.Kind != project.DeliveryPullRequest || preview.Repository != "o/r" {
		t.Fatalf("pull request preview %+v", preview)
	}
}

func ownWork(version int, brief string) WorkRequest {
	return WorkRequest{Version: version, Operation: project.StartWork, Settings: WorkSettings{Mission: brief}}
}

func TestLaterBuild(t *testing.T) {
	t.Parallel()
	b := newBench(t, true)
	p := b.create("Initial feature")
	base := "/api/projects/" + p.ID
	repo := filepath.Join(p.Folder, "repo")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	next := ownWork(p.Version, "Add reminders")
	b.fails("POST", base+"/work", next, 409, "conflict")
	var first Build
	var accepted Batch
	var oldText, oldTask string
	for build := 1; build <= 2; build++ {
		if build == 2 {
			b.fails("POST", base+"/cancel", struct{}{}, 409, "conflict")
		}
		for round := 1; round <= 2; round++ {
			p = b.settle(p.ID)
			n := 2*(build-1) + round
			if p.Phase != project.PhasePlanning || len(p.Rounds) != n || p.Rounds[n-1].Number != n {
				t.Fatalf("round %d: %s %s, %d rounds", n, p.Phase, p.Error, len(p.Rounds))
			}
			b.post(base+"/answers", AnswersRequest{Round: n})
		}
		p = b.settle(p.ID)
		if p.Phase != project.PhaseApproval || len(p.Revisions) != build {
			t.Fatalf("review: %s %s", p.Phase, p.Error)
		}
		approval := ApproveRequest{Revision: build, Hashes: p.Revisions[build-1].Hashes}
		if build == 2 {
			// The approved revision and the build number can differ.
			b.post(base+"/feedback", FeedbackRequest{Revision: 2, Comments: []CommentRequest{{Body: "Allow weekly reminders"}}})
			p = b.settle(p.ID)
			if len(p.Revisions) != 3 || p.Revisions[1].Comments[0].ResponseRevision != 3 {
				t.Fatal("feedback did not carry into the revised design")
			}
			b.fails("POST", base+"/approve", approval, 409, "conflict")
			approval = ApproveRequest{Revision: 3, Hashes: p.Revisions[2].Hashes}
			file := filepath.Join(repo, "scratch.txt")
			if err := os.WriteFile(file, []byte("mine"), 0600); err != nil {
				t.Fatal(err)
			}
			b.fails("POST", base+"/approve", approval, 409, "conflict")
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}
		b.post(base+"/approve", approval)
		p = b.settle(p.ID)
		if p.Phase != project.PhaseCompleted || len(p.Builds) != build || len(p.Tasks) != 3*build {
			t.Fatalf("build %d: %s %s (%d tasks)", build, p.Phase, p.Error, len(p.Tasks))
		}
		got, work := p.Builds[build-1], p.Work.Batches[build-1]
		if got.Number != build || work.Build != build || work.Candidate == "" || work.Candidate != git("rev-parse", "HEAD") || work.Candidate != p.Tasks[3*build-1].Commit || work.Base != git("rev-parse", "HEAD~4") || git("branch", "--show-current") != "main" {
			t.Fatalf("commit range: %+v, %+v", got, work)
		}
		_, text := b.do("GET", base+"/designs/1/overview.md", "")
		task := get[TaskDetails](b, base+"/tasks/1")
		if build == 1 {
			first, accepted, oldText, oldTask = got, work, text, task.Document
			b.fails("POST", base+"/work", ownWork(p.Version, "  "), 400, "invalid")
			b.fails("POST", base+"/work", next, 409, "conflict") // from before the build
			next.Version = p.Version
			file := filepath.Join(repo, "simulated", "task-1.md")
			original, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("mine"), 0600); err != nil {
				t.Fatal(err)
			}
			b.fails("POST", base+"/work", next, 409, "conflict")
			if read, _ := os.ReadFile(file); string(read) != "mine" {
				t.Fatal("edits lost")
			}
			if err := os.WriteFile(file, original, 0600); err != nil {
				t.Fatal(err)
			}
			p = b.post(base+"/work", next)
			if p.RunState != project.StateActive || p.HasIssues || len(p.Work.Batches) != 2 || p.Work.Batches[1].Settings.Mission != next.Settings.Mission {
				t.Fatalf("continued: %s %s", p.Phase, p.Error)
			}
			b.fails("POST", base+"/work", next, 409, "conflict")
			continue
		}
		if p.Builds[0].Brief != first.Brief || p.Work.Batches[0].Candidate != accepted.Candidate || work.Base != accepted.Candidate || text != oldText || task.Document != oldTask {
			t.Fatal("earlier build changed")
		}
		if !strings.Contains(get[TaskDetails](b, base+"/tasks/4").Document, "task-4.md") {
			t.Error("new task reads the old document")
		}
		if !strings.Contains(git("show", "HEAD:docs/architecture/todo-app/overview.md"), next.Settings.Mission) {
			t.Error("new design missing")
		}
		if list := get[[]ProjectSummary](b, "/api/projects"); len(list) != 1 || list[0].TasksTotal != 3 || list[0].TasksFinished != 3 {
			t.Errorf("project progress %+v", list)
		}
		b.fails("POST", base+"/work", next, 409, "conflict")
	}

	if p.TasksTotal != 3 || p.TasksFinished != 3 || p.Tasks[0].Build != 1 || p.Tasks[3].Build != 2 {
		t.Fatalf("wrong build progress: %+v", p.Tasks)
	}
	plans := map[string]bool{}
	for _, h := range get[[]HistoryEntry](b, base+"/history") {
		if h.Round == nil && h.Revision == nil {
			continue
		}
		if h.Planner == nil || h.Planner.Kind != project.RunPlan || plans[h.Planner.ID] {
			t.Fatalf("missing or repeated planner: %+v", h)
		}
		plans[h.Planner.ID] = true
	}
	if len(plans) != 7 {
		t.Fatalf("got %d planner turns", len(plans))
	}
	second := p.Work.Batches[1]
	b.post(base+"/work", ownWork(p.Version, "Add search"))
	p = b.settle(p.ID)
	if len(p.Builds) != 3 || p.Builds[1].Revision != 3 || p.Work.Batches[2].Base != second.Candidate {
		t.Fatalf("third build did not start at the second result: %+v", p.Builds)
	}
	_, approved := b.do("GET", base+"/designs/3/overview.md", "")
	if !strings.Contains(approved, "Allow weekly reminders") {
		t.Error("second build's approved design is missing")
	}
}
