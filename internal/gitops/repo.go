package gitops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pliu/projectbuilder/internal/githuburl"
)

// workRef is a symbolic ref to the work branch. It records the branch in the
// repo, since an agent may leave HEAD anywhere.
const workRef = "refs/projectbuilder/work"

// repo is a working copy that agents can write to, after open has checked it
// and put it in order.
type repo struct {
	dir string
	ref string // the work branch, as refs/heads/...
}

func (r repo) command() command {
	return command{gitDir: filepath.Join(r.dir, ".git"), workTree: r.dir}
}

func (r repo) git(ctx context.Context, args ...string) (string, error) {
	return r.command().run(ctx, args...)
}

// Init creates a repo with an empty first commit on main, replacing dir if it
// exists.
func Init(ctx context.Context, dir string) (sha string, err error) {
	err = replace(dir, func(tmp string) error {
		if _, err := (command{}).run(ctx, "init", "--quiet", "--template=", "--initial-branch=main", "--", tmp); err != nil {
			return err
		}
		r := repo{dir: tmp, ref: "refs/heads/main"}
		tree, err := r.git(ctx, "write-tree")
		if err != nil {
			return err
		}
		if sha, err = r.commit(ctx, tree, "", "Initial commit"); err != nil {
			return err
		}
		_, err = r.git(ctx, "symbolic-ref", workRef, r.ref)
		return err
	})
	return sha, err
}

// Clone copies a source and creates the work branch at the tip of base,
// replacing dir if it exists.
func Clone(ctx context.Context, src Source, dir, base, workBranch string) (baseSHA string, err error) {
	if err := src.validate(); err != nil {
		return "", err
	}
	err = replace(dir, func(tmp string) error {
		// --no-local copies the objects of a local source. Hard links would
		// let an agent damage the original.
		_, err := src.run(ctx, command{}, func(url string) []string {
			return []string{"clone", "--quiet", "--no-checkout", "--template=", "--no-local", "--single-branch", "--origin=origin",
				"--branch=" + base, "--", url, tmp}
		})
		if err != nil {
			return err
		}
		r := repo{dir: tmp, ref: "refs/heads/" + workBranch}
		// Git may have been given another name for it.
		if _, err := r.git(ctx, "config", "remote.origin.url", src.URL); err != nil {
			return err
		}
		// --branch also accepts a tag.
		if baseSHA, err = r.resolve(ctx, "refs/remotes/origin/"+base); err != nil {
			return err
		}
		if err := r.moveBranch(ctx, baseSHA); err != nil {
			return err
		}
		for _, ref := range []string{workRef, "HEAD"} {
			if _, err := r.git(ctx, "symbolic-ref", ref, r.ref); err != nil {
				return err
			}
		}
		// Files are written without the token, because that can run filters
		// from the user's config.
		_, err = r.git(ctx, "reset", "--quiet", "--hard")
		return err
	})
	return baseSHA, err
}

// PlannerCheckout makes an independent copy at a saved commit. A stable
// working directory lets a CLI resume its conversation across attempts.
func PlannerCheckout(ctx context.Context, src, dir, sha, docs string) error {
	return replace(dir, func(tmp string) error {
		if _, err := (command{}).run(ctx, "clone", "--quiet", "--template=", "--no-local", "--no-checkout", "--", src, tmp); err != nil {
			return err
		}
		r := repo{dir: tmp}
		// Preserve the approved bytes even in a repo with text filters.
		if docs != "" {
			if err := r.configureExact(docs); err != nil {
				return err
			}
		}
		_, err := r.git(ctx, "checkout", "--quiet", "--detach", sha, "--")
		return err
	})
}

// replace builds a folder next to dir and swaps it in once it is complete, so a
// failure leaves what was there.
func replace(dir string, build func(tmp string) error) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+".partial-")
	if err != nil {
		return err
	}
	remove := true
	defer func() {
		if remove {
			os.RemoveAll(tmp)
		}
	}()
	built, old := filepath.Join(tmp, "new"), filepath.Join(tmp, "old")
	if err := build(built); err != nil {
		return err
	}
	err = os.Rename(dir, old)
	if errors.Is(err, fs.ErrNotExist) {
		return os.Rename(built, dir)
	}
	if err != nil {
		return err
	}
	if err := os.Rename(built, dir); err != nil {
		if undo := os.Rename(old, dir); undo != nil {
			remove = false
			return fmt.Errorf("%w; the previous folder is now at %s", err, old)
		}
		return err
	}
	return nil
}

