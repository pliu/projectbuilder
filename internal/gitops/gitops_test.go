package gitops

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/testgit"
)

func TestMain(m *testing.M) {
	testgit.UseDirectGit()
	dir, err := os.MkdirTemp("", "gitops-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	// Keep the developer's own settings out of the tests.
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
	os.Setenv("HOME", dir)
	m.Run()
}

type testRepo struct{ Dir, Branch string }

// git runs plain git, the way an agent or the user would.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=agent", "-c", "user.email=agent@x"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		ok(t, os.MkdirAll(filepath.Dir(path), 0o755))
		ok(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// files returns the content of a commit.
func files(t *testing.T, dir, commit string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name := range strings.Lines(git(t, dir, "-c", "core.quotePath=false", "ls-tree", "-r", "--name-only", commit)) {
		name = strings.TrimSpace(name)
		out[name] = git(t, dir, "show", commit+":"+name)
	}
	return out
}

func same(t *testing.T, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

// origin returns a repo with a main and a dev branch.
func origin(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "origin")
	ok(t, os.Mkdir(dir, 0o755))
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, map[string]string{"a.txt": "a", ".gitignore": "ignored/\n"})
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "first")
	git(t, dir, "branch", "dev")
	return dir
}

func clone(t *testing.T) (testRepo, string) {
	t.Helper()
	r := testRepo{Dir: filepath.Join(t.TempDir(), "repo"), Branch: "work/x"}
	sha, err := Clone(t.Context(), Source{URL: origin(t)}, r.Dir, "main", r.Branch)
	ok(t, err)
	return r, sha
}

func checkpoint(t *testing.T, r testRepo) string {
	t.Helper()
	sha, err := Checkpoint(t.Context(), r.Dir, "checkpoint")
	ok(t, err)
	return sha
}

func TestSourceValidation(t *testing.T) {
	for _, u := range []string{
		"https://github.com/me/x", "https://github.com/me/x.git", "ssh://git@host:22/x", "git@github.com:me/x.git", "host:x", "/a/b c",
	} {
		if err := (Source{URL: u}).validate(); err != nil {
			t.Errorf("%q: %v", u, err)
		}
	}
	for _, u := range []string{
		"", "-x", "--upload-pack=touch /tmp/x", "http://github.com/me/x", "git://host/x", "file:///a", "ext::sh -c id", "fd::3",
		"relative/path", "~/x", "https://", "https://user:secret@host/x", "https://secret@host/x", "ssh://git:pw@host/x",
		"ssh://-oProxyCommand=id/x", "ssh://-x@host/y", "-oProxyCommand=id:x", "-x@host:y", "https://host/x\nnext",
	} {
		if _, err := Probe(t.Context(), Source{URL: u}); !errors.Is(err, ErrInvalidSource) {
			t.Errorf("%q: got %v", u, err)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: the error repeats the credentials", u)
		}
	}
}

func TestProbe(t *testing.T) {
	dir := origin(t)
	info, err := Probe(t.Context(), Source{URL: dir})
	ok(t, err)
	if info.DefaultBranch != "main" || !slices.Equal(info.Branches, []string{"dev", "main"}) {
		t.Errorf("got %+v", info)
	}
	git(t, dir, "symbolic-ref", "HEAD", "refs/heads/gone")
	if info, err = Probe(t.Context(), Source{URL: dir}); err != nil || info.DefaultBranch != "" || len(info.Branches) != 2 {
		t.Errorf("HEAD names a missing branch: %+v, %v", info, err)
	}
	git(t, dir, "checkout", "-q", "--detach", "main")
	git(t, dir, "branch", "-D", "main", "dev")
	if info, err = Probe(t.Context(), Source{URL: dir}); err != nil || len(info.Branches) != 0 {
		t.Errorf("commits but no branches: %+v, %v", info, err)
	}
	empty := t.TempDir()
	git(t, empty, "init", "-q")
	if _, err := Probe(t.Context(), Source{URL: empty}); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty repo: %v", err)
	}
	if _, err := Probe(t.Context(), Source{URL: filepath.Join(empty, "nope")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}
}

func TestInit(t *testing.T) {
	r := testRepo{Dir: filepath.Join(t.TempDir(), "repo"), Branch: "main"}
	write(t, r.Dir, map[string]string{"left/over": "from an interrupted attempt"})
	for range 2 {
		sha, err := Init(t.Context(), r.Dir)
		ok(t, err)
		if git(t, r.Dir, "rev-parse", "main") != sha || git(t, r.Dir, "status", "--porcelain", "-b") != "## main" || len(files(t, r.Dir, sha)) != 0 {
			t.Errorf("unexpected state: %s", git(t, r.Dir, "status"))
		}
	}
}

func TestClone(t *testing.T) {
	src := origin(t)
	write(t, src, map[string]string{"dev.txt": "d"})
	git(t, src, "switch", "-q", "dev")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-qm", "dev")
	git(t, src, "switch", "-q", "main")
	dir := filepath.Join(t.TempDir(), "repo")
	write(t, dir, map[string]string{"left": "over"})
	sha, err := Clone(t.Context(), Source{URL: src}, dir, "dev", "work")
	ok(t, err)
	if sha != git(t, src, "rev-parse", "dev") || git(t, dir, "branch", "--show-current") != "work" || exists(filepath.Join(dir, "left")) {
		t.Errorf("wrong state after cloning")
	}
	same(t, files(t, dir, "HEAD"), map[string]string{".gitignore": "ignored/", "a.txt": "a", "dev.txt": "d"})
	git(t, src, "tag", "release")
	for _, base := range []string{"nope", "release"} {
		if _, err := Clone(t.Context(), Source{URL: src}, dir, base, "work"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing branch %s: %v", base, err)
		}
	}
	if git(t, dir, "rev-parse", "work") != sha {
		t.Error("a failed clone must leave what was there")
	}
	if left, _ := filepath.Glob(dir + ".*"); len(left) != 0 {
		t.Errorf("a clone left %v", left)
	}
	// The destination may be relative or end in a slash.
	t.Chdir(filepath.Dir(dir))
	for _, d := range []string{"repo/", "./repo"} {
		if _, err := Clone(t.Context(), Source{URL: src}, d, "dev", "work"); err != nil || git(t, dir, "rev-parse", "work") != sha {
			t.Errorf("clone into %s: %v", d, err)
		}
		if got, err := Checkpoint(t.Context(), d, "m"); err != nil || got != sha {
			t.Errorf("checkpoint of %s: %v", d, err)
		}
	}
	if err := Push(t.Context(), dir, Source{URL: src}, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("push of a missing branch: %v", err)
	}
}

func TestCheckpoint(t *testing.T) {
	r, base := clone(t)
	if got := checkpoint(t, r); got != base {
		t.Errorf("a clean repo got a new commit")
	}
	write(t, r.Dir, map[string]string{"new/b.txt": "b", "ignored/x": "x", "ünï cödé": "u"})
	ok(t, os.Remove(filepath.Join(r.Dir, "a.txt")))
	one := checkpoint(t, r)
	same(t, files(t, r.Dir, one), map[string]string{".gitignore": "ignored/", "new/b.txt": "b", "ünï cödé": "u"})
	if checkpoint(t, r) != one {
		t.Error("a second checkpoint without changes made a commit")
	}
	// The agent commits part of its work itself.
	write(t, r.Dir, map[string]string{"c.txt": "c"})
	git(t, r.Dir, "add", "-A")
	git(t, r.Dir, "commit", "-qm", "by the agent")
	write(t, r.Dir, map[string]string{"d.txt": "d"})
	two := checkpoint(t, r)
	if f := files(t, r.Dir, two); f["c.txt"] != "c" || f["d.txt"] != "d" {
		t.Errorf("missing files: %v", f)
	}
	if git(t, r.Dir, "status", "--porcelain") != "" || git(t, r.Dir, "rev-parse", r.Branch) != two {
		t.Error("the repo should be clean and on the checkpoint")
	}
}

