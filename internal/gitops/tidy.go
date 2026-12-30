package gitops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// unfinished is where git keeps the state of a merge, rebase and the like, and
// info can hide files from git.
var unfinished = []string{
	"MERGE_HEAD", "MERGE_MSG", "MERGE_MODE", "AUTO_MERGE", "SQUASH_MSG", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD",
	"rebase-merge", "rebase-apply", "sequencer", "info",
}

// open prepares a repo for use after an agent has worked in it. It points HEAD
// at the work branch and removes whatever could make git refuse to work, miss
// changes or run a program. It touches no project files.
func open(ctx context.Context, dir string) (r repo, err error) {
	if r.dir, err = filepath.Abs(dir); err != nil {
		return r, err
	}
	if info, err := os.Lstat(r.dir); err != nil {
		return r, err
	} else if !info.IsDir() {
		return r, fmt.Errorf("%s is not a folder", r.dir)
	}
	gitDir := filepath.Join(r.dir, ".git")
	remove, configs, err := inspect(gitDir)
	if err != nil {
		return r, fmt.Errorf("inspect the repository: %w", err)
	}
	for _, name := range unfinished {
		remove = append(remove, filepath.Join(gitDir, name))
	}
	for _, path := range remove {
		if err := os.RemoveAll(path); err != nil {
			return r, fmt.Errorf("clean up the repository: %w", err)
		}
	}
	for _, path := range configs {
		if err := cleanConfig(ctx, path); err != nil {
			return r, fmt.Errorf("clean up the repository: %w", err)
		}
	}
	// This changes nothing in an existing repo, except that git detects again
	// whether the disk supports executable bits.
	if _, err := r.git(ctx, "init", "--quiet", "--template="); err != nil {
		return r, err
	}
	if err := r.applyExact(); err != nil {
		return r, err
	}
	if r.ref, err = r.git(ctx, "symbolic-ref", workRef); err != nil {
		return r, err
	}
	// The agent may have renamed or deleted the branch. Which commit replaces it
	// matters little, because the working copy decides what is checkpointed.
	if _, err := r.resolve(ctx, r.ref); errors.Is(err, ErrNotFound) {
		head, err := r.resolve(ctx, "HEAD")
		if err != nil {
			return r, err
		}
		if err := r.moveBranch(ctx, head); err != nil {
			return r, err
		}
	} else if err != nil {
		return r, err
	}
	if _, err := r.git(ctx, "symbolic-ref", "HEAD", r.ref); err != nil {
		return r, err
	}
	return r, r.unhide(ctx)
}

// ClearLocks removes the locks of git commands that were stopped in a checkout, which
// would block the next ones. Nothing may be running there.
func ClearLocks(dir string) error {
	remove, _, err := inspect(filepath.Join(dir, ".git"))
	for _, path := range remove {
		if strings.HasSuffix(path, ".lock") {
			err = errors.Join(err, os.Remove(path))
		}
	}
	return err
}

// inspect finds the config files in a repo's data, and what to remove: leftover locks,
// pipes and the like, which would block whatever reads them, and hooks. These never run
// and are often links, which a project's own setup script can have made. It
// fails if an agent has made any of the data live somewhere else, because git
// would then change another repo.
func inspect(gitDir string) (remove, configs []string, err error) {
	err = filepath.WalkDir(gitDir, func(path string, d fs.DirEntry, err error) error {
		// Submodules have these too. A branch can have the same name, but git only
		// takes a folder for a repo if it has all of these.
		isPartOfRepo := func() bool {
			return !slices.ContainsFunc([]string{"HEAD", "objects", "refs"}, func(name string) bool {
				_, err := os.Lstat(filepath.Join(filepath.Dir(path), name))
				return err != nil
			})
		}
		switch {
		case err != nil:
			return err
		case d.Name() == "hooks" && isPartOfRepo():
			remove = append(remove, path)
			if d.IsDir() {
				return fs.SkipDir
			}
		case path == gitDir && !d.IsDir(), d.Type()&fs.ModeSymlink != 0, path == filepath.Join(gitDir, "commondir"):
			return fmt.Errorf("%s points outside the repository", path)
		case !d.IsDir() && (strings.HasSuffix(path, ".lock") || !d.Type().IsRegular()):
			remove = append(remove, path)
		case !d.IsDir() && d.Name() == "config" && isPartOfRepo():
			configs = append(configs, path)
		}
		return nil
	})
	return remove, configs, err
}

