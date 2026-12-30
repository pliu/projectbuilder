package claude

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/cli/clitest"
)

const reply = `cat <<'EOF'
{"type":"system","subtype":"init","model":"claude-opus-5-6"}
{"type":"assistant","message":{"content":[{"type":"text","text":"I'll look."},{"type":"tool_use","id":"1","name":"Bash","input":{"command":"ls","description":"List"}}]},"parent_tool_use_id":null}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"1","content":"main.go"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"2","name":"Read","input":{"file_path":"main.go"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"2","content":[{"type":"text","text":"package main"}]}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"from a subagent"}]},"parent_tool_use_id":"3"}
{"type":"user","message":{"content":"plain"}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}
EOF
`

// ending reports a cost, and tokens that grow with each call.
func ending(cost string) string {
	return `echo '{"type":"result","subtype":"success","is_error":false,"result":"Done.","total_cost_usd":` + cost + `,"modelUsage":{"a":{"inputTokens":1'$CALL',"outputTokens":2'$CALL',"cacheReadInputTokens":3'$CALL',"cacheCreationInputTokens":4'$CALL'},"b":{"inputTokens":100}}}'
`
}

func TestTurns(t *testing.T) {
	f := clitest.New(t, Name, reply+ending(`0.'$CALL'5`))
	a := New("opus")
	first, log := clitest.Turn(t)
	var reserved string
	first.OnSession = func(id string) error {
		if f.Args("1") != "" {
			t.Error("Claude launched before its session was recorded")
		}
		reserved = id
		return nil
	}
	first.Effort = "xhigh"
	first.ReadDirs = []string{"/design"}
	got, err := a.Run(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	if reserved == "" || reserved != got.SessionID {
		t.Error("Claude did not use its preassigned session")
	}
	if got.Message != "Done." || got.Model != "claude-opus-5-6" || got.CostSource != agent.CostReported || math.Abs(*got.CostUSD-0.15) > 1e-9 ||
		*got.Usage != (agent.Usage{InputTokens: 111, OutputTokens: 21, CachedInputTokens: 31, CacheWriteTokens: 41}) {
		t.Errorf("got %+v, %+v", got, got.Usage)
	}
	if want := "I'll look.\n\n> Bash: ls\nmain.go\n\n> Read: main.go\n\n"; log.String() != want {
		t.Errorf("log %q", log.String())
	}
	for _, want := range []string{"--session-id " + got.SessionID, "--model opus", "--effort xhigh", "--add-dir /out", "--add-dir /design", "--strict-mcp-config"} {
		if !strings.Contains(f.Args("1"), want) {
			t.Errorf("no %q in %s", want, f.Args("1"))
		}
	}
	if f.Input() != "do it" {
		t.Errorf("prompt %q", f.Input())
	}

	// Resume with an explicit model pin. The totals include the first turn.
	a = New("claude-opus-5-6")
	second, _ := clitest.Turn(t)
	second.Effort = "high"
	second.SessionID, second.ResumeState = got.SessionID, got.ResumeState
	again, err := a.Run(t.Context(), second)
	if err != nil || again.SessionID != got.SessionID || math.Abs(*again.CostUSD-0.1) > 1e-9 ||
		*again.Usage != (agent.Usage{InputTokens: 1, OutputTokens: 1, CachedInputTokens: 1, CacheWriteTokens: 1}) {
		t.Errorf("got %+v, %+v, %v", again, again.Usage, err)
	}
	if !strings.Contains(f.Args("2"), "--resume "+got.SessionID) || !strings.Contains(f.Args("2"), "--model claude-opus-5-6") || !strings.Contains(f.Args("2"), "--effort high") {
		t.Error(f.Args("2"))
	}
}

func TestTotalsThatStartAgain(t *testing.T) {
	clitest.New(t, Name, ending("0.2"))
	in, _ := clitest.Turn(t)
	in.SessionID, in.ResumeState = "s", `{"session":"s","cost_usd":5,"tokens":"{\"session\":\"s\",\"totals\":{\"InputTokens\":9000}}"}`
	if got, err := New("opus").Run(t.Context(), in); err != nil || *got.CostUSD != 0.2 || got.Usage.InputTokens != 111 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestFailedStart(t *testing.T) {
	clitest.New(t, Name, `echo '{"type":"result","subtype":"error_during_execution","is_error":true,"total_cost_usd":0,"modelUsage":{},"errors":["no"]}'; exit 1`)
	in, _ := clitest.Turn(t)
	in.SessionID, in.ResumeState = "s", `{"session":"s","cost_usd":0.5}`
	if got, err := New("opus").Run(t.Context(), in); err == nil || got.CostUSD != nil || got.ResumeState != in.ResumeState {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestLostConversation(t *testing.T) {
	f := clitest.New(t, Name, `if [ $CALL = 1 ]; then
echo '{"type":"result","subtype":"error_during_execution","is_error":true,"total_cost_usd":0,"errors":["No conversation found with session ID: s"],"startup_failure_reason":"resume_target_not_found"}'
exit 1; fi
`+ending("0.2"))
	in, _ := clitest.Turn(t)
	in.Prompt, in.FullPrompt = "Continue.", "full instructions"
	in.SessionID, in.ResumeState = "s", `{"session":"s","cost_usd":0.1}`
	got, err := New("opus").Run(t.Context(), in)
	if err != nil || got.SessionID == "s" || *got.CostUSD != 0.2 || !strings.Contains(f.Args("2"), "--session-id "+got.SessionID) {
		t.Errorf("got %+v, %v", got, err)
	}
	if !strings.Contains(f.Input(), "full instructions") {
		t.Errorf("fresh session got %q", f.Input())
	}
}

func TestFailures(t *testing.T) {
	for name, c := range map[string]struct {
		script, want string
		limited      bool
	}{
		"limit": {`cat <<'EOF'
{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1796346000}}
{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit · resets 7:30pm (America/New_York)","total_cost_usd":0.5}
EOF
exit 1`, "until 2026-12-04T01:00:00Z: You've hit", true},
		"reported":      {`echo '{"type":"result","subtype":"success","is_error":true,"result":"API Error: 500","total_cost_usd":0.5}'`, "API Error: 500", false},
		"only a status": {`echo '{"type":"result","subtype":"error_max_turns","is_error":true,"total_cost_usd":0.5}'; exit 1`, "error_max_turns", false},
		"no result":     {`echo '{"type":"system"}'; echo nonsense`, "without a result", false},
		"crash":         {`echo 'segfault' >&2; exit 2`, "exit status 2: segfault", false},
		"mentioned limit": {`cat <<'EOF'
{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1796346000}}
{"type":"assistant","message":{"content":[{"type":"text","text":"The session limit is 10."}]}}
EOF
exit 1`, "exit status 1", false},
	} {
		t.Run(name, func(t *testing.T) {
			clitest.New(t, Name, c.script)
			in, _ := clitest.Turn(t)
			got, err := New("opus").Run(t.Context(), in)
			_, limited := errors.AsType[*agent.LimitError](err)
			if err == nil || !strings.Contains(err.Error(), c.want) || limited != c.limited {
				t.Errorf("got %v", err)
			}
			if got == nil || got.SessionID == "" || (got.CostUSD != nil) != strings.Contains(c.script, "total_cost_usd") {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestResetTime(t *testing.T) {
	now := time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC) // 3 pm in New York
	for said, want := range map[string]time.Time{
		"resets 7:30pm (America/New_York)": time.Date(2026, 12, 5, 0, 30, 0, 0, time.UTC),
		"resets 2pm (America/New_York)":    time.Date(2026, 12, 5, 19, 0, 0, 0, time.UTC),
		"resets 2pm (Nowhere)":             {},
		"resets soon":                      {},
	} {
		if got := resetTime(said, now); !got.Equal(want) {
			t.Errorf("%s: got %s", said, got)
		}
	}
}

func TestAvailable(t *testing.T) {
	clitest.Available(t, New("opus"), map[string]bool{
		`echo '{"loggedIn": true}'`:                                         true,
		`echo '{"loggedIn": false}'; exit 1`:                                false,
		`echo 'A new version is available' >&2; echo '{"loggedIn": false}'`: false,
		`echo 'unknown command'; exit 1`:                                    true,
	})
}