// The functions below work on a repo made by Init or Clone. None may be called
// while an agent is running in it.

// Checkpoint commits the working copy as it is to the work branch, including
// changes that an agent committed itself, and returns the commit. If nothing has
// changed, that is the current one. Commits that the agent made but then switched
// away from are not included: the files on disk are its result.
func Checkpoint(ctx context.Context, dir, message string) (sha string, err error) {
	return commitWorkingTree(ctx, dir, message, false)
}

// ignoredFile lists what was ignored when a turn began, inside .git so that it
// lasts as long as the checkout does.
const ignoredFile = "projectbuilder-ignored"

// IgnoredError says that a commit would include files that were ignored before,
// such as the owner's local settings.
type IgnoredError struct{ Files []string }

func (e *IgnoredError) Error() string {
	return "files that were ignored before would be committed: " + strings.Join(e.Files, ", ")
}

// RememberIgnored notes which files the repo ignores now, for CheckIgnored.
func RememberIgnored(ctx context.Context, dir string) error {
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	// This names a folder only if a rule matches the folder itself. New files may be
	// added next to ignored ones in any other.
	out, err := r.git(ctx, "status", "--porcelain", "--ignored=matching", "--untracked-files=all", "-z")
	if err != nil {
		return err
	}
	var files strings.Builder
	for entry := range strings.SplitSeq(out, "\x00") {
		if name, ok := strings.CutPrefix(entry, "!! "); ok {
			files.WriteString(name + "\x00")
		}
	}
	name := filepath.Join(r.dir, ".git", ignoredFile)
	if err := os.RemoveAll(name); err != nil {
		return err
	}
	return os.WriteFile(name, []byte(files.String()), 0o600)
}

// CheckIgnored returns an IgnoredError if a checkpoint would include files that
// were ignored at the time of RememberIgnored.
func CheckIgnored(ctx context.Context, dir string) error {
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(r.dir, ".git", ignoredFile))
	if err != nil {
		return err
	}
	// Git doesn't list what is in a nested repo, but a checkpoint would include it.
	if err := r.absorbNestedRepos(ctx); err != nil {
		return err
	}
	ignored := map[string]bool{}
	for name := range strings.SplitSeq(string(data), "\x00") {
		ignored[name] = name != ""
	}
	files, err := r.git(ctx, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	var found []string
	for name := range strings.SplitSeq(files, "\x00") {
		// Git lists an ignored folder instead of what is in it.
		if ignored[name] || slices.ContainsFunc(parents(name), func(dir string) bool { return ignored[dir+"/"] }) {
			found = append(found, name)
		}
	}
	if len(found) == 0 {
		return nil
	}
	return &IgnoredError{Files: slices.Compact(found)}
}

// CommitDesign marks a build in the branch history even when a small change
// needs no edits to the architecture documents.
func CommitDesign(ctx context.Context, dir, message string) (string, error) {
	return commitWorkingTree(ctx, dir, message, true)
}

func commitWorkingTree(ctx context.Context, dir, message string, allowEmpty bool) (sha string, err error) {
	r, err := open(ctx, dir)
	if err != nil {
		return "", err
	}
	if err := r.absorbNestedRepos(ctx); err != nil {
		return "", err
	}
	if _, err := r.git(ctx, "add", "--all"); err != nil {
		return "", err
	}
	tree, err := r.git(ctx, "write-tree")
	if err != nil {
		return "", err
	}
	head, err := r.resolve(ctx, r.ref)
	if err != nil {
		return "", err
	}
	if headTree, err := r.tree(ctx, head); err != nil || (!allowEmpty && tree == headTree) {
		return head, err
	}
	return r.commit(ctx, tree, head, message)
}

