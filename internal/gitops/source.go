// Package gitops performs all git operations. The repos it works on can be
// modified by agents, so it never trusts their config or hooks, and never uses
// a token inside them.
package gitops

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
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
		return invalid("use an https or ssh URL, or an absolute path")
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
	out, err := command{token: src.Token}.run(ctx, "ls-remote", "--symref", "--", src.URL, "HEAD", "refs/heads/*", "refs/tags/*")
	if err != nil {
		return info, classify(err)
	}
	if out == "" {
		return info, ErrEmpty
	}
	hasHead := false
	for line := range strings.SplitSeq(out, "\n") {
		value, ref, _ := strings.Cut(line, "\t")
		if target, ok := strings.CutPrefix(value, "ref: refs/heads/"); ok {
			info.DefaultBranch = target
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
