package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-github/v88/github"

	"github.com/pliu/projectbuilder/internal/githuburl"
)

// GitHub is the Provider for github.com.
type GitHub struct {
	token  string
	gitURL string // where repos are cloned from
	http   *http.Client
	client *github.Client
}

var _ Provider = (*GitHub)(nil)

// NewGitHub returns a provider that uses a token. Without one, only Match works.
func NewGitHub(token string) (*GitHub, error) {
	return newGitHub(token, "https://api.github.com/", "https://github.com/")
}

func newGitHub(token, apiURL, gitURL string) (*GitHub, error) {
	httpClient := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// The API client adds the token to every request, wherever it goes.
			if req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host || len(via) > 5 {
				return errors.New("refused to follow a redirect")
			}
			return nil
		},
	}
	options := []github.ClientOptionsFunc{github.WithURLs(&apiURL, nil), github.WithHTTPClient(httpClient)}
	if token != "" {
		options = append(options, github.WithAuthToken(token))
	}
	client, err := github.NewClient(options...)
	return &GitHub{token: token, gitURL: gitURL, http: httpClient, client: client}, err
}

// Name implements Provider.
func (g *GitHub) Name() string { return "GitHub" }

var repoPath = regexp.MustCompile(`^([A-Za-z0-9_-]+)/([A-Za-z0-9._-]+)$`)

// Match implements Provider.
func (g *GitHub) Match(repoURL string) (Repo, bool) {
	path, ok := githuburl.Path(repoURL)
	if !ok {
		return Repo{}, false
	}
	m := repoPath.FindStringSubmatch(strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git"))
	if m == nil || m[2] == "." || m[2] == ".." {
		return Repo{}, false
	}
	return Repo{Owner: m[1], Name: m[2]}, true
}

// CheckPush implements Provider.
func (g *GitHub) CheckPush(ctx context.Context, r Repo) error {
	info, err := g.repo(ctx, r)
	if err != nil {
		return err
	}
	if info.GetArchived() {
		return g.errorf(ErrReadOnly, "%s is archived", r)
	}
	// The permissions in info are those of the user, and the token can have
	// fewer. Starting a push, without sending anything, shows what it can do.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.gitURL+current(info).String()+".git/info/refs?service=git-receive-pack", nil)
	if err != nil {
		return g.explain(ctx, r, err)
	}
	req.SetBasicAuth("x-access-token", g.token)
	resp, err := g.http.Do(req)
	if err != nil {
		return g.explain(ctx, r, err)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code == http.StatusOK:
		// Something in between, such as a proxy's sign-in page, can answer too.
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return g.explain(ctx, r, err)
		}
		// A git server lists its capabilities after a zero byte, also for an
		// empty repo, and ends with 0000.
		if resp.Header.Get("Content-Type") != "application/x-git-receive-pack-advertisement" ||
			!bytes.ContainsRune(body, 0) || !bytes.HasSuffix(body, []byte("0000")) {
			return g.errorf(nil, "GitHub did not give a complete git server's answer")
		}
		return nil
	case !temporary(resp):
		return g.errorf(ErrReadOnly, "the GitHub token cannot push to %s", r)
	default:
		return g.errorf(nil, "GitHub answered with status %d", code)
	}
}

// repo looks up a repo, following renames.
func (g *GitHub) repo(ctx context.Context, r Repo) (*github.Repository, error) {
	if g.token == "" {
		return nil, fmt.Errorf("%w for GitHub: set GITHUB_TOKEN", ErrNoToken)
	}
	info, _, err := g.client.Repositories.Get(ctx, r.Owner, r.Name)
	if err != nil {
		return nil, g.explain(ctx, r, err)
	}
	return info, nil
}

// current returns a repo's present name.
func current(info *github.Repository) Repo {
	return Repo{Owner: info.GetOwner().GetLogin(), Name: info.GetName()}
}