// safeConfig matches the settings that git itself writes when it creates a repo
// or submodule. Many others make git run a program.
var safeConfig = regexp.MustCompile(`(?s)^(core\.(repositoryformatversion|bare|logallrefupdates|ignorecase|precomposeunicode|symlinks|worktree)` +
	`|extensions\.(objectformat|refstorage)|(remote|branch|submodule)\..*\.(url|fetch|remote|merge|active))$`)

// cleanConfig removes all other settings from a repo's config file.
func cleanConfig(ctx context.Context, path string) error {
	// Outside any repo, so the file is only edited and not obeyed.
	config := func(args ...string) (string, error) {
		return command{}.run(ctx, append([]string{"config", "--file", path}, args...)...)
	}
	out, err := config("--null", "--name-only", "--list")
	if err != nil {
		return err
	}
	removed := map[string]bool{}
	for key := range strings.SplitSeq(out, "\x00") {
		if key == "" || removed[key] || safeConfig.MatchString(key) {
			continue
		}
		if _, err := config("--unset-all", key); err != nil {
			return err
		}
		removed[key] = true
	}
	return nil
}

// unlocking repeats a change to a path in the working copy if it failed, after making
// the folders there writable. Some tools protect theirs, such as Go's module cache.
func (r repo) unlocking(path string, change func() error) error {
	err := change()
	if err == nil {
		return nil
	}
	root, openErr := os.OpenRoot(r.dir)
	if openErr != nil {
		return err
	}
	defer root.Close()
	unlocked := false
	unlock := func(name string) {
		info, err := root.Lstat(name)
		if err == nil && info.IsDir() && info.Mode().Perm()&0o700 != 0o700 {
			unlocked = root.Chmod(name, info.Mode().Perm()|0o700) == nil || unlocked
		}
	}
	for _, parent := range parents(path) {
		unlock(parent)
	}
	fs.WalkDir(root.FS(), path, func(name string, d fs.DirEntry, walkErr error) error {
		if name == ".git" {
			return fs.SkipDir
		}
		if walkErr == nil && d.IsDir() {
			unlock(name)
		}
		return nil
	})
	if !unlocked {
		return err
	}
	return change()
}

// parents returns the folders above a path, starting at the top.
func parents(path string) []string {
	var out []string
	for i, c := range path {
		if c == '/' {
			out = append(out, path[:i])
		}
	}
	return out
}

// removeFiles removes a path from the working copy, and an untracked link or file that
// takes the place of a folder above it.
func (r repo) removeFiles(ctx context.Context, path string) error {
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, parent := range parents(path) {
		info, err := root.Lstat(parent)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.IsDir() {
			continue
		}
		tracked, err := r.git(ctx, "ls-files", "--", parent)
		if err != nil || tracked != "" {
			return err
		}
		return root.Remove(parent)
	}
	return root.RemoveAll(path)
}

// removeUntracked removes everything that is neither tracked nor ignored.
func (r repo) removeUntracked(ctx context.Context) error {
	if err := r.removeUntrackedRules(ctx); err != nil {
		return err
	}
	_, err := r.git(ctx, "clean", "--quiet", "-d", "--force", "--force")
	return err
}

