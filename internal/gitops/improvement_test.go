package gitops

import (
	"strings"
	"testing"
)

func TestCandidateDiffExcludesDesign(t *testing.T) {
	r, base := clone(t)
	const docs = "docs/architecture/app"
	commit := func(name string) string {
		write(t, r.Dir, map[string]string{name: "changed\n"})
		git(t, r.Dir, "add", name)
		git(t, r.Dir, "commit", "-qm", "change")
		return git(t, r.Dir, "rev-parse", "HEAD")
	}
	diff := func(sha string) string {
		out, err := CandidateDiff(t.Context(), r.Dir, base, sha, docs)
		ok(t, err)
		return out
	}
	if got := diff(commit(docs + "/plan.md")); got != "" {
		t.Errorf("design-only change counted as a product diff: %q", got)
	}
	if got := diff(commit("main.txt")); !strings.Contains(got, "main.txt") || strings.Contains(got, docs) {
		t.Errorf("mixed diff should show only main.txt: %q", got)
	}
}
