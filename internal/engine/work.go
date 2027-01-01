package engine

import (
	"context"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func (a *action) evaluate(ctx context.Context) (project.Result, error) {
	result, err := a.turn(ctx)
	return a.withAuthority(result), err
}

// withAuthority keeps a simulated evaluator from approving anything but simulated
// work.
func (a *action) withAuthority(result project.Result) project.Result {
	agents := a.snapshot.Project.Agents
	if !a.Agents.TestOnly(agents.Reviewer) || a.Agents.TestOnly(agents.Planner) && a.Agents.TestOnly(agents.Implementer) {
		return result
	}
	const note = "A simulated reviewer cannot approve real work. "
	if r, ok := result.(project.CorrectionReview); ok && r.Decision == project.CorrectionApproved {
		r.Decision, r.Reason = project.CorrectionOwner, note+r.Reason
		return r
	}
	if r, ok := result.(project.WorkResult); ok && r.Verdict == project.VerdictPass {
		r.Verdict, r.Summary = project.VerdictInconclusive, note+r.Summary
		return r
	}
	return result
}

// checkScope freezes the design the evaluator saw only if it approved it.
func (a *action) checkScope(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	rev := *a.snapshot.Revision

	for _, d := range rev.Documents {
		data, err := a.Workspace.ReadDesign(p, rev, d.Path)
		if err != nil {
			return nil, err
		}
		rev.Hashes = append(rev.Hashes, workspace.DocumentHash(d.Path, data))
	}
	result, err := a.evaluate(ctx)
	checked, ok := result.(project.WorkResult)
	if !ok || err != nil || checked.Verdict != project.VerdictPass {
		return result, err
	}
	checked.Hashes = rev.Hashes
	return checked, a.Workspace.SaveApproval(p, rev)
}

// measureBaseline records what the owner's check says about the version that the work starts from.
func (a *action) measureBaseline(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Work.Current()
	base := c.Base
	if c.Settings.Discover { // the owner's own work was only just started, with the same check
		if err := a.requireClean(ctx, base); err != nil {
			return nil, err
		}
	}
	if p.Blank() {
		return project.WorkResult{Action: a.Kind, Summary: "Starting from scratch"}, nil
	}
	m, err := a.measure(ctx, base)
	if err != nil {
		return nil, err
	}
	return project.WorkResult{Action: a.Kind, Measurement: m, Summary: "Recorded the baseline"}, nil
}

// reviewFeedback decides whether the owner's feedback needs a new design.
func (a *action) reviewFeedback(ctx context.Context) (project.Result, error) {
	if err := a.resetAll(ctx, a.snapshot.Project, a.snapshot.SavedCommit()); err != nil {
		return nil, err
	}
	return a.turn(ctx)
}

func (a *action) measureCandidate(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Work.Current()
	r := project.WorkResult{Action: a.Kind}
	r.Candidate = a.snapshot.SavedCommit()
	if c.After != nil { // the owner has asked for another check
		if err := a.resetAll(ctx, p, r.Candidate); err != nil {
			return nil, err
		}
	}
	diff, err := gitops.CandidateDiff(ctx, a.Workspace.CandidateDir(p), c.Base, r.Candidate, p.DocsDir())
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

// syncBranch first prepares the merge with upstream. Once that is recorded, it moves the
// accepted branch there.
func (a *action) syncBranch(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	base, dir, target := a.snapshot.Accepted().EndSHA, a.Workspace.CandidateDir(p), p.Work.SyncTarget
	if target != "" {
		if err := a.promote(ctx, base, target); err != nil {
			return nil, err
		}
		return project.WorkResult{Action: a.Kind, Candidate: target}, nil
	}
	if err := a.requireClean(ctx, base); err != nil {
		return nil, err
	}
	target, err := gitops.PrepareSync(ctx, gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}, a.Workspace.RepoDir(p), dir, p.WorkBranch, p.BaseBranch, base, p.DocsDir())
	if err != nil {
		return nil, err
	}
	return project.WorkResult{Action: a.Kind, Candidate: target}, nil
}

func (a *action) promoteCandidate(ctx context.Context) (project.Result, error) {
	c := a.snapshot.Project.Work.Current()
	if err := a.promote(ctx, c.Base, c.Candidate); err != nil {
		return nil, err
	}
	return project.WorkResult{Action: a.Kind, Summary: "Promoted " + c.Candidate}, nil
}
