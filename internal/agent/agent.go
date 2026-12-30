// Package agent defines how a coding agent is run. It knows nothing about
// projects. Each agent is one implementation of Agent in a package of its own.
package agent

import (
	"context"
	"io"
	"time"
)

// Agent runs a coding agent, one turn at a time.
type Agent interface {
	// Name is the stable identifier stored on projects.
	Name() string
	// Available reports whether the agent can be used. A CLI must be installed, and
	// counts as logged in unless it clearly says otherwise, so that a change in its
	// status command doesn't make it unusable. It must return when the context ends.
	Available(ctx context.Context) bool
	// Run performs one unattended turn. On failure it still returns a Result
	// with whatever usage was reported. Its conversation id is empty if there is
	// none to resume. If a usage limit was hit, the error is or wraps a *LimitError.
	Run(ctx context.Context, t Turn) (*Result, error)
}

// Turn is what an agent is asked to do.
type Turn struct {
	WorkDir     string   // where the agent runs: the build's checkout or a disposable copy
	OutputDir   string   // where it must write its result; outside WorkDir
	ReadDirs    []string // extra directories it needs to read
	Prompt      string
	FullPrompt  string    // self-contained fallback if the requested session is gone
	Effort      string    // reasoning effort for this turn, empty for the CLI default
	SessionID   string    // conversation to resume; empty starts a new one
	ResumeState string    // opaque value from the previous Result
	Log         io.Writer // the agent's process output
	// OnSession records the CLI session before launch or as soon as its ID
	// arrives on the event stream. Calls are serial and finish before Run returns.
	OnSession func(string) error
}

// StartFresh restores the full instructions before retrying a missing session.
func (t *Turn) StartFresh() {
	t.SessionID, t.ResumeState = "", ""
	if t.FullPrompt != "" {
		t.Prompt, t.FullPrompt = t.FullPrompt, ""
	}
}

// Result is what a turn left behind, besides files.
type Result struct {
	SessionID   string
	ResumeState string
	Message     string   // final message, for display only
	Model       string   // model used, or the one assumed for pricing
	Usage       *Usage   // nil if the agent reports no tokens
	CostUSD     *float64 // nil if unknown
	CostSource  CostSource
}

// Usage covers one turn only. The fields never overlap.
type Usage struct {
	InputTokens       int64 // not cached
	CachedInputTokens int64
	CacheWriteTokens  int64
	OutputTokens      int64 // including reasoning
}

// CostSource says where a cost comes from.
type CostSource string

const (
	CostReported   CostSource = "reported"
	CostCalculated CostSource = "calculated"
	CostSimulated  CostSource = "simulated"
	CostUnknown    CostSource = "unknown"
)

// LimitError means that the agent has reached a usage limit. The turn can be
// repeated later.
type LimitError struct {
	Agent   string
	RetryAt time.Time // zero if the agent did not say
	Detail  string    // what the agent said
}

func (e *LimitError) Error() string {
	msg := e.Agent + " has reached its usage limit"
	if !e.RetryAt.IsZero() {
		msg += " until " + e.RetryAt.UTC().Format(time.RFC3339)
	}
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}
