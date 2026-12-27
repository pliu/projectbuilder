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
	"github.com/pliu/projectbuilder/internal/store"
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

func (a *action) quotaScope() project.QuotaScope {
	p := a.snapshot.Project
	return project.QuotaScope{Action: a.Kind, Checkpoint: a.turnCommit(), Revision: p.CurrentRevision}
}

// A quota retry can itself be interrupted, including while still queued.
// Walk back through interruptions to find the matching quota response. A
// completed or failed attempt ends that chain.
func (a *action) conversation(ctx context.Context, run *project.Run) (project.Conversation, error) {
	if a.Kind == project.CheckScope {
		return project.Conversation{}, nil // the draft may have changed since
	}
	var latest project.Conversation
	var newest *project.Run // last to prepare the checkout, even if it never started
	for _, prior := range slices.Backward(a.runs) {
		if prior.Agent != run.Agent || prior.ProjectID != run.ProjectID ||
			prior.Build != run.Build || prior.Session != run.Session || prior.Batch != run.Batch ||
			prior.Kind != run.Kind || prior.TaskID != run.TaskID || prior.Stage != run.Stage || prior.Iteration != run.Iteration {
			continue
		}
		if prior.Status != project.RunLimited && prior.Status != project.RunInterrupted {
			break
		}
		if newest == nil {
			newest = &prior
		}
		if prior.StartedAt.IsZero() {
			continue
		}
		c, err := a.Store.RunConversation(ctx, prior.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return project.Conversation{}, err
		}
		if err == nil && c.SessionID == "" {
			break // the CLI has rejected the session, so there is nothing to continue
		}
		// A shutdown can interrupt the run after the quota record is saved.
		if c.Quota.Action != "" {
			if c.Quota != a.quotaScope() {
				break
			}
			// A retry can replace a missing CLI session before being interrupted.
			if latest.SessionID != "" && (latest.SessionID != c.SessionID || latest.ResumeState != "") {
				c.SessionID, c.ResumeState = latest.SessionID, latest.ResumeState
			}
			// A later attempt with its own output folder has reset the checkout. A
			// pause discards the work even if the owner has resumed at once.
			if newest.OutputRunID == prior.OutputRunID && !c.Paused {
				run.OutputRunID = prior.OutputRunID
			}
			return c, nil
		}
		if prior.Status == project.RunLimited || !prior.NotBefore.IsZero() {
			break // quota was reached before the CLI supplied a session ID
		}
		if latest.SessionID == "" {
			latest = c
		}
	}
	if a.independent(*run) {
		return project.Conversation{}, nil
	}
	c, err := a.Store.Conversation(ctx, run.Conversation())
	c.Quota = project.QuotaScope{} // a limit that it met is not what stopped this turn
	return c, err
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
