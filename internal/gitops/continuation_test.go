package gitops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalExclude(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{".git/info/exclude": "local-notes.txt\n", "local-notes.txt": "my notes"})
	if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"); err == nil {
		t.Fatal("accepted a file ignored only by info/exclude")
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "local-notes.txt")); err != nil {
		t.Fatal(err)
	}
}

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

func TestContinuationIgnoredFiles(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{"ignored/dependency.txt": "cache", "ignored/sub/.gitignore": "*"})
	ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"))
	if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "ignored"); err == nil {
		t.Fatal("accepted an ignored file inside the design")
	}
}

func TestContinuationUntrackedRules(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{"local/.gitignore": "*", "local/notes": "mine"})
	if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "design"); err == nil {
		t.Fatal("accepted a local ignore file hiding itself")
	}
}
func TestContinuationPopulatedSubmodule(t *testing.T) {
	r, _ := clone(t)
	git(t, r.Dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", origin(t), "lib")
	git(t, r.Dir, "commit", "-qm", "add lib")
	base := git(t, r.Dir, "rev-parse", "HEAD")
	if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "design"); err == nil {
		t.Fatal("accepted a populated submodule")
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
	ok(t, promote())
	if got := git(t, r.Dir, "rev-parse", "HEAD"); got != sha {
		t.Fatal(got)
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
	ok(t, KeepExact(ctx, dir, docs))
	write(t, dir, map[string]string{path: approved, "a.txt": "better"})
	sha := checkpoint(t, testRepo{Dir: dir, Branch: r.Branch})
	write(t, r.Dir, map[string]string{".git/info/attributes": "a.txt -text\n"})
	for range 2 {
		ok(t, Promote(ctx, r.Dir, dir, r.Branch, base, sha, docs))
		ok(t, CheckContinuation(ctx, r.Dir, r.Branch, sha, docs))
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