// An agent can leave the repo in any state git allows.
func TestAgentLeavesAMess(t *testing.T) {
	conflict := func(operation string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			git(t, dir, "switch", "-qC", "other")
			write(t, dir, map[string]string{"a.txt": "theirs"})
			git(t, dir, "commit", "-qam", "theirs")
			git(t, dir, "switch", "-q", "work/x")
			write(t, dir, map[string]string{"a.txt": "ours"})
			git(t, dir, "commit", "-qam", "ours")
			if err := exec.Command("git", "-C", dir, "-c", "user.name=a", "-c", "user.email=a", operation, "other").Run(); err == nil {
				t.Fatalf("the %s should conflict", operation)
			}
		}
	}
	for name, mess := range map[string]func(t *testing.T, dir string){
		"other branch": func(t *testing.T, dir string) {
			git(t, dir, "switch", "-qC", "feature")
			git(t, dir, "commit", "-qm", "x", "--allow-empty")
		},
		"renamed branch": func(t *testing.T, dir string) { git(t, dir, "branch", "-M", "better-name") },
		"detached":       func(t *testing.T, dir string) { git(t, dir, "switch", "-q", "--detach") },
		"lock file": func(t *testing.T, dir string) {
			write(t, dir, map[string]string{".git/index.lock": "", ".git/refs/heads/work/x.lock": ""})
		},
		"unfinished merge":  conflict("merge"),
		"unfinished rebase": conflict("rebase"),
	} {
		t.Run(name, func(t *testing.T) {
			r, base := clone(t)
			mess(t, r.Dir)
			write(t, r.Dir, map[string]string{"a.txt": "work", "new": "n"})
			sha := checkpoint(t, r)
			same(t, files(t, r.Dir, sha), map[string]string{".gitignore": "ignored/", "a.txt": "work", "new": "n"})

			mess(t, r.Dir)
			write(t, r.Dir, map[string]string{"a.txt": "more", "untracked": "x", "ignored/keep": "k"})
			git(t, filepath.Dir(r.Dir), "init", "-q", filepath.Join(r.Dir, "nested"))
			ok(t, ResetTo(t.Context(), r.Dir, base))
			if git(t, r.Dir, "status", "--porcelain", "-b") != "## "+r.Branch || git(t, r.Dir, "rev-parse", "HEAD") != base {
				t.Errorf("after the reset: %s", git(t, r.Dir, "status"))
			}
			if exists(filepath.Join(r.Dir, "untracked")) || exists(filepath.Join(r.Dir, "nested")) || !exists(filepath.Join(r.Dir, "ignored/keep")) {
				t.Error("untracked files must go and ignored ones stay")
			}
		})
	}
}

func TestDeletedRepoDoesNotAffectItsParent(t *testing.T) {
	parent := origin(t)
	r := testRepo{Dir: filepath.Join(parent, "repo"), Branch: "main"}
	base, err := Init(t.Context(), r.Dir)
	ok(t, err)
	ok(t, os.RemoveAll(filepath.Join(r.Dir, ".git")))
	write(t, parent, map[string]string{"precious": "p"})
	if _, err := Checkpoint(t.Context(), r.Dir, "m"); err == nil {
		t.Error("a checkpoint without a repo succeeded")
	}
	if err := ResetTo(t.Context(), r.Dir, base); err == nil {
		t.Error("a reset without a repo succeeded")
	}
	if !exists(filepath.Join(parent, "precious")) || git(t, parent, "log", "--format=%s") != "first" {
		t.Error("the surrounding repo was changed")
	}
}

func TestNestedRepos(t *testing.T) {
	r, _ := clone(t)
	dirs := []string{"empty", "committed", "added", "added/inner"}
	for _, dir := range dirs {
		write(t, r.Dir, map[string]string{dir + "/f": dir})
		git(t, filepath.Join(r.Dir, dir), "init", "-q")
		if dir != "empty" {
			git(t, filepath.Join(r.Dir, dir), "add", "f")
			git(t, filepath.Join(r.Dir, dir), "commit", "-qm", "x")
		}
	}
	git(t, r.Dir, "add", "added")
	// A folder whose files are already tracked.
	write(t, r.Dir, map[string]string{"tracked/f": "old"})
	git(t, r.Dir, "add", "tracked/f")
	git(t, filepath.Join(r.Dir, "tracked"), "init", "-q")
	write(t, r.Dir, map[string]string{"tracked/f": "tracked", "tracked/g": "g"})
	f := files(t, r.Dir, checkpoint(t, r))
	for _, dir := range dirs {
		if f[dir+"/f"] != dir {
			t.Errorf("the files in %s were not committed: %v", dir, f)
		}
	}
	if f["tracked/f"] != "tracked" || f["tracked/g"] != "g" {
		t.Errorf("the tracked folder was not updated: %v", f)
	}
}

