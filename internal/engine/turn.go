package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// turn has an agent carry out the action, records what it took, and returns its
// checked result. An error means that the turn failed.
func (a *action) turn(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	run := project.NewRun(a.snapshot, a.Action, time.Now())
	if a.secondReviewer != "" {
		run.Agent = a.secondReviewer
	}
	a.log = a.log.With("run", run.ID)
	in := a.promptInput(run)
	ag, ok := a.Agents.Get(run.Agent)
	prefixer, _ := ag.(roles.Prefixer)
	prompt, err := roles.Prompt(in, prefixer)
	if err != nil {
		return nil, err
	}
	dir, err := a.Workspace.NewRun(p, run.ID, prompt)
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
	turn, err := a.agentTurn(ctx, in)
	if err != nil {
		return nil, err
	}
	turn.Prompt, turn.Log = prompt, log
	if run.Role() == project.RolePlanner || a.independent() {
		dir, cleanup, err := a.Workspace.PlannerDir(p)
		if err != nil {
			return nil, err
		}
		defer cleanup()
		turn.WorkDir = dir
		if err := a.checkoutTurn(ctx, dir); err != nil {
			return nil, err
		}
	}

	g := a.gates[run.Agent]
	queue := ctx
	if i := p.Improvement; i.Live() && !i.Deadline.IsZero() {
		var cancel context.CancelFunc
		queue, cancel = context.WithDeadline(ctx, i.Deadline)
		defer cancel()
	}
	if err := a.begin(queue, ag, g); err != nil {
		if ctx.Err() == nil && errors.Is(queue.Err(), context.DeadlineExceeded) {
			return project.ImprovementResult{Action: a.Kind, Limit: project.DeadlineReached}, nil
		}
		return nil, err
	}
	// A finished primary must not occupy a slot while its peer is still working.
	release := sync.OnceFunc(g.release)
	defer release()
	if i := p.Improvement; i.Live() && i.Expired(time.Now()) {
		a.run.StartedAt = time.Time{}
		return project.ImprovementResult{Action: a.Kind, Limit: project.DeadlineReached}, nil
	}
	if run.Kind == project.RunReview && run.Stage == project.StageCorrectness && a.secondReviewer == "" {
		return a.correctnessReview(ctx, func() (project.Result, error) {
			defer release()
			return a.executeTurn(ctx, ag, g, turn, dir)
		})
	}
	return a.executeTurn(ctx, ag, g, turn, dir)
}

func (a *action) independent() bool {
	return a.secondReviewer != "" || a.run.Independent()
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
	if a.secondReviewer != "" {
		held = nil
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
	if a.secondRun != nil {
		a.interruptRun(ctx, a.secondRun)
	}
	if a.run == nil {
		return
	}
	a.interruptRun(ctx, a.run)
}

func (a *action) interruptRun(ctx context.Context, run *project.Run) {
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
