package pricing

// DefaultAgyModel includes the reasoning effort in the CLI model ID.
const DefaultAgyModel = "gemini-4-neon-xhigh"

// price is in dollars per million tokens. CacheWrite defaults to Input.
type price struct{ Input, CachedInput, CacheWrite, Output float64 }

// prices are standard list prices, keyed by model name without date and effort.
// Promotional prices are left out on purpose, so that costs stay comparable over
// time, and so are models without a published price per token. Surcharges for
// long prompts can't be detected from totals, so such turns are underestimated.
var prices = map[string]price{
	// OpenAI, used by Codex. Use 30-minute writes for Astra 6.3 because
	// usage omits retention. https://developers.openai.com/api/docs/pricing
	"gpt-6.3-astra": {Input: 8, CachedInput: 0.4, CacheWrite: 10, Output: 40},
	"gpt-6.2-astra": {Input: 8, CachedInput: 0.4, Output: 40},
	"gpt-6.2-sol":   {Input: 2, CachedInput: 0.1, Output: 10},
	"gpt-6.1-sol":   {Input: 2, CachedInput: 0.1, Output: 10},
	"gpt-6.1-terra": {Input: 1, CachedInput: 0.05, Output: 5},
	"gpt-6-astra":   {Input: 10, CachedInput: 1, Output: 50},
	"gpt-6-sol":     {Input: 2, CachedInput: 0.2, Output: 10},
	"gpt-6-luna":    {Input: 0.1, CachedInput: 0.01, Output: 0.5},

	// Google, used by agy.
	"gemini-4-argon":    {Input: 4, CachedInput: 0.2, Output: 20},
	"gemini-4-carbon":   {Input: 4, CachedInput: 0.2, Output: 20},
	"gemini-4-neon":     {Input: 3, CachedInput: 0.15, Output: 15},
	"gemini-4-hydrogen": {Input: 1.5, CachedInput: 0.075, Output: 7.5},
}
