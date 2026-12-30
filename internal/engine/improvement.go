package engine

import (
	"context"
	"fmt"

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
	switch r := result.(type) {
	case project.ProductReview:
		if r.Verdict == project.VerdictPass {
			r.Verdict, r.Summary = project.VerdictInconclusive, note+r.Summary
		}
		return r
	case project.ImprovementResult:
		if r.Verdict == project.VerdictPass {
			r.Verdict, r.Summary = project.VerdictInconclusive, note+r.Summary
		}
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
	checked, ok := result.(project.ImprovementResult)
	if !ok || err != nil || checked.Verdict != project.VerdictPass {
		return result, err
	}
	if err := a.requireClean(ctx, p.DesignBase()); err != nil {
		return nil, err
	}
	checked.Hashes = rev.Hashes
	return checked, a.Workspace.SaveApproval(p, rev)
}

// measureBaseline records what the owner's check says about the version to improve.
func (a *action) measureBaseline(ctx context.Context) (project.Result, error) {
	base := a.snapshot.Project.Improvement.Current().Base
	if err := a.requireClean(ctx, base); err != nil {
		return nil, err
	}
	m, err := a.measure(ctx, base)
	if err != nil {
		return nil, err
	}
	return project.ImprovementResult{Action: a.Kind, Measurement: m, Summary: "Recorded the baseline"}, nil
}

func (a *action) measureCandidate(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Improvement.Current()
	r := project.ImprovementResult{Action: a.Kind}
	r.Candidate = a.snapshot.SavedCommit()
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
	base, dir, target := a.snapshot.Accepted().EndSHA, a.Workspace.CandidateDir(p), p.Improvement.SyncTarget
	if target != "" {
		if err := a.promote(ctx, base, target); err != nil {
			return nil, err
		}
		return project.ImprovementResult{Action: a.Kind, Candidate: target}, nil
	}
	if err := a.requireClean(ctx, base); err != nil {
		return nil, err
	}
	target, err := gitops.PrepareSync(ctx, gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}, a.Workspace.RepoDir(p), dir, p.WorkBranch, p.BaseBranch, base)
	if err != nil {
		return nil, err
	}
	return project.ImprovementResult{Action: a.Kind, Candidate: target}, gitops.CheckDesignRoom(dir, p.DocsDir())
}

func (a *action) promoteCandidate(ctx context.Context) (project.Result, error) {
	c := a.snapshot.Project.Improvement.Current()
	if err := a.promote(ctx, c.Base, c.Candidate); err != nil {
		return nil, err
	}
	return project.ImprovementResult{Action: a.Kind, Summary: "Promoted " + c.Candidate}, nil
}

// promote moves the repo from the accepted commit to one that was made in the candidate. A
// human can't interrupt it.
func (a *action) promote(ctx context.Context, base, sha string) error {
	p := a.snapshot.Project
	err := gitops.Promote(context.WithoutCancel(ctx), a.Workspace.RepoDir(p), a.Workspace.CandidateDir(p), p.WorkBranch, base, sha, p.DocsDir())
	if err != nil {
		return fmt.Errorf("%w: %v", errCheckout, err)
	}
	return nil
}
