package gitops

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

func TestPromotionRetryAndLocalEdits(t *testing.T) {
	r, base := clone(t)
	dir := filepath.Join(t.TempDir(), "candidate")
	ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base, "docs/design"))
	write(t, dir, map[string]string{"a.txt": "candidate"})
	sha, err := Checkpoint(t.Context(), dir, base, "docs/design", "change")
	ok(t, err)
	promote := func() error { return Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/design") }
	write(t, r.Dir, map[string]string{"a.txt": "owner edit"})
	if promote() == nil {
		t.Fatal("overwrote a dirty checkout")
	}
	if data, err := os.ReadFile(filepath.Join(r.Dir, "a.txt")); err != nil || string(data) != "owner edit" {
		t.Fatal("lost owner edits")
	}
	write(t, r.Dir, map[string]string{"a.txt": "a"})
	ok(t, promote())
	if got := git(t, r.Dir, "rev-parse", "HEAD"); got != sha {
		t.Fatal(got)
	}
	// The owner may go on working before it is repeated.
	write(t, r.Dir, map[string]string{"a.txt": "owner edit"})
	ok(t, promote())
	git(t, r.Dir, "commit", "-qam", "owner")
	ok(t, promote())
	git(t, r.Dir, "switch", "-qc", "experiment", base)
	ok(t, promote())
	if got := git(t, r.Dir, "branch", "--show-current"); got != "experiment" || git(t, r.Dir, "show", r.Branch+":a.txt") != "owner edit" {
		t.Errorf("repeating the promotion changed the checkout, now on %s", got)
	}
}

// The repo can hold the only copy of files that git ignores.
func TestPromotionKeepsIgnoredFiles(t *testing.T) {
	for name, c := range map[string]struct {
		mine    map[string]string // ignored files in the repo
		link    string            // an ignored link in the repo
		change  map[string]string // what the build commits
		refused bool
	}{
		"beside the changes": {mine: map[string]string{
			".env": "secret", "cache/x": "x", "docs/design/draft.tmp": "x", "excluded": "x", "local/.gitignore": "*", "local/notes": "x",
		}, change: map[string]string{"a.txt": "new", "docs/design/plan.md": "x"}},
		"no longer ignored":         {mine: map[string]string{".env": "secret", "cache/x": "x"}, change: map[string]string{".gitignore": ""}},
		"same name":                 {mine: map[string]string{".env": "secret"}, change: map[string]string{".gitignore": "", ".env": "theirs"}, refused: true},
		"excluded in this repo":     {mine: map[string]string{"excluded": "x"}, change: map[string]string{"excluded": "theirs"}, refused: true},
		"other upper case":          {mine: map[string]string{".env": "secret"}, change: map[string]string{".gitignore": "", ".ENV": "theirs"}, refused: runtime.GOOS == "darwin"},
		"file in place of folder":   {mine: map[string]string{"cache": "x"}, change: map[string]string{".gitignore": "", "cache/new": "x"}, refused: true},
		"folder in place of file":   {mine: map[string]string{"cache/x": "x"}, change: map[string]string{".gitignore": "", "cache": "x"}, refused: true},
		"in the design":             {mine: map[string]string{"docs/design/draft.tmp": "x"}, change: map[string]string{"docs/design/draft.tmp": "theirs"}, refused: true},
		"nested repo":               {mine: map[string]string{"cache/.git/HEAD": "ref: refs/heads/main\n", "cache/x": "x"}, change: map[string]string{".gitignore": "", "cache": "x"}, refused: true},
		"link in place of a folder": {link: "cache", change: map[string]string{".gitignore": "", "cache/x": "theirs"}, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := clone(t)
			write(t, r.Dir, map[string]string{".gitignore": ".env\n/cache\n*.tmp\n", "deleted.txt": "x"})
			base := checkpoint(t, r)
			dir := filepath.Join(t.TempDir(), "candidate")
			ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base, "docs/design"))
			write(t, dir, c.change)
			ok(t, os.Remove(filepath.Join(dir, "deleted.txt")))
			git(t, dir, "add", "-Af")
			git(t, dir, "commit", "-qm", "change")
			sha := git(t, dir, "rev-parse", "HEAD")

			write(t, r.Dir, map[string]string{".git/info/exclude": "excluded\n"})
			write(t, r.Dir, c.mine)
			outside := t.TempDir()
			if c.link != "" {
				write(t, outside, map[string]string{"x": "mine"})
				ok(t, os.Symlink(outside, filepath.Join(r.Dir, c.link)))
				c.mine = map[string]string{c.link + "/x": "mine"}
			}
			err := Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/design")
			if (err != nil) != c.refused {
				t.Errorf("got %v", err)
			}
			want := sha
			if c.refused {
				want = base
				if got := git(t, r.Dir, "status", "--porcelain"); got != "" {
					t.Errorf("a refused promotion changed %s", got)
				}
			}
			if got := git(t, r.Dir, "rev-parse", "HEAD"); got != want {
				t.Errorf("the repo is at %s, want %s", got, want)
			}
			for name, want := range c.mine {
				if got, err := os.ReadFile(filepath.Join(r.Dir, name)); err != nil || string(got) != want {
					t.Errorf("%s contains %q: %v", name, got, err)
				}
			}
		})
	}
}

