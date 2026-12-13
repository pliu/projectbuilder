// Package pricing calculates what a turn cost for agents that report only
// tokens. Costs are estimates based on list prices, not bills.
package pricing

import (
	"cmp"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/pliu/projectbuilder/internal/agent"
)

// SetCost fills in a result's cost from its model and usage. If either is
// unknown, so is the cost.
func SetCost(r *agent.Result) {
	r.CostUSD, r.CostSource = nil, agent.CostUnknown
	p, ok := lookupPrice(r.Model)
	if !ok || r.Usage == nil {
		return
	}
	u := *r.Usage
	usd := (float64(u.InputTokens)*p.Input + float64(u.CachedInputTokens)*p.CachedInput +
		float64(u.CacheWriteTokens)*cmp.Or(p.CacheWrite, p.Input) + float64(u.OutputTokens)*p.Output) / 1_000_000
	r.CostUSD, r.CostSource = &usd, agent.CostCalculated
}

// modelSuffix matches a date, a "latest" or a reasoning effort at the end of a
// model name. Effort changes how many tokens are used, not what they cost.
var modelSuffix = regexp.MustCompile(`-(\d{8}|\d{4}-\d{2}-\d{2}|latest|minimal|low|medium|high|xhigh)$`)

// lookupPrice finds the price of a model by its name as reported, configured or
// displayed.
func lookupPrice(model string) (price, bool) {
	// "GPT-6.1 Terra" and "Gemini 4 Neon (High)" are display names.
	key := strings.ToLower(strings.Join(strings.FieldsFunc(model, func(r rune) bool { return strings.ContainsRune(" ()", r) }), "-"))
	for {
		if p, ok := prices[key]; ok {
			return p, true
		}
		short := modelSuffix.ReplaceAllString(key, "")
		if short == key {
			return price{}, false
		}
		key = short
	}
}

// baseline is the last running total seen in a conversation.
type baseline struct {
	Session string      `json:"session"`
	Totals  agent.Usage `json:"totals"`
}

// SinceLastTurn is for agents that report running totals for a conversation. It
// returns the usage of the latest turn alone, and the state to pass back on the
// next one. Call it for failed turns too, or their tokens are counted again. The
// totals are nil if the turn reported none; the state is then unchanged.
func SinceLastTurn(session, state string, totals *agent.Usage) (*agent.Usage, string) {
	if totals == nil {
		return nil, state
	}
	var last baseline
	if session == "" || json.Unmarshal([]byte(state), &last) != nil || last.Session != session {
		last = baseline{}
	}
	// A lower total can be an old report that is followed by higher ones again,
	// so what has been counted stays counted.
	count := func(last, now int64) (highest, turn int64) {
		highest = max(last, now)
		return highest, highest - last
	}
	var highest, turn agent.Usage
	highest.InputTokens, turn.InputTokens = count(last.Totals.InputTokens, totals.InputTokens)
	highest.CachedInputTokens, turn.CachedInputTokens = count(last.Totals.CachedInputTokens, totals.CachedInputTokens)
	highest.CacheWriteTokens, turn.CacheWriteTokens = count(last.Totals.CacheWriteTokens, totals.CacheWriteTokens)
	highest.OutputTokens, turn.OutputTokens = count(last.Totals.OutputTokens, totals.OutputTokens)
	next, err := json.Marshal(baseline{Session: session, Totals: highest})
	if err != nil {
		panic(err) // it contains only text and numbers
	}
	return &turn, string(next)
}
