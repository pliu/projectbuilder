package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/gitops"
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
	a.log = a.log.With("run", run.ID)
	in, err := a.promptInput(ctx, run)
	if err != nil {
		return nil, err
	}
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
	if run.Role() == project.RolePlanner || run.Independent() {
		dir, cleanup, err := a.Workspace.PlannerDir(p)
		if err != nil {
			return nil, err
		}
		defer cleanup()
		turn.WorkDir = dir
		docs := ""
		if p.DesignCommit != "" || len(a.snapshot.PreviousBuilds) > 0 {
			docs = p.DocsDir()
		}
		sha := savedCommit(a.snapshot)
		if a.Kind == project.InspectProduct || a.Kind == project.RankProposals {
			sha = p.Improvement.Current().Base
			docs = p.DocsDir()
		}
		if err := gitops.PlannerCheckout(ctx, a.repo(), turn.WorkDir, sha, docs); err != nil {
			return nil, err
		}
	}

	g := a.gates[run.Agent]
	queue := ctx
	if i := p.Improvement; i.Live() {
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
	defer g.release()
	if i := p.Improvement; i.Live() && !time.Now().Before(i.Deadline) {
		a.run.StartedAt = time.Time{}
		return project.ImprovementResult{Action: a.Kind, Limit: project.DeadlineReached}, nil
	}
	err = a.runAgent(ctx, ag, g, turn)
	if _, limited := errors.AsType[*agent.LimitError](err); limited {
		return project.Failed{Kind: project.FailureLimited, Message: err.Error(), RetryAt: a.run.NotBefore}, nil
	}
	if err != nil {
		return nil, err
	}
	return a.readOutput(dir)
}

// promptInput collects what the prompt is made from.
func (a *action) promptInput(ctx context.Context, run project.Run) (roles.Input, error) {
	p := a.snapshot.Project
	in := roles.Input{Action: a.Action, Snapshot: a.snapshot, OutputDir: a.Workspace.RunDir(p, run.ID).Output()}
	if p.CurrentRevision > a.snapshot.Previous().Revision && p.DesignCommit == "" && (a.Kind == project.RunPlanner || a.Kind == project.CheckScope) {
		in.DesignDir = workspace.DesignDir(a.Workspace, p, p.CurrentRevision)
	}
	if t, ok := a.snapshot.CurrentTask(); ok && t.RepairBrief == "" {
		in.TaskFile = workspace.TaskFile(a.Workspace, p, a.snapshot.TaskBuild(t.Number), t.Path)
	}
	var errs [3]error
	in.Rounds, errs[0] = a.Store.Rounds(ctx, p.ID)
	in.Revisions, errs[1] = a.Store.Revisions(ctx, p.ID)
	in.Runs, errs[2] = a.Store.Runs(ctx, p.ID)
	return in, errors.Join(errs[:]...)
}

// agentTurn returns what the agent is given besides the prompt and the log.
func (a *action) agentTurn(ctx context.Context, in roles.Input) (agent.Turn, error) {
	var conversation project.Conversation
	var err error
	if !a.run.Independent() {
		conversation, err = a.Store.Conversation(ctx, a.run.Conversation())
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return agent.Turn{}, err
	}
	turn := agent.Turn{
		WorkDir: a.repo(), OutputDir: in.OutputDir,
		SessionID: conversation.SessionID, ResumeState: conversation.ResumeState,
	}
	if in.DesignDir != "" {
		turn.ReadDirs = append(turn.ReadDirs, in.DesignDir)
	}
	if in.TaskFile != "" {
		turn.ReadDirs = append(turn.ReadDirs, filepath.Dir(in.TaskFile))
	}
	return turn, nil
}