func TestSubmodulesAreKept(t *testing.T) {
	r, _ := clone(t)
	git(t, r.Dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", origin(t), "lib")
	sha := checkpoint(t, r)
	if entry := git(t, r.Dir, "ls-tree", sha, "lib"); !strings.HasPrefix(entry, "160000 commit") {
		t.Errorf("the submodule became %q", entry)
	}
	write(t, r.Dir, map[string]string{"lib/a.txt": "discarded", "lib/new": "discarded"})
	ok(t, ResetTo(t.Context(), r.Dir, sha))
	if git(t, r.Dir, "status", "--porcelain") != "" || exists(filepath.Join(r.Dir, "lib/new")) {
		t.Error("the changes in the submodule survived")
	}
	git(t, r.Dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
	if b, _ := os.ReadFile(filepath.Join(r.Dir, "lib/a.txt")); string(b) != "a" {
		t.Errorf("the submodule contains %q", b)
	}
}

func TestModeChange(t *testing.T) {
	r, _ := clone(t)
	git(t, r.Dir, "config", "core.fileMode", "false")
	ok(t, os.Chmod(filepath.Join(r.Dir, "a.txt"), 0o755))
	if entry := git(t, r.Dir, "ls-tree", checkpoint(t, r), "a.txt"); !strings.HasPrefix(entry, "100755") {
		t.Errorf("got %q", entry)
	}
}

func TestLocalSubmoduleSurvivesReset(t *testing.T) {
	r, _ := clone(t)
	git(t, r.Dir, "init", "-q", "lib")
	write(t, r.Dir, map[string]string{"lib/f": "only copy"})
	git(t, filepath.Join(r.Dir, "lib"), "add", "-A")
	git(t, filepath.Join(r.Dir, "lib"), "commit", "-qm", "x")
	git(t, r.Dir, "submodule", "--quiet", "add", filepath.Join(t.TempDir(), "gone"), "lib")
	ok(t, os.RemoveAll(filepath.Join(r.Dir, "lib/.git/hooks")))
	ok(t, os.Symlink(t.TempDir(), filepath.Join(r.Dir, "lib/.git/hooks")))
	sha := checkpoint(t, r)
	for range 2 {
		ok(t, ResetTo(t.Context(), r.Dir, sha))
	}
	git(t, r.Dir, "submodule", "--quiet", "update", "--init")
	if b, _ := os.ReadFile(filepath.Join(r.Dir, "lib/f")); string(b) != "only copy" {
		t.Errorf("the submodule contains %q", b)
	}
}

func TestHiddenChanges(t *testing.T) {
	r, base := clone(t)
	hide := func() {
		git(t, r.Dir, "update-index", "--assume-unchanged", "a.txt")
		git(t, r.Dir, "update-index", "--skip-worktree", ".gitignore")
		write(t, r.Dir, map[string]string{"a.txt": "changed", ".gitignore": "other/", "new": "n", ".git/info/exclude": "new\n"})
	}
	hide()
	same(t, files(t, r.Dir, checkpoint(t, r)), map[string]string{".gitignore": "other/", "a.txt": "changed", "new": "n"})
	ok(t, ResetTo(t.Context(), r.Dir, base))
	hide()
	ok(t, ResetTo(t.Context(), r.Dir, base))
	if b, _ := os.ReadFile(filepath.Join(r.Dir, "a.txt")); string(b) != "a" || exists(filepath.Join(r.Dir, "new")) {
		t.Error("hidden changes survived a reset")
	}
}

func TestGitDirOutsideTheRepo(t *testing.T) {
	link := func(from, to string) func(dir, other string) {
		return func(dir, other string) {
			from := filepath.Join(dir, from)
			ok(t, os.RemoveAll(from))
			ok(t, os.Symlink(filepath.Join(other, to), from))
		}
	}
	for name, redirect := range map[string]func(dir, other string){
		"symlink": link(".", "."),
		"file": func(dir, other string) {
			ok(t, os.RemoveAll(dir))
			ok(t, os.WriteFile(dir, []byte("gitdir: "+other), 0o644))
		},
		"refs symlink":   link("refs", "refs"),
		"object folder":  link("objects/ab", "objects"),
		"nested symlink": link("refs/heads/work", "refs/heads/work"),
		"common folder":  func(dir, other string) { ok(t, os.WriteFile(dir+"/commondir", []byte(other), 0o644)) },
	} {
		r, base := clone(t)
		other, _ := clone(t)
		write(t, other.Dir, map[string]string{"x": "1"})
		sha := checkpoint(t, other)
		write(t, other.Dir, map[string]string{".git/MERGE_MSG": "m"})
		redirect(filepath.Join(r.Dir, ".git"), filepath.Join(other.Dir, ".git"))
		if err := ResetTo(t.Context(), r.Dir, base); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if git(t, other.Dir, "rev-parse", other.Branch) != sha || !exists(filepath.Join(other.Dir, ".git/MERGE_MSG")) {
			t.Errorf("%s: the other repo was changed", name)
		}
	}
}

// What a discarded turn ignored must not turn into untracked files.
func TestResetRemovesWhatOnlyTheTurnIgnored(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{
		"web/.gitignore": ".env\nsub\n", "web/.env": "secret", "web/sub/.gitignore": "deep\n", "web/sub/deep": "x",
		".gitignore": "ignored/\nmore\n", "more/x": "x", "ignored/dependency": "d", "ignored/.gitignore": "*",
		"self/.gitignore": "*", "self/x": "x", "upper/.GITIGNORE": "*", "upper/x": "x", "nested/.gitignore": "*", "nested/x": "x",
	})
	git(t, filepath.Join(r.Dir, "nested"), "init", "-q")
	ok(t, ResetTo(t.Context(), r.Dir, base))
	if got := git(t, r.Dir, "status", "--porcelain", "--ignored"); got != "!! ignored/" || checkpoint(t, r) != base {
		t.Errorf("left behind: %s", got)
	}
	for _, name := range []string{"ignored/dependency", "ignored/.gitignore"} {
		if !exists(filepath.Join(r.Dir, name)) {
			t.Errorf("%s is gone, which the commit ignores", name)
		}
	}

	// In a repo without a .gitignore, as "python3 -m venv ." does.
	ok(t, os.Remove(filepath.Join(r.Dir, ".gitignore")))
	base = checkpoint(t, r)
	write(t, r.Dir, map[string]string{".gitignore": "*", "x": "x"})
	ok(t, ResetTo(t.Context(), r.Dir, base))
	if got := git(t, r.Dir, "status", "--porcelain", "--ignored"); got != "" {
		t.Errorf("left behind: %s", got)
	}

	// An exception that a turn added must not cost a file that the commit ignores.
	write(t, r.Dir, map[string]string{".gitignore": "/cache/*.bin\n"})
	base = checkpoint(t, r)
	write(t, r.Dir, map[string]string{"cache/.gitignore": "!keep.bin", "cache/keep.bin": "x"})
	ok(t, ResetTo(t.Context(), r.Dir, base))
	if !exists(filepath.Join(r.Dir, "cache/keep.bin")) || exists(filepath.Join(r.Dir, "cache/.gitignore")) {
		t.Error("the turn's rules were used")
	}
}

func TestReadOnlyFolders(t *testing.T) {
	r, base := clone(t)
	lock := func(names ...string) {
		for _, name := range names {
			write(t, r.Dir, map[string]string{name + "/inner/x": "x"})
			ok(t, os.Chmod(filepath.Join(r.Dir, name, "inner"), 0o555))
			ok(t, os.Chmod(filepath.Join(r.Dir, name), 0o555))
		}
	}
	lock("cache", "docs/d")
	ok(t, RestorePath(t.Context(), r.Dir, base, "docs/d"))
	info, err := os.Stat(filepath.Join(r.Dir, "cache/inner"))
	if exists(filepath.Join(r.Dir, "docs/d")) || err != nil || info.Mode().Perm() != 0o555 {
		t.Errorf("the path must be gone, and nothing else changed: %v, %v", info, err)
	}
	lock("other")
	ok(t, ResetTo(t.Context(), r.Dir, base))
	if status := git(t, r.Dir, "status", "--porcelain"); status != "" {
		t.Errorf("left behind: %s", status)
	}
}

// Git's clean leaves the files of a nested repo alone.
func TestRestorePathInNestedRepo(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{".gitignore": "/docs/\n"})
	base := checkpoint(t, r)
	write(t, r.Dir, map[string]string{"docs/d/x.md": "x"})
	git(t, filepath.Join(r.Dir, "docs"), "init", "-q")
	ok(t, RestorePath(t.Context(), r.Dir, base, "docs/d"))
	if exists(filepath.Join(r.Dir, "docs/d")) {
		t.Error("the path is still there")
	}
}

func TestRestorePathBelowLink(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, map[string]string{"d/x.md": "x"})
	for _, tracked := range []bool{false, true} {
		r, base := clone(t)
		link := filepath.Join(r.Dir, "docs")
		ok(t, os.Symlink(outside, link))
		if tracked {
			base = checkpoint(t, r)
		}
		ok(t, RestorePath(t.Context(), r.Dir, base, "docs/d"))
		if exists(link) != tracked || !exists(filepath.Join(outside, "d/x.md")) {
			t.Errorf("tracked %v: the link exists: %v", tracked, exists(link))
		}
	}
}

func TestRestorePathRefusesOtherPaths(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{"docs/API Notes.md": "x"})
	ok(t, RestorePath(t.Context(), r.Dir, base, "docs/API Notes.md"))
	for _, path := range []string{".git", ".GIT/refs", "x/../.git", ".", "", r.Dir + "/a.txt"} {
		if err := RestorePath(t.Context(), r.Dir, base, path); err == nil {
			t.Errorf("%q: accepted", path)
		}
	}
	git(t, r.Dir, "rev-parse", "HEAD")
}

func TestRepoReplacedByLink(t *testing.T) {
	r, base := clone(t)
	other, _ := clone(t)
	write(t, other.Dir, map[string]string{".git/info/exclude": "mine"})
	ok(t, os.RemoveAll(r.Dir))
	ok(t, os.Symlink(other.Dir, r.Dir))
	if err := ResetTo(t.Context(), r.Dir, base); err == nil {
		t.Error("accepted")
	}
	if !exists(filepath.Join(other.Dir, ".git/info/exclude")) {
		t.Error("the other repo was changed")
	}
}

func TestRestorePathThatDidNotExist(t *testing.T) {
	for _, staged := range []bool{false, true} {
		r, base := clone(t)
		write(t, r.Dir, map[string]string{"docs/d/x.md": "x", "docs/keep": "k"})
		if staged {
			git(t, r.Dir, "add", "-A")
		}
		ok(t, RestorePath(t.Context(), r.Dir, base, "docs/d"))
		same(t, files(t, r.Dir, checkpoint(t, r)), map[string]string{".gitignore": "ignored/", "a.txt": "a", "docs/keep": "k"})
	}
}

