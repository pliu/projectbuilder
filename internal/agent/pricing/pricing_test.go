package pricing

import (
	"math"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
)

func TestSetCost(t *testing.T) {
	const m = 1_000_000
	for _, c := range []struct {
		model string
		usage agent.Usage
		want  float64
	}{
		{"gpt-6.3-astra", agent.Usage{InputTokens: m}, 8},
		{"GPT-6.3 Astra", agent.Usage{CachedInputTokens: m}, 0.4},
		{"gpt-6.3-astra-high", agent.Usage{CacheWriteTokens: m}, 10},
		{"gpt-6.3-astra-2026-12-01", agent.Usage{OutputTokens: m}, 40},
		{"gpt-6.2-sol", agent.Usage{InputTokens: m}, 2},
		{"gpt-6.2-sol", agent.Usage{CachedInputTokens: m}, 0.1},
		{"gpt-6.2-sol", agent.Usage{CacheWriteTokens: m}, 2},
		{"gpt-6.2-sol", agent.Usage{OutputTokens: m}, 10},
		{"gpt-6.2-sol", agent.Usage{InputTokens: 1000, CachedInputTokens: 2000, CacheWriteTokens: 3000, OutputTokens: 4000}, 0.0482},
		{"gpt-6.2-sol", agent.Usage{}, 0},
		{"GPT-6.2-Sol", agent.Usage{InputTokens: m}, 2},
		{"GPT-6.1 Terra", agent.Usage{InputTokens: m}, 1},
		{"gpt-6-luna", agent.Usage{InputTokens: m}, 0.1},
		{"gpt-6-sol-20260807", agent.Usage{InputTokens: m}, 2},
		{"gpt-6-luna-2026-08-07", agent.Usage{InputTokens: m}, 0.1},
		{"gpt-6-astra-latest", agent.Usage{InputTokens: m}, 10},
		{"gpt-6.2-sol-20260901-high", agent.Usage{InputTokens: m}, 2},
		{"gemini-4-neon", agent.Usage{InputTokens: m}, 3},
		{"gemini-4-neon-xhigh", agent.Usage{OutputTokens: m}, 15},
		{"gemini-4-hydrogen-low", agent.Usage{CachedInputTokens: m}, 0.075},
		{"Gemini 4 Neon (High)", agent.Usage{InputTokens: m}, 3},
		{"gemini-4-neon-xhigh", agent.Usage{InputTokens: m}, 3},
	} {
		r := agent.Result{Model: c.model, Usage: &c.usage}
		SetCost(&r)
		if r.CostUSD == nil || math.Abs(*r.CostUSD-c.want) > 1e-9 || r.CostSource != agent.CostCalculated {
			t.Errorf("%s %+v: got %v (%s), want %v", c.model, c.usage, r.CostUSD, r.CostSource, c.want)
		}
	}
	stale := 1.0
	for _, r := range []agent.Result{
		{Model: "gpt-9", Usage: &agent.Usage{InputTokens: 1}},
		{Model: "gpt-6.2-ultra", Usage: &agent.Usage{InputTokens: 1}},
		{Model: "", Usage: &agent.Usage{InputTokens: 1}},
		{Model: "gemini-pro-orchestrator-high", Usage: &agent.Usage{InputTokens: 1}, CostUSD: &stale, CostSource: agent.CostReported},
		{Model: "gpt-6-sol"},
	} {
		SetCost(&r)
		if r.CostUSD != nil || r.CostSource != agent.CostUnknown {
			t.Errorf("%q: got %v (%s), want unknown", r.Model, r.CostUSD, r.CostSource)
		}
	}
}

func TestPrices(t *testing.T) {
	for model, p := range prices {
		if p.Input <= 0 || p.CachedInput <= 0 || p.CachedInput > p.Input || p.Output < p.Input {
			t.Errorf("%s: implausible price %+v", model, p)
		}
		if found, ok := lookupPrice(model); !ok || found != p {
			t.Errorf("%s: looked up %+v, want %+v", model, found, p)
		}
	}
}

func TestSinceLastTurn(t *testing.T) {
	check := func(name string, got *agent.Usage, want agent.Usage) {
		t.Helper()
		if got == nil || *got != want {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
	first := agent.Usage{InputTokens: 10, CachedInputTokens: 20, CacheWriteTokens: 5, OutputTokens: 30}
	u, state := SinceLastTurn("s1", "", &first)
	check("first turn", u, first)

	// A failed turn, then one that reported nothing, then a resumed one.
	failed := agent.Usage{InputTokens: 11, CachedInputTokens: 22, CacheWriteTokens: 5, OutputTokens: 33}
	u, state = SinceLastTurn("s1", state, &failed)
	check("failed turn", u, agent.Usage{InputTokens: 1, CachedInputTokens: 2, OutputTokens: 3})
	u, same := SinceLastTurn("s1", state, nil)
	if u != nil || same != state {
		t.Errorf("a turn without totals: got %+v, state %s", u, same)
	}
	resumed := agent.Usage{InputTokens: 111, CachedInputTokens: 222, CacheWriteTokens: 55, OutputTokens: 333}
	u, state = SinceLastTurn("s1", state, &resumed)
	check("resumed turn", u, agent.Usage{InputTokens: 100, CachedInputTokens: 200, CacheWriteTokens: 50, OutputTokens: 300})

	u, _ = SinceLastTurn("s2", state, &first)
	check("another conversation", u, first)
	for _, bad := range []string{"not json", "null", `{"session":"s1","totals":{"InputTokens":"x"}}`} {
		u, _ = SinceLastTurn("s1", bad, &first)
		check("state "+bad, u, first)
	}
	u, state = SinceLastTurn("s1", state, &agent.Usage{InputTokens: 100, OutputTokens: 400})
	check("counters went backwards", u, agent.Usage{OutputTokens: 67})
	u, _ = SinceLastTurn("s1", state, &agent.Usage{InputTokens: 112, OutputTokens: 400})
	check("and recovered", u, agent.Usage{InputTokens: 1})
	_, state = SinceLastTurn("", "", &first)
	u, _ = SinceLastTurn("", state, &first)
	check("conversations without an id", u, first)
}
