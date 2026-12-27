package agent_test

import (
	"math"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/agent/cli/clitest"
	"github.com/pliu/projectbuilder/internal/agent/codex"
)

// Terminal event measurements from two separate CLI processes in one session.
// Claude's usage is incremental, but modelUsage and total_cost_usd are cumulative.
func TestResumedUsage(t *testing.T) {
	for _, tc := range []struct {
		adapter       agent.Agent
		first, second string
		want          agent.Usage
	}{
		{claude.New("claude-opus-5-6"),
			`{"type":"result","usage":{"output_tokens":121},"total_cost_usd":0.0262538,"modelUsage":{"claude-opus-5-6":{"inputTokens":2,"outputTokens":121,"cacheReadInputTokens":649,"cacheCreationInputTokens":2962}}}`,
			`{"type":"result","usage":{"output_tokens":4},"total_cost_usd":0.028176,"modelUsage":{"claude-opus-5-6":{"inputTokens":6,"outputTokens":125,"cacheReadInputTokens":4260,"cacheCreationInputTokens":3100}}}`,
			agent.Usage{InputTokens: 4, CachedInputTokens: 3611, CacheWriteTokens: 138, OutputTokens: 4}},
		{codex.New("gpt-6.3-astra"),
			`{"type":"thread.started","thread_id":"test"}
{"type":"turn.completed","usage":{"input_tokens":9497,"cached_input_tokens":7296,"output_tokens":123}}`,
			`{"type":"turn.completed","usage":{"input_tokens":20563,"cached_input_tokens":16790,"output_tokens":128}}`,
			agent.Usage{InputTokens: 1572, CachedInputTokens: 9494, OutputTokens: 5}},
		{agy.New("gemini-4-neon-xhigh"),
			`{"event":"result","result":{"status":"SUCCESS","conversation_id":"test","usage":{"input_tokens":12281,"output_tokens":668,"thinking_tokens":497,"cache_read_tokens":0}}}`,
			`{"event":"result","result":{"status":"SUCCESS","conversation_id":"test","usage":{"input_tokens":15378,"output_tokens":694,"thinking_tokens":521,"cache_read_tokens":10066}}}`,
			agent.Usage{InputTokens: 3097, CachedInputTokens: 10066, OutputTokens: 26}},
	} {
		t.Run(tc.adapter.Name(), func(t *testing.T) {
			clitest.New(t, tc.adapter.Name(), `if [ "$CALL" = 1 ]; then
echo '`+tc.first+`'
else
echo '`+tc.second+`'
fi`)
			in, _ := clitest.Turn(t)
			r, err := tc.adapter.Run(t.Context(), in)
			if err != nil || r.SessionID == "" {
				t.Fatalf("first invocation: %+v %v", r, err)
			}
			in.SessionID, in.ResumeState = r.SessionID, r.ResumeState
			r, err = tc.adapter.Run(t.Context(), in)
			if err != nil || r.Usage == nil || *r.Usage != tc.want {
				t.Fatalf("resumed usage: %+v %v", r.Usage, err)
			}
			if tc.adapter.Name() == claude.Name && (r.CostUSD == nil || math.Abs(*r.CostUSD-0.0019222) > 1e-10) {
				t.Fatal("wrong incremental cost")
			}
		})
	}
}
