package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const token = "secret-token"

func TestMatch(t *testing.T) {
	g, err := NewGitHub("")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{
		"https://github.com/me/my.repo", "https://github.com/me/my.repo.git", "https://github.com/me/my.repo/", "https://GitHub.com/me/my.repo.git/",
		"https://github.com:443/me/my.repo", "https://token@github.com/me/my.repo", "https://github.com/me/my%2Erepo%2Egit",
		"ssh://git@github.com:/me/my.repo",
		"git@github.com:me/my.repo.git", "git@github.com:me/my.repo", "github.com:me/my.repo", "git@github.com:/me/my.repo",
		"ssh://git@github.com/me/my.repo.git", "ssh://git@github.com:22/me/my.repo", "ssh://github.com/me/my.repo",
		"ssh://git@ssh.github.com:443/me/my.repo.git",
	} {
		if r, ok := g.Match(u); !ok || r != (Repo{"me", "my.repo"}) {
			t.Errorf("%s: got %v, %v", u, r, ok)
		}
	}
	for _, u := range []string{
		"", "/home/me/github.com/me/x", "https://github.com", "https://github.com/me", "https://github.com/me/", "https://github.com/me/x/tree/main",
		"https://github.com.example.org/me/x", "https://example.org/github.com/me/x", "https://github.com@example.org/me/x",
		"https://notgithub.com/me/x", "https://gist.github.com/me/x", "https://github.com:8443/me/x", "https://github.com/me/x?y=1", "https://github.com/me/x%",
		"https://github.com/me/..", "https://github.com/../x", "https://github.com/me/.git",
		"git@github.com.example.org:me/x", "git@example.org:github.com/me/x", "github.com@example.org:me/x", "ssh://git@github.com.example.org/me/x",
		"ssh://git@github.com:2222/me/x", "ssh://git@ssh.github.com/me/x", "https://ssh.github.com/me/x", "http://github.com/me/x", "git://github.com/me/x", "https://gitlab.com/me/x",
	} {
		if r, ok := g.Match(u); ok {
			t.Errorf("%s: matched %v", u, r)
		}
	}
}

