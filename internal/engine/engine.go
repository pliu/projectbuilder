// Package engine carries out the next action of every active project. What that
// is always comes from stored state.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// Deps is what the engine works with.
type Deps struct {
	Store     store.Store
	Workspace workspace.Disk
	Agents    *agent.Registry
	Hosting   hosting.Provider
	Log       *slog.Logger

	GitHubToken    string        // for cloning and pushing; may be empty
	AgentTimeout   time.Duration // for one turn
	MaxConcurrency int           // turns at once, for each agent
	LimitCooldown  time.Duration // after a usage limit without a time
}

// Engine runs at most one worker for each project.
type Engine struct {
	Deps
	// retryDelay is the wait before the second attempt at an action. The wait
	// before the third is four times as long.
	retryDelay time.Duration
	// storeDelay is the wait before using the store again after it failed. Usage
	// is also saved during a shutdown, so it must be short.
	storeDelay time.Duration

	ctx    context.Context // ends when the engine stops
	stop   context.CancelFunc
	wg     sync.WaitGroup
	gates  map[string]*gate // by agent
	mu     sync.Mutex
	closed bool // no worker may start: before Start and after Stop
	// workers has an entry for each project with a running worker. A worker
	// removes its own, under mu and only if there is no wake.
	workers map[string]*worker
}

type worker struct {
	wake      bool               // something changed since the worker last looked
	interrupt context.CancelFunc // ends the current step
}

// storeAttempts is how often a write is tried.
const storeAttempts = 3

// New returns an engine that does nothing until Start.
func New(d Deps) *Engine {
	e := &Engine{
		Deps: d, retryDelay: 5 * time.Second, storeDelay: time.Second,
		gates: map[string]*gate{}, workers: map[string]*worker{}, closed: true,
	}
	e.ctx, e.stop = context.WithCancel(context.Background())
	for _, a := range d.Agents.List() {
		e.gates[a.Name] = newGate(d.MaxConcurrency)
	}
	return e
}

// Start recovers from the last shutdown or crash and continues all active
// projects. The context only applies to this call.
func (e *Engine) Start(ctx context.Context) error {
	if err := e.Workspace.DropPartial(); err != nil {
		e.Log.Error("cannot remove unfinished copies", "error", err)
	}
	if err := e.Store.InterruptOpenRuns(ctx); err != nil {
		return err
	}
	projects, holds, err := e.Store.Recovery(ctx)
	if err != nil {
		return err
	}
	for name, until := range holds {
		if g := e.gates[name]; g != nil {
			g.hold(until)
		}
	}
	deferred := make(map[string]bool)
	for _, p := range projects {
		// The worker must check for suspended work before undoing edits.
		if p.State == project.StateActive && p.Phase == project.PhaseImplementation {
			deferred[p.ID] = true
			continue
		}
		e.tidyStored(ctx, p.ID)
	}
	// Projects that are woken from here on are not missed.
	e.mu.Lock()
	e.closed = e.ctx.Err() != nil
	e.mu.Unlock()
	ids, err := e.Store.ActiveProjectIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		delete(deferred, id)
		e.Wake(id)
	}
	// If a project stopped during recovery, no worker will finish its reset.
	for id := range deferred {
		e.tidyStored(ctx, id)
	}
	return nil
}

// Wake makes the engine look at a project again after its state has changed.
func (e *Engine) Wake(projectID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	if w := e.workers[projectID]; w != nil {
		w.wake = true
		return
	}
	w := &worker{interrupt: func() {}}
	e.workers[projectID] = w
	e.wg.Go(func() { e.work(projectID, w) })
}

// LiftHold lets an agent's waiting turns start before its usage limit was due to
// reset. If the limit still applies, the next turn meets it and holds the agent again.
func (e *Engine) LiftHold(ctx context.Context, agentName string) error {
	g := e.gates[agentName]
	if g == nil {
		return fmt.Errorf("%w: agent %q", store.ErrNotFound, agentName)
	}
	// First on record, or a restart could bring back a hold that was lifted.
	if err := e.Store.LiftHold(ctx, agentName, time.Now()); err != nil {
		return err
	}
	g.lift()
	return nil
}

// Busy reports whether a worker may still touch the project's checkout.
func (e *Engine) Busy(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.workers[id] != nil
}

// Interrupt ends whatever the engine is doing for a project and makes it look
// again. Call it after changing the state, or the same work starts over.
func (e *Engine) Interrupt(projectID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if w := e.workers[projectID]; w != nil {
		w.wake = true
		w.interrupt()
	}
}

// Stop interrupts all work and waits until it has ended or the context does.
func (e *Engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.stop()
	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the engine did not stop in time: %w", ctx.Err())
	}
}

