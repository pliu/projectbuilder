package codex

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/cli/clitest"
)

const reply = `cat <<EOF
{"type":"thread.started","thread_id":"t1"}
{"type":"turn.started"}
{"type":"error","message":"Reconnecting... 1/5"}
{"type":"item.completed","item":{"type":"agent_message","text":"I'll look."}}
{"type":"item.started","item":{"type":"command_execution","command":"ls","aggregated_output":"","exit_code":null}}
{"type":"item.completed","item":{"type":"command_execution","command":"ls","aggregated_output":"main.go","exit_code":0}}
{"type":"item.completed","item":{"type":"command_execution","command":"false","aggregated_output":"","exit_code":1}}
{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"a.go","kind":"add"}]}}
{"type":"item.completed","item":{"type":"agent_message","text":"Done."}}
{"type":"turn.completed","usage":{"input_tokens":${CALL}000000,"cached_input_tokens":${CALL}00000,"cache_write_input_tokens":${CALL}0,"output_tokens":${CALL}000,"reasoning_output_tokens":5}}
EOF
`

func TestAstra63Cost(t *testing.T) {
	clitest.New(t, Name, reply)
	in, _ := clitest.Turn(t)
	got, err := New("gpt-6.3-astra").Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	// The million input tokens include 100,000 cache hits and 10 writes.
	if got.CostSource != agent.CostCalculated || got.CostUSD == nil || math.Abs(*got.CostUSD-7.28002) > 1e-9 {
		t.Errorf("Astra 6.3 cost: %+v, usage %+v", got, got.Usage)
	}
}

func TestTurns(t *testing.T) {
	f := clitest.New(t, Name, reply)
	a := New("gpt-6-astra")
	first, log := clitest.Turn(t)
	var started string
	first.OnSession = func(id string) error {
		if log.Len() != 0 {
			t.Error("session was not captured at thread.started")
		}
		started = id
		return nil
	}
	first.Effort = "xhigh"
	got, err := a.Run(t.Context(), first)
	if started != "t1" {
		t.Error("missing Codex session event")
	}
	if err != nil {
		t.Fatal(err)
	}
	usage := agent.Usage{InputTokens: 899_990, CachedInputTokens: 100_000, CacheWriteTokens: 10, OutputTokens: 1000}
	if got.SessionID != "t1" || got.Message != "Done." || got.Model != "gpt-6-astra" || got.CostSource != agent.CostCalculated ||
		math.Abs(*got.CostUSD-9.15) > 1e-9 || *got.Usage != usage {
		t.Errorf("got %+v, %+v", got, got.Usage)
	}
	if want := "> Problem\nReconnecting... 1/5\n\nI'll look.\n\n> ls\nmain.go\n\n> false\n(exit code 1)\n\n> Files: add a.go\n\n"; log.String() != want {
		t.Errorf("log %q", log.String())
	}
	if want := `exec --json --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check --model gpt-6-astra -c model_reasoning_effort="xhigh" -`; f.Args("1") != want || f.Input() != "do it" {
		t.Errorf("%s; input %q", f.Args("1"), f.Input())
	}

	// The totals include the first turn.
	second, _ := clitest.Turn(t)
	second.Effort = "high"
	second.SessionID, second.ResumeState = got.SessionID, got.ResumeState
	if again, err := a.Run(t.Context(), second); err != nil || *again.Usage != usage || math.Abs(*again.CostUSD-9.15) > 1e-9 {
		t.Errorf("got %+v, %+v, %v", again, again.Usage, err)
	}
	if args := f.Args("2"); !strings.HasPrefix(args, "exec resume ") || !strings.HasSuffix(args, ` -c model_reasoning_effort="high" t1 -`) {
		t.Error(args)
	}
}

