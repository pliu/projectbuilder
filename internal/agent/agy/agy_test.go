package agy

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/cli/clitest"
)

func TestTurns(t *testing.T) {
	f := clitest.New(t, Name, `cat <<'END'
{"event":"init","conversation_id":"test","init":{"model":"gemini-4-neon-xhigh"}}
{"event":"step_update","step_update":{"step_type":"user_input","state":"DONE","text_delta":"do not echo"}}
{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"Checking"}}
{"event":"step_update","step_update":{"step_type":"agent_response","state":"DONE","text_delta":" now."}}
{"event":"step_update","step_update":{"step_type":"tool","state":"DONE","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"ls"},"output":"main.go"}}}
END
if [ "$CALL" = 1 ]; then
echo '{"event":"result","result":{"conversation_id":"test","status":"SUCCESS","response":"Done.","usage":{"input_tokens":100,"cache_read_tokens":40,"output_tokens":20,"thinking_tokens":15}}}'
else
echo '{"event":"result","result":{"conversation_id":"test","status":"SUCCESS","response":"Again.","usage":{"input_tokens":110,"cache_read_tokens":42,"output_tokens":25,"thinking_tokens":17}}}'
fi`)
	a := New("gemini-4-neon-xhigh")
	in, log := clitest.Turn(t)
	var started string
	in.OnSession = func(id string) error {
		if log.Len() != 0 {
			t.Error("session was not captured at init")
		}
		started = id
		return nil
	}
	in.Prompt = "line 1\n\"quoted\""
	in.ReadDirs = []string{"/design"}
	in.Effort = "high"
	r, err := a.Run(t.Context(), in)
	if started != "test" {
		t.Error("missing agy session event")
	}
	in.OnSession = nil
	if err != nil {
		t.Fatal(err)
	}
	if r.SessionID != "test" || r.Message != "Done." || r.Model != "gemini-4-neon-xhigh" || r.CostSource != agent.CostCalculated ||
		r.CostUSD == nil || math.Abs(*r.CostUSD-0.000606) > 1e-10 {
		t.Fatalf("first result: %+v", r)
	}
	if log.String() != "Checking now.\n\n> run_command {\"CommandLine\":\"ls\"}\nmain.go\n\n" {
		t.Fatal(log.String())
	}
	var prompt struct {
		Event   string
		Message struct{ Content string }
	}
	if json.Unmarshal([]byte(f.Input()), &prompt) != nil || prompt.Event != "user" || prompt.Message.Content != in.Prompt {
		t.Fatal(f.Input())
	}
	for _, want := range []string{"--input-format stream-json", "--output-format stream-json", "--no-server", "--dangerously-skip-permissions", "--add-dir /out", "--add-dir /design", "--model gemini-4-neon-xhigh"} {
		if !strings.Contains(f.Args("1"), want) {
			t.Errorf("missing %q in %s", want, f.Args("1"))
		}
	}
	if strings.Contains(f.Args("1"), "--effort") || strings.Contains(f.Args("1"), "line 1") {
		t.Fatal(f.Args("1"))
	}
	in.SessionID, in.ResumeState = r.SessionID, r.ResumeState
	r, err = a.Run(t.Context(), in)
	if err != nil || !strings.Contains(f.Args("2"), "--conversation test") || r.Usage == nil || *r.Usage != (agent.Usage{InputTokens: 10, CachedInputTokens: 2, OutputTokens: 5}) {
		t.Fatalf("resume %+v %v", r, err)
	}
}

func TestLimitAndMissingConversation(t *testing.T) {
	f := clitest.New(t, Name, `if [ "$CALL" = 1 ]; then
echo '{"event":"result","result":{"status":"ERROR","error":"conversation \"gone\" not found"}}'
else
echo '{"event":"result","result":{"status":"ERROR","conversation_id":"fresh","error":"Quota exceeded until 2027-01-02T03:04:05Z","usage":{"input_tokens":3}}}'
fi
exit 1`)
	in, _ := clitest.Turn(t)
	in.Prompt, in.FullPrompt = "Continue.", "full instructions"
	in.SessionID = "gone"
	r, err := New("custom").Run(t.Context(), in)
	limit, ok := errors.AsType[*agent.LimitError](err)
	if !ok || limit.RetryAt.Hour() != 3 || r.SessionID != "fresh" || r.CostUSD != nil || r.Usage.InputTokens != 3 || strings.Contains(f.Args("2"), "--conversation") || !strings.Contains(f.Args("2"), "--model custom") {
		t.Fatalf("%+v %v", r, err)
	}
	if !strings.Contains(f.Input(), "full instructions") {
		t.Errorf("fresh session got %q", f.Input())
	}
}

