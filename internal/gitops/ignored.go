package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// ignoredFile lists what was ignored when a turn began, inside .git so that it
// lasts as long as the checkout does.
const ignoredFile = "projectbuilder-ignored"

// IgnoredError says that a commit would include files that were ignored before,
// such as the owner's local settings.
type IgnoredError struct{ Files []string }

func (e *IgnoredError) Error() string {
	return "files that were ignored before would be committed: " + strings.Join(e.Files, ", ")
}

// remembered is what was ignored when a turn began. A nested repo counts as one file,
// and its name ends with a slash.
type remembered struct {
	ids   map[string]string // by name
	names map[string]string // by id
}

// identity recognizes a file after it or a folder above it was renamed.
func (r repo) identity(name string) string {
	info, err := os.Lstat(filepath.Join(r.dir, name))
	if err != nil {
		return ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	id := fmt.Sprint(stat.Dev, " ", stat.Ino)
	if !info.IsDir() {
		id += " " + since(info, stat) // some disks soon give a new file the number of a deleted one
	}
	return id
}

// RememberIgnored notes which files the repo ignores now, for CheckIgnored and ResetTo.
func RememberIgnored(ctx context.Context, dir string) error {
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	out, err := r.git(ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return err
	}
	var files strings.Builder
	for name := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		if name != "" {
			files.WriteString(name + "\x00" + r.identity(name) + "\x00")
		}
	}
	name := filepath.Join(r.dir, ".git", ignoredFile)
	if err := os.RemoveAll(name); err != nil {
		return err
	}
	return os.WriteFile(name, []byte(files.String()), 0o600)
}

func (r repo) remembered() (remembered, error) {
	m := remembered{ids: map[string]string{}, names: map[string]string{}}
	data, err := os.ReadFile(filepath.Join(r.dir, ".git", ignoredFile))
	if err != nil {
		return m, err
	}
	fields := strings.Split(string(data), "\x00")
	for pair := range slices.Chunk(fields[:len(fields)-1], 2) {
		if len(pair) == 2 {
			m.ids[pair[0]] = pair[1]
			if pair[1] != "" {
				m.names[pair[1]] = pair[0]
			}
		}
	}
	return m, nil
}

// movedFrom returns the earlier name of a remembered file that has another one now.
func (r repo) movedFrom(m remembered, name string) string {
	if len(m.names) == 0 {
		return ""
	}
	id := r.identity(name)
	// The old name still has it if this is a second link to the same file.
	if old := m.names[id]; id != "" && old != name && r.identity(old) != id {
		return old
	}
	return ""
}

// CheckIgnored returns an IgnoredError if a checkpoint would include files that
// were ignored at the time of RememberIgnored, even under another name.
func CheckIgnored(ctx context.Context, dir string) error {
	r, err := open(ctx, dir)
	if err != nil {
		return err
	}
	m, err := r.remembered()
	if err != nil {
		return err
	}
	// The owner may have a repo among the ignored files. Look before changing any.
	if err := r.checkIgnored(ctx, m); err != nil {
		return err
	}
	// Git doesn't list what is in a nested repo, but a checkpoint would include it.
	if err := r.absorbNestedRepos(ctx); err != nil {
		return err
	}
	return r.checkIgnored(ctx, m)
}

func (r repo) checkIgnored(ctx context.Context, m remembered) error {
	files, err := r.git(ctx, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	was := func(name string) bool { _, ok := m.ids[name]; return ok }
	var found []string
	for name := range strings.SplitSeq(files, "\x00") {
		if name == "" {
			continue
		}
		// A nested repo has no final slash once it is staged.
		if was(name) || was(name+"/") || slices.ContainsFunc(parents(name), func(dir string) bool { return was(dir + "/") }) {
			found = append(found, name)
		} else if old := r.movedFrom(m, name); old != "" {
			found = append(found, fmt.Sprintf("%s (moved from %s)", name, old))
		}
	}
	if len(found) == 0 {
		return nil
	}
	return &IgnoredError{Files: slices.Compact(found)}
}

// moveBack undoes the renaming of a remembered file that a reset would delete.
func (r repo) moveBack(root *os.Root, m remembered, name string) (moved bool, err error) {
	old := r.movedFrom(m, name)
	if old == "" {
		return false, nil
	}
	name, old = strings.TrimSuffix(name, "/"), strings.TrimSuffix(old, "/")
	if err := root.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		return false, err
	}
	if err := root.Rename(name, old); err != nil {
		return false, fmt.Errorf("move the ignored %s back to %s: %w", name, old, err)
	}
	return true, nil
}

// uncover moves remembered files back that have taken the place of tracked ones, which a
// hard reset would overwrite.
func (r repo) uncover(ctx context.Context, m remembered) error {
	moved := false
	for name, id := range m.ids {
		moved = moved || id != "" && r.identity(name) != id
	}
	if !moved {
		return nil
	}
	out, err := r.git(ctx, "ls-files", "-z", "--cached")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name := range strings.SplitSeq(out, "\x00") {
		if name == "" {
			continue
		}
		if _, err := r.moveBack(root, m, name); err != nil {
			return err
		}
	}
	return nil
}

// removeUntracked removes everything that is neither tracked nor ignored.
func (r repo) removeUntracked(ctx context.Context, m remembered) error {
	if err := r.removeUntrackedRules(ctx, m); err != nil {
		return err
	}
	out, err := r.git(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name := range strings.SplitSeq(out, "\x00") {
		if name == "" {
			continue
		}
		if _, err := r.moveBack(root, m, name); err != nil {
			return err
		}
	}
	_, err = r.git(ctx, "clean", "--quiet", "-d", "--force", "--force")
	return err
}