// OpenPR implements Provider.
func (g *GitHub) OpenPR(ctx context.Context, r Repo, pr PullRequest) (string, error) {
	info, err := g.repo(ctx, r)
	if err != nil {
		return "", err
	}
	r = current(info)
	if found, err := g.findPR(ctx, r, pr.Head, pr.Base); err != nil {
		return "", err
	} else if found != nil {
		return g.reconcile(ctx, r, found, pr)
	}
	request := &github.NewPullRequest{Title: &pr.Title, Body: &pr.Body, Head: &pr.Head, Base: &pr.Base, Draft: &pr.Draft}
	created, _, err := g.client.PullRequests.Create(ctx, r.Owner, r.Name, request)
	if err != nil && pr.Draft && strings.Contains(strings.ToLower(err.Error()), "draft pull requests are not supported") {
		// Some private repos have no drafts.
		request.Draft = new(false)
		created, _, err = g.client.PullRequests.Create(ctx, r.Owner, r.Name, request)
	}
	if err == nil {
		return created.GetHTMLURL(), nil
	}
	if strings.Contains(err.Error(), "already exists") {
		// It was created a moment ago and was not in the list yet.
		if found, err := g.findPR(ctx, r, pr.Head, pr.Base); err != nil {
			return "", err
		} else if found != nil {
			return g.reconcile(ctx, r, found, pr)
		}
	}
	return "", g.explain(ctx, r, err)
}

// CheckTarget checks the destination before publishing the branch. OpenPR
// repeats the lookup because the target may change during the push.
func (g *GitHub) CheckTarget(ctx context.Context, r Repo, head, base string) error {
	info, err := g.repo(ctx, r)
	if err != nil {
		return err
	}
	_, err = g.findPR(ctx, current(info), head, base)
	return err
}

func (g *GitHub) findPR(ctx context.Context, r Repo, branch, base string) (*github.PullRequest, error) {
	opts := &github.PullRequestListOptions{State: "open", Head: r.Owner + ":" + branch}
	var found *github.PullRequest
	for {
		prs, resp, err := g.client.PullRequests.List(ctx, r.Owner, r.Name, opts)
		if err != nil {
			return nil, g.explain(ctx, r, err)
		}
		for _, pr := range prs {
			head := pr.GetHead()
			if head.GetRef() != branch || !strings.EqualFold(head.GetRepo().GetFullName(), r.String()) {
				continue
			}
			if pr.GetBase().GetRef() != base {
				return nil, g.errorf(ErrRejected, "open pull request %s targets a different branch than %s", pr.GetHTMLURL(), base)
			}
			found = pr
		}
		if resp.NextPage == 0 {
			return found, nil
		}
		opts.Page = resp.NextPage
	}
}

// Keep manual titles and notes. If someone edited the generated summary
// itself, preserve it below the current one. A retry must not add it again.
func (p PullRequest) updatedBody(old string) string {
	// A description edited on the website comes back with CRLF line endings.
	lf := strings.NewReplacer("\r\n", "\n").Replace
	// A note can start on the line after the summary.
	end := func(body string) string { return strings.TrimRight(lf(body), "\n") }
	old, p.Body, p.PreviousBody = end(old), end(p.Body), end(p.PreviousBody)
	for _, body := range p.AttemptedBodies {
		if tried := end(body); strings.Contains("\n"+old+"\n", "\n"+tried+"\n") {
			p.PreviousBody = tried
			break
		}
	}
	if old == "" || old == p.PreviousBody {
		return p.Body
	}
	// Compare whole lines so a shorter new summary is not mistaken for
	// an existing copy merely because it is a prefix of the previous text.
	padded := "\n" + old + "\n"
	current, previous := "\n"+p.Body+"\n", "\n"+p.PreviousBody+"\n"
	if strings.Contains(padded, current) && !strings.Contains(previous, current) {
		return old
	}
	if p.PreviousBody != "" && strings.Count(padded, previous) == 1 {
		updated := strings.Replace(padded, previous, current, 1)
		return updated[1 : len(updated)-1]
	}
	if strings.Contains(padded, current) {
		return old
	}
	return p.Body + "\n\n---\n\n" + old
}

