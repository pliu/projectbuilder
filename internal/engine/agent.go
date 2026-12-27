package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/project"
)

// runAgent calls the agent and saves its time, usage and conversation, whatever
// the outcome. After a usage limit, it also holds the gate.
func (a *action) runAgent(ctx context.Context, ag agent.Agent, g *gate, turn agent.Turn) error {
	saveCtx := context.WithoutCancel(ctx)
	conversation := project.Conversation{
		ConversationKey: a.run.Conversation(), Agent: a.run.Agent, Independent: a.independent(*a.run),
	}
	turn.OnSession = func(id string) error {
		conversation.SessionID, conversation.ResumeState = id, ""
		if id == turn.SessionID {
			conversation.ResumeState = turn.ResumeState
		}
		return a.persist(saveCtx, func() error { return a.Store.RecordSession(saveCtx, a.run.ID, conversation) })
	}
	start := time.Now()
	result, err := a.call(ctx, ag, turn)
	duration := time.Since(start)
	a.run.StartedAt = start // instead of when it was recorded as running
	limit, limited := errors.AsType[*agent.LimitError](err)
	if limited {
		a.run.NotBefore = a.limitRetryAt(ag.Name(), limit.RetryAt, time.Now())
		g.hold(a.run.NotBefore) // at once, before another project starts a turn
	}

	if result == nil {
		result = &agent.Result{SessionID: conversation.SessionID}
	}
	if result.Message != "" {
		fmt.Fprintf(turn.Log, "%s\n", result.Message)
	}
	a.run.RunUsage = usage(result, duration)
	if limited {
		a.run.LimitedUntil = a.run.NotBefore
		conversation.Quota = a.quotaScope()
	}
	// It has no ID if the CLI rejected the requested one and stopped before it
	// assigned another.
	conversation.SessionID, conversation.ResumeState = result.SessionID, result.ResumeState
	if result.SessionID == turn.SessionID && result.ResumeState == "" {
		conversation.ResumeState = turn.ResumeState
	}
	saveErr := a.persist(saveCtx, func() error { return a.Store.RecordUsage(saveCtx, a.run.ID, a.run.RunUsage, conversation) })
	if saveErr != nil {
		// Another turn would not know where the conversation or its totals are.
		// This matters more than the turn's own error, which is only mentioned.
		return fmt.Errorf("%w: %w (the turn itself returned: %v)", errNotSaved, saveErr, err)
	}
	a.suspended = limited && conversation.SessionID != ""
	if err != nil && !limited && ctx.Err() == nil {
		// The agent may have been logged out since the last check.
		if a.Agents.Refresh(ctx); !a.Agents.Available(ag.Name()) {
			return fmt.Errorf("%w. It said: %w", unavailable(ag), err)
		}
	}
	return err
}

func (e *Engine) limitRetryAt(name string, reset, now time.Time) time.Time {
	if reset.IsZero() {
		return now.Add(e.LimitCooldown)
	}
	delay := e.retryDelay
	if !e.Agents.TestOnly(name) {
		// Providers may omit seconds. Give every reported reset a full minute
		// of margin, including when the provider repeats an expired time.
		reset = reset.Add(time.Minute)
		delay = time.Minute
	}
	if !reset.After(now) {
		return now.Add(delay)
	}
	return reset
}

// call runs the agent's turn within the time limit.
func (a *action) call(ctx context.Context, ag agent.Agent, t agent.Turn) (result *agent.Result, err error) {
	ctx, cancel := context.WithTimeoutCause(ctx, a.AgentTimeout, fmt.Errorf("the agent did not finish within %v", a.AgentTimeout))
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			err = a.panicked(r)
		}
	}()
	result, err = ag.Run(ctx, t)
	if _, limited := errors.AsType[*agent.LimitError](err); !limited && ctx.Err() != nil {
		err = context.Cause(ctx) // also if the agent claims to have succeeded
	}
	return result, err
}

func usage(r *agent.Result, d time.Duration) project.RunUsage {
	u := project.RunUsage{Duration: &d, Model: r.Model, CostUSD: r.CostUSD, CostSource: project.CostSource(r.CostSource)}
	if t := r.Usage; t != nil {
		u.Tokens = &project.Tokens{Input: t.InputTokens, CachedInput: t.CachedInputTokens, CacheWrite: t.CacheWriteTokens, Output: t.OutputTokens}
	}
	return u
}
