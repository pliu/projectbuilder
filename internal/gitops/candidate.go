package gitops

import (
	"context"
	"errors"
	"fmt"
)

// Candidate creates the independent repository that a build works in, and removes the
// upstream so ordinary pushes from the working copy cannot target the accepted checkout.
func Candidate(ctx context.Context, src, dir, branch, sha, docs string) error {
	return replace(dir, func(tmp string) error {
		got, err := cloneInto(ctx, Source{URL: src}, tmp, branch, branch, docs)
		if err != nil {
			return err
		}
		if got != sha {
			return errors.New("the branch moved while it was copied")
		}
		_, err = (repo{dir: tmp}).git(ctx, "remote", "remove", "origin")
		return err
	})
}

func CandidateDiff(ctx context.Context, dir, base, sha, docs string) (string, error) {
	// Only this command uses Git pathspec syntax. Keep the directory
	// literal, even when a component contains pattern characters.
	cmd := (repo{dir: dir}).command()
	cmd.env = []string{"GIT_LITERAL_PATHSPECS=0"}
	return cmd.run(ctx, "diff", "--no-ext-diff", "--no-textconv", base, sha,
		"--", ".", ":(top,exclude,literal)"+docs)
}

// Promote only moves a clean accepted checkout forward. Git refuses if that would overwrite
// an ignored file. Repeating it does nothing, even if the human has gone on working there.
func Promote(ctx context.Context, dir, candidate, branch, base, sha, docs string) error {
	if Contains(ctx, dir, branch, sha) {
		return nil
	}
	if err := CheckContinuation(ctx, dir, branch, base); err != nil {
		return err
	}
	r := repo{dir: dir}
	if _, err := r.git(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--", candidate, sha); err != nil {
		return err
	}
	if _, err := r.git(ctx, "merge-base", "--is-ancestor", base, sha); err != nil {
		return err
	}
	if err := CheckContinuation(ctx, dir, branch, base); err != nil {
		return err
	}
	if err := r.keepExact(docs); err != nil {
		return err
	}
	if _, err := r.git(ctx, "merge", "--ff-only", "--no-overwrite-ignore", "--no-edit", "--no-verify-signatures", sha); err != nil {
		if left := CheckContinuation(ctx, dir, branch, base); left != nil {
			// The checkout was clean before. The owner may have begun to work there since, so
			// this is not undone here.
			return fmt.Errorf("git updated only a part of %s: %w. Fix the cause and undo the partial update, for example with \"git stash --include-untracked\" there, before continuing", dir, err)
		}
		return err
	}
	return CheckBranch(ctx, dir, branch, sha)
}

// Contains reports whether a branch of the owner's checkout has a commit.
func Contains(ctx context.Context, dir, branch, sha string) bool {
	c, err := inspected(dir)
	if err == nil {
		_, err = c.run(ctx, "merge-base", "--is-ancestor", sha, "refs/heads/"+branch)
	}
	return err == nil
}

// ErrMerge means that upstream conflicts with the accepted version.
var ErrMerge = errors.New("upstream merge failed")

// PrepareSync merges the configured upstream in a disposable clone. The
// accepted tree is untouched on conflicts. Persist the resulting SHA before
// Promote so recovery can distinguish a completed sync from a moved branch.
func PrepareSync(ctx context.Context, src Source, accepted, dir, branch, baseBranch, base, docs string) (string, error) {
	if err := src.validate(); err != nil {
		return "", err
	}
	if err := Candidate(ctx, accepted, dir, branch, base, docs); err != nil {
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
	if _, err := cmd.run(ctx, "merge", "--ff", "--no-edit", "--no-gpg-sign", "--no-verify-signatures", "--no-overwrite-ignore", "FETCH_HEAD"); err != nil {
		return "", fmt.Errorf("%w in the disposable checkout, accepted branch unchanged: %v", ErrMerge, err)
	}
	sha, err := r.resolve(ctx, "HEAD")
	if err != nil {
		return "", err
	}
	// The accepted checkout would show the same changes and block the next build.
	if err := CheckContinuation(ctx, dir, branch, sha); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: this disk can't hold the merged files as they are, for example because two names differ only in case. The accepted branch is unchanged: %v", ErrMerge, err)
	}
	return sha, CheckDesignRoom(ctx, dir, docs)
}