// RestoreOtherFiles puts back the files in the design's folder that the approved
// documents did not replace, and returns their names. The index still has their
// latest accepted contents, including what came from upstream. Only documents of
// earlier designs are retired, unless they were already there at the import.
// It never overwrites a published file, even on a disk where two spellings name
// the same file.
func RestoreOtherFiles(ctx context.Context, dir, imported, prefix string, approved, earlier []string) ([]string, error) {
	r := repo{dir: dir}
	// Without files or a folder, both commands succeed and print nothing.
	original, err := r.git(ctx, "ls-tree", "-rz", "--name-only", imported, "--", prefix)
	if err != nil {
		return nil, err
	}
	current, err := r.git(ctx, "ls-files", "--stage", "-z", "--", prefix)
	if err != nil || current == "" {
		return nil, err
	}
	updates, retired := map[string]bool{}, map[string]bool{}
	for _, file := range approved {
		updates[prefix+"/"+file] = true
	}
	for _, file := range earlier {
		retired[prefix+"/"+file] = true
	}
	for name := range strings.SplitSeq(original, "\x00") {
		delete(retired, name)
	}
	var keep []string
	var input strings.Builder
	for entry := range strings.SplitSeq(strings.TrimSuffix(current, "\x00"), "\x00") {
		meta, name, _ := strings.Cut(entry, "\t")
		if updates[name] {
			if !strings.HasPrefix(meta, "100") {
				return nil, fmt.Errorf("cannot replace a link or submodule at %s with a design document", name)
			}
			continue
		}
		if retired[name] {
			continue
		}
		keep = append(keep, strings.TrimPrefix(name, prefix+"/"))
		input.WriteString(name)
		input.WriteByte(0)
	}
	if len(keep) > 0 {
		c := r.command()
		c.stdin = input.String()
		if _, err := c.run(ctx, "checkout-index", "-z", "--stdin"); err != nil {
			return nil, fmt.Errorf("preserve existing architecture files: %w", err)
		}
	}
	return keep, nil
}

// CheckDocuments verifies the paths Git actually recorded against the approved list.
func CheckDocuments(ctx context.Context, dir, sha, prefix string, files []string) error {
	out, err := (repo{dir: dir}).git(ctx, "ls-tree", "-rz", "--name-only", sha, "--", prefix)
	if err != nil {
		return err
	}
	got := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	want := make([]string, len(files))
	for i, file := range files {
		want[i] = prefix + "/" + file
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		return fmt.Errorf("the committed paths in %s differ from the approved design", prefix)
	}
	return nil
}

// Stage makes the next Checkpoint include a path even if the repo ignores it.
func Stage(ctx context.Context, dir, path string) error {
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	c := r.command()
	// On a disk that ignores case, git would otherwise take over the spelling of a
	// folder that is already in the repo, and the path could not be found in the commit.
	c.settings = []setting{{"core.ignorecase", "false"}}
	_, err = c.run(ctx, "add", "--all", "--force", "--", path)
	return err
}

// KeepExact makes git store and check out a path byte for byte, whatever attributes
// the repo has. An agent can undo this, so call it again after each turn, before
// ResetTo or RestorePath. These then write all files under the path anew.
func KeepExact(ctx context.Context, dir, path string) error {
	if !plainPath.MatchString(path) {
		return fmt.Errorf("unsupported path %q", path)
	}
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	// An agent may have replaced the marker with a directory.
	if err := os.RemoveAll(filepath.Join(r.dir, ".git", exactFile)); err != nil {
		return err
	}
	if err := r.configureExact(path); err != nil {
		return err
	}
	// Git would leave a file alone that was converted when it was checked out.
	return r.removeFromIndex(ctx, path)
}

// ResetTo returns the working copy to a commit on the work branch. It removes
// untracked files but keeps those that the commit ignores, such as installed
// dependencies.
func ResetTo(ctx context.Context, dir, sha string) error {
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	return r.unlocking(".", func() error {
		// A hard reset deletes files that only the index has, even if the commit
		// ignores them. An agent may have added the owner's.
		if _, err := r.git(ctx, "reset", "--quiet", "--mixed", sha, "--"); err != nil {
			return err
		}
		if _, err := r.git(ctx, "reset", "--quiet", "--hard", sha, "--"); err != nil {
			return err
		}
		if err := r.removeUntrackedRules(ctx); err != nil {
			return err
		}
		if _, err := r.git(ctx, "clean", "--quiet", "-d", "--force", "--force"); err != nil {
			return err
		}
		return r.emptySubmodules(ctx)
	})
}

// RestorePath makes a path exactly what it was in a commit, without touching
// anything else. Ignored files under the path are removed too.
func RestorePath(ctx context.Context, dir, sha, path string) error {
	if top, _, _ := strings.Cut(path, "/"); !fs.ValidPath(path) || path == "." || strings.EqualFold(top, ".git") {
		return fmt.Errorf("unsupported path %q", path)
	}
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	entry, err := r.git(ctx, "ls-tree", sha, "--", path)
	if err != nil {
		return err
	}
	return r.unlocking(path, func() error {
		// Git's own clean skips what is inside a nested repo.
		if err := r.removeFiles(ctx, path); err != nil {
			return err
		}
		if entry == "" {
			return r.removeFromIndex(ctx, path)
		}
		_, err := r.git(ctx, "restore", "--source="+sha, "--staged", "--worktree", "--", path)
		return err
	})
}

