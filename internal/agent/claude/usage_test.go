package claude

import (
	"encoding/json"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/cli/clitest"
)

func TestModelUsageWithoutPrice(t *testing.T) {
	clitest.New(t, Name, `echo '{"type":"result","is_error":false,"modelUsage":{"a":{"inputTokens":99}}}'`)
	in, _ := clitest.Turn(t)
	got, err := New("opus").Run(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Usage == nil || got.Usage.InputTokens != 99 || got.CostUSD != nil {
		t.Errorf("lost 99 tokens with missing cost")
	}
}

func TestIndependentUsageBaselines(t *testing.T) {
	var resume string
	measure := func(raw string) *agent.Result {
		var e end
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		r := &agent.Result{SessionID: "session", ResumeState: resume}
		setUsage(r, e)
		resume = r.ResumeState
		return r
	}
	measure(`{"total_cost_usd":1,"modelUsage":{"a":{"inputTokens":10}}}`)
	if r := measure(`{"modelUsage":{"a":{"inputTokens":12}}}`); r.Usage == nil || r.Usage.InputTokens != 2 || r.CostUSD != nil {
		t.Fatalf("tokens only: %+v", r)
	}
	if r := measure(`{"total_cost_usd":3}`); r.Usage != nil || r.CostUSD == nil || *r.CostUSD != 2 {
		t.Fatalf("cost only: %+v", r)
	}
	if r := measure(`{"total_cost_usd":3,"modelUsage":{"a":{"inputTokens":15}}}`); r.Usage == nil || r.Usage.InputTokens != 3 || r.CostUSD == nil || *r.CostUSD != 0 {
		t.Fatalf("both: %+v", r)
	}
}