func TestFirstPromotionPreservesApprovedDesign(t *testing.T) {
	r, _ := clone(t)
	ctx := t.Context()
	write(t, r.Dir, map[string]string{".gitattributes": "*.md text eol=crlf\n"})
	base := checkpoint(t, r)
	dir := filepath.Join(t.TempDir(), "candidate")
	docs := "docs/architecture/app"
	path := docs + "/plan.md"
	approved := "# Approved\n\nBody\n"
	ok(t, Candidate(ctx, r.Dir, dir, r.Branch, base, docs))
	ok(t, ResetTo(ctx, dir, base, docs))
	write(t, dir, map[string]string{path: approved, "a.txt": "better"})
	sha := checkpoint(t, testRepo{Dir: dir, Branch: r.Branch})
	write(t, r.Dir, map[string]string{".git/info/attributes": "a.txt -text\n"})
	for range 2 {
		ok(t, Promote(ctx, r.Dir, dir, r.Branch, base, sha, docs))
		ok(t, CheckContinuation(ctx, r.Dir, r.Branch, sha))
	}
	if got := git(t, r.Dir, "check-attr", "text", "--", "a.txt"); got != "a.txt: text: unset" {
		t.Fatal(got)
	}
	data, err := os.ReadFile(filepath.Join(r.Dir, path))
	ok(t, err)
	if string(data) != approved {
		t.Errorf("accepted checkout changed approved bytes to %q", data)
	}
}