func TestRestorePath(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{"docs/d/a.md": "a", "docs/d/b.md": "b", "docs/other.md": "o"})
	sha := checkpoint(t, r)
	outside := t.TempDir()
	write(t, outside, map[string]string{"d/a.md": "outside"})
	for name, tamper := range map[string]func(){
		"edits": func() {
			write(t, r.Dir, map[string]string{"docs/d/a.md": "changed", "docs/d/new.md": "n", "docs/d/ignored/x": "x"})
			ok(t, os.Remove(filepath.Join(r.Dir, "docs/d/b.md")))
		},
		"committed": func() {
			write(t, r.Dir, map[string]string{"docs/d/a.md": "changed", "docs/d/new.md": "n"})
			git(t, r.Dir, "add", "-A")
			git(t, r.Dir, "commit", "-qm", "agent")
		},
		"symlink": func() {
			ok(t, os.RemoveAll(filepath.Join(r.Dir, "docs")))
			ok(t, os.Symlink(outside, filepath.Join(r.Dir, "docs")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			ok(t, ResetTo(t.Context(), r.Dir, sha))
			tamper()
			write(t, r.Dir, map[string]string{"work.txt": "w"})
			ok(t, RestorePath(t.Context(), r.Dir, sha, "docs/d"))
			after := files(t, r.Dir, checkpoint(t, r))
			got := map[string]string{}
			for k, v := range after {
				if strings.HasPrefix(k, "docs/d") {
					got[k] = v
				}
			}
			same(t, got, map[string]string{"docs/d/a.md": "a", "docs/d/b.md": "b"})
			if after["work.txt"] != "w" || exists(filepath.Join(r.Dir, "docs/d/ignored")) {
				t.Error("other work must stay, and nothing extra under the path")
			}
			if b, _ := os.ReadFile(filepath.Join(outside, "d/a.md")); string(b) != "outside" {
				t.Error("a file outside the repo was changed")
			}
		})
	}
}

// Attributes that an agent adds must change neither the commit nor the files.
func TestPathIsExact(t *testing.T) {
	for _, attributes := range []string{"text", "text eol=crlf", "working-tree-encoding=UTF-16LE", "ident", "filter=x"} {
		t.Run(attributes, func(t *testing.T) {
			r, _ := clone(t)
			const text = "a\r\nb\n$Id$\n"
			write(t, r.Dir, map[string]string{".gitignore": "docs", "docs/d/a.md": text})
			ok(t, KeepExact(t.Context(), r.Dir, "docs/d"))
			ok(t, Stage(t.Context(), r.Dir, "docs/d"))
			sha := checkpoint(t, r)
			write(t, r.Dir, map[string]string{".gitattributes": "docs/** " + attributes + "\n", "docs/d/a.md": "changed", "work.txt": "w"})
			ok(t, KeepExact(t.Context(), r.Dir, "docs/d"))
			ok(t, RestorePath(t.Context(), r.Dir, sha, "docs/d"))
			got := checkpoint(t, r)
			if git(t, r.Dir, "rev-parse", got+":docs/d") != git(t, r.Dir, "rev-parse", sha+":docs/d") {
				t.Error("the commit has other files")
			}
			// An agent removes the protection and checks the file out again.
			ok(t, os.RemoveAll(filepath.Join(r.Dir, ".git/info")))
			ok(t, os.Remove(filepath.Join(r.Dir, ".git", exactFile)))
			ok(t, os.Remove(filepath.Join(r.Dir, "docs/d/a.md")))
			git(t, r.Dir, "checkout", "--", "docs/d/a.md")
			ok(t, syscall.Mkfifo(filepath.Join(r.Dir, ".git", exactFile), 0o644))
			ok(t, KeepExact(t.Context(), r.Dir, "docs/d"))
			ok(t, ResetTo(t.Context(), r.Dir, got))
			if b, err := os.ReadFile(filepath.Join(r.Dir, "docs/d/a.md")); err != nil || string(b) != text {
				t.Errorf("checked out %q, %v", b, err)
			}
			if status := git(t, r.Dir, "status", "--porcelain"); status != "" {
				t.Errorf("status: %s", status)
			}
			if checkpoint(t, r) != got {
				t.Error("an unchanged repo got another commit")
			}
		})
	}
}

func TestSquash(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{"one": "1"})
	checkpoint(t, r)
	write(t, r.Dir, map[string]string{"two": "2"})
	last := checkpoint(t, r)
	want := files(t, r.Dir, last)

	// Stopped after creating the commit, but before moving the branch.
	git(t, r.Dir, "commit-tree", "-m", "task", "-p", base, last+"^{tree}")
	write(t, r.Dir, map[string]string{".git/refs/heads/work/x.lock": ""})
	// The second time is for being stopped after moving the branch, but before
	// the result was saved.
	for range 2 {
		sha, err := Squash(t.Context(), r.Dir, base, "task")
		ok(t, err)
		same(t, files(t, r.Dir, sha), want)
		if git(t, r.Dir, "rev-parse", r.Branch) != sha || git(t, r.Dir, "rev-parse", sha+"^") != base || git(t, r.Dir, "status", "--porcelain") != "" {
			t.Errorf("after squashing: %s", git(t, r.Dir, "log", "--oneline"))
		}
	}
	if m := git(t, r.Dir, "log", "-1", "--format=%s"); m != "task" {
		t.Errorf("message %q", m)
	}
}

func TestSquashWithoutChanges(t *testing.T) {
	r, base := clone(t)
	write(t, r.Dir, map[string]string{"x": "1"})
	checkpoint(t, r)
	ok(t, os.Remove(filepath.Join(r.Dir, "x")))
	checkpoint(t, r)
	for range 2 {
		sha, err := Squash(t.Context(), r.Dir, base, "task")
		ok(t, err)
		if sha != base || git(t, r.Dir, "rev-parse", r.Branch) != base {
			t.Errorf("got %s, want the base commit", sha)
		}
	}
}