// fake is a GitHub with one repo, me/x. Its handlers can be replaced.
type fake struct {
	*GitHub
	handlers map[string]http.HandlerFunc // by method and path
	prs      []map[string]any
	created  int
	noDrafts bool
	refused  int // drafts
	requests []string
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func answer(status int, v any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { reply(w, status, v) }
}

func (f *fake) addPR(repo, branch string, draft bool) {
	n := len(f.prs) + 1
	f.prs = append(f.prs, map[string]any{
		"number": n, "node_id": "PR_1", "title": pr.Title, "body": pr.Body,
		"html_url": fmt.Sprintf("https://github.com/me/x/pull/%d", n), "draft": draft,
		"base": map[string]any{"ref": "main"},
		"head": map[string]any{"ref": branch, "repo": map[string]any{"full_name": repo}},
	})
}

var repoInfo = map[string]any{"name": "x", "owner": map[string]any{"login": "me"}, "permissions": map[string]any{"push": true}}

const (
	getRepo   = "GET /repos/me/x"
	createPR  = "POST /repos/me/x/pulls"
	pushCheck = "GET /git/me/x.git/info/refs"
)

// advertisement is how a git server answers the start of a push to an empty repo.
const advertisement = "001f# service=git-receive-pack\n0000" +
	"004b0000000000000000000000000000000000000000 capabilities^{}\x00report-status\n0000"

func advertise(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
	fmt.Fprint(w, body)
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{}
	f.handlers = map[string]http.HandlerFunc{
		getRepo: answer(200, repoInfo),
		"POST /graphql": func(w http.ResponseWriter, r *http.Request) {
			if f.noDrafts {
				reply(w, 200, map[string]any{"errors": []any{map[string]string{"message": "Draft pull requests are not supported in this repository."}}})
				return
			}
			var payload struct {
				Query     string
				Variables map[string]string
			}
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Variables["id"] != "PR_1" || !strings.Contains(payload.Query, "convertPullRequestToDraft") {
				t.Error("invalid draft request")
			}
			f.prs[0]["draft"] = true
			reply(w, 200, map[string]any{"data": map[string]any{"convertPullRequestToDraft": map[string]any{"pullRequest": map[string]bool{"isDraft": true}}}})
		},
		"PATCH /repos/me/x/pulls/1": func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&f.prs[0]); err != nil {
				t.Error(err)
			}
			reply(w, 200, f.prs[0])
		},
		pushCheck: func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery != "service=git-receive-pack" {
				t.Errorf("unexpected query %q", r.URL.RawQuery)
			}
			advertise(w, advertisement)
		},
		"GET /repos/me/x/pulls": func(w http.ResponseWriter, r *http.Request) {
			if q := r.URL.Query(); q.Get("state") != "open" || !strings.HasPrefix(q.Get("head"), "me:") {
				t.Errorf("unexpected query %v", q)
			}
			reply(w, 200, f.prs)
		},
		createPR: func(w http.ResponseWriter, r *http.Request) {
			var body PullRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Title != pr.Title || body.Body != pr.Body || body.Base != pr.Base {
				t.Errorf("unexpected request %+v, %v", body, err)
			}
			if f.noDrafts && body.Draft {
				f.refused++
				reply(w, 422, map[string]any{"message": "Draft pull requests are not supported in this repository."})
				return
			}
			f.created++
			f.addPR("me/x", body.Head, body.Draft)
			reply(w, 201, f.prs[len(f.prs)-1])
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, password, _ := r.BasicAuth()
		if r.Header.Get("Authorization") != "Bearer "+token && password != token {
			t.Errorf("%s %s: wrong credentials", r.Method, r.URL)
		}
		route := r.Method + " " + r.URL.Path
		f.requests = append(f.requests, route)
		h := f.handlers[route]
		if h == nil {
			reply(w, 404, map[string]any{"message": "Not Found"})
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	g, err := newGitHub(token, srv.URL+"/", srv.URL+"/git/")
	if err != nil {
		t.Fatal(err)
	}
	f.GitHub = g
	return f
}

var (
	repo      = Repo{"me", "x"}
	pr        = PullRequest{Title: "T", Body: "B", Head: "work/x", Base: "main"}
	permanent = []error{ErrNoToken, ErrBadToken, ErrNotFound, ErrReadOnly, ErrRejected}
)

// check expects one of the permanent errors, or a temporary one if want is nil.
func check(t *testing.T, name string, err, want error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: no error", name)
		return
	}
	for _, p := range permanent {
		if errors.Is(err, p) != (p == want) {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("%s: the error contains the token", name)
	}
}

func TestCheckPush(t *testing.T) {
	f := newFake(t)
	if err := f.CheckPush(t.Context(), repo); err != nil {
		t.Error(err)
	}
	check(t, "missing repo", f.CheckPush(t.Context(), Repo{"me", "nope"}), ErrNotFound)
	// The user can push, but the token cannot.
	for _, status := range []int{401, 403, 404} {
		f.handlers[pushCheck] = answer(status, nil)
		check(t, "read access", f.CheckPush(t.Context(), repo), ErrReadOnly)
	}
	f.handlers[pushCheck] = answer(503, nil)
	check(t, "git server down", f.CheckPush(t.Context(), repo), nil)
	for name, h := range map[string]http.HandlerFunc{
		"sign-in page":     func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>Sign in</html>") },
		"wrong type":       func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, advertisement) },
		"empty answer":     func(w http.ResponseWriter, r *http.Request) { advertise(w, "") },
		"only the service": func(w http.ResponseWriter, r *http.Request) { advertise(w, advertisement[:35]) },
		"cut off":          func(w http.ResponseWriter, r *http.Request) { advertise(w, advertisement[:100]) },
		"lost connection": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			advertise(w, advertisement)
		},
	} {
		f.handlers[pushCheck] = h
		check(t, name, f.CheckPush(t.Context(), repo), nil)
	}
	f.handlers[pushCheck] = func(w http.ResponseWriter, r *http.Request) {
		advertise(w, "001e# service=git-receive-pack"+advertisement[31:])
	}
	if err := f.CheckPush(t.Context(), repo); err != nil {
		t.Errorf("without the optional newline: %v", err)
	}
	f.handlers[getRepo] = answer(200, map[string]any{"name": token + "%zz", "owner": map[string]any{"login": "me"}})
	check(t, "malformed name", f.CheckPush(t.Context(), repo), nil)
	check(t, "token in the name", f.CheckPush(t.Context(), Repo{"me", token}), ErrNotFound)
	archived := maps.Clone(repoInfo)
	archived["archived"] = true
	f.handlers[getRepo] = answer(200, archived)
	check(t, "archived", f.CheckPush(t.Context(), repo), ErrReadOnly)
	f.handlers[getRepo] = answer(401, map[string]any{"message": "Bad credentials " + token})
	check(t, "bad token", f.CheckPush(t.Context(), repo), ErrBadToken)
	none, err := NewGitHub("")
	if err != nil {
		t.Fatal(err)
	}
	check(t, "no token", none.CheckPush(t.Context(), repo), ErrNoToken)
	_, err = none.OpenPR(t.Context(), repo, pr)
	check(t, "no token", err, ErrNoToken)
}

