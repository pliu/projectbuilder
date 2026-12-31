// Package hosting talks to the services that host git repos.
package hosting

import (
	"context"
	"errors"
)

// Errors that repeating the same call cannot fix. Anything else, such as a
// network problem or a rate limit, may be temporary.
var (
	ErrNoToken  = errors.New("no token is configured")
	ErrBadToken = errors.New("the token was rejected")
	ErrNotFound = errors.New("the repository does not exist, or the token cannot see it")
	ErrReadOnly = errors.New("no write access")
	ErrRejected = errors.New("the request was rejected")
)

// Repo identifies a repository on a hosting service.
type Repo struct{ Owner, Name string }

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// PullRequest is a request to merge Head into Base, both branches of one repo.
type PullRequest struct {
	Title, Body string
	Head, Base  string
	Draft       bool
	// Only replace text known to have been generated for the preceding build.
	PreviousTitle, PreviousBody string
	// An earlier attempt may have published one of these without being recorded. A longer one
	// comes before those that it contains.
	AttemptedBodies []string
}

// Provider is a hosting service.
type Provider interface {
	Name() string
	// Match reports whether a git URL belongs to this service.
	Match(repoURL string) (Repo, bool)
	// CheckPush reports whether branches can be pushed to a repo.
	CheckPush(ctx context.Context, r Repo) error
	// CheckTarget rejects a conflicting open PR before any push.
	CheckTarget(ctx context.Context, r Repo, head, base string) error
	// OpenPR checks again and reconciles an existing pull request, or creates one.
	// If the repo does not support drafts, it opens an ordinary one. It can be
	// repeated after any failure.
	OpenPR(ctx context.Context, r Repo, pr PullRequest) (url string, err error)
}
