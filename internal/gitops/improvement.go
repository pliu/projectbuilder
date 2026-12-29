package gitops

import (
	"context"
	"errors"
	"fmt"
)

// Candidate creates an independent repository and removes the upstream so
// ordinary pushes from the working copy cannot target the accepted checkout.
func Candidate(ctx context.Context, src, dir, branch, sha string) error {
	got, err := Clone(ctx, Source{URL: src}, dir, branch, branch)
	if err != nil {
		return err
	}
	if got != sha {
		return fmt.Errorf("branch moved while preparing improvement")
	}
	_, err = (repo{dir: dir}).git(ctx, "remote", "remove", "origin")
	return err
}

func CandidateDiff(ctx context.Context, dir, base, sha, docs string) (string, error) {
	// Only this command uses Git pathspec syntax. Keep the directory
	// literal, even when a component contains pattern characters.
	cmd := (repo{dir: dir}).command()
	cmd.env = []string{"GIT_LITERAL_PATHSPECS=0"}
	return cmd.run(ctx, "diff", "--no-ext-diff", "--no-textconv", base, sha,
		"--", ".", ":(top,exclude,literal)"+docs)
}

// Promote only moves a clean accepted checkout forward. A restart after
// merge and before the database commit sees the intended SHA already there.
func Promote(ctx context.Context, dir, candidate, branch, base, sha, docs string) error {
	if CheckBranch(ctx, dir, branch, sha) == nil {
		// The fast-forward already happened. Report any new local changes
		// against this commit so recovery never suggests rolling it back.
		return CheckContinuation(ctx, dir, branch, sha, docs)
	}
	if err := CheckContinuation(ctx, dir, branch, base, docs); err != nil {
		return err
	}
	r := repo{dir: dir}
	if _, err := r.git(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--", candidate, sha); err != nil {
		return err
	}
	if _, err := r.git(ctx, "merge-base", "--is-ancestor", base, sha); err != nil {
		return err
	}
	if err := CheckContinuation(ctx, dir, branch, base, docs); err != nil {
		return err
	}
	if err := r.configureExact(docs); err != nil {
		return err
	}
	if _, err := r.git(ctx, "merge", "--ff-only", "--no-overwrite-ignore", "--no-edit", sha); err != nil {
		return err
	}
	return CheckContinuation(ctx, dir, branch, sha, docs)
}

// ErrMerge means that upstream conflicts with the accepted version.
var ErrMerge = errors.New("upstream merge failed")

// PrepareSync merges the configured upstream in a disposable clone. The
// accepted tree is untouched on conflicts. Persist the resulting SHA before
// Promote so recovery can distinguish a completed sync from a moved branch.
func PrepareSync(ctx context.Context, src Source, accepted, dir, branch, baseBranch, base string) (string, error) {
	if err := src.validate(); err != nil {
		return "", err
	}
	if err := Candidate(ctx, accepted, dir, branch, base); err != nil {
		return "", err
	}
	r := repo{dir: dir}
	if _, err := src.run(ctx, r.command(), func(url string) []string {
		return []string{"fetch", "--no-tags", "--no-recurse-submodules", "--", url, "refs/heads/" + baseBranch}
	}); err != nil {
		return "", err
	}
	ident, err := identity(ctx)
	if err != nil {
		return "", err
	}
	cmd := r.command()
	cmd.env = ident
	if _, err := cmd.run(ctx, "merge", "--no-edit", "--no-gpg-sign", "--no-overwrite-ignore", "FETCH_HEAD"); err != nil {
		return "", fmt.Errorf("%w in the disposable checkout, accepted branch unchanged: %v", ErrMerge, err)
	}
	return r.resolve(ctx, "HEAD")
}
