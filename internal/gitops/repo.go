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
	"github.com/pliu/projectbuilder/internal/safefile"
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

// replace builds a repo next to dir and swaps it in once it is complete, so a
// failure leaves what was there.
func replace(dir string, build func(tmp string) error) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer root.Close()
	return safefile.Replace(root, filepath.Base(dir), func(tmp string) error { return build(filepath.Join(root.Name(), tmp)) })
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
// dependencies. Ignored files that were moved since RememberIgnored return too.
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
		m, err := r.remembered()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := r.uncover(ctx, m); err != nil {
			return err
		}
		if _, err := r.git(ctx, "reset", "--quiet", "--hard", sha, "--"); err != nil {
			return err
		}
		if err := r.removeUntracked(ctx, m); err != nil {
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
	c, err := inspected(dir)
	if err != nil {
		return err
	}
	for _, ref := range []string{"HEAD", workRef} {
		if got, err := c.run(ctx, "symbolic-ref", "--quiet", ref); err != nil || got != "refs/heads/"+branch {
			return fmt.Errorf("restore the project checkout to branch %s before continuing", branch)
		}
	}
	if head, err := c.run(ctx, "rev-parse", "--verify", "HEAD"); err != nil || head != sha {
		return fmt.Errorf("the project branch moved since completion. Save your work elsewhere and restore %s to %s before continuing", branch, sha)
	}
	return nil
}

// CheckUnfinished checks whether an agent can continue in the checkout of its stopped turn.
// It may have switched to another branch, since the files on disk are its result. The work
// branch may have commits on top of sha, made by the agent or by the server when it saved
// the turn's work.
func CheckUnfinished(ctx context.Context, dir, branch, sha string) error {
	c, err := inspected(dir)
	if err != nil {
		return err
	}
	if got, err := c.run(ctx, "symbolic-ref", "--quiet", workRef); err != nil || got != "refs/heads/"+branch {
		return fmt.Errorf("the checkout does not belong to branch %s", branch)
	}
	head, err := c.run(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil { // the agent has renamed it
		head = "HEAD"
	}
	_, err = c.run(ctx, "merge-base", "--is-ancestor", sha, head)
	return err
}

// inspected returns the command for reading from a checkout that must not be changed.
func inspected(dir string) (command, error) {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return command{}, errors.New("the project checkout is missing or has moved")
	}
	if _, _, err := inspect(filepath.Join(dir, ".git")); err != nil {
		return command{}, err
	}
	c := (repo{dir: dir}).command()
	c.env = []string{"GIT_OPTIONAL_LOCKS=0"}
	return c, nil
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