// begin waits until the agent may start and records that it runs. Without an error,
// the caller must release the gate.
func (a *action) begin(ctx context.Context, ag agent.Agent, g *gate) error {
	for {
		err := g.acquire(ctx, a.run.NotBefore, func(until time.Time) {
			a.run.NotBefore = until
			a.updateRun(ctx)
		})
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

// runAgent calls the agent and saves its time, usage and conversation, whatever
// the outcome. After a usage limit, it also holds the gate.
func (a *action) runAgent(ctx context.Context, ag agent.Agent, g *gate, turn agent.Turn) error {
	start := time.Now()
	result, err := a.call(ctx, ag, turn)
	duration := time.Since(start)
	a.run.StartedAt = start // instead of when it was recorded as running
	limit, limited := errors.AsType[*agent.LimitError](err)
	if limited {
		a.run.NotBefore = limit.RetryAt
		if limit.RetryAt.IsZero() {
			a.run.NotBefore = time.Now().Add(a.LimitCooldown)
		}
		// A time that has passed must not make the agent run in a tight loop.
		if now := time.Now(); !a.run.NotBefore.After(now) {
			a.run.NotBefore = now.Add(a.retryDelay)
		}
		g.hold(a.run.NotBefore) // at once, before another project starts a turn
	}

	if result == nil {
		result = &agent.Result{}
	}
	if result.Message != "" {
		fmt.Fprintf(turn.Log, "%s\n", result.Message)
	}
	a.run.RunUsage = usage(result, duration)
	if limited {
		a.run.LimitedUntil = a.run.NotBefore
	}
	conversation := project.Conversation{
		ConversationKey: a.run.Conversation(), Agent: a.run.Agent, SessionID: result.SessionID, ResumeState: result.ResumeState,
	}
	if a.run.Independent() {
		conversation.SessionID = ""
	}
	saveCtx := context.WithoutCancel(ctx)
	saveErr := a.persist(saveCtx, func() error { return a.Store.RecordUsage(saveCtx, a.run.ID, a.run.RunUsage, conversation) })
	if saveErr != nil {
		// Another turn would not know where the conversation or its totals are.
		// This matters more than the turn's own error, which is only mentioned.
		return fmt.Errorf("%w: %w (the turn itself returned: %v)", errNotSaved, saveErr, err)
	}
	if err != nil && !limited && ctx.Err() == nil {
		// The agent may have been logged out since the last check.
		if a.Agents.Refresh(ctx); !a.Agents.Available(ag.Name()) {
			return fmt.Errorf("%w. It said: %w", unavailable(ag), err)
		}
	}
	return err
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

// readOutput checks what the agent wrote and copies documents into place.
func (a *action) readOutput(dir workspace.RunDir) (project.Result, error) {
	files := dir.Files()
	result, err := roles.ReadOutput(a.Action, a.snapshot, files.Read)
	if err != nil {
		return nil, err
	}
	p := a.snapshot.Project
	switch r := result.(type) {
	case project.DesignWritten:
		err = a.Workspace.ImportDesign(p, files, p.CurrentRevision+1, paths(r.Documents))
	case project.TasksWritten:
		err = a.Workspace.ImportTasks(p, files, a.snapshot.BuildNumber(), paths(r.Tasks))
	}
	if errors.Is(err, workspace.ErrInvalidFile) {
		err = &roles.OutputError{Problems: []string{err.Error()}}
	}
	return result, err
}

func paths(docs []project.Document) []string {
	var out []string
	for _, d := range docs {
		out = append(out, d.Path)
	}
	return out
}

// interrupted completes the record of a turn whose result is not used. If the turn met
// a usage limit, that stays on record, since it concerns the agent.
func (a *action) interrupted(ctx context.Context) {
	if a.run == nil {
		return
	}
	a.run.Status, a.run.FinishedAt = project.RunInterrupted, time.Now()
	// While the server is live, a terminal write must finish before another
	// turn can start. On shutdown the startup sweep is the fallback.
	for delay := a.storeDelay; ; delay = min(2*delay, 10*a.storeDelay) {
		err := a.Store.UpdateRun(ctx, *a.run, runEvent(*a.run))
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