// The owner's own settings for merges are not meant for these.
func TestMergeSettings(t *testing.T) {
	r, _ := clone(t)
	src := Source{URL: git(t, r.Dir, "config", "remote.origin.url")}
	write(t, src.URL, map[string]string{"upstream.txt": "u"})
	git(t, src.URL, "add", "-A")
	git(t, src.URL, "commit", "-qm", "upstream")
	write(t, r.Dir, map[string]string{"local.txt": "l"})
	base := checkpoint(t, r)
	config := filepath.Join(t.TempDir(), "config")
	ok(t, os.WriteFile(config, []byte("[merge]\nff = only\nverifySignatures = true\n[branch \""+r.Branch+"\"]\nmergeoptions = --squash\n[core]\nsafecrlf = true\nautocrlf = input\n[color]\nui = always\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	dir := filepath.Join(t.TempDir(), "candidate")
	sha, err := PrepareSync(t.Context(), src, r.Dir, dir, r.Branch, "main", base, "docs/d")
	ok(t, err)
	ok(t, Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/d"))
	write(t, dir, map[string]string{"dos.txt": "a\r\n"})
	next, err := Checkpoint(t.Context(), dir, sha, "docs/d", "dos")
	ok(t, err)
	if diff, err := CandidateDiff(t.Context(), dir, sha, next, "docs/d"); err != nil || strings.Contains(diff, "\x1b") {
		t.Errorf("diff %q, %v", diff, err)
	}
	if !exists(filepath.Join(r.Dir, "upstream.txt")) || !exists(filepath.Join(r.Dir, "local.txt")) {
		t.Error("the merge is not in the repo")
	}
}

// Git may convert the design documents that a repo already has.
func TestPromotionWithConvertedDocuments(t *testing.T) {
	src := origin(t)
	write(t, src, map[string]string{".gitattributes": "* text=auto eol=crlf\n", "docs/d/a.md": "a\n", "docs/d/b.md": "b\n"})
	git(t, src, "add", "-A")
	git(t, src, "commit", "-qm", "documents")
	r := testRepo{Dir: filepath.Join(t.TempDir(), "repo"), Branch: "work"}
	base, err := Import(t.Context(), Source{URL: src}, r.Dir, "main", r.Branch, "docs/d")
	ok(t, err)
	dir := filepath.Join(t.TempDir(), "candidate")
	ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base, "docs/d"))
	write(t, dir, map[string]string{"docs/d/a.md": "changed\n"})
	sha := checkpoint(t, testRepo{Dir: dir, Branch: r.Branch})
	ok(t, Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/d"))
	ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, sha))
}

func TestPartialPromotion(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{"locked/x": "x"})
	base := checkpoint(t, r)
	dir := filepath.Join(t.TempDir(), "candidate")
	ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base, "docs/d"))
	write(t, dir, map[string]string{"a.txt": "new", "added": "new", "locked/x": "new"})
	sha := checkpoint(t, testRepo{Dir: dir, Branch: r.Branch})
	locked := filepath.Join(r.Dir, "locked")
	ok(t, os.Chmod(locked, 0o555))
	defer os.Chmod(locked, 0o755)
	promote := func() error { return Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/d") }
	if err := promote(); err == nil || !strings.Contains(err.Error(), "only a part") {
		t.Fatalf("got %v", err)
	}
	// What the message advises.
	ok(t, os.Chmod(locked, 0o755))
	git(t, r.Dir, "stash", "--include-untracked")
	ok(t, promote())
	if got := git(t, r.Dir, "status", "--porcelain"); got != "" {
		t.Errorf("left: %s", got)
	}
}

func TestSyncThatTheDiskCannotHold(t *testing.T) {
	r, base := clone(t)
	src := git(t, r.Dir, "config", "remote.origin.url")
	// With the same content, git sees no change.
	for _, other := range []string{".gitignore", "a.txt"} {
		blob := git(t, src, "hash-object", "-w", other)
		git(t, src, "update-index", "--add", "--cacheinfo", "100644,"+blob+",A.txt")
		git(t, src, "commit", "-qm", "two spellings")
		_, err := PrepareSync(t.Context(), Source{URL: src}, r.Dir, filepath.Join(t.TempDir(), "candidate"), r.Branch, "main", base, "docs/d")
		if ignoresCase := exists(filepath.Join(r.Dir, "A.txt")); errors.Is(err, ErrMerge) != ignoresCase {
			t.Errorf("content of %s: the disk ignores case: %v, got %v", other, ignoresCase, err)
		}
	}
}

// The owner may rewrite the branch in the candidate while the build waits for them.
func TestCheckoutAfterAmend(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{"x.txt": "x"})
	sha := checkpoint(t, r)
	git(t, r.Dir, "commit", "-q", "--amend", "-m", "mine")
	dir := filepath.Join(t.TempDir(), "review")
	ok(t, DisposableCheckout(t.Context(), r.Dir, dir, "docs/d", sha))
	if !AtCommit(t.Context(), dir, sha) {
		t.Error("wrong commit")
	}
	// Also a commit that the turn only needs for a diff.
	mine := git(t, r.Dir, "rev-parse", "HEAD")
	ok(t, DisposableCheckout(t.Context(), r.Dir, dir, "docs/d", mine, sha))
	if !AtCommit(t.Context(), dir, mine) || git(t, dir, "rev-parse", "HEAD") == sha {
		t.Error("wrong commit")
	}
	git(t, dir, "diff", sha, mine)
}

