package gitops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
	gitDir := filepath.Join(r.dir, ".git")
	remove, configs, err := inspect(gitDir)
	if err != nil {
		return r, fmt.Errorf("inspect the repository: %w", err)
	}
	for _, name := range unfinished {
		if err := os.RemoveAll(filepath.Join(gitDir, name)); err != nil {
			return r, fmt.Errorf("clean up the repository: %w", err)
		}
	}
	for _, path := range remove {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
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

// inspect finds the config files in a repo's data, and the files to remove: leftover
// locks, and pipes and the like, which would block whatever reads them. It
// fails if an agent has made any of the data live somewhere else, because git
// would then change another repo.
func inspect(gitDir string) (remove, configs []string, err error) {
	err = filepath.WalkDir(gitDir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case path == gitDir && !d.IsDir(), d.Type()&fs.ModeSymlink != 0, path == filepath.Join(gitDir, "commondir"):
			return fmt.Errorf("%s points outside the repository", path)
		case !d.IsDir() && (strings.HasSuffix(path, ".lock") || !d.Type().IsRegular()):
			remove = append(remove, path)
		case !d.IsDir() && d.Name() == "config":
			// Submodules have one too. A branch can have this name as well.
			if _, err := os.Lstat(filepath.Join(filepath.Dir(path), "HEAD")); err == nil {
				configs = append(configs, path)
			}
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

// exactFile is in the repo's data and names the path that git must not convert.
const exactFile = "projectbuilder-exact"

// plainPath has no characters with a meaning in an attributes file.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)

// applyExact writes the attributes for KeepExact where they override all others.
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
	return os.WriteFile(filepath.Join(gitDir, "info", "attributes"), fmt.Appendf(nil, "/%s %s\n/%[1]s/** %[2]s\n", path, exact), 0o644)
}

// unhide clears the marks that tell git to ignore changes to a tracked file.
func (r repo) unhide(ctx context.Context) error {
	out, err := r.git(ctx, "ls-files", "-z", "-v")
	if err != nil {
		return err
	}
	var hidden strings.Builder
	for entry := range strings.SplitSeq(out, "\x00") {
		// S is skip-worktree; lower case is assume-unchanged.
		if tag, name, ok := strings.Cut(entry, " "); ok && (tag == "S" || tag != strings.ToUpper(tag)) {
			hidden.WriteString(name + "\x00")
		}
	}
	if hidden.Len() == 0 {
		return nil
	}
	c := r.command()
	c.stdin = hidden.String()
	for _, flag := range []string{"--no-assume-unchanged", "--no-skip-worktree"} {
		if _, err := c.run(ctx, "update-index", flag, "-z", "--stdin"); err != nil {
			return err
		}
	}
	return nil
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
			// Hooks are often linked to a shared folder, and are never used.
			if err := root.RemoveAll(filepath.Join(dir, ".git", "hooks")); err != nil {
				return err
			}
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
