package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// turn has an agent carry out the action, records what it took, and returns its
// checked result. An error means that the turn failed.
func (a *action) turn(ctx context.Context) (_ project.Result, err error) {
	p := a.snapshot.Project
	run := project.NewRun(a.snapshot, a.Action, time.Now())
	run.Agent = routing.Resolve(a.Agents, p.Agents).Agent(run, a.task().IsBuildReview(), a.reviewer)
	a.log = a.log.With("run", run.ID)
	conversation, err := a.conversation(ctx, &run)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if conversation.Agent != run.Agent {
		conversation = project.Conversation{}
	}
	quota := conversation.SessionID != "" && conversation.Quota.Action != ""
	retained := quota && run.OutputRunID != "" && a.Workspace.RunDir(p, run.OutputRunID).HasOutput()
	// A shutdown while queued or running must not discard a suspended turn.
	// Explicit pauses and cancellations still return a clean repo to the owner.
	keep := func() bool { return a.suspended || retained && ctx.Err() != nil && a.Engine.ctx.Err() != nil }
	work := a.repo()
	if run.Role() == project.RolePlanner || a.independent(run) {
		dir, cleanup, e := a.Workspace.TurnDir(p, a.reviewer)
		if e != nil {
			return nil, e
		}
		defer func() { cleanup(keep()) }()
		work = dir
		retained = retained && workspace.AtCheckpoint(dir, a.turnCommit())
		if !retained {
			if err := a.checkoutTurn(ctx, dir); err != nil {
				return nil, err
			}
		}
	} else {
		if retained {
			pending, e := a.Workspace.PendingReset(p)
			if e != nil {
				return nil, e
			}
			retained = pending && gitops.CheckBranch(ctx, work, p.WorkBranch, a.turnCommit()) == nil
		}
		if !retained {
			if err := a.prepareRepoTurn(ctx); err != nil {
				return nil, err
			}
		}
		if run.Kind == project.RunReview {
			defer func() {
				if !keep() {
					err = errors.Join(err, a.reset(context.WithoutCancel(ctx), p, a.task().CheckpointSHA))
				}
			}()
		}
	}
	if !retained {
		run.OutputRunID = run.ID
	}
	in := a.promptInput(run)
	in.ResumingQuota, in.Retained = quota, retained
	ag, ok := a.Agents.Get(run.Agent)
	prefixer, _ := ag.(roles.Prefixer)
	prompt, err := roles.Prompt(in, prefixer)
	if err != nil {
		return nil, err
	}
	var fallback string
	if retained {
		fallback = prompt
		in.Compact = true
		prompt, err = roles.Prompt(in, prefixer)
		if err != nil {
			return nil, err
		}
	}
	dir, err := a.Workspace.NewInvocation(p, run, prompt)
	if err != nil {
		return nil, err
	}
	if err := a.Store.CreateRun(ctx, run, runEvent(run)); err != nil {
		return nil, err
	}
	a.run = &run
	if !ok {
		return nil, fmt.Errorf("the agent %q %w: this server doesn't have it", run.Agent, errUnavailable)
	}
	log, err := dir.Log()
	if err != nil {
		return nil, err
	}
	defer log.Close()
	turn := a.agentTurn(in, conversation)
	turn.WorkDir, turn.Prompt, turn.FullPrompt, turn.Log = work, prompt, fallback, log
	g := a.gates[run.Agent]
	if err := a.begin(ctx, ag, g); err != nil {
		return nil, err
	}
	defer g.release()
	return a.executeTurn(ctx, ag, g, turn, a.Workspace.RunDir(p, run.OutputRunID))
}

func (a *action) independent(run project.Run) bool {
	return a.reviewer != "" || run.Independent()
}