// Git only warns if it can't delete a file, and moves the branch all the same.
func TestPromotionThatLeavesFiles(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{"locked/x.txt": "x"})
	base := checkpoint(t, r)
	dir := filepath.Join(t.TempDir(), "candidate")
	ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base, "docs/d"))
	ok(t, os.RemoveAll(filepath.Join(dir, "locked")))
	sha, err := Checkpoint(t.Context(), dir, base, "docs/d", "remove")
	ok(t, err)
	locked := filepath.Join(r.Dir, "locked")
	ok(t, os.Chmod(locked, 0o500))
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	promote := func() error { return Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/d") }
	if err := promote(); err == nil || !strings.Contains(err.Error(), "retry: locked/x.txt") {
		t.Errorf("got %v", err)
	}
	ok(t, os.Chmod(locked, 0o700))
	ok(t, os.RemoveAll(locked))
	ok(t, promote())
	ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, sha))
}

func TestContains(t *testing.T) {
	r, base := clone(t)
	other, _ := clone(t)
	write(t, other.Dir, map[string]string{"x.txt": "x"})
	unknown := checkpoint(t, other)
	check := func(name, dir, branch, sha string, want, fails bool) {
		t.Helper()
		if got, err := Contains(t.Context(), dir, branch, sha); got != want || (err != nil) != fails {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	check("the current commit", r.Dir, r.Branch, base, true, false)
	check("a commit from elsewhere", r.Dir, r.Branch, unknown, false, false)
	git(t, r.Dir, "commit", "-q", "--allow-empty", "-m", "later")
	check("an earlier commit", r.Dir, r.Branch, base, true, false)
	git(t, r.Dir, "switch", "-qc", "side")
	git(t, r.Dir, "commit", "-q", "--allow-empty", "-m", "side")
	check("a commit of another branch", r.Dir, r.Branch, git(t, r.Dir, "rev-parse", "HEAD"), false, false)
	check("a missing branch", r.Dir, "gone", base, false, true)
	check("a missing repo", r.Dir+"x", r.Branch, base, false, false)
	ok(t, os.Symlink("config", filepath.Join(r.Dir, ".git/link")))
	check("a repo that can't be inspected", r.Dir, r.Branch, base, false, true)
}

func TestDiffShowsIgnoredSubmodule(t *testing.T) {
	r, _ := clone(t)
	git(t, r.Dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", origin(t), "sub")
	git(t, r.Dir, "config", "-f", ".gitmodules", "submodule.sub.ignore", "all")
	base := checkpoint(t, r)
	git(t, filepath.Join(r.Dir, "sub"), "commit", "-q", "--allow-empty", "-m", "new")
	git(t, r.Dir, "update-index", "--cacheinfo", "160000,"+git(t, filepath.Join(r.Dir, "sub"), "rev-parse", "HEAD")+",sub")
	git(t, r.Dir, "commit", "-qm", "update")
	if diff, err := CandidateDiff(t.Context(), r.Dir, base, git(t, r.Dir, "rev-parse", "HEAD"), "docs/d"); err != nil || !strings.Contains(diff, "+Subproject commit") {
		t.Errorf("%q, %v", diff, err)
	}
}

func TestPromoteRenameInCaseOnly(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{"src/ui/button.txt": "b"})
	base := checkpoint(t, r)
	dir := filepath.Join(t.TempDir(), "candidate")
	ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base, "docs/d"))
	ok(t, os.Rename(filepath.Join(dir, "src/ui"), filepath.Join(dir, "src/UI")))
	ok(t, os.Rename(filepath.Join(dir, "src/UI/button.txt"), filepath.Join(dir, "src/UI/Button.txt")))
	sha, err := Checkpoint(t.Context(), dir, base, "docs/d", "rename")
	ok(t, err)
	ok(t, Promote(t.Context(), r.Dir, dir, r.Branch, base, sha, "docs/d"))
	ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, sha))
	if got := files(t, r.Dir, sha); got["src/UI/Button.txt"] != "b" || got["src/ui/button.txt"] != "" {
		t.Errorf("got %v", got)
	}
	if b, err := os.ReadFile(filepath.Join(r.Dir, "src/UI/Button.txt")); err != nil || string(b) != "b" {
		t.Errorf("the owner's file: %q, %v", b, err)
	}
}