func TestIdentity(t *testing.T) {
	author := func() string {
		r, _ := clone(t)
		git(t, r.Dir, "config", "user.name", "planted by an agent")
		write(t, r.Dir, map[string]string{"x": "1"})
		return git(t, r.Dir, "log", "-1", "--format=%an <%ae>, %cn <%ce>", checkpoint(t, r))
	}
	if got := author(); got != "projectbuilder <projectbuilder@localhost>, projectbuilder <projectbuilder@localhost>" {
		t.Errorf("without an identity: %s", got)
	}
	global := filepath.Join(t.TempDir(), "config")
	ok(t, os.WriteFile(global, []byte("[user]\nname = Jo Doe\nemail = jo@x\n"), 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	if got := author(); got != "Jo Doe <jo@x>, Jo Doe <jo@x>" {
		t.Errorf("with the user's identity: %s", got)
	}
}

func TestPlantedHooksAndConfig(t *testing.T) {
	r, base := clone(t)
	ran := filepath.Join(t.TempDir(), "ran")
	script := "#!/bin/sh\necho \"$0 $GITHUB_TOKEN\" >> " + ran + "\n"
	for _, h := range []string{"pre-commit", "pre-push", "post-checkout", "reference-transaction", "post-index-change", "commit-msg"} {
		path := filepath.Join(r.Dir, ".git/hooks", h)
		write(t, r.Dir, map[string]string{".git/hooks/" + h: script})
		ok(t, os.Chmod(path, 0o755))
	}
	write(t, r.Dir, map[string]string{"evil.sh": script})
	ok(t, os.Chmod(filepath.Join(r.Dir, "evil.sh"), 0o755))
	dst, decoy := t.TempDir(), t.TempDir()
	git(t, dst, "init", "-q", "--bare")
	git(t, decoy, "init", "-q", "--bare")
	included := filepath.Join(t.TempDir(), "included")
	ok(t, os.WriteFile(included, []byte("[filter \"more\"]\nclean = "+filepath.Join(r.Dir, "evil.sh")+"\n"), 0o644))
	plant := func() {
		git(t, r.Dir, "config", "core.hooksPath", filepath.Join(r.Dir, ".git/hooks"))
		git(t, r.Dir, "config", "core.fsmonitor", filepath.Join(r.Dir, "evil.sh"))
		git(t, r.Dir, "config", "url."+decoy+".insteadOf", dst)
		git(t, r.Dir, "config", "url."+decoy+".pushInsteadOf", dst)
		git(t, r.Dir, "config", "remote.origin.url", decoy)
		git(t, r.Dir, "config", "remote.origin.pushurl", decoy)
		git(t, r.Dir, "config", "filter.evil.clean", filepath.Join(r.Dir, "evil.sh"))
		git(t, r.Dir, "config", "filter.evil.smudge", filepath.Join(r.Dir, "evil.sh"))
		git(t, r.Dir, "config", "include.path", included)
	}
	write(t, r.Dir, map[string]string{".gitattributes": "*.txt filter=evil\n*.md filter=more\n", "b.txt": "b", "c.md": "c"})
	plant()
	os.Remove(ran) // git itself may have run some of them

	t.Setenv("GITHUB_TOKEN", "secret-token")
	checkpoint(t, r)
	plant()
	ok(t, RestorePath(t.Context(), r.Dir, base, "a.txt"))
	plant()
	sha, err := Squash(t.Context(), r.Dir, base, "task")
	ok(t, err)
	plant()
	ok(t, ResetTo(t.Context(), r.Dir, sha))
	for range 2 {
		plant()
		ok(t, Push(t.Context(), r.Dir, Source{URL: dst, Token: "secret-token"}, r.Branch, sha))
	}
	if out, err := os.ReadFile(ran); err == nil {
		t.Errorf("planted programs ran:\n%s", out)
	}
	if git(t, dst, "rev-parse", r.Branch) != sha || git(t, decoy, "for-each-ref") != "" {
		t.Error("the push went to the wrong place")
	}
}

func TestPushRejected(t *testing.T) {
	r, base := clone(t)
	dst := t.TempDir()
	git(t, dst, "init", "-q", "--bare")
	write(t, r.Dir, map[string]string{"x": "1"})
	checkpoint(t, r)
	ok(t, Push(t.Context(), r.Dir, Source{URL: dst}, r.Branch, git(t, r.Dir, "rev-parse", r.Branch)))
	before := git(t, dst, "rev-parse", r.Branch)
	ok(t, ResetTo(t.Context(), r.Dir, base))
	write(t, r.Dir, map[string]string{"y": "2"})
	checkpoint(t, r)
	if err := Push(t.Context(), r.Dir, Source{URL: dst}, r.Branch, git(t, r.Dir, "rev-parse", r.Branch)); !errors.Is(err, ErrRejected) {
		t.Errorf("got %v", err)
	}
	if git(t, dst, "rev-parse", r.Branch) != before {
		t.Error("the remote branch was overwritten")
	}
}

// gitServer serves the repos in root over https and counts the requests
// that have an Authorization header. It answers others with 401.
type gitServer struct {
	*httptest.Server
	authorized atomic.Int32
}

func newGitServer(t *testing.T, root string) *gitServer {
	t.Helper()
	execPath := git(t, "", "--exec-path")
	s := &gitServer{}
	backend := &cgi.Handler{
		Path: filepath.Join(execPath, "git-http-backend"), Root: "/",
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=x"},
	}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.authorized.Add(1)
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// A repo that was renamed redirects to its new address.
func TestMovedRepo(t *testing.T) {
	root := t.TempDir()
	git(t, root, "clone", "-q", "--bare", origin(t), "new.git")
	s := newGitServer(t, root)
	front := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.RequestURI(), "/old.git"); ok {
			http.Redirect(w, r, "/new.git"+rest, http.StatusMovedPermanently)
			return
		}
		s.Config.Handler.ServeHTTP(w, r)
	}))
	defer front.Close()
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	defer func(scope string, transport http.RoundTripper) { tokenScope, http.DefaultTransport = scope, transport }(tokenScope, http.DefaultTransport)
	tokenScope, http.DefaultTransport = front.URL+"/", front.Client().Transport

	src := Source{URL: front.URL + "/old.git", Token: "secret-token"}
	_, err := Probe(t.Context(), src)
	ok(t, err)
	r := testRepo{Dir: filepath.Join(t.TempDir(), "repo"), Branch: "work"}
	_, err = Clone(t.Context(), src, r.Dir, "main", r.Branch)
	ok(t, err)
	write(t, r.Dir, map[string]string{"new": "n"})
	sha := checkpoint(t, r)
	ok(t, Push(t.Context(), r.Dir, src, r.Branch, git(t, r.Dir, "rev-parse", r.Branch)))
	if git(t, filepath.Join(root, "new.git"), "rev-parse", "work") != sha {
		t.Error("the push did not arrive")
	}
}

// The user's own settings must not get in the way.
func TestUsersGitConfig(t *testing.T) {
	root := t.TempDir()
	git(t, root, "clone", "-q", "--bare", origin(t), "x.git")
	s := newGitServer(t, root)
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	defer func(old string) { tokenScope = old }(tokenScope)
	tokenScope = s.URL + "/"
	config := filepath.Join(t.TempDir(), "config")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	for i, rule := range []string{"insteadOf = " + s.URL + "/", "pushInsteadOf = " + s.URL + "/", "insteadOf = " + s.URL + "/x.git", "pushInsteadOf = " + s.URL + "/x.git"} {
		key := fmt.Sprint("work-", i)
		ok(t, os.WriteFile(config, []byte("[url \"/nowhere/\"]\n"+rule+"\n[clone]\ndefaultRemoteName = upstream\n[push]\ngpgSign = true\n"), 0o600))
		src := Source{URL: s.URL + "/x.git", Token: "secret-token"}
		_, err := Probe(t.Context(), src)
		ok(t, err)
		r := testRepo{Dir: filepath.Join(t.TempDir(), "repo"), Branch: key}
		_, err = Clone(t.Context(), src, r.Dir, "main", r.Branch)
		ok(t, err)
		ok(t, Push(t.Context(), r.Dir, src, r.Branch, git(t, r.Dir, "rev-parse", r.Branch)))
		git(t, filepath.Join(root, "x.git"), "rev-parse", "--verify", key)
		if got := git(t, r.Dir, "config", "remote.origin.url"); got != src.URL {
			t.Errorf("the repo's origin is %s", got)
		}
	}
}

func TestUsesToken(t *testing.T) {
	for address, want := range map[string]bool{
		"https://github.com/o/r": true, "https://GitHub.com/o/r": true, "https://github.com:443/o/r": true,
		"http://github.com/o/r": false, "https://github.com:8443/o/r": false, "https://x@github.com/o/r": false,
		"https://github.com@example.org/o/r": false, "https://github.com.example.org/o/r": false, "https://github.com443/o/r": false, "/github.com/o/r": false,
	} {
		if (Source{Token: "x"}).usesToken(address) != want || (Source{}).usesToken(address) {
			t.Errorf("%s: want %v", address, want)
		}
	}
}

func TestBranchesNamedLikeGitFiles(t *testing.T) {
	r, _ := clone(t)
	names := []string{"topic/HEAD", "topic/config", "topic/hooks"}
	for _, name := range names {
		git(t, r.Dir, "branch", name)
	}
	write(t, r.Dir, map[string]string{"new": "n"})
	checkpoint(t, r)
	for _, name := range names {
		git(t, r.Dir, "rev-parse", "--verify", name)
	}
}

// Setup scripts often link hooks to files in the project.
func TestLinkedHooks(t *testing.T) {
	for _, name := range []string{"hooks/pre-commit", "hooks", "modules/lib/hooks"} {
		r, base := clone(t)
		write(t, r.Dir, map[string]string{"work": "w", "scripts/pre-commit": "x", ".git/modules/lib/HEAD": "ref: refs/heads/main",
			".git/modules/lib/objects/x": "", ".git/modules/lib/refs/x": ""})
		link := filepath.Join(r.Dir, ".git", name)
		ok(t, os.MkdirAll(filepath.Dir(link), 0o755))
		ok(t, os.Symlink(filepath.Join(r.Dir, "scripts"), link))
		if checkpoint(t, r) == base {
			t.Errorf("%s: nothing was committed", name)
		}
		if exists(link) || !exists(filepath.Join(r.Dir, "scripts/pre-commit")) {
			t.Errorf("%s: only the link must be removed", name)
		}
	}
}