func (a *action) executeTurn(ctx context.Context, ag agent.Agent, g *gate, turn agent.Turn, dir workspace.RunDir) (project.Result, error) {
	err := a.runAgent(ctx, ag, g, turn)
	if _, limited := errors.AsType[*agent.LimitError](err); limited {
		return project.Failed{Kind: project.FailureLimited, Message: err.Error(), RetryAt: a.run.NotBefore}, nil
	}
	if err != nil {
		return nil, err
	}
	return a.readOutput(dir)
}

// begin waits until the agent may start and records that it runs. Without an error,
// the caller must release the gate.
func (a *action) begin(ctx context.Context, ag agent.Agent, g *gate) error {
	held := func(until time.Time) {
		a.run.NotBefore = until
		a.updateRun(ctx)
	}
	for {
		err := g.acquire(ctx, a.run.NotBefore, held)
		if err != nil {
			return err
		}
		if started, err := a.tryBegin(ctx, ag, g); started || err != nil {
			return err
		}
	}
}

// tryBegin uses a slot of the gate. It gives the slot back if the turn can't start,
// which is not an error if another turn has met a limit meanwhile.
func (a *action) tryBegin(ctx context.Context, ag agent.Agent, g *gate) (started bool, err error) {
	defer func() {
		if !started {
			g.release()
			a.run.Status, a.run.StartedAt = project.RunQueued, time.Time{}
		}
	}()
	if !a.available(ctx, ag) {
		return false, unavailable(ag)
	}
	a.run.Status, a.run.NotBefore, a.run.StartedAt = project.RunRunning, time.Time{}, time.Now()
	if err := a.Store.UpdateRun(ctx, *a.run, runEvent(*a.run)); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if until := g.holdUntil(); time.Now().Before(until) {
		// A limit arrived during the write. Undo it before releasing the slot.
		a.run.Status, a.run.StartedAt, a.run.NotBefore = project.RunQueued, time.Time{}, until
		return false, a.persist(ctx, func() error { return a.Store.UpdateRun(ctx, *a.run, runEvent(*a.run)) })
	}
	return true, nil
}

// available trusts a positive answer from the last check, but not a negative one,
// since a human may have just fixed the problem.
func (a *action) available(ctx context.Context, ag agent.Agent) bool {
	if a.Agents.Available(ag.Name()) {
		return true
	}
	a.Agents.Refresh(ctx)
	return a.Agents.Available(ag.Name())
}

func unavailable(ag agent.Agent) error {
	return fmt.Errorf("the agent %q %w: check that it is installed and logged in, then retry", ag.Name(), errUnavailable)
}

// interrupted completes the record of a turn whose result is not used. If the turn met
// a usage limit, that stays on record, since it concerns the agent.
func (a *action) interrupted(ctx context.Context) {
	if a.run == nil {
		return
	}
	run := a.run
	run.Status, run.FinishedAt = project.RunInterrupted, time.Now()
	// While the server is live, a terminal write must finish before another
	// turn can start. On shutdown the startup sweep is the fallback.
	for delay := a.storeDelay; ; delay = min(2*delay, 10*a.storeDelay) {
		err := a.Store.UpdateRun(ctx, *run, runEvent(*run))
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return
		}
		a.log.Error("cannot finish interrupted turn", "error", err)
		if !sleep(a.Engine.ctx, delay) {
			return
		}
		ctx = a.Engine.ctx
	}
}

// updateRun saves changes that the turn doesn't depend on.
func (a *action) updateRun(ctx context.Context) {
	err := a.persist(ctx, func() error { return a.Store.UpdateRun(ctx, *a.run, runEvent(*a.run)) })
	if err != nil && ctx.Err() == nil {
		a.log.Error("cannot update the run", "error", err)
	}
}

func runEvent(r project.Run) project.Event {
	return project.Event{
		ProjectID: r.ProjectID, Type: project.EventRunChanged, Actor: project.ActorSystem, CreatedAt: time.Now(),
		Message: fmt.Sprintf("The %s turn of %s is %s", r.Kind, r.Agent, r.Status),
	}
}