func TestQuotaKeepsOriginalConversation(t *testing.T) {
	clitest.New(t, Name, `echo '{"event":"init","conversation_id":"parent"}'
echo '{"event":"step_update","step_update":{"conversation_id":"other","step_type":"tool"}}'
echo 'RESOURCE_EXHAUSTED' >&2
exit 3`)
	in, _ := clitest.Turn(t)
	var saved []string
	in.OnSession = func(id string) error { saved = append(saved, id); return nil }
	r, err := New("gemini-4-neon-xhigh").Run(t.Context(), in)
	if _, limited := errors.AsType[*agent.LimitError](err); !limited || r.SessionID != "parent" || len(saved) != 1 || saved[0] != "parent" {
		t.Fatalf("reported %v, returned %+v, %v", saved, r, err)
	}
}

func TestIndividualQuotaReached(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		wait   time.Duration
	}{
		"result": {`echo '{"event":"result","result":{"status":"ERROR","error":"Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 57m20s."}}'
echo 'AGY_ERROR: {"status":"RESOURCE_EXHAUSTED","error_code":429,"retryable":true}' >&2
exit 3`, 57*time.Minute + 20*time.Second},
		"stderr": {`echo '{"event":"result","result":{"status":"ERROR","error":"RESOURCE_EXHAUSTED"}}'
echo 'error: Individual quota reached. Resets in 1h6m22s.' >&2
exit 3`, time.Hour + 6*time.Minute + 22*time.Second},
		"unknown reset": {`echo 'Individual quota reached. Resets in an hour.' >&2
exit 3`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			clitest.New(t, Name, tc.script)
			in, _ := clitest.Turn(t)
			before := time.Now()
			_, err := New("gemini-4-neon-xhigh").Run(t.Context(), in)
			after := time.Now()
			limit, ok := errors.AsType[*agent.LimitError](err)
			if !ok || limit.Agent != Name {
				t.Fatalf("expected agy quota hold, got %v", err)
			}
			if tc.wait == 0 {
				if !limit.RetryAt.IsZero() {
					t.Errorf("expected default cooldown, got %v", limit.RetryAt)
				}
			} else if limit.RetryAt.Before(before.Add(tc.wait)) || limit.RetryAt.After(after.Add(tc.wait)) {
				t.Errorf("expected a wait of %s, got %v", tc.wait, limit.RetryAt)
			}
		})
	}
}

func TestMissingResult(t *testing.T) {
	clitest.New(t, Name, `echo '{"event":"init","conversation_id":"open"}'`)
	in, _ := clitest.Turn(t)
	r, err := New("gemini-4-neon-xhigh").Run(t.Context(), in)
	if err == nil || r.SessionID != "open" || r.Usage != nil {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestAvailable(t *testing.T) {
	clitest.Available(t, New("gemini-4-neon-xhigh"), map[string]bool{
		"echo gemini-4-neon-xhigh": true, "echo 'Run agy login' >&2; exit 1": false,
		"echo 'not authenticated'": false, "echo 'network down'; exit 1": true,
	})
}

func TestProseDoesNotHoldQuota(t *testing.T) {
	clitest.New(t, Name, `echo '{"event":"result","result":{"status":"SUCCESS","response":"Checked rate limit middleware."}}'
 exit 1`)
	in, _ := clitest.Turn(t)
	_, err := New("gemini-4-neon-xhigh").Run(t.Context(), in)
	if _, held := errors.AsType[*agent.LimitError](err); err == nil || held {
		t.Fatalf("expected ordinary process failure, got %v", err)
	}
}

func TestResetTime(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	for detail, want := range map[string]time.Time{
		"2026-05-04T10:00:00Z ERROR: Quota exceeded until 2026-05-04T16:00:00Z":        now.Add(6 * time.Hour),
		"2026-05-04T09:59:59Z Quota exceeded, next 2026-05-04T16:00:00Z":               now.Add(6 * time.Hour),
		"2026-05-04T09:59:59Z ERROR: Quota exceeded":                                   {},
		"2026-05-04T10:00:00Z Quota exceeded. Resets at 2026-05-04T09:00:00Z":          now.Add(-time.Hour), // the engine tries again soon
		"2026-05-04T10:00:00Z Quota exceeded until 2026-05-04T16:00:00Z. Resets in 5m": now.Add(5 * time.Minute),
	} {
		if got := resetTime(detail, now); !got.Equal(want) {
			t.Errorf("%s: got %v", detail, got)
		}
	}
}
