// Package gitops performs all git operations. The repos it works on can be
// modified by agents, so it never trusts their config or hooks, and never uses
// a token inside them.
package gitops

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Source is a repository to read from or push to.
type Source struct {
	URL   string // https, ssh, user@host:path, or an absolute local path
	Token string // optional; only ever sent to GitHub over https
}

// scpLike matches host:path and user@host:path. A second colon would name a
// transport helper, which can run commands.
var scpLike = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9_][A-Za-z0-9_.-]*:[^:]`)

func (s Source) validate() error {
	invalid := func(reason string) error { return fmt.Errorf("%w: %s", ErrInvalidSource, reason) }
	if s.URL == "" || strings.HasPrefix(s.URL, "-") || strings.ContainsFunc(s.URL, unicode.IsControl) {
		return invalid("it is empty or malformed")
	}
	if filepath.IsAbs(s.URL) {
		return nil
	}
	if !strings.Contains(s.URL, "://") {
		if scpLike.MatchString(s.URL) {
			return nil
		}
		return invalid("use an https or ssh URL, or an absolute path, which starts with /")
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") {
		return invalid("it is malformed")
	}
	_, hasPassword := u.User.Password()
	switch {
	case u.Scheme != "https" && u.Scheme != "ssh":
		return invalid("only https, ssh and local paths are supported")
	case hasPassword || (u.Scheme == "https" && u.User != nil):
		// They would end up in the database, in config files and in logs.
		return invalid("the URL must not contain credentials")
	case strings.HasPrefix(u.User.Username(), "-"):
		return invalid("it is malformed")
	}
	return nil
}

// run executes a git command on the source, with its token. If a repo on GitHub has
// moved, it goes on at the new address.
func (s Source) run(ctx context.Context, c command, args func(url string) []string) (string, error) {
	address, name := s.URL, s.URL
	for moves := 0; ; moves++ {
		if s.usesToken(address) {
			c.token = s.Token
			// The user's settings can replace addresses, for example to use ssh. Git
			// replaces only once, so they don't apply to what this name stands for.
			name = "projectbuilder-source:"
			c.settings = []setting{{"url." + address + ".insteadOf", name}}
		}
		out, err := c.run(ctx, args(name)...)
		if ge, ok := errors.AsType[*gitError](err); ok && s.usesToken(address) && movedAway.MatchString(ge.detail) && moves < 5 {
			if next := s.movedTo(ctx, address); next != "" {
				address = next
				continue
			}
		}
		return out, classify(err)
	}
}

func (s Source) usesToken(address string) bool {
	u, err := url.Parse(address)
	if err != nil || s.Token == "" || u.User != nil {
		return false
	}
	host := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(u.Host), ":443"), ":")
	return u.Scheme+"://"+host+"/" == tokenScope
}

var movedAway = regexp.MustCompile(`returned error: 30[1278]\b`)

// movedTo returns where a repo on GitHub is now. Git must not follow the redirect
// itself, because it would send the token wherever that leads. An address elsewhere is
// not returned.
func (s Source) movedTo(ctx context.Context, address string) string {
	const refs = "/info/refs?service=git-upload-pack"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(address, "/")+refs, nil)
	if err != nil {
		return ""
	}
	req.SetBasicAuth("x-access-token", s.Token)
	client := http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	location, err := resp.Location()
	if err != nil {
		return ""
	}
	next, ok := strings.CutSuffix(location.String(), refs)
	if !ok || !s.usesToken(next) {
		return ""
	}
	return next
}

// RemoteInfo describes a repository that has at least one commit.
type RemoteInfo struct {
	DefaultBranch string   // empty if the remote does not name an existing one
	Branches      []string // may be empty, for example if there are only tags
}

// Probe checks that a source can be read, without downloading it.
func Probe(ctx context.Context, src Source) (RemoteInfo, error) {
	var info RemoteInfo
	if err := src.validate(); err != nil {
		return info, err
	}
	out, err := src.run(ctx, command{}, func(url string) []string {
		return []string{"ls-remote", "--symref", "--", url, "HEAD", "refs/heads/*", "refs/tags/*"}
	})
	if err != nil {
		return info, err
	}
	if out == "" {
		return info, ErrEmpty
	}
	hasHead := false
	for line := range strings.SplitSeq(out, "\n") {
		value, ref, _ := strings.Cut(line, "\t")
		if target, ok := strings.CutPrefix(value, "ref: refs/heads/"); ok {
			if ref == "HEAD" { // and not an alias for a branch
				info.DefaultBranch = target
			}
		} else if ref == "HEAD" {
			hasHead = true
		} else if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			info.Branches = append(info.Branches, branch)
		}
	}
	if !hasHead {
		info.DefaultBranch = ""
	}
	return info, nil
}