func TestOpenPR(t *testing.T) {
	for _, draft := range []bool{false, true} {
		f := newFake(t)
		f.addPR("me/fork", pr.Head, false) // someone else's branch of the same name
		pr := pr
		pr.Draft = draft
		for range 2 {
			if u, err := f.OpenPR(t.Context(), repo, pr); err != nil || u != "https://github.com/me/x/pull/2" {
				t.Errorf("got %q, %v", u, err)
			}
		}
		if f.created != 1 || f.prs[1]["draft"] != draft {
			t.Errorf("created %d, %v", f.created, f.prs)
		}
	}
}

func TestOpenPRAfterLostResponse(t *testing.T) {
	f := newFake(t)
	create := f.handlers[createPR]
	f.handlers[createPR] = func(w http.ResponseWriter, r *http.Request) {
		create(httptest.NewRecorder(), r)
		reply(w, 502, map[string]any{"message": "Bad Gateway"})
	}
	_, err := f.OpenPR(t.Context(), repo, pr)
	check(t, "lost response", err, nil)
	if u, err := f.OpenPR(t.Context(), repo, pr); err != nil || u == "" || f.created != 1 {
		t.Errorf("got %q, %v after creating %d", u, err, f.created)
	}
}

func TestOpenPRCreatedMeanwhile(t *testing.T) {
	f := newFake(t)
	f.handlers[createPR] = func(w http.ResponseWriter, r *http.Request) {
		f.addPR("me/x", pr.Head, false)
		reply(w, 422, map[string]any{"message": "Validation Failed", "errors": []any{map[string]any{"message": "A pull request already exists for me:work/x."}}})
	}
	if u, err := f.OpenPR(t.Context(), repo, pr); err != nil || u != "https://github.com/me/x/pull/1" {
		t.Errorf("got %q, %v", u, err)
	}
}

func TestOpenPRWithoutDraftSupport(t *testing.T) {
	f := newFake(t)
	f.noDrafts = true
	pr := pr
	pr.Draft = true
	if _, err := f.OpenPR(t.Context(), repo, pr); err != nil {
		t.Fatal(err)
	}
	// Only the creation is repeated, so a failing lookup can't prevent it.
	if want := []string{getRepo, "GET /repos/me/x/pulls", createPR, createPR}; !slices.Equal(f.requests, want) {
		t.Errorf("sent %v, want %v", f.requests, want)
	}
	if u, err := f.OpenPR(t.Context(), repo, pr); err != nil || u != "https://github.com/me/x/pull/1" {
		t.Errorf("got %q, %v", u, err)
	}
	if f.refused != 1 || f.created != 1 || f.prs[0]["draft"] != false {
		t.Errorf("refused %d, created %d, %v", f.refused, f.created, f.prs)
	}

	// Other refusals of a draft are reported, not worked around.
	f = newFake(t)
	f.handlers[createPR] = func(w http.ResponseWriter, r *http.Request) {
		f.created++
		reply(w, 422, map[string]any{"message": "Validation Failed"})
	}
	_, err := f.OpenPR(t.Context(), repo, pr)
	check(t, "other refusal", err, ErrRejected)
	if f.created != 1 {
		t.Errorf("tried %d times", f.created)
	}
}

