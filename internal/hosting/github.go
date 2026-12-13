package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-github/v88/github"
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

var (
	scpForm  = regexp.MustCompile(`^(?:[^@/:]+@)?([^@/:]+):(.*)$`)
	repoPath = regexp.MustCompile(`^/?([A-Za-z0-9_-]+)/([A-Za-z0-9._-]+)$`)
)

// Match implements Provider.
func (g *GitHub) Match(repoURL string) (Repo, bool) {
	var host, path string
	if u, err := url.Parse(repoURL); err == nil && u.Host != "" {
		if u.RawQuery != "" || u.Fragment != "" {
			return Repo{}, false
		}
		switch {
		case u.Scheme == "ssh" && u.Port() == "443" && strings.EqualFold(u.Hostname(), "ssh.github.com"):
			host, path = "github.com", u.Path // for networks that block the usual port
		case u.Scheme == "https" && (u.Port() == "" || u.Port() == "443"), u.Scheme == "ssh" && (u.Port() == "" || u.Port() == "22"):
			host, path = u.Hostname(), u.Path
		}
	} else if m := scpForm.FindStringSubmatch(repoURL); m != nil {
		host, path = m[1], m[2]
	}
	m := repoPath.FindStringSubmatch(strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git"))
	if !strings.EqualFold(host, "github.com") || m == nil || m[2] == "." || m[2] == ".." {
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
	if found, err := g.findPR(ctx, r, pr.Head, pr.Base); err != nil || found != "" {
		return found, err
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
		if found, err := g.findPR(ctx, r, pr.Head, pr.Base); err != nil || found != "" {
			return found, err
		}
	}
	return "", g.explain(ctx, r, err)
}

// findPR returns the URL of the open pull request for a branch, if any.
func (g *GitHub) findPR(ctx context.Context, r Repo, branch, base string) (string, error) {
	prs, _, err := g.client.PullRequests.List(ctx, r.Owner, r.Name, &github.PullRequestListOptions{State: "open", Head: r.Owner + ":" + branch})
	if err != nil {
		return "", g.explain(ctx, r, err)
	}
	var other string
	for _, pr := range prs {
		// A fork in the same organization can have a branch with this name.
		head := pr.GetHead()
		if head.GetRef() == branch && strings.EqualFold(head.GetRepo().GetFullName(), r.String()) {
			if pr.GetBase().GetRef() == base {
				return pr.GetHTMLURL(), nil
			}
			other = pr.GetHTMLURL()
		}
	}
	if other != "" {
		return "", g.errorf(ErrRejected, "open pull request %s targets a different branch than %s", other, base)
	}
	return "", nil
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
