// Package simulated is an agent that plays every role without calling a model. It
// writes real files, so a whole project can be run with it.
//
// It decides only from the header of its prompt. The same header therefore gives
// the same files, also after a restart.
package simulated

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/pliu/projectbuilder/internal/agent"
)

// Name is the agent's name.
const Name = "simulated"

// limitWait is how long [sim:limit] lasts.
const limitWait = 30 * time.Second

// Agent is the simulated agent.
type Agent struct{ delay time.Duration }

// New returns an agent whose turns take about as long as the delay.
func New(delay time.Duration) *Agent { return &Agent{delay: delay} }

func (*Agent) TestOnly() bool { return true }

func (*Agent) Name() string { return Name }

func (*Agent) Available(context.Context) bool { return true }

// Run implements agent.Agent.
func (a *Agent) Run(ctx context.Context, t agent.Turn) (*agent.Result, error) {
	h, err := ParseHeader(t.Prompt)
	kind, ok := turns[h.Kind]
	result := newResult(h, kind.usage, t.SessionID)
	if err != nil {
		return result, err
	}
	if !ok {
		return result, fmt.Errorf("the simulated agent does not know the turn kind %q", h.Kind)
	}
	if t.OnSession != nil {
		if err := t.OnSession(result.SessionID); err != nil {
			return result, err
		}
	}
	if err := a.work(ctx, t, h); err != nil {
		return result, err
	}
	if err := failure(h); err != nil {
		fmt.Fprintln(t.Log, "Simulated failure:", err)
		return result, err
	}
	w := kind.act(h)
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := w.write(t); err != nil {
		return result, err
	}
	result.Message = w.message
	return result, nil
}

// work spends the delay and logs some progress meanwhile.
func (a *Agent) work(ctx context.Context, t agent.Turn, h Header) error {
	steps := []string{"Reading the prompt for a " + h.Kind + " turn", "Looking around in " + t.WorkDir, "Thinking", "Writing the result to " + t.OutputDir}
	for _, step := range steps {
		fmt.Fprintln(t.Log, step)
		select {
		case <-ctx.Done():
		case <-time.After(a.delay / time.Duration(len(steps))):
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

// failure returns the error that a directive asks for in this turn.
func failure(h Header) error {
	first := h.Task-h.PreviousTasks == 1 && h.Stage == "correctness" && h.Iteration == 1
	switch {
	case first && h.Kind == "implement" && h.Attempt == 1 && directed(h, "crash"):
		return errors.New("the simulated agent crashed, as [sim:crash] asks")
	case first && h.Kind == "review" && !h.Limited && directed(h, "limit"):
		return &agent.LimitError{Agent: Name, RetryAt: time.Now().Add(limitWait), Detail: "simulated by [sim:limit]"}
	}
	return nil
}

func directed(h Header, directive string) bool { return slices.Contains(h.Directives, directive) }

// newResult returns the result of a turn, without its message.
func newResult(h Header, u usage, session string) *agent.Result {
	if session == "" {
		session = uuid.NewString()
	}
	r := &agent.Result{SessionID: session, Model: "simulated-1", CostSource: agent.CostUnknown}
	if h.Kind == "review" && directed(h, "no-cost") {
		return r
	}
	r.Usage, r.CostUSD, r.CostSource = &u.Usage, &u.cost, agent.CostSimulated
	return r
}

type usage struct {
	agent.Usage
	cost float64
}

// turns says what each kind of turn does and uses.
var turns = map[string]struct {
	act   func(Header) written
	usage usage
}{
	"inspect":   {assessment, usage{cost: 0.05}},
	"scope":     {assessment, usage{cost: 0.05}},
	"feedback":  {assessment, usage{cost: 0.05}},
	"evaluate":  {assessment, usage{agent.Usage{InputTokens: 10000, OutputTokens: 1000}, 0.05}},
	"product":   {assessment, usage{agent.Usage{InputTokens: 10000, OutputTokens: 1000}, 0.05}},
	"plan":      {plan, usage{agent.Usage{InputTokens: 12000, CachedInputTokens: 30000, CacheWriteTokens: 8000, OutputTokens: 4000}, 0.21}},
	"breakdown": {breakdown, usage{agent.Usage{InputTokens: 9000, CachedInputTokens: 24000, CacheWriteTokens: 6000, OutputTokens: 3000}, 0.16}},
	"implement": {implement, usage{agent.Usage{InputTokens: 20000, CachedInputTokens: 150000, CacheWriteTokens: 15000, OutputTokens: 9000}, 0.48}},
	"review":    {review, usage{agent.Usage{InputTokens: 15000, CachedInputTokens: 60000, CacheWriteTokens: 10000, OutputTokens: 2000}, 0.18}},
}