// work performs a project's actions until there is nothing to do.
func (e *Engine) work(id string, w *worker) {
	checkCheckout := true
	for {
		// An interrupt concerns the state before it. The context is therefore
		// created before the state is read.
		ctx, cancel := context.WithCancel(e.ctx)
		e.mu.Lock()
		checkCheckout = checkCheckout || w.wake
		w.wake, w.interrupt = false, cancel
		e.mu.Unlock()
		more := e.step(ctx, id, &checkCheckout)
		cancel()

		e.mu.Lock()
		if e.ctx.Err() != nil || !more && !w.wake {
			delete(e.workers, id)
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()
	}
}

// step performs one action and saves what came of it. It returns whether there
// may be more to do.
func (e *Engine) step(ctx context.Context, id string, checkCheckout *bool) (more bool) {
	log := e.Log.With("project", id)
	defer func() {
		// A panic in an action is handled in perform. This one comes from the
		// code below, which would fail in the same way again.
		if r := recover(); r != nil {
			log.Error("stopped working on the project", "panic", r, "stack", string(debug.Stack()))
			more = false
		}
	}()
	records, err := e.Store.Records(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			log.Error("cannot read the project", "error", err)
		}
		return !errors.Is(err, store.ErrNotFound) && sleep(ctx, e.storeDelay)
	}
	s := records.Snapshot()
	a := project.Next(s)
	if a.Kind == project.Wait {
		e.tidy(ctx, records) // a human may have stopped the project
		return false
	}
	if n := s.Project.Attempt; n > 0 && !sleep(ctx, e.retryDelay<<(2*(n-1))) {
		return true
	}

	act := &action{Engine: e, Action: a, log: log.With("action", a.Kind), snapshot: s, rounds: records.Rounds, revisions: records.Revisions, runs: records.Runs,
		suspended: len(records.Suspended()) > 0}
	defer act.leaveCheckout()
	var result project.Result
	if *checkCheckout && s.Project.Phase == project.PhaseImplementation {
		// With a pending reset we still own the checkout. A turn that works in it decides
		// whether to keep it after matching the saved session and checkpoint.
		var pending bool
		if a.Kind == project.DoImplement || a.Kind == project.DoReview && !act.task().IsBuildReview() {
			pending, err = e.Workspace.PendingReset(s.Project)
		} else {
			err = e.finishReset(ctx, s.Project)
		}
		if err == nil && !pending && a.TaskID != "" {
			err = act.requireClean(ctx, s.SavedCommit())
		}
		if err != nil {
			result = project.Failed{Kind: failureKind(err), Message: err.Error()}
		} else {
			*checkCheckout = false
		}
	}
	if result == nil {
		result = act.perform(ctx)
	}
	saveCtx := context.WithoutCancel(ctx)
	if ctx.Err() != nil {
		// The result may be incomplete, even if it looks like a success.
		act.interrupted(saveCtx)
		return true
	}
	if failed, ok := result.(project.Failed); ok {
		act.log.Warn("action failed", "kind", failed.Kind, "error", failed.Message)
		if !act.suspended {
			e.tryReset(ctx, s.Project) // before handing the repo back to the owner
		}
	}
	err = act.save(ctx, result)
	if err != nil && !errors.Is(err, store.ErrStale) && ctx.Err() == nil {
		// Repeating the action could fail in the same way and cost another
		// turn each time, so a human decides.
		e.tryReset(ctx, s.Project)
		act.suspended = false
		failed := project.Failed{Kind: project.FailureFatal, Message: "The result could not be saved: " + err.Error()}
		for err != nil && !errors.Is(err, store.ErrStale) && ctx.Err() == nil {
			act.log.Error("cannot save the result", "error", err)
			// Without this, the project would stay active with nobody working on it.
			if err = act.save(ctx, failed); err != nil {
				sleep(ctx, 10*e.storeDelay)
			}
		}
	}
	if err != nil {
		// A human changed the project meanwhile, or the engine is stopping.
		act.notSaved(saveCtx, result)
	} else if a.Kind == project.DoReview && !act.suspended {
		e.tryReset(saveCtx, s.Project) // a task reviewer worked in the repo
	}
	return true
}

// persist repeats a write that fails for another reason than a change by a human,
// since the work it records has been done and paid for. It starts no write after
// the context has ended.
func (e *Engine) persist(ctx context.Context, write func() error) error {
	for try := 1; ; try++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := write()
		if err == nil || errors.Is(err, store.ErrStale) || try == storeAttempts {
			return err
		}
		sleep(ctx, e.storeDelay)
	}
}

// sleep returns false if the context ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
