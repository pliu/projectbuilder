package pricing

// DefaultAgyModel is assumed when neither the configuration nor the CLI names a
// model. It is what the CLI offers first.
const DefaultAgyModel = "gemini-4-neon-high"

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
	"gpt-5.6-sol":   {Input: 5, CachedInput: 0.5, Output: 30},
	"gpt-5.6-terra": {Input: 2, CachedInput: 0.2, Output: 12},
	"gpt-5.6-luna":  {Input: 0.2, CachedInput: 0.02, Output: 1.2},
	"gpt-5.5":       {Input: 5, CachedInput: 0.5, Output: 30},
	"gpt-5.5-pro":   {Input: 30, CachedInput: 30, Output: 180},
	"gpt-5.4":       {Input: 2.5, CachedInput: 0.25, Output: 15},
	"gpt-5.4-mini":  {Input: 0.75, CachedInput: 0.075, Output: 4.5},
	"gpt-5.4-nano":  {Input: 0.2, CachedInput: 0.02, Output: 1.25},
	"gpt-5.4-pro":   {Input: 30, CachedInput: 30, Output: 180},
	"gpt-5.2":       {Input: 1.75, CachedInput: 0.175, Output: 14},
	"gpt-5.2-pro":   {Input: 21, CachedInput: 21, Output: 168},
	"gpt-5.1":       {Input: 1.25, CachedInput: 0.125, Output: 10},
	"gpt-5":         {Input: 1.25, CachedInput: 0.125, Output: 10},
	"gpt-5-mini":    {Input: 0.25, CachedInput: 0.025, Output: 2},
	"gpt-5-nano":    {Input: 0.05, CachedInput: 0.005, Output: 0.4},
	"gpt-5-pro":     {Input: 15, CachedInput: 15, Output: 120},
	"gpt-4.1":       {Input: 2, CachedInput: 0.5, Output: 8},
	"gpt-4.1-mini":  {Input: 0.4, CachedInput: 0.1, Output: 1.6},
	"gpt-4.1-nano":  {Input: 0.1, CachedInput: 0.025, Output: 0.4},
	"o3":            {Input: 2, CachedInput: 0.5, Output: 8},
	"o4-mini":       {Input: 1.1, CachedInput: 0.275, Output: 4.4},

	// Google, used by agy.
	"gemini-4-argon":    {Input: 4, CachedInput: 0.2, Output: 20},
	"gemini-4-carbon":   {Input: 4, CachedInput: 0.2, Output: 20},
	"gemini-4-neon":     {Input: 3, CachedInput: 0.15, Output: 15},
	"gemini-4-hydrogen": {Input: 1.5, CachedInput: 0.075, Output: 7.5},
	"gemini-3.8-flash":  {Input: 1.5, CachedInput: 0.15, Output: 7.5},
	"gemini-3.7-flash":  {Input: 1.5, CachedInput: 0.15, Output: 7.5},
	"gemini-3.6-flash":  {Input: 1.5, CachedInput: 0.15, Output: 7.5},
	"gemini-3.1-pro":    {Input: 2, CachedInput: 0.2, Output: 12},
}