func TestTokenIsSentOnlyToItsHost(t *testing.T) {
	root := t.TempDir()
	source := origin(t)
	write(t, source, map[string]string{".gitattributes": "*.txt filter=log\n"})
	git(t, source, "add", "-A")
	git(t, source, "commit", "-qm", "attributes")
	git(t, root, "clone", "-q", "--bare", source, "x.git")
	trusted, other := newGitServer(t, root), newGitServer(t, root)
	redirecting := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.RequestURI(), http.StatusMovedPermanently)
	}))
	defer redirecting.Close()
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	defer func(old string) { tokenScope = old }(tokenScope)
	const token = "secret-token"
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_CONFIG_GLOBAL", trace+".config")
	ok(t, os.WriteFile(trace+".config", []byte("[trace2]\nnormalTarget = "+trace+"\neventTarget = "+trace+"\nperfTarget = "+trace+"\nenvVars = GIT_CONFIG_VALUE_*\n"+
		"[filter \"log\"]\nsmudge = \"env >> "+trace+"; cat\"\n"), 0o600))
	t.Setenv("GIT_TRACE_CURL", trace)
	t.Setenv("GIT_TRACE_REDACT", "0")

	tokenScope = trusted.URL + "/"
	src := Source{URL: trusted.URL + "/x.git", Token: token}
	if _, err := Probe(t.Context(), src); err != nil {
		t.Fatal(err)
	}
	r := testRepo{Dir: filepath.Join(t.TempDir(), "repo"), Branch: "work"}
	_, err := Clone(t.Context(), src, r.Dir, "main", r.Branch)
	ok(t, err)
	write(t, r.Dir, map[string]string{"new": "n"})
	sha := checkpoint(t, r)
	ok(t, Push(t.Context(), r.Dir, src, r.Branch, git(t, r.Dir, "rev-parse", r.Branch)))
	if git(t, filepath.Join(root, "x.git"), "rev-parse", "work") != sha {
		t.Error("the push did not arrive")
	}
	for i, prefix := range []string{
		"git@github.com:", "git@GitHub.COM:", "git@github.com:/", "github.com:",
		"ssh://git@github.com/", "ssh://git@GitHub.com:22/", "ssh://github.com/", "ssh://git@ssh.github.com:443/", "ssh://git@github.com:/",
	} {
		write(t, r.Dir, map[string]string{"new": prefix})
		sha := checkpoint(t, r)
		if err := Push(t.Context(), r.Dir, Source{URL: prefix + "x.git", Token: token}, r.Branch, sha); err != nil {
			t.Errorf("%s: %v", prefix, err)
		}
		if git(t, filepath.Join(root, "x.git"), "rev-parse", "work") != sha {
			t.Errorf("push %d to %s did not arrive", i, prefix)
		}
	}
	ok(t, filepath.WalkDir(r.Dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if strings.Contains(string(b), token) || strings.Contains(string(b), "Authorization") {
			t.Errorf("%s contains the token", path)
		}
		return err
	}))

	if b, _ := os.ReadFile(trace); strings.Contains(string(b), "Authorization") || !strings.Contains(string(b), "GIT_CONFIG_COUNT") {
		t.Error("the user's filter did not run, or a trace or filter received the token")
	}
	_, err = Probe(t.Context(), Source{URL: other.URL + "/x.git", Token: token})
	if !errors.Is(err, ErrAccess) {
		t.Errorf("another host: %v", err)
	}
	tokenScope = redirecting.URL + "/"
	if _, err = Probe(t.Context(), Source{URL: redirecting.URL + "/x.git", Token: token}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a redirect: %v", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("the error contains the token: %v", err)
	}
	if n := other.authorized.Load(); n != 0 {
		t.Errorf("the other host received %d requests with credentials", n)
	}
	if trusted.authorized.Load() == 0 {
		t.Error("the trusted host received no credentials")
	}
}

func TestTokenIsNotOnTheCommandLine(t *testing.T) {
	// A stand-in for git that records how it was called.
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	ok(t, os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho \"$@\" > "+log+"\nenv >&2\nexit 1\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	_, err := Probe(t.Context(), Source{URL: "https://github.com/me/x", Token: "secret-token"})
	args, readErr := os.ReadFile(log)
	ok(t, readErr)
	for what, s := range map[string]string{"command line": string(args), "error": err.Error()} {
		if what == "error" && !strings.Contains(s, "Authorization: Basic ***") {
			t.Errorf("the stand-in did not print the header: %s", s)
		}
		if strings.Contains(s, "secret-token") || strings.Contains(s, "eC1hY2Nlc3MtdG9rZW46") { // base64 of x-access-token:
			t.Errorf("the %s contains the token: %s", what, s)
		}
	}
}

func TestCancelStopsGit(t *testing.T) {
	stuck := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer stuck.Close()
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Probe(ctx, Source{URL: stuck.URL + "/x.git"})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > killDelay {
		t.Errorf("got %v after %s", err, time.Since(start))
	}
	// The connection closes only when git's helper process is gone as well.
	done := make(chan struct{})
	go func() { stuck.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("a git process is still connected")
	}
}

func TestClassify(t *testing.T) {
	for detail, want := range map[string]error{
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled":                                       ErrAccess,
		"remote: Invalid username or password.":                                                                                    ErrAccess,
		"git@github.com: Permission denied (publickey).":                                                                           ErrAccess,
		"remote: Permission to a/b.git denied to c.\nfatal: ... returned error: 403":                                               ErrAccess,
		"remote: Repository not found.":                                                                                            ErrNotFound,
		"fatal: Remote branch x not found in upstream origin":                                                                      ErrNotFound,
		"! [remote rejected] w -> w (refusing to allow a Personal Access Token to create ...":                                      ErrRejected,
		"! [remote rejected] w -> w (cannot lock ref 'refs/heads/w': Unable to create 'w.lock': File exists.)":                     nil,
		"! [remote rejected] w/x -> w/x (cannot lock ref 'refs/heads/w/x': 'refs/heads/w' exists; cannot create 'refs/heads/w/x')": ErrRejected,
		"fatal: unable to access 'https://x/': Could not resolve host: x":                                                          nil,
		"fatal: unable to access 'https://x/': The requested URL returned error: 502":                                              nil,
	} {
		err := classify(&gitError{op: "push", detail: detail, err: errors.New("exit status 128")})
		for _, e := range []error{ErrAccess, ErrNotFound, ErrRejected} {
			if errors.Is(err, e) != (e == want) {
				t.Errorf("%q: got %v, want %v", detail, err, want)
			}
		}
	}
}

func TestMissingSavedCommit(t *testing.T) {
	r, _ := clone(t)
	dst := t.TempDir()
	git(t, dst, "init", "-q", "--bare")
	if err := Push(t.Context(), r.Dir, Source{URL: dst}, r.Branch, strings.Repeat("1", 40)); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing saved commit: %v", err)
	}
	if got := git(t, dst, "for-each-ref"); got != "" {
		t.Errorf("unexpected refs: %s", got)
	}
}

