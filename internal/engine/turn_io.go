package engine

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
	"github.com/pliu/projectbuilder/internal/store"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func (a *action) checkoutTurn(ctx context.Context, dir string) error {
	p := a.snapshot.Project
	docs := ""
	if p.DesignCommit != "" || len(a.snapshot.PreviousBuilds) > 0 {
		docs = p.DocsDir()
	}
	sha := a.snapshot.SavedCommit()
	if a.Kind == project.InspectProduct || a.Kind == project.RankProposals {
		sha = p.Improvement.Current().Base
		docs = p.DocsDir()
	}
	return gitops.PlannerCheckout(ctx, a.repo(), dir, sha, docs)
}

// promptInput collects what the prompt is made from.
func (a *action) promptInput(run project.Run) roles.Input {
	p := a.snapshot.Project
	in := roles.Input{Action: a.Action, Snapshot: a.snapshot, OutputDir: a.Workspace.RunDir(p, run.ID).Output()}
	if p.CurrentRevision > a.snapshot.Previous().Revision && p.DesignCommit == "" && (a.Kind == project.RunPlanner || a.Kind == project.CheckScope) {
		in.DesignDir = workspace.DesignDir(a.Workspace, p, p.CurrentRevision)
	}
	if t, ok := a.snapshot.CurrentTask(); ok && !t.IsRepair() {
		if t.IsBuildReview() {
			in.TaskDir = workspace.TaskFile(a.Workspace, p, a.snapshot.BuildNumber(), "")
		} else {
			in.TaskFile = workspace.TaskFile(a.Workspace, p, a.snapshot.TaskBuild(t.Number), t.Path)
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

// agentTurn returns what the agent is given besides the prompt and the log.
func (a *action) agentTurn(ctx context.Context, in roles.Input) (agent.Turn, error) {
	var conversation project.Conversation
	var err error
	if !a.independent() {
		conversation, err = a.Store.Conversation(ctx, a.run.Conversation())
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return agent.Turn{}, err
	}
	if conversation.Agent != a.run.Agent {
		conversation = project.Conversation{}
	}
	turn := agent.Turn{
		WorkDir: a.repo(), OutputDir: in.OutputDir,
		SessionID: conversation.SessionID, ResumeState: conversation.ResumeState,
		Effort: "xhigh",
	}
	role := a.run.Role()
	if (role == project.RoleImplementer && !a.task().IsBuildReview()) || (a.run.Agent == claude.Name && role == project.RoleEvaluator) {
		turn.Effort = "high"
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
	return turn, nil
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
