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
	if a.Kind == project.InspectProduct {
		return a.snapshot.Project.Improvement.Current().Base
	}
	return a.snapshot.SavedCommit()
}

func (a *action) checkoutTurn(ctx context.Context, dir string) error {
	p := a.snapshot.Project
	docs := ""
	if p.DesignCommit != "" || len(a.snapshot.PreviousBuilds) > 0 || a.Kind == project.InspectProduct {
		docs = p.DocsDir()
	}
	return gitops.PlannerCheckout(ctx, a.repo(), dir, a.turnCommit(), docs)
}

// promptInput collects what the prompt is made from.
func (a *action) promptInput(run project.Run) roles.Input {
	p := a.snapshot.Project
	in := roles.Input{Action: a.Action, Snapshot: a.snapshot, OutputDir: a.Workspace.RunDir(p, run.OutputRunID).Output()}
	if r := a.snapshot.Revision; p.CurrentRevision > a.snapshot.Previous().Revision && p.DesignCommit == "" &&
		(a.Kind == project.CheckScope || a.Kind == project.RunPlanner && r.Decision == project.DecisionChangesRequested) {
		in.DesignDir = a.Workspace.DesignDir(p, p.CurrentRevision)
	}
	if t, ok := a.snapshot.CurrentTask(); ok && !t.IsRepair() {
		if t.IsBuildReview() {
			in.TaskDir = a.Workspace.TaskFile(p, a.snapshot.BuildNumber(), "")
		} else {
			in.TaskFile = a.Workspace.TaskFile(p, a.snapshot.TaskBuild(t.Number), t.Path)
		}
	}
	in.Rounds, in.Revisions, in.Runs = a.rounds, a.revisions, a.runs
	if run.Kind == project.RunReview {
		// A retry should only describe this reviewer's previous attempts.
		in.Runs = nil
		for _, prior := range a.runs {
			if prior.Agent == run.Agent && prior.TaskID == run.TaskID && prior.Kind == run.Kind {
				in.Runs = append(in.Runs, prior)
			}
		}
	}
	return in
}

// conversation returns what the turn continues, and whether a usage limit suspended
// it. A retry can itself be interrupted, including while still queued, so this walks
// back through interruptions. A completed or failed attempt ends that chain.
func (a *action) conversation(run *project.Run) (c project.Conversation, suspended bool) {
	if a.Kind == project.CheckScope {
		return c, false // the draft may have changed since
	}
	var newest *project.Run // the last to prepare the checkout, even if it never started
	var latest project.Conversation
	for _, prior := range slices.Backward(a.runs) {
		if !prior.SameTurn(*run) {
			continue
		}
		if prior.Status != project.RunLimited && prior.Status != project.RunInterrupted {
			break
		}
		if newest == nil {
			newest = &prior
		}
		// Without a session, the limit came before the CLI supplied it, or the CLI has
		// rejected the one that the turn asked for.
		if (prior.Returned() || prior.MetLimit()) && prior.Conversation.SessionID == "" {
			break
		}
		if !prior.MetLimit() {
			if latest.SessionID == "" {
				latest = prior.Conversation
			}
			continue
		}
		c = prior.Conversation
		// A retry can replace a missing CLI session before being interrupted.
		if latest.SessionID != "" && (latest.SessionID != c.SessionID || latest.ResumeState != "") {
			c = latest
		}
		// A later attempt with its own output folder has reset the checkout. A pause
		// discards the work even if the owner has resumed at once.
		if newest.OutputRunID == prior.OutputRunID && a.lastPause.Before(prior.CreatedAt) {
			run.OutputRunID = prior.OutputRunID
		}
		return c, true
	}
	if a.independent(*run) {
		return project.Conversation{}, false
	}
	for _, prior := range slices.Backward(a.runs) {
		if prior.Build == run.Build && prior.Role() == run.Role() && prior.TaskID == run.TaskID && prior.Returned() {
			return prior.Conversation, false
		}
	}
	return project.Conversation{}, false
}

// agentTurn returns what the agent is given besides the prompt and the log.
func (a *action) agentTurn(in roles.Input, conversation project.Conversation) agent.Turn {
	turn := agent.Turn{
		OutputDir: in.OutputDir,
		SessionID: conversation.SessionID, ResumeState: conversation.ResumeState,
		Effort: routing.Effort(a.run.Kind),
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
