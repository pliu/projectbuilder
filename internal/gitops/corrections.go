package gitops

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pliu/projectbuilder/internal/safefile"
)

var ErrDesignEdit = errors.New("invalid design correction")

// checkEdits compares commits, even if the agent committed or changed branches.
// Only declared, existing regular documents can change. Never follow links.
func (r repo) checkEdits(ctx context.Context, base, next, docs string, files []string) error {
	raw, err := r.git(ctx, "diff", "--raw", "--ignore-submodules=none", "--no-renames", "--no-ext-diff", "--no-textconv", "-z", base, next, "--", docs)
	if err != nil {
		return err
	}
	expected := map[string]bool{}
	for _, f := range files {
		expected[docs+"/"+f] = true
	}
	for raw != "" {
		var meta, name string
		meta, raw, _ = strings.Cut(raw, "\x00")
		name, raw, _ = strings.Cut(raw, "\x00")
		if !expected[name] {
			return fmt.Errorf("%w: undeclared edit to %q. List each changed design document in design_corrections", ErrDesignEdit, name)
		}
		if !strings.HasPrefix(meta, ":100644 100644 ") || !strings.HasSuffix(meta, " M") {
			return fmt.Errorf("%w: only edit the text of %q", ErrDesignEdit, name)
		}
		delete(expected, name)
	}
	for name := range expected {
		return fmt.Errorf("%w: %q was declared but did not change", ErrDesignEdit, name)
	}
	return nil
}

// DesignChange reads the checkpoint, never an agent's description or working copy.
func DesignChange(ctx context.Context, dir, original, base, next, file string) (text, diff, cumulative string, err error) {
	r := repo{dir: dir}
	blob := next + ":" + file
	size, err := r.git(ctx, "cat-file", "-s", blob)
	if err != nil {
		return
	}
	n, e := strconv.Atoi(size)
	if e != nil || n > safefile.MaxSize {
		err = fmt.Errorf("%w: %s is too large", ErrDesignEdit, file)
		return
	}
	text, err = r.git(ctx, "cat-file", "blob", blob)
	if err != nil {
		return
	}
	// command.run removes one trailing newline.
	if len(text) < n {
		text += "\n"
	}
	if len(text) != n || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || strings.TrimSpace(text) == "" {
		err = fmt.Errorf("%w: %s must be nonempty UTF-8 text", ErrDesignEdit, file)
		return
	}
	patch := func(from string) (string, error) {
		return r.git(ctx, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--text", from, next, "--", file)
	}
	diff, err = patch(base)
	if err != nil {
		return
	}
	cumulative = diff
	if base != original {
		cumulative, err = patch(original)
	}
	return
}