// removeUntrackedRules removes the .gitignore files that are not in the commit, so that
// only the commit decides what is ignored. Those inside an ignored folder, such as
// node_modules, belong to its content and stay. It also turns untracked nested repos into
// ordinary folders, since git doesn't look into them and they can hold ignored files.
func (r repo) removeUntrackedRules(ctx context.Context) error {
	out, err := r.git(ctx, "ls-files", "-z", "--others")
	if err != nil {
		return err
	}
	// What to remove unless a folder is ignored, by how deep the folder is. Rules
	// further up must be gone before those below are judged.
	var levels []map[string]string
	for name := range strings.SplitSeq(out, "\x00") {
		folder, nested := strings.CutSuffix(name, "/")
		if !nested {
			// Git opens it by this name, which finds any spelling if the disk ignores case.
			if !strings.EqualFold(filepath.Base(name), ".gitignore") {
				continue
			}
			folder = filepath.Dir(name)
		}
		depth := 0
		if folder != "." {
			depth = 1 + strings.Count(folder, "/")
		}
		for len(levels) <= depth {
			levels = append(levels, map[string]string{})
		}
		levels[depth][folder] = strings.TrimSuffix(name, "/")
	}
	if len(levels) == 0 {
		return nil
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	revealed := false
	for _, level := range levels {
		ignored, err := r.ignored(ctx, slices.Collect(maps.Keys(level)))
		if err != nil {
			return err
		}
		for folder, name := range level {
			if ignored[folder] {
				continue
			}
			if name == folder {
				name = filepath.Join(folder, ".git")
				revealed = true
			}
			if err := root.RemoveAll(name); err != nil {
				return err
			}
		}
	}
	if revealed {
		return r.removeUntrackedRules(ctx) // what was in the nested repos
	}
	return nil
}

// ignored returns which of the folders git ignores.
func (r repo) ignored(ctx context.Context, folders []string) (map[string]bool, error) {
	ignored := map[string]bool{}
	folders = slices.DeleteFunc(folders, func(f string) bool { return f == "." })
	if len(folders) == 0 {
		return ignored, nil
	}
	c := r.command()
	// This command refuses to take names literally. The prefix has the same effect.
	c.env = []string{"GIT_LITERAL_PATHSPECS=0"}
	for _, f := range folders {
		c.stdin += "./" + f + "\x00"
	}
	out, err := c.run(ctx, "check-ignore", "--no-index", "-z", "--stdin")
	if ge, ok := errors.AsType[*gitError](err); ok && ge.detail == "" {
		return ignored, nil // none
	}
	for name := range strings.SplitSeq(out, "\x00") {
		ignored[strings.TrimPrefix(name, "./")] = true
	}
	return ignored, err
}

// exactFile is in the repo's data and names the path that git must not convert.
const exactFile = "projectbuilder-exact"

// plainPath has no characters with a meaning in an attributes file.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)

// configureExact installs the design rules before checkout or fast-forward.
// It leaves the index and working tree alone.
func (r repo) configureExact(path string) error {
	if !plainPath.MatchString(path) || !fs.ValidPath(path) {
		return fmt.Errorf("unsupported path %q", path)
	}
	file := filepath.Join(r.dir, ".git", exactFile)
	if err := os.WriteFile(file, []byte(path), 0644); err != nil {
		return err
	}
	return r.applyExact()
}

// applyExact writes the attributes for configureExact where they override all others.
func (r repo) applyExact() error {
	gitDir := filepath.Join(r.dir, ".git")
	path, err := os.ReadFile(filepath.Join(gitDir, exactFile))
	if err != nil || !plainPath.Match(path) {
		return nil // not set, or an agent has damaged it
	}
	if err := os.MkdirAll(filepath.Join(gitDir, "info"), 0o755); err != nil {
		return err
	}
	const exact = "-text -ident -filter !working-tree-encoding"
	file := filepath.Join(gitDir, "info", "attributes")
	rules := fmt.Sprintf("/%s %s\n/%[1]s/** %[2]s\n", path, exact)
	// Promotion can run in a checkout with additional local attributes.
	existing, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.HasSuffix(string(existing), rules) {
		return nil
	}
	if len(existing) > 0 {
		rules = string(existing) + "\n" + rules
	}
	return os.WriteFile(file, []byte(rules), 0644)
}

// unhide clears the marks that tell git to ignore changes to a tracked file.
func (r repo) unhide(ctx context.Context) error {
	c := r.command()
	hidden, err := c.hiddenPaths(ctx)
	if err != nil || hidden == "" {
		return err
	}
	c.stdin = hidden
	for _, flag := range []string{"--no-assume-unchanged", "--no-skip-worktree"} {
		if _, err := c.run(ctx, "update-index", flag, "-z", "--stdin"); err != nil {
			return err
		}
	}
	return nil
}

func (c command) hiddenPaths(ctx context.Context) (string, error) {
	out, err := c.run(ctx, "ls-files", "-z", "-v")
	if err != nil {
		return "", err
	}
	var hidden strings.Builder
	for entry := range strings.SplitSeq(out, "\x00") {
		// S is skip-worktree; lower case is assume-unchanged.
		if tag, name, ok := strings.Cut(entry, " "); ok && (tag == "S" || tag != strings.ToUpper(tag)) {
			hidden.WriteString(name + "\x00")
		}
	}
	return hidden.String(), nil
}

// links returns the paths of the index entries that stand for other repos:
// submodules, and nested repos that were added by mistake.
func (r repo) links(ctx context.Context) ([]string, error) {
	out, err := r.git(ctx, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	var links []string
	for entry := range strings.SplitSeq(out, "\x00") {
		if info, name, _ := strings.Cut(entry, "\t"); strings.HasPrefix(info, "160000 ") {
			links = append(links, name)
		}
	}
	return links, nil
}

// emptySubmodules returns submodules to how a clone leaves them. Their contents
// are not part of a commit, so nothing else undoes changes to them. This also
// removes their ignored files: telling those apart would mean running git in
// repos whose location and config the agent controls. Checking submodules out
// again needs no download.
func (r repo) emptySubmodules(ctx context.Context) error {
	links, err := r.links(ctx)
	if err != nil || len(links) == 0 {
		return err
	}
	submodules, err := r.submodules(ctx)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, dir := range links {
		// A submodule made from a local repo has its only copy of the commits
		// in its own folder. Move them to where git normally keeps them.
		if info, err := root.Lstat(filepath.Join(dir, ".git")); err == nil && info.IsDir() && submodules[dir] {
			if _, _, err := inspect(filepath.Join(r.dir, dir, ".git")); err != nil {
				return err
			}
			if _, err := r.git(ctx, "submodule", "--quiet", "absorbgitdirs", "--", dir); err != nil {
				return err
			}
		}
		if err := root.RemoveAll(dir); err != nil {
			return err
		}
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// absorbNestedRepos turns git repos inside the working copy into ordinary
// folders. Project generators create them, and git would not commit what is in
// them. Submodules that the project declares are left alone.
func (r repo) absorbNestedRepos(ctx context.Context) error {
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for {
		nested, err := r.nestedRepos(ctx, root)
		if err != nil || len(nested) == 0 {
			return err
		}
		// Absorbing one can reveal others inside it.
		for _, dir := range nested {
			if err := root.RemoveAll(filepath.Join(dir, ".git")); err != nil {
				return fmt.Errorf("absorb the git repository in %s: %w", dir, err)
			}
			// --force is about the index only; with --cached the files stay.
			if _, err := r.git(ctx, "rm", "--quiet", "--cached", "--force", "--ignore-unmatch", "--", dir); err != nil {
				return err
			}
		}
	}
}

func (r repo) nestedRepos(ctx context.Context, root *os.Root) ([]string, error) {
	var nested []string
	// Files are listed one by one, so a name with a final slash is a repo.
	out, err := r.git(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	for name := range strings.SplitSeq(out, "\x00") {
		if dir, ok := strings.CutSuffix(name, "/"); ok {
			nested = append(nested, dir)
		}
	}
	links, err := r.links(ctx)
	if err != nil || len(links) == 0 {
		return nested, err
	}
	submodules, err := r.submodules(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		// Without a repo on disk there is nothing to absorb, as with an old
		// entry in the user's project that was never set up.
		if _, err := root.Lstat(filepath.Join(l, ".git")); err == nil && !submodules[l] {
			nested = append(nested, l)
		}
	}
	return nested, nil
}

// submodules returns the paths declared in .gitmodules.
func (r repo) submodules(ctx context.Context) (map[string]bool, error) {
	paths := map[string]bool{}
	if _, err := os.Lstat(filepath.Join(r.dir, ".gitmodules")); errors.Is(err, fs.ErrNotExist) {
		return paths, nil
	}
	out, err := r.git(ctx, "config", "--file", ".gitmodules", "-z", "--get-regexp", `^submodule\..*\.path$`)
	if ge, ok := errors.AsType[*gitError](err); ok && ge.detail == "" {
		return paths, nil // no such setting
	}
	if err != nil {
		return nil, err
	}
	for entry := range strings.SplitSeq(out, "\x00") {
		if _, path, ok := strings.Cut(entry, "\n"); ok {
			paths[path] = true
		}
	}
	return paths, nil
}
