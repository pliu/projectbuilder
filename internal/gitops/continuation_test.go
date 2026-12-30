package gitops

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPushPreservesCheckout(t *testing.T) {
	r, base := clone(t)
	dst := t.TempDir()
	git(t, dst, "init", "-q", "--bare")
	git(t, r.Dir, "switch", "-c", "experiment")
	write(t, r.Dir, map[string]string{"try.txt": "experiment"})
	git(t, r.Dir, "add", "try.txt")
	git(t, r.Dir, "commit", "-qm", "experiment")
	write(t, r.Dir, map[string]string{"staged.txt": "initial"})
	git(t, r.Dir, "add", "staged.txt")
	write(t, r.Dir, map[string]string{"staged.txt": "working"})
	before := git(t, r.Dir, "status", "--porcelain")
	head := git(t, r.Dir, "rev-parse", "HEAD")
	ok(t, Push(t.Context(), r.Dir, Source{URL: dst}, r.Branch, base))
	if git(t, r.Dir, "status", "--porcelain") != before || git(t, r.Dir, "rev-parse", "HEAD") != head || git(t, r.Dir, "show", ":staged.txt") != "initial" {
		t.Fatal("push modified the checkout")
	}
	if git(t, dst, "rev-parse", r.Branch) != base {
		t.Fatal("unexpected push")
	}
	if got := git(t, r.Dir, "branch", "--show-current"); got != "experiment" {
		t.Fatalf("now on %s with status %s", got, git(t, r.Dir, "status", "--porcelain"))
	}
}

func TestOtherHostRedirectPolicy(t *testing.T) {
	src := Source{URL: "https://other.example/repo", Token: "fixture"}
	got, err := src.run(t.Context(), command{settings: []setting{{"http.followRedirects", "initial"}}}, func(string) []string {
		return []string{"config", "--get", "http.followRedirects"}
	})
	ok(t, err)
	if got != "initial" {
		t.Errorf("non-GitHub redirect setting changed to %q", got)
	}
}

func TestPromotionRetryAndLocalEdits(t *testing.T) {
	r, base := clone(t)
	dir := filepath.Join(t.TempDir(), "candidate")
	ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base))
	write(t, dir, map[string]string{"a.txt": "candidate"})
	sha, err := Checkpoint(t.Context(), dir, "change")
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
			write(t, r.Dir, map[string]string{".gitignore": ".env\n/cache\n*.tmp\n"})
			base := checkpoint(t, r)
			dir := filepath.Join(t.TempDir(), "candidate")
			ok(t, Candidate(t.Context(), r.Dir, dir, r.Branch, base))
			write(t, dir, c.change)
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
	ok(t, Candidate(ctx, r.Dir, dir, r.Branch, base))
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

func TestDesignDirectoryAliases(t *testing.T) {
	const docs = "docs/architecture/todo-app"
	root := t.TempDir()
	actual := filepath.Join(root, "docs/architecture/Todo-App")
	if err := cmp.Or(os.MkdirAll(actual, 0o755), os.WriteFile(filepath.Join(actual, "notes.md"), nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(filepath.Join(root, docs))
	if err := CheckDesignRoom(root, docs); errors.Is(err, ErrNoRoom) != (statErr == nil) {
		t.Fatalf("case alias: %v, stat: %v", err, statErr)
	}
	link := "docs/architecture/linked"
	if err := os.Symlink("Todo-App", filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	if err := CheckDesignRoom(root, link); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("linked design: %v", err)
	}
}

func TestNoRoomForDesign(t *testing.T) {
	const docs = "docs/architecture/todo-app"
	for _, dir := range []string{"docs", "docs/architecture", docs} {
		root := t.TempDir()
		write(t, root, map[string]string{dir: "mine"})
		if err := CheckDesignRoom(root, docs); !errors.Is(err, ErrNoRoom) || !strings.Contains(err.Error(), dir+" in the repository is not a folder") {
			t.Errorf("%s: %v", dir, err)
		}
		r, _ := clone(t)
		git(t, r.Dir, "update-index", "--add", "--cacheinfo", "160000,"+git(t, r.Dir, "rev-parse", "HEAD")+","+dir)
		git(t, r.Dir, "commit", "-qm", "submodule")
		ok(t, ResetTo(t.Context(), r.Dir, git(t, r.Dir, "rev-parse", "HEAD"), "docs/d"))
		if err := CheckDesignRoom(r.Dir, docs); !errors.Is(err, ErrNoRoom) || !strings.Contains(err.Error(), dir+" in the repository is a submodule") {
			t.Errorf("submodule at %s: %v", dir, err)
		}
	}
}

// An agent may name a branch in its disposable checkout.
func TestAtCommit(t *testing.T) {
	r, base := clone(t)
	if !AtCommit(t.Context(), r.Dir, base) || AtCommit(t.Context(), r.Dir, "") {
		t.Error("wrong at the start")
	}
	git(t, r.Dir, "switch", "-q", "-c", "testing")
	if !AtCommit(t.Context(), r.Dir, base) {
		t.Error("lost on another branch")
	}
	git(t, r.Dir, "commit", "-q", "--allow-empty", "-m", "x")
	if AtCommit(t.Context(), r.Dir, base) || AtCommit(t.Context(), t.TempDir(), base) {
		t.Error("accepted another commit or folder")
	}
}
