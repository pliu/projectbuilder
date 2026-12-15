// Package githuburl recognizes the GitHub transports shared by Git and hosting.
package githuburl

import (
	"net/url"
	"regexp"
	"strings"
)

var scpForm = regexp.MustCompile(`(?i)^(?:[^@/:]+@)?github\.com:/?(.+)$`)

// Path returns a repository path without a leading slash. Callers separately
// validate the source and any restrictions on owner and repository names.
func Path(raw string) (string, bool) {
	if m := scpForm.FindStringSubmatch(raw); m != nil {
		return m[1], true
	}
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.Path == "" {
		return "", false
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	switch u.Scheme {
	case "https":
		if host != "github.com" || (port != "" && port != "443") {
			return "", false
		}
	case "ssh":
		if !(host == "github.com" && (port == "" || port == "22") || host == "ssh.github.com" && port == "443") {
			return "", false
		}
	default:
		return "", false
	}
	return strings.TrimPrefix(u.Path, "/"), true
}
