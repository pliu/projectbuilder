package engine

import (
	"context"
	"fmt"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/roles"
)

// deliver promotes a finished build to the repo first. If the push then fails, a retry goes on
// from there.
func (a *action) deliver(ctx context.Context) (project.Delivered, error) {
	p := a.snapshot.Project
	if p.BuildsBatch() {
		return project.Delivered{}, fmt.Errorf("unaccepted improvement cannot be delivered")
	}
	sha := a.snapshot.SavedCommit()
	if p.Improvement.Publishing() {
		sha = a.snapshot.Accepted().EndSHA // was promoted when it was accepted
	} else if err := a.promote(ctx, p.BaseSHA, sha); err != nil {
		return project.Delivered{}, err
	}
	if p.StaysLocal() || p.Delivery != project.DeliveryDryRun && p.Delivery != project.DeliveryPullRequest {
		return project.Delivered{}, nil
	}
	text := roles.DescribePullRequest(a.snapshot)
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
		PreviousTitle: previous.PRTitle, PreviousBody: previous.PRBody,
	}
	url, err := a.publish(ctx, repo, gitops.Source{URL: p.RepoURL, Token: a.GitHubToken}, sha, pr)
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
