package gitops

import "context"

// ReviewDiff includes only changed lines. Disabling rename detection makes
// changes to either side of a move visible to the review policy.
func ReviewDiff(ctx context.Context, dir, base, checkpoint string) (string, error) {
	return (repo{dir: dir}).git(ctx, "diff", "--no-ext-diff", "--no-textconv", "--no-color",
		"--no-renames", "--no-prefix", "--unified=0", base, checkpoint, "--")
}