func TestLostConversation(t *testing.T) {
	f := clitest.New(t, Name, `if [ $CALL = 1 ]; then
echo 'Error: thread/resume: thread/resume failed: no rollout found for thread id t0 (code -32600)' >&2
exit 1; fi
`+reply)
	in, _ := clitest.Turn(t)
	in.Prompt, in.FullPrompt = "Continue.", "full instructions"
	in.SessionID = "t0"
	if got, err := New("gpt-6.2-sol").Run(t.Context(), in); err != nil || got.SessionID != "t1" || strings.Contains(f.Args("2"), "resume") {
		t.Errorf("got %+v, %v", got, err)
	}
	if !strings.Contains(f.Input(), "full instructions") {
		t.Errorf("fresh session got %q", f.Input())
	}
}

func TestFailures(t *testing.T) {
	const started = `echo '{"type":"thread.started","thread_id":"t1"}'; `
	for name, c := range map[string]struct {
		script, want, session string
		limited               bool
	}{
		"limit": {started + `cat <<'EOF'
{"type":"error","message":"You've hit your usage limit. Upgrade to Pro or try again at Sep 5th, 2036 2:09 AM."}
{"type":"turn.failed","error":{"message":"You've hit your usage limit. Upgrade to Pro or try again at Sep 5th, 2036 2:09 AM."}}
EOF
exit 1`, "until 2036-09-05T", "t1", true},
		"limit on stderr": {`echo "You've hit your usage limit. Upgrade to Pro or try again at Sep 5th, 2036 2:09 AM." >&2; exit 1`, "until 2036-09-05T", "", true},
		"limit after a problem": {started + `echo '{"type":"error","message":"Reconnecting... 1/5"}'
echo "You've hit your usage limit. Upgrade to Pro or try again at Sep 5th, 2036 2:09 AM." >&2; exit 1`, "until 2036-09-05T", "t1", true},
		"reported":  {started + `echo '{"type":"turn.failed","error":{"message":"The model is not supported."}}'; exit 1`, "exit status 1: The model is not supported.", "t1", false},
		"no end":    {started, "the turn failed", "t1", false},
		"crash":     {`echo 'broken config' >&2; exit 2`, "exit status 2: broken config", "", false},
		"mentioned": {started + `echo '{"type":"item.completed","item":{"type":"agent_message","text":"You hit your usage limit"}}'; exit 1`, "exit status 1", "t1", false},
	} {
		t.Run(name, func(t *testing.T) {
			clitest.New(t, Name, c.script)
			in, _ := clitest.Turn(t)
			got, err := New("gpt-6.2-sol").Run(t.Context(), in)
			_, limited := errors.AsType[*agent.LimitError](err)
			// The date can be the day before in UTC.
			if err == nil || limited != c.limited || !strings.Contains(strings.Replace(err.Error(), "09-04T", "09-05T", 1), c.want) {
				t.Errorf("got %v", err)
			}
			if got == nil || got.SessionID != c.session || got.CostUSD != nil || got.CostSource != agent.CostUnknown {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestResetTime(t *testing.T) {
	zone := time.FixedZone("here", -5*3600)
	now := time.Date(2026, 9, 4, 11, 0, 0, 0, zone)
	for said, want := range map[string]time.Time{
		"try again at 11:46 AM.":              time.Date(2026, 9, 4, 11, 46, 0, 0, zone),
		"try again at 10:46 AM.":              time.Date(2026, 9, 5, 10, 46, 0, 0, zone),
		"try again at Sep 5th, 2026 2:09 AM.": time.Date(2026, 9, 5, 2, 9, 0, 0, zone),
		"try again at Xyz 5th, 2026 2:09 AM.": {},
		"try again later":                     {},
	} {
		if got := resetTime(said, now); !got.Equal(want) {
			t.Errorf("%s: got %s", said, got)
		}
	}
}

func TestAvailable(t *testing.T) {
	clitest.Available(t, New("gpt-6.2-sol"), map[string]bool{
		`echo 'Logged in using ChatGPT' >&2`: true,
		`echo 'Not logged in' >&2; exit 1`:   false,
		`echo 'unknown command'; exit 1`:     true,
	})
}
