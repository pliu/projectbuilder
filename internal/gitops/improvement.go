package gitops

import (
	"context"
	"fmt"
	"strings"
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
	r := repo{dir: dir}
	names, err := r.git(ctx, "diff", "--name-only", base, sha, "--", ".", ":(exclude)"+docs)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(names) == "" {
		return "", nil
	}
	return r.git(ctx, "diff", "--no-ext-diff", "--no-textconv", base, sha, "--", ".", ":(exclude)"+docs)
}

// Promote only moves a clean accepted checkout forward. A restart after
// merge and before the database commit sees the intended SHA already there.
func Promote(ctx context.Context, dir, candidate, branch, base, sha, docs string) error {
	if CheckContinuation(ctx, dir, branch, sha, docs) == nil {
		return nil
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
	if _, err := r.git(ctx, "merge", "--ff-only", "--no-overwrite-ignore", "--no-edit", sha); err != nil {
		return err
	}
	return CheckContinuation(ctx, dir, branch, sha, docs)
}
