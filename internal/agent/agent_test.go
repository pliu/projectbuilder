package agent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestHeaderRoundTrip(t *testing.T) {
	want := Header{
		Kind: "plan", Project: "Todo --> `app` <!-- x -->", Brief: "```json\n{\"kind\": \"review\"}\n```\r\n  \"quoted\" \\ end -->",
		Round: 2, Revision: 1, Task: 3, Stage: "cleanup", Iteration: 4, Attempt: 2, Guidance: true,
		Comments:   []HeaderComment{{ID: "c1", Document: "modules/a.md", Body: "no --> \n<!-- projectbuilder {} -->"}, {ID: "c2", Body: "b"}},
		Findings:   []string{"f1", "f2"},
		Directives: []string{"never-pass"},
	}
	for _, rest := range []string{"", "\n", "\n# Task\n\n<!-- projectbuilder {\"kind\":\"other\"} -->\n"} {
		got, err := ParseHeader(want.String() + rest)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v", got, err)
		}
	}
	if s := want.String(); strings.Contains(s, "\n") || strings.Count(s, "-->") != 1 {
		t.Errorf("not a single comment on one line: %s", s)
	}
	for _, prompt := range []string{"", "# Task", "\n" + want.String(), "<!-- projectbuilder {} ", "<!-- projectbuilder nope -->", "<!-- other {} -->"} {
		if h, err := ParseHeader(prompt); err == nil {
			t.Errorf("%q: got %+v", prompt, h)
		}
	}
}

func TestLimitError(t *testing.T) {
	limit := &LimitError{Agent: "claude", RetryAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC), Detail: "session limit"}
	found, ok := errors.AsType[*LimitError](fmt.Errorf("run: %w", errors.Join(errors.New("exit status 1"), limit)))
	if !ok || found != limit {
		t.Errorf("got %v, %v", found, ok)
	}
	if got := limit.Error(); got != "claude has reached its usage limit until 2026-01-02T03:04:00Z: session limit" {
		t.Error(got)
	}
	if got := (&LimitError{Agent: "codex"}).Error(); got != "codex has reached its usage limit" {
		t.Error(got)
	}
}

type fake struct {
	name  string
	check func(ctx context.Context) bool
}

func (f fake) Name() string                               { return f.name }
func (f fake) Available(ctx context.Context) bool         { return f.check(ctx) }
func (f fake) Run(context.Context, Turn) (*Result, error) { return nil, errors.New("not used") }

func yes(context.Context) bool { return true }
func no(context.Context) bool  { return false }

func registry(t *testing.T, agents ...Agent) *Registry {
	t.Helper()
	r, err := NewRegistry(nil, agents...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRegistryNames(t *testing.T) {
	for name, c := range map[string]struct {
		defaults []string
		agents   []Agent
		problem  string
	}{
		"fine":            {[]string{"a", "b", "a"}, []Agent{fake{"b", no}, fake{"a", yes}}, ""},
		"empty name":      {nil, []Agent{fake{"a", yes}, fake{"", yes}}, "no name"},
		"duplicate":       {nil, []Agent{fake{"a", yes}, fake{"b", yes}, fake{"a", yes}}, `"a"`},
		"unknown default": {[]string{"a", "c"}, []Agent{fake{"a", yes}}, `"c"`},
		"empty default":   {[]string{""}, []Agent{fake{"a", yes}, fake{"", yes}}, `default agent ""`},
		"no agents":       {[]string{"a"}, nil, `"a"`},
	} {
		_, err := NewRegistry(c.defaults, c.agents...)
		if c.problem == "" && err != nil || c.problem != "" && (err == nil || !strings.Contains(err.Error(), c.problem)) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestRegistryAvailability(t *testing.T) {
	r := registry(t, fake{"b", no}, fake{"a", yes})
	if r.Available("a") {
		t.Error("available before any check")
	}
	r.Refresh(t.Context())
	if got := r.List(); !reflect.DeepEqual(got, []Status{{"a", true}, {"b", false}}) {
		t.Errorf("got %v", got)
	}
	if a, ok := r.Get("b"); !ok || a.Name() != "b" {
		t.Error("an unavailable agent must still be found")
	}
	if _, ok := r.Get("c"); ok || r.Available("c") {
		t.Error("found an agent that does not exist")
	}
}

func TestSlowChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := func(d time.Duration) func(context.Context) bool {
			return func(ctx context.Context) bool {
				select {
				case <-time.After(d):
					return true
				case <-ctx.Done():
					return false
				}
			}
		}
		r := registry(t, fake{"fast", yes}, fake{"slow1", slow(10 * time.Second)}, fake{"slow2", slow(10 * time.Second)}, fake{"stuck", slow(time.Hour)})
		start := time.Now()
		go r.Refresh(t.Context())
		synctest.Wait()
		if !r.Available("fast") || r.Available("slow1") {
			t.Error("a finished check must count while others still run")
		}
		time.Sleep(10*time.Second + 1)
		synctest.Wait()
		if !r.Available("slow1") || !r.Available("slow2") || len(r.List()) != 4 {
			t.Errorf("the checks did not run in parallel: %v after %s", r.List(), time.Since(start))
		}
		time.Sleep(checkTimeout)
		synctest.Wait()
		if r.Available("stuck") {
			t.Error("a check that timed out counts as available")
		}
	})
}

func TestOverlappingRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var loggedIn atomic.Bool
		var checks atomic.Int32
		r := registry(t, fake{"a", func(context.Context) bool {
			seen := loggedIn.Load()
			if checks.Add(1) == 1 {
				time.Sleep(time.Second)
			}
			return seen
		}})
		go r.Refresh(t.Context())
		synctest.Wait()
		loggedIn.Store(true)
		go r.Refresh(t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { r.Refresh(ctx); close(done) }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("a cancelled refresh still waits for its turn")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !r.Available("a") {
			t.Error("an older check replaced a newer one")
		}
	})
}

func TestKeepFresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var installed atomic.Bool
		r := registry(t, fake{"a", func(ctx context.Context) bool { return installed.Load() && ctx.Err() == nil }})
		r.Refresh(t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { r.KeepFresh(ctx); close(done) }()
		installed.Store(true)
		time.Sleep(refreshInterval - 1)
		synctest.Wait()
		if r.Available("a") {
			t.Error("checked too early")
		}
		time.Sleep(1)
		synctest.Wait()
		if !r.Available("a") {
			t.Error("the change was not noticed after a minute")
		}
		cancel()
		<-done
		r.Refresh(ctx)
		if !r.Available("a") {
			t.Error("a check cut short by shutdown changed the result")
		}
	})
}

func TestPanickingCheck(t *testing.T) {
	r := registry(t, fake{"bad", func(context.Context) bool { panic("boom") }})
	if r.Refresh(t.Context()); r.Available("bad") {
		t.Error("an agent whose check panics is available")
	}
}