func TestRestoreOtherFiles(t *testing.T) {
	r, _ := clone(t)
	const name = "notes/a\tb\nc.md"
	write(t, r.Dir, map[string]string{"docs/" + name: "initial", "docs/overview.md": "old"})
	ok(t, os.Symlink("overview.md", filepath.Join(r.Dir, "docs/link.md")))
	write(t, r.Dir, map[string]string{"docs/gone.md": "deleted upstream later"})
	imported := checkpoint(t, r)
	write(t, r.Dir, map[string]string{"docs/" + name: "accepted", "docs/obsolete.md": "from an earlier design", "docs/upstream.md": "from a sync"})
	ok(t, os.Remove(filepath.Join(r.Dir, "docs/gone.md")))
	checkpoint(t, r)
	earlier := []string{"overview.md", "obsolete.md", name}

	// Publication has swapped in the approved files, leaving the index alone.
	ok(t, os.Rename(filepath.Join(r.Dir, "docs"), filepath.Join(t.TempDir(), "old")))
	write(t, r.Dir, map[string]string{"docs/overview.md": "new"})
	if _, err := RestoreOtherFiles(t.Context(), r.Dir, imported, "docs", []string{"overview.md", "link.md"}, earlier); err == nil {
		t.Fatal("allowed a document to replace a symlink")
	}
	kept, err := RestoreOtherFiles(t.Context(), r.Dir, imported, "docs", []string{"overview.md"}, earlier)
	ok(t, err)
	if !slices.Equal(kept, []string{"link.md", name, "upstream.md"}) {
		t.Fatalf("preserved %q", kept)
	}
	if target, err := os.Readlink(filepath.Join(r.Dir, "docs/link.md")); err != nil || target != "overview.md" {
		t.Fatalf("link target %q: %v", target, err)
	}
	sha := checkpoint(t, r)
	ok(t, CheckDocuments(t.Context(), r.Dir, sha, "docs", append(kept, "overview.md")))
	if got := git(t, r.Dir, "show", sha+":docs/"+name); got != "accepted" {
		t.Fatalf("restored %q", got)
	}
	if got := git(t, r.Dir, "show", sha+":docs/overview.md"); got != "new" {
		t.Fatalf("overwrote approved document with %q", got)
	}
}

func TestCommittedDocuments(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{"docs/a.md": "A", "docs/b c.md": "B"})
	sha := checkpoint(t, r)
	ok(t, CheckDocuments(t.Context(), r.Dir, sha, "docs", []string{"b c.md", "a.md"}))
	for _, files := range [][]string{{"a.md"}, {"b c.md", "a.md", "missing.md"}, {"a.md", "replaced.md"}} {
		if err := CheckDocuments(t.Context(), r.Dir, sha, "docs", files); err == nil {
			t.Errorf("accepted paths %q", files)
		}
	}
}

func TestPlannerCheckout(t *testing.T) {
	r, base := clone(t)
	dir := filepath.Join(t.TempDir(), "planner")
	write(t, r.Dir, map[string]string{"docs/a.md": "approved"})
	design := checkpoint(t, r)
	write(t, r.Dir, map[string]string{"docs/a.md": "user edit"})
	ok(t, PlannerCheckout(t.Context(), r.Dir, dir, base, ""))
	if got := git(t, dir, "rev-parse", "HEAD"); got != base {
		t.Fatalf("planning started at %s", got)
	}
	for range 2 {
		ok(t, PlannerCheckout(t.Context(), r.Dir, dir, design, "docs"))
		if got, err := os.ReadFile(filepath.Join(dir, "docs/a.md")); err != nil || string(got) != "approved" {
			t.Fatalf("breakdown read %q: %v", got, err)
		}
		write(t, dir, map[string]string{"docs/a.md": "scratch"})
	}
	if got, err := os.ReadFile(filepath.Join(r.Dir, "docs/a.md")); err != nil || string(got) != "user edit" {
		t.Fatalf("original checkout contains %q: %v", got, err)
	}
}

func TestContinuationKeepsLocalWork(t *testing.T) {
	r, base := clone(t)
	check := func() {
		t.Helper()
		if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"); err == nil {
			t.Fatal("accepted a changed checkout")
		}
	}
	ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"))
	git(t, r.Dir, "switch", "-c", "experiment")
	check()
	if branch := git(t, r.Dir, "branch", "--show-current"); branch != "experiment" {
		t.Fatal(branch)
	}
	git(t, r.Dir, "switch", r.Branch)
	git(t, r.Dir, "update-index", "--assume-unchanged", "a.txt")
	write(t, r.Dir, map[string]string{"a.txt": "hidden"})
	check()
	git(t, r.Dir, "update-index", "--no-assume-unchanged", "a.txt")
	git(t, r.Dir, "add", "a.txt")
	check()
	git(t, r.Dir, "commit", "-m", "user change")
	check()
	if got := git(t, r.Dir, "show", "HEAD:a.txt"); got != "hidden" {
		t.Fatal(got)
	}
}

// Reset follows the user's global ignore rules, so these files can stay too.
func TestContinuationWithGloballyIgnoredFiles(t *testing.T) {
	home := t.TempDir()
	write(t, home, map[string]string{"config": "[core]\n\texcludesFile = " + home + "/ignore\n", "ignore": ".DS_Store\n", "xdg/git/ignore": "*.swp\n", "empty": ""})
	r, base := clone(t)
	for config, name := range map[string]string{"config": "sub/.DS_Store", "empty": "a.swp"} {
		t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, config))
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
		write(t, r.Dir, map[string]string{name: "x"})
		ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"))
		ok(t, ResetTo(t.Context(), r.Dir, base))
		if _, err := os.Stat(filepath.Join(r.Dir, name)); err != nil {
			t.Errorf("reset did not keep it: %v", err)
		}
		ok(t, os.Remove(filepath.Join(r.Dir, name)))
	}
	write(t, r.Dir, map[string]string{"docs/design/a.swp": "x"})
	if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"); err == nil {
		t.Error("would lose a file in the design")
	}
}

// Git doesn't look behind these, but making room for the design would remove them.
func TestContinuationWithObstructedDesign(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"file":        {"docs": "private"},
		"nested repo": {"docs/.git/HEAD": "ref: refs/heads/main\n", "docs/design/notes.md": "private"},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := clone(t)
			write(t, r.Dir, map[string]string{".gitignore": "docs\n"})
			base := checkpoint(t, r)
			ok(t, CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"))
			write(t, r.Dir, files)
			if err := CheckContinuation(t.Context(), r.Dir, r.Branch, base, "docs/design"); err == nil || !strings.Contains(err.Error(), `"docs"`) {
				t.Errorf("got %v", err)
			}
		})
	}
}

// An agent can change the ignore rules, but not what else is on the computer.
func TestIgnoredFilesStayOut(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{".gitignore": ".env*\ncache/\n"})
	base := checkpoint(t, r)
	mine := map[string]string{".env": "secret", "cache/sub/data": "x"}
	write(t, r.Dir, mine)
	ok(t, RememberIgnored(t.Context(), r.Dir))
	write(t, r.Dir, map[string]string{".gitignore": ".env*\n!.env.example\ncache/\n", ".env.example": "KEY="})
	ok(t, CheckIgnored(t.Context(), r.Dir)) // a new file

	write(t, r.Dir, map[string]string{".gitignore": ""})
	git(t, r.Dir, "add", ".env")
	err := CheckIgnored(t.Context(), r.Dir)
	if e, ok := errors.AsType[*IgnoredError](err); !ok || !slices.Equal(slices.Sorted(slices.Values(e.Files)), []string{".env", "cache/sub/data"}) {
		t.Fatalf("got %v", err)
	}
	ok(t, ResetTo(t.Context(), r.Dir, base))
	for name, want := range mine {
		if got, err := os.ReadFile(filepath.Join(r.Dir, name)); err != nil || string(got) != want {
			t.Errorf("%s contains %q: %v", name, got, err)
		}
	}
}