func (g *GitHub) reconcile(ctx context.Context, r Repo, found *github.PullRequest, p PullRequest) (string, error) {
	body := p.updatedBody(found.GetBody())
	patch := &github.PullRequest{}
	if body != found.GetBody() {
		patch.Body = &body
	}
	if found.GetTitle() == p.PreviousTitle && p.Title != found.GetTitle() {
		patch.Title = &p.Title
	}
	if patch.Title != nil || patch.Body != nil {
		if _, _, err := g.client.PullRequests.Edit(ctx, r.Owner, r.Name, found.GetNumber(), patch); err != nil {
			return "", g.explain(ctx, r, err)
		}
	}
	// Never mark a draft ready on the user's behalf.
	if p.Draft && !found.GetDraft() {
		if err := g.convertToDraft(ctx, r, found.GetNodeID()); err != nil {
			return "", err
		}
	}
	return found.GetHTMLURL(), nil
}

// GitHub's REST edit operation cannot convert an existing PR to draft.
func (g *GitHub) convertToDraft(ctx context.Context, r Repo, id string) error {
	req, err := g.client.NewRequest(ctx, http.MethodPost, "graphql", map[string]any{
		"query":     "mutation($id: ID!) { convertPullRequestToDraft(input: {pullRequestId: $id}) { pullRequest { isDraft } } }",
		"variables": map[string]string{"id": id},
	})
	if err != nil {
		return g.explain(ctx, r, err)
	}
	var result struct {
		Data struct {
			ConvertPullRequestToDraft struct{ PullRequest struct{ IsDraft bool } }
		}
		Errors []struct{ Message string }
	}
	if _, err := g.client.Do(req, &result); err != nil {
		return g.explain(ctx, r, err)
	}
	for _, problem := range result.Errors {
		if !strings.Contains(strings.ToLower(problem.Message), "draft pull requests are not supported") {
			return g.errorf(ErrRejected, "cannot convert pull request to draft: %s", problem.Message)
		}
	}
	if len(result.Errors) == 0 && !result.Data.ConvertPullRequestToDraft.PullRequest.IsDraft {
		return g.errorf(nil, "GitHub did not confirm draft conversion")
	}
	return nil
}

// explain turns a failed call into a readable error, adding one of the errors
// above if retrying cannot help.
func (g *GitHub) explain(ctx context.Context, r Repo, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	// Rate limits have types of their own.
	resp, ok := errors.AsType[*github.ErrorResponse](err)
	if !ok {
		return g.errorf(nil, "GitHub: %v", err)
	}
	detail := resp.Message
	for _, e := range resp.Errors {
		if e.Message != "" {
			detail += ": " + e.Message
		} else {
			detail += fmt.Sprintf(": %s of %s is %s", e.Field, e.Resource, e.Code)
		}
	}
	code := resp.Response.StatusCode
	switch {
	case temporary(resp.Response):
		return g.errorf(nil, "GitHub answered with status %d: %s", code, detail)
	case code == http.StatusUnauthorized:
		return g.errorf(ErrBadToken, "GitHub: %s", detail)
	case code == http.StatusNotFound:
		return g.errorf(ErrNotFound, "%s on GitHub", r)
	case code == http.StatusForbidden:
		return g.errorf(ErrReadOnly, "GitHub refused access to %s: %s", r, detail)
	default:
		return g.errorf(ErrRejected, "GitHub: %s", detail)
	}
}

// temporary reports whether the same request can succeed later.
func temporary(resp *http.Response) bool {
	code := resp.StatusCode
	return code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500 || resp.Header.Get("Retry-After") != ""
}

// errorf returns an error without the token, whatever the arguments contain. The
// kind is one of the errors above, or nil if the problem may be temporary.
func (g *GitHub) errorf(kind error, format string, args ...any) error {
	text := strings.ReplaceAll(fmt.Sprintf(format, args...), g.token, "***")
	if kind == nil {
		return errors.New(text)
	}
	return fmt.Errorf("%w: %s", kind, text)
}