func TestOpenPRFindsExistingWithoutWriteAccess(t *testing.T) {
	f := newFake(t)
	f.addPR("me/x", pr.Head, false)
	f.handlers[getRepo] = answer(200, map[string]any{"name": "x", "owner": map[string]any{"login": "me"}, "archived": true})
	f.handlers[pushCheck] = answer(403, nil)
	if u, err := f.OpenPR(t.Context(), repo, pr); err != nil || u != "https://github.com/me/x/pull/1" {
		t.Errorf("got %q, %v", u, err)
	}
}

func TestRenamedRepo(t *testing.T) {
	f := newFake(t)
	f.handlers["GET /repos/old/name"] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/repositories/7", http.StatusMovedPermanently)
	}
	f.handlers["GET /repositories/7"] = f.handlers[getRepo]
	if err := f.CheckPush(t.Context(), Repo{"old", "name"}); err != nil {
		t.Error(err)
	}
	for range 2 {
		if u, err := f.OpenPR(t.Context(), Repo{"old", "name"}, pr); err != nil || u != "https://github.com/me/x/pull/1" {
			t.Errorf("got %q, %v", u, err)
		}
	}
}

func TestErrors(t *testing.T) {
	later := fmt.Sprint(time.Now().Add(time.Hour).Unix())
	for name, c := range map[string]struct {
		status  int
		body    any
		headers map[string]string
		want    error
		detail  string
	}{
		"forbidden":            {403, map[string]any{"message": "Resource not accessible by personal access token"}, nil, ErrReadOnly, ""},
		"rate limit":           {403, map[string]any{"message": "API rate limit exceeded"}, map[string]string{"X-RateLimit-Limit": "5000", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": later}, nil, ""},
		"secondary rate limit": {403, map[string]any{"message": "You have exceeded a secondary rate limit", "documentation_url": "https://docs.github.com/rest#secondary-rate-limits"}, map[string]string{"Retry-After": "60"}, nil, ""},
		"undocumented limit":   {403, map[string]any{"message": "wait"}, map[string]string{"Retry-After": "60"}, nil, ""},
		"too many requests":    {429, map[string]any{"message": "slow down"}, nil, nil, ""},
		"server error":         {500, map[string]any{"message": token}, nil, nil, ""},
		"invalid":              {422, map[string]any{"message": "Validation Failed", "errors": []any{map[string]any{"message": "No commits between main and work/x"}}}, nil, ErrRejected, "No commits between"},
		"invalid field":        {422, map[string]any{"message": "Validation Failed", "errors": []any{map[string]any{"resource": "PullRequest", "field": "base", "code": "invalid"}}}, nil, ErrRejected, "base of PullRequest is invalid"},
	} {
		f := newFake(t)
		f.handlers[createPR] = func(w http.ResponseWriter, r *http.Request) {
			for k, v := range c.headers {
				w.Header().Set(k, v)
			}
			reply(w, c.status, c.body)
		}
		_, err := f.OpenPR(t.Context(), repo, pr)
		check(t, name, err, c.want)
		if err != nil && !strings.Contains(err.Error(), c.detail) {
			t.Errorf("%s: the reason is missing: %v", name, err)
		}
	}
}

func TestRedirectToAnotherHost(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("another host received a request with %q", r.Header.Get("Authorization"))
	}))
	defer other.Close()
	f := newFake(t)
	for _, status := range []int{301, 302, 307} {
		f.handlers[getRepo] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, status) }
		check(t, "redirect", f.CheckPush(t.Context(), repo), nil)
	}
}

func TestUnreachableAndCancelled(t *testing.T) {
	g, err := newGitHub(token, "http://127.0.0.1:1/", "http://127.0.0.1:1/")
	if err != nil {
		t.Fatal(err)
	}
	check(t, "unreachable", g.CheckPush(t.Context(), repo), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := newFake(t).CheckPush(ctx, repo); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
