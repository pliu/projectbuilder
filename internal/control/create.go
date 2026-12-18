package control

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/hosting"
	"github.com/pliu/projectbuilder/internal/project"
)

// checkTimeout limits how long creating a project waits for its repo.
const checkTimeout = 30 * time.Second

// NewProject is what a user enters to create a project.
type NewProject struct {
	Improvement *project.ImprovementSettings
	project.Details
	Brief            string
	Source           project.SourceKind
	RepoURL          string
	BaseBranch       string // empty means the repo's default
	Agents           project.Agents
	ExpectedDelivery project.DeliveryKind // if the caller previewed delivery
}

// Preview resolves delivery without probing the repository or contacting the host.
func (s *Service) Preview(source project.SourceKind, url string, agents project.Agents) (project.DeliveryKind, string) {
	d, repo := s.draft(NewProject{Source: source, RepoURL: url, Agents: agents})
	if d.GitHub {
		return d.Delivery(), repo.String()
	}
	return d.Delivery(), ""
}

func (s *Service) draft(n NewProject) (project.Draft, hosting.Repo) {
	var repo hosting.Repo
	d := project.Draft{
		Improvement: n.Improvement, Details: n.Details, Brief: n.Brief, Source: n.Source, Agents: n.Agents,
	}
	if n.Source == project.SourceGit {
		d.RepoURL, d.BaseBranch = strings.TrimSpace(n.RepoURL), strings.TrimSpace(n.BaseBranch)
		repo, d.GitHub = s.Hosting.Match(d.RepoURL)
		d.DryRun = !s.AllowTestDelivery && (s.Agents.TestOnly(n.Agents.Planner) || s.Agents.TestOnly(n.Agents.Implementer) || s.Agents.TestOnly(n.Agents.Reviewer))
	}
	return d, repo
}

// Create checks a new project, including access to its repo, and starts it. All
// problems are reported together, and then nothing is created.
func (s *Service) Create(ctx context.Context, n NewProject) (id string, err error) {
	d, repo := s.draft(n)
	if n.ExpectedDelivery != "" && d.Delivery() != n.ExpectedDelivery {
		return "", fmt.Errorf("%w: delivery changed. Review the updated result before creating the project", project.ErrConflict)
	}
	fields := map[string]string{}
	if err := d.Validate(); err != nil {
		invalid, ok := errors.AsType[*project.InvalidError](err)
		if !ok {
			return "", err
		}
		fields = invalid.Fields
	}
	for _, role := range []project.Role{project.RolePlanner, project.RoleImplementer, project.RoleReviewer} {
		name, field := n.Agents.For(role), "agents."+string(role)
		if _, ok := s.Agents.Get(name); name != "" && !ok {
			fields[field] = fmt.Sprintf("there is no agent named %q", name)
		} else if ok && !s.Agents.Available(name) {
			fields[field] = fmt.Sprintf("%s is not available; check that it is installed and logged in", name)
		}
	}
	if d.RepoURL != "" {
		s.checkRepo(ctx, &d, repo, fields)
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	if len(fields) > 0 {
		return "", &project.InvalidError{Fields: fields}
	}

	p, event, err := project.New(d, actor(ctx), time.Now())
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateProject(ctx, p, event); err != nil {
		return "", err
	}
	s.Wake(p.ID)
	return p.ID, nil
}

// checkRepo makes sure that the repo can be cloned and, if a pull request will be
// opened, pushed to. It completes the draft and adds any problems to fields.
func (s *Service) checkRepo(ctx context.Context, d *project.Draft, repo hosting.Repo, fields map[string]string) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	const url, branch = "source.url", "source.base_branch"

	info, err := s.probe(ctx, gitops.Source{URL: d.RepoURL, Token: s.GitHubToken})
	if err != nil {
		fields[url] = s.explain(err)
		return
	}
	d.BaseBranch = cmp.Or(d.BaseBranch, info.DefaultBranch)
	if d.BaseBranch == "" {
		fields[branch] = "is required, because the repository has no default branch"
	} else if !slices.Contains(info.Branches, d.BaseBranch) { // a server can hide even its default
		fields[branch] = fmt.Sprintf("the repository has no branch named %q", d.BaseBranch)
	}
	// Git can't have both a branch and branches below its name.
	isFolder := func(name string) bool { return strings.EqualFold(name, project.BranchFolder) }
	if isFolder(d.BaseBranch) {
		fields[branch] = fmt.Sprintf("can't be %q, because new branches start with this name", d.BaseBranch)
	}

	if d.Delivery() != project.DeliveryPullRequest {
		return
	}
	if fields[branch] == "" && slices.ContainsFunc(info.Branches, isFolder) {
		fields[url] = fmt.Sprintf("the repository has a branch named %q, so the result can't be pushed to a branch that starts with this name", project.BranchFolder)
		return
	}
	if err := s.Hosting.CheckPush(ctx, repo); err != nil {
		fields[url] = "a pull request can't be opened there: " + s.explain(err)
	}
}

// explain says what is wrong with a repo in words for the form.
func (s *Service) explain(err error) string {
	switch {
	case errors.Is(err, gitops.ErrInvalidSource):
		return strings.TrimPrefix(err.Error(), gitops.ErrInvalidSource.Error()+": ")
	case errors.Is(err, gitops.ErrEmpty):
		return "the repository has no commits; start from scratch instead, or add a first commit"
	case errors.Is(err, hosting.ErrNoToken):
		return "GITHUB_TOKEN is not set on the server"
	case errors.Is(err, hosting.ErrBadToken):
		return "GitHub rejected the server's GITHUB_TOKEN"
	case errors.Is(err, hosting.ErrReadOnly):
		return "the server's GITHUB_TOKEN has no write access"
	case errors.Is(err, context.DeadlineExceeded):
		return "the repository did not answer in time"
	case errors.Is(err, gitops.ErrNotFound), errors.Is(err, gitops.ErrAccess), errors.Is(err, hosting.ErrNotFound):
		if s.GitHubToken == "" {
			return "the repository does not exist or is private; private GitHub repositories need GITHUB_TOKEN on the server"
		}
		return "the repository does not exist, or the server has no access to it"
	default:
		return "the repository can't be reached: " + err.Error()
	}
}
