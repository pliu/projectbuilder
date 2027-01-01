package engine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/routing"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func (a *action) turnCommit() string {
	if a.Kind == project.ReviewCorrection {
		return a.snapshot.Project.Work.Current().PendingImplementation.CheckpointSHA
	}
	if a.Kind == project.InspectProduct {
		return a.snapshot.Project.Work.Current().Base
	}
	return a.snapshot.SavedCommit()
}

// prepareCheckout makes the turn's checkout what its commit says.
func (a *action) prepareCheckout(ctx context.Context, dir string) error {
	p := a.snapshot.Project
	if a.usesCandidate() {
		return a.beginReset(ctx, p, a.turnCommit())
	}
	var extra []string
	if a.Kind == project.ReviewCorrection {
		extra = append(extra, a.task().CheckpointSHA, p.DesignCommit)
	}
	if a.Kind == project.DoReview {
		// Its diff starts there. The implementer may have amended that commit.
		extra = append(extra, a.snapshot.ReviewScope(a.task()).Base)
	}
	return gitops.DisposableCheckout(ctx, a.Workspace.SavedDir(p), dir, p.DocsDir(), a.turnCommit(), extra...)
}

// keepsWork reports whether a checkout still has what a suspended turn did there.
func (a *action) keepsWork(ctx context.Context, dir string) (bool, error) {
	p, keeps := a.snapshot.Project, false
	if a.usesCandidate() {
		pending, err := a.Workspace.PendingReset(p)
		if err != nil {
			return false, err
		}
		keeps = pending && gitops.CheckUnfinished(ctx, dir, p.WorkBranch, a.turnCommit()) == nil
	} else {
		keeps = gitops.AtCommit(ctx, dir, a.turnCommit())
	}
	keeps = keeps && gitops.ClearLocks(dir) == nil
	return keeps, ctx.Err() // a check that was stopped says nothing about the work
}

// promptInput collects what the prompt is made from.
func (a *action) promptInput(run project.Run) roles.Input {
	p := a.snapshot.Project
	in := roles.Input{Action: a.Action, Snapshot: a.snapshot, OutputDir: a.Workspace.RunDir(p, run.OutputRunID).Output()}
	if r := a.snapshot.BuildRevision(); r != nil && p.DesignCommit == "" &&
		(a.Kind == project.CheckScope || a.Kind == project.RunPlanner && r.Decision == project.DecisionChangesRequested) {
		in.DesignDir = a.Workspace.DesignDir(p, r.Number)
	}
	if t, ok := a.snapshot.CurrentTask(); ok && !t.IsRepair() {
		if t.IsBuildReview() {
			in.TaskDir = a.Workspace.TaskFile(p, a.snapshot.BuildNumber(), "")
		} else {
			in.TaskFile = a.Workspace.TaskFile(p, a.snapshot.TaskBuild(t.Number), t.Path)
		}
	}
	in.Agent, in.Rounds, in.Revisions, in.Runs = run.Agent, a.rounds, a.revisions, a.runs
	return in
}

// conversation returns the session that the turn uses, and the suspended attempt that it
// continues, if there is one.
func (a *action) conversation(run *project.Run) (c project.Conversation, suspended *project.Run) {
	if !a.Resumable() {
		return c, nil
	}
	if last, kept, ok := project.Suspension(a.runs, *run); ok {
		if kept {
			run.OutputRunID = last.OutputRunID
		}
		return last.Conversation, &last
	}
	if a.independent(*run) {
		return c, nil
	}
	for _, prior := range slices.Backward(a.runs) {
		if prior.Build == run.Build && prior.Role() == run.Role() && prior.TaskID == run.TaskID && !prior.StartedAt.IsZero() {
			if !prior.Returned() {
				break // the server was killed meanwhile, and the session remembers work that is undone
			}
			return prior.Conversation, nil // empty if the owner has discarded the turn
		}
	}
	return c, nil
}

// inherited reports whether the session of a suspended attempt was already used before
// it. The attempt may then have stopped before the agent got its instructions.
func (a *action) inherited(last project.Run) bool {
	return slices.ContainsFunc(a.runs, func(r project.Run) bool {
		return r.Conversation.SessionID == last.Conversation.SessionID && r.OutputRunID != last.OutputRunID
	})
}

// agentTurn returns what the agent is given besides the prompt and the log.
func (a *action) agentTurn(in roles.Input, conversation project.Conversation) agent.Turn {
	turn := agent.Turn{
		OutputDir: in.OutputDir,
		SessionID: conversation.SessionID, ResumeState: conversation.ResumeState,
		Effort: routing.Effort(a.run.Kind),
	}
	if in.EarlierPrompt != "" {
		turn.ReadDirs = append(turn.ReadDirs, filepath.Dir(in.EarlierPrompt))
	}
	if in.DesignDir != "" {
		turn.ReadDirs = append(turn.ReadDirs, in.DesignDir)
	}
	if in.TaskDir != "" {
		turn.ReadDirs = append(turn.ReadDirs, in.TaskDir)
	}
	if in.TaskFile != "" {
		turn.ReadDirs = append(turn.ReadDirs, filepath.Dir(in.TaskFile))
	}
	return turn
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
