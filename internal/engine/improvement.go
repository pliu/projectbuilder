package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/workspace"
)

// A test reviewer can authorize only a fully simulated workflow.
// Real candidates also need a required check for automatic acceptance.
func (a *action) canDelegate(checked bool) bool {
	agents := a.snapshot.Project.Agents
	if !a.Agents.TestOnly(agents.Reviewer) {
		return checked
	}
	return a.Agents.TestOnly(agents.Planner) && a.Agents.TestOnly(agents.Implementer)
}

// checkScope freezes the design the evaluator saw only if it approved it.
func (a *action) checkScope(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	rev := *a.snapshot.Revision
	build := a.snapshot.BuildNumber()
	for _, d := range rev.Documents {
		data, err := a.Workspace.ReadDesign(p, build, rev, d.Path)
		if err != nil {
			return nil, err
		}
		rev.Hashes = append(rev.Hashes, workspace.DocumentHash(d.Path, data))
	}
	result, err := a.turn(ctx)
	checked, ok := result.(project.ImprovementResult)
	if !ok || err != nil || checked.Verdict != project.VerdictPass || !a.canDelegate(true) {
		return result, err
	}
	if err := gitops.CheckContinuation(ctx, a.repo(), p.WorkBranch, p.BaseSHA, p.DocsDir()); err != nil {
		return nil, fmt.Errorf("%w: %v", errCheckout, err)
	}
	checked.CanDelegate = true
	checked.Hashes = rev.Hashes
	return checked, a.Workspace.SaveApproval(p, build, rev)
}

// prepareCandidate leaves the accepted checkout in place. Once the project
// records the build, RepoDir points to the new candidate instead.
func (a *action) prepareCandidate(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Improvement.Current()
	main := a.repo()
	clean := func() error {
		if err := gitops.CheckContinuation(ctx, main, p.WorkBranch, c.Base, p.DocsDir()); err != nil {
			return fmt.Errorf("%w: %v", errCheckout, err)
		}
		return nil
	}
	if err := clean(); err != nil {
		return nil, err
	}
	m, err := a.measure(ctx, c.Base)
	if err != nil {
		return nil, err
	}
	dir := workspace.CandidateDir(a.Workspace, p)
	if err = gitops.Candidate(ctx, main, dir, p.WorkBranch, c.Base); err != nil {
		return nil, err
	}
	if err = workspace.ClearCandidateReset(a.Workspace, p); err != nil {
		return nil, err
	}
	if err = clean(); err != nil {
		return nil, err
	}

	return project.ImprovementResult{Action: a.Kind, Measurement: m, Summary: "Recorded baseline and prepared candidate checkout"}, nil
}

func (a *action) measureCandidate(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Improvement.Current()
	r := project.ImprovementResult{Action: a.Kind}
	r.Candidate = savedCommit(a.snapshot)
	diff, err := gitops.CandidateDiff(ctx, a.repo(), c.Base, r.Candidate, p.DocsDir())
	if err != nil {
		return nil, err
	}
	r.Diff = markdown.Shorten(diff, 24000)
	r.Measurement, err = a.measure(ctx, r.Candidate)
	if err != nil {
		return nil, err
	}
	r.Summary = "Checked candidate " + r.Candidate

	return r, nil
}

func (a *action) promoteCandidate(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Improvement.Current()
	main := workspace.AcceptedDir(a.Workspace, p)
	if err := gitops.Promote(context.WithoutCancel(ctx), main, a.repo(), p.WorkBranch, c.Base, c.Candidate, p.DocsDir()); err != nil {
		return nil, fmt.Errorf("%w: %v", errCheckout, err)
	}

	return project.ImprovementResult{Action: a.Kind, Summary: "Promoted " + c.Candidate}, nil
}