// Squash replaces the commits since base with a single one that has the same
// content, and returns it. If the content is the same as base, the branch
// returns to base. The only change is one atomic move of the branch, so it can
// be interrupted and repeated at any point.
func Squash(ctx context.Context, dir, baseSHA, message string) (sha string, err error) {
	r, err := open(ctx, dir)
	if err != nil {
		return "", err
	}
	tree, err := r.tree(ctx, r.ref)
	if err != nil {
		return "", err
	}
	baseTree, err := r.tree(ctx, baseSHA)
	if err != nil {
		return "", err
	}
	if tree == baseTree {
		return baseSHA, r.moveBranch(ctx, baseSHA)
	}
	return r.commit(ctx, tree, baseSHA, message)
}

// Push sends the saved commit to a branch, without force. Pushing the same commit again
// does nothing. With a token, it is used even if the source is a GitHub URL for ssh,
// where git would use a key that may have other permissions.
func Push(ctx context.Context, dir string, dst Source, branch, sha string) error {
	if err := dst.validate(); err != nil {
		return err
	}
	// Export the named branch without repairing the caller's checkout.
	// In particular, a delivery retry may happen after a user switched branches.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("%w: missing project checkout", ErrNotFound)
	}
	if _, _, err := inspect(filepath.Join(dir, ".git")); err != nil {
		return err
	}
	r := repo{dir: dir}
	ref := "refs/heads/" + branch
	if _, err := r.resolve(ctx, ref); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "projectbuilder-push-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// The token is never used in a repo that agents can write to. A fresh copy
	// carries over neither its config nor its hooks.
	clean := filepath.Join(tmp, "repo.git")
	_, err = command{}.run(ctx, "clone", "--quiet", "--bare", "--template=", "--no-local", "--single-branch",
		"--branch="+branch, "--", r.dir, clean)
	if err != nil {
		return err
	}
	// The branch may have moved since review. Only send the stored
	// commit, even if newer local commits are available in the clone.
	bare := command{gitDir: clean}
	if len(sha) != 40 && len(sha) != 64 {
		return fmt.Errorf("%w: missing saved commit", ErrNotFound)
	}
	resolved, err := bare.run(ctx, "rev-parse", "--verify", "--end-of-options", sha+"^{commit}")
	if err != nil || resolved != sha {
		return fmt.Errorf("%w: saved commit %s is unavailable in %s", ErrNotFound, sha, branch)
	}
	if dst.Token != "" {
		if path, ok := githuburl.Path(dst.URL); ok {
			dst.URL = tokenScope + (&url.URL{Path: path}).EscapedPath()
		}
	}
	_, err = dst.run(ctx, bare, func(url string) []string {
		return []string{"push", "--quiet", "--no-follow-tags", "--no-signed", "--recurse-submodules=no", "--", url, sha + ":" + ref}
	})
	return err
}

func (r repo) removeFromIndex(ctx context.Context, path string) error {
	_, err := r.git(ctx, "rm", "--quiet", "-r", "--cached", "--force", "--ignore-unmatch", "--", path)
	return err
}

// moveBranch points the work branch at a commit.
func (r repo) moveBranch(ctx context.Context, sha string) error {
	_, err := r.git(ctx, "update-ref", r.ref, sha)
	return err
}

// tree returns the tree of a commit.
func (r repo) tree(ctx context.Context, commit string) (string, error) {
	return r.git(ctx, "rev-parse", "--verify", commit+"^{tree}")
}