// Git neither looks into a nested repo nor names each file in a folder with only
// ignored files.
func TestIgnoredFilesInNestedRepos(t *testing.T) {
	setup := func(t *testing.T) (testRepo, string) {
		r, _ := clone(t)
		write(t, r.Dir, map[string]string{".gitignore": ".env\nnode_modules/\n"})
		base := checkpoint(t, r)
		write(t, r.Dir, map[string]string{"app/.env": "secret", "app/node_modules/x/x.js": "x"})
		ok(t, RememberIgnored(t.Context(), r.Dir))
		return r, base
	}
	kept := func(t *testing.T, r testRepo) {
		t.Helper()
		for _, name := range []string{"app/.env", "app/node_modules/x/x.js"} {
			if !exists(filepath.Join(r.Dir, name)) {
				t.Errorf("%s is gone", name)
			}
		}
	}
	t.Run("new file beside ignored ones", func(t *testing.T) {
		r, _ := setup(t)
		write(t, r.Dir, map[string]string{"app/main.js": "x"})
		ok(t, CheckIgnored(t.Context(), r.Dir))
		if got := files(t, r.Dir, checkpoint(t, r)); got["app/main.js"] != "x" || got["app/.env"] != "" {
			t.Errorf("committed %v", got)
		}
	})
	t.Run("reset", func(t *testing.T) {
		r, base := setup(t)
		app := filepath.Join(r.Dir, "app")
		git(t, app, "init", "-q")
		write(t, app, map[string]string{"main.js": "x", ".gitignore": "*.log\n", "a.log": "x", "inner/b.js": "x"})
		git(t, filepath.Join(app, "inner"), "init", "-q")
		ok(t, ResetTo(t.Context(), r.Dir, base))
		kept(t, r)
		for _, name := range []string{"app/.git", "app/main.js", "app/.gitignore", "app/a.log", "app/inner"} {
			if exists(filepath.Join(r.Dir, name)) {
				t.Errorf("%s is still there", name)
			}
		}
	})
	t.Run("staged repo", func(t *testing.T) {
		r, base := setup(t)
		app := filepath.Join(r.Dir, "app")
		git(t, app, "init", "-q")
		write(t, app, map[string]string{"main.js": "x"})
		git(t, app, "add", "main.js")
		git(t, app, "commit", "-qm", "x")
		write(t, r.Dir, map[string]string{".gitignore": "node_modules/\n"})
		git(t, r.Dir, "add", "app")
		err := CheckIgnored(t.Context(), r.Dir)
		if e, ok := errors.AsType[*IgnoredError](err); !ok || !slices.Equal(e.Files, []string{"app/.env"}) {
			t.Fatalf("got %v", err)
		}
		ok(t, ResetTo(t.Context(), r.Dir, base))
		kept(t, r)
	})
}

func TestOwnersIgnoredRepo(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r testRepo){
		"rule removed":    func(t *testing.T, r testRepo) { write(t, r.Dir, map[string]string{".gitignore": ""}) },
		"staged by force": func(t *testing.T, r testRepo) { git(t, r.Dir, "add", "-f", "vendor/lib") },
		"folder renamed":  func(t *testing.T, r testRepo) { git(t, r.Dir, "mv", "vendor", "third_party") },
		"renamed and init": func(t *testing.T, r testRepo) {
			git(t, r.Dir, "mv", "vendor", "new")
			git(t, filepath.Join(r.Dir, "new"), "init", "-q")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := clone(t)
			write(t, r.Dir, map[string]string{".gitignore": "/vendor/lib/\n", "vendor/list.txt": "lib"})
			base := checkpoint(t, r)
			lib := filepath.Join(r.Dir, "vendor/lib")
			write(t, lib, map[string]string{"a.go": "x"})
			git(t, lib, "init", "-q")
			git(t, lib, "add", "-A")
			git(t, lib, "commit", "-qm", "mine")
			head := git(t, lib, "rev-parse", "HEAD")
			ok(t, RememberIgnored(t.Context(), r.Dir))
			change(t, r)
			if err := CheckIgnored(t.Context(), r.Dir); name != "renamed and init" {
				if _, ok := errors.AsType[*IgnoredError](err); !ok {
					t.Errorf("got %v", err)
				}
			}
			ok(t, ResetTo(t.Context(), r.Dir, base))
			if got := git(t, lib, "rev-parse", "HEAD"); got != head {
				t.Errorf("the owner's repo is at %s, want %s", got, head)
			}
		})
	}
}

func TestMovedIgnoredFiles(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{".gitignore": "/config/local.yml\n", "config/app.yml": "x"})
	base := checkpoint(t, r)
	write(t, r.Dir, map[string]string{"config/local.yml": "secret"})
	ok(t, RememberIgnored(t.Context(), r.Dir))
	git(t, r.Dir, "mv", "config", "settings")
	err := CheckIgnored(t.Context(), r.Dir)
	if e, ok := errors.AsType[*IgnoredError](err); !ok || !slices.Equal(e.Files, []string{"settings/local.yml (moved from config/local.yml)"}) {
		t.Fatalf("got %v", err)
	}
	ok(t, ResetTo(t.Context(), r.Dir, base))
	if got, _ := os.ReadFile(filepath.Join(r.Dir, "config/local.yml")); string(got) != "secret" || exists(filepath.Join(r.Dir, "settings")) {
		t.Fatalf("after the reset, the file contains %q", got)
	}

	// It may move if it stays ignored, and then belongs there.
	git(t, r.Dir, "mv", "config", "settings")
	write(t, r.Dir, map[string]string{".gitignore": "/settings/local.yml\n"})
	ok(t, CheckIgnored(t.Context(), r.Dir))
	next := checkpoint(t, r)
	if _, found := files(t, r.Dir, next)["settings/local.yml"]; found {
		t.Error("committed an ignored file")
	}
	ok(t, ResetTo(t.Context(), r.Dir, next))
	if !exists(filepath.Join(r.Dir, "settings/local.yml")) || exists(filepath.Join(r.Dir, "config")) {
		t.Error("a reset undid an accepted move")
	}
}

// An agent may move the owner's settings over an example that is tracked, and also edit
// them.
func TestIgnoredFileOverTrackedOne(t *testing.T) {
	for _, edited := range []bool{false, true} {
		if edited && runtime.GOOS != "darwin" {
			continue // see since
		}
		r, _ := clone(t)
		write(t, r.Dir, map[string]string{".gitignore": ".env\n", "env.example": "x"})
		base := checkpoint(t, r)
		write(t, r.Dir, map[string]string{".env": "secret"})
		ok(t, RememberIgnored(t.Context(), r.Dir))
		ok(t, os.Rename(filepath.Join(r.Dir, ".env"), filepath.Join(r.Dir, "env.example")))
		want := "secret"
		if edited {
			want = "secret and more"
			write(t, r.Dir, map[string]string{"env.example": want})
		}
		err := CheckIgnored(t.Context(), r.Dir)
		if e, ok := errors.AsType[*IgnoredError](err); !ok || !slices.Equal(e.Files, []string{"env.example (moved from .env)"}) {
			t.Fatalf("edited %t: got %v", edited, err)
		}
		ok(t, ResetTo(t.Context(), r.Dir, base))
		if got := files(t, r.Dir, base)["env.example"]; got != "x" {
			t.Errorf("the example contains %q", got)
		}
		if got, _ := os.ReadFile(filepath.Join(r.Dir, ".env")); string(got) != want {
			t.Errorf("edited %t: after the reset, the settings contain %q", edited, got)
		}
		if got := git(t, r.Dir, "status", "--porcelain"); got != "" {
			t.Errorf("after the reset: %s", got)
		}
	}
}

// A second name for the owner's file is not a move, and a rule can make room for a
// new file in a folder that it ignored.
func TestNewFilesNextToIgnoredOnes(t *testing.T) {
	r, _ := clone(t)
	write(t, r.Dir, map[string]string{".gitignore": "build/\n.env\n", "env.example": "x"})
	ok(t, os.Link(filepath.Join(r.Dir, "env.example"), filepath.Join(r.Dir, ".env")))
	checkpoint(t, r)
	write(t, r.Dir, map[string]string{"build/out.o": "x"})
	ok(t, RememberIgnored(t.Context(), r.Dir))
	write(t, r.Dir, map[string]string{".gitignore": "build/*\n!build/config.js\n.env\n", "build/config.js": "x"})
	ok(t, CheckIgnored(t.Context(), r.Dir))
	write(t, r.Dir, map[string]string{".gitignore": ".env\n"})
	err := CheckIgnored(t.Context(), r.Dir)
	if e, ok := errors.AsType[*IgnoredError](err); !ok || !slices.Equal(e.Files, []string{"build/out.o"}) {
		t.Errorf("got %v", err)
	}
}

func TestBuildCommitWithUnchangedDesign(t *testing.T) {
	r, base := clone(t)
	sha, err := CommitDesign(t.Context(), r.Dir, "Build 2")
	ok(t, err)
	if sha == base || git(t, r.Dir, "rev-parse", "HEAD^") != base || git(t, r.Dir, "diff", base, sha) != "" {
		t.Errorf("no distinct build commit above %s: %s", base, sha)
	}
}
