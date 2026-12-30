package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

// promoteBuild moves the repo to a finished build.
func (a *action) promoteBuild(ctx context.Context) (project.Result, error) {
	return project.BuildPromoted{}, a.promote(ctx, a.snapshot.Project.BaseSHA, a.snapshot.SavedCommit())
}

// promote moves the repo from the accepted commit to one that was made in the candidate. A
// human can't interrupt it.
func (a *action) promote(ctx context.Context, base, sha string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := a.snapshot.Project
	err := gitops.Promote(context.WithoutCancel(ctx), a.Workspace.RepoDir(p), a.Workspace.CandidateDir(p), p.WorkBranch, base, sha, p.DocsDir())
	if err != nil {
		return fmt.Errorf("%w: %v", errCheckout, err)
	}
	return nil
}

// deliver publishes what the owner's repo has.
func (a *action) deliver(ctx context.Context) (project.Delivered, error) {
	p := a.snapshot.Project
	text := roles.DescribePullRequest(a.snapshot, a.revisions)
	result := project.Delivered{PRTitle: text.Title, PRBody: text.Body}
	if p.Delivery == project.DeliveryDryRun {
		return result, nil
	}
	repo, ok := a.Hosting.Match(p.RepoURL)
	if !ok {
		return project.Delivered{}, fmt.Errorf("%w: %s can't open a pull request for %s", hosting.ErrRejected, a.Hosting.Name(), p.RepoURL)
	}
	previous := a.snapshot.LastPublication()
	pr := hosting.PullRequest{
		Title: text.Title, Body: text.Body, Head: p.WorkBranch, Base: p.BaseBranch, Draft: text.HasDefects,
		PreviousTitle: previous.PRTitle, PreviousBody: previous.PRBody, AttemptedBody: text.Attempted,
	}
	url, err := a.publish(ctx, repo, gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}, a.snapshot.Accepted().EndSHA, pr)
	if err != nil {
		return project.Delivered{}, err
	}
	result.PRURL = url
	return result, nil
}

// publish preflights the destination, exports only the saved commit, and
// reports whether a failure happened after the branch was already updated.
func (a *action) publish(ctx context.Context, repo hosting.Repo, dst gitops.Source, sha string, pr hosting.PullRequest) (string, error) {
	if err := a.Hosting.CheckTarget(ctx, repo, pr.Head, pr.Base); err != nil {
		return "", err
	}
	if err := gitops.Push(ctx, a.Workspace.RepoDir(a.snapshot.Project), dst, pr.Head, sha); err != nil {
		return "", err
	}
	url, err := a.Hosting.OpenPR(ctx, repo, pr)
	if err != nil {
		return "", fmt.Errorf("branch %s was pushed, but the pull request could not be updated: %w", pr.Head, err)
	}
	return url, nil
}