// resolve returns the commit a ref points to, or ErrNotFound.
func (r repo) resolve(ctx context.Context, ref string) (string, error) {
	sha, err := r.git(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if ge, ok := errors.AsType[*gitError](err); ok && ge.detail == "" {
		return "", fmt.Errorf("%w: %s", ErrNotFound, ref)
	}
	return sha, err
}

// commit creates a commit and moves the work branch to it. It uses git's
// low-level commands because they run no hooks.
func (r repo) commit(ctx context.Context, tree, parent, message string) (sha string, err error) {
	ident, err := identity(ctx)
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", "--no-gpg-sign", "-m", message}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	c := r.command()
	c.env = ident
	sha, err = c.run(ctx, append(args, tree)...)
	if err != nil {
		return "", err
	}
	return sha, r.moveBranch(ctx, sha)
}

var identFormat = regexp.MustCompile(`^(.*) <(.*)> \d+ [+-]\d+$`)

// identity returns the author and committer to use: the user's own if git has
// one. It is looked up outside the repo, where agents can't have changed it.
func identity(ctx context.Context) ([]string, error) {
	name, email := "projectbuilder", "projectbuilder@localhost"
	out, err := command{}.run(ctx, "-c", "user.useConfigOnly=true", "var", "GIT_AUTHOR_IDENT")
	if m := identFormat.FindStringSubmatch(out); m != nil {
		name, email = m[1], m[2]
	} else if ctx.Err() != nil {
		return nil, err
	}
	return []string{
		"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email,
	}, nil
}

// CheckBranch inspects a completed checkout without running open, which
// would change HEAD and clean up Git state before we know whose edits are there.
func CheckBranch(ctx context.Context, dir, branch, sha string) error {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return errors.New("the project checkout is missing or has moved")
	}
	if _, _, err := inspect(filepath.Join(dir, ".git")); err != nil {
		return err
	}
	c := (repo{dir: dir}).command()
	c.env = []string{"GIT_OPTIONAL_LOCKS=0"}
	for _, ref := range []string{"HEAD", workRef} {
		got, err := c.run(ctx, "symbolic-ref", "--quiet", ref)
		if err != nil || got != "refs/heads/"+branch {
			return fmt.Errorf("restore the project checkout to branch %s before continuing", branch)
		}
	}
	head, err := c.run(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || head != sha {
		return fmt.Errorf("the project branch moved since completion. Save your work elsewhere and restore %s to %s before continuing", branch, sha)
	}
	return nil
}

// globalIgnoreFile returns the user's ignore rules for all repos, if there are any.
func globalIgnoreFile(ctx context.Context) string {
	// Outside of a repo, this reads only the user's and the system's settings.
	file, err := (command{}).run(ctx, "config", "--type=path", "--get", "core.excludesFile")
	if err != nil {
		config := os.Getenv("XDG_CONFIG_HOME")
		if config == "" {
			config = filepath.Join(os.Getenv("HOME"), ".config")
		}
		file = filepath.Join(config, "git", "ignore")
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() || !filepath.IsAbs(file) {
		return ""
	}
	return file
}

// CheckContinuation additionally checks for changes before modifying the checkout.
func CheckContinuation(ctx context.Context, dir, branch, sha, design string) error {
	if err := CheckBranch(ctx, dir, branch, sha); err != nil {
		return err
	}
	c := (repo{dir: dir}).command()
	c.env = []string{"GIT_OPTIONAL_LOCKS=0"}
	if hidden, err := c.hiddenPaths(ctx); err != nil {
		return err
	} else if hidden != "" {
		return errors.New("Git is hiding tracked files. Clear skip-worktree and assume-unchanged flags and check the project checkout before continuing")
	}
	status, err := c.run(ctx, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("the project checkout has local changes. Save them elsewhere or stash them, including untracked files, before continuing: %s", status)
	}
	// Reset removes local Git configuration and info/exclude. Only count the
	// checkout's own ignore rules and the user's global ones, which reset
	// follows too. The design is replaced in full, so even ignored files there
	// would be lost.
	//
	// Reset removes untracked ignore files outside ignored folders,
	// even when a rule hides the ignore file itself.
	kept := []string{"--exclude-per-directory=.gitignore", "--exclude=!.gitignore", "--directory", "--no-empty-directory"}
	if file := globalIgnoreFile(ctx); file != "" {
		kept = append(kept, "--exclude-from="+file)
	}
	// Git doesn't list what is behind an ignored file or a nested repo.
	for _, parent := range parents(design) {
		info, err := os.Lstat(filepath.Join(dir, parent))
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(dir, parent, ".git")); err == nil || !info.IsDir() {
			return fmt.Errorf("continuing would remove %q or files in it. Move it elsewhere first", parent)
		}
	}
	for _, args := range [][]string{kept, {"--", design}} {
		files, err := c.run(ctx, append([]string{"ls-files", "--others", "-z"}, args...)...)
		if err != nil {
			return err
		}
		if first, _, _ := strings.Cut(files, "\x00"); first != "" {
			return fmt.Errorf("continuing would remove %q. Save it elsewhere first", first)
		}
	}
	// Reset empties submodules, including ignored files inside them.
	links, err := (repo{dir: dir}).links(ctx)
	if err != nil {
		return err
	}
	for _, name := range links {
		entries, err := os.ReadDir(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return fmt.Errorf("continuing would empty submodule %q. Save its contents and deinitialize it first", name)
		}
	}
	return nil
}
