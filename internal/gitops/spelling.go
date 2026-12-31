package gitops

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
)

// sameFile reports whether two spellings of a path name the same file on this disk.
func sameFile(root *os.Root, a, b string) bool {
	x, errX := root.Lstat(a)
	y, errY := root.Lstat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// checkNames fails if two tracked names are the same file on this disk. Git sees no changes as
// long as both have the same content, but whoever edits one of them also changes the other.
func (r repo) checkNames(ctx context.Context) error {
	tracked, err := r.git(ctx, "ls-files", "-z")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	seen := map[string][]string{}
	for name := range strings.SplitSeq(tracked, "\x00") {
		key := strings.ToLower(name)
		for _, other := range seen[key] {
			if sameFile(root, other, name) {
				return fmt.Errorf("%s and %s are the same file on this disk", other, name)
			}
		}
		seen[key] = append(seen[key], name)
	}
	return nil
}

// respelled is a tracked file that a disk which ignores case shows under another spelling.
type respelled struct {
	entry         string // its mode and blob in the index
	tracked, disk string
	renamed       string // the tracked name, with those parts that were renamed as they are on the disk
}

// respelled finds what was renamed only in upper and lower case, which git itself ignores on
// such a disk. The design's folder docs and those above it keep their names.
func (r repo) respelled(ctx context.Context, docs string) ([]respelled, error) {
	c := r.command()
	c.settings = []setting{{"core.ignorecase", "false"}}
	others, err := c.run(ctx, "ls-files", "-z", "--others")
	if err != nil || others == "" {
		return nil, err
	}
	index, err := r.git(ctx, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, err
	}
	type file struct{ entry, name string }
	files, folders := map[string][]file{}, map[string]bool{}
	for line := range strings.SplitSeq(index, "\x00") {
		if entry, name, ok := strings.Cut(line, "\t"); ok {
			files[strings.ToLower(name)] = append(files[strings.ToLower(name)], file{entry, name})
			for _, p := range parents(name) {
				folders[p] = true
			}
		}
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out []respelled
	for disk := range strings.SplitSeq(others, "\x00") {
		found := files[strings.ToLower(disk)]
		if len(found) != 1 || !sameFile(root, disk, found[0].name) {
			continue
		}
		tracked, shown := strings.Split(found[0].name, "/"), strings.Split(disk, "/")
		name := ""
		for i, part := range tracked {
			old, now := path.Join(name, part), path.Join(name, shown[i])
			// A folder that is tracked under both spellings can only show one of them.
			both := i < len(tracked)-1 && folders[now]
			if name = now; both || old == docs || strings.HasPrefix(docs, old+"/") || strings.HasPrefix(old, docs+"/") {
				name = old
			}
		}
		if name != found[0].name {
			out = append(out, respelled{found[0].entry, found[0].name, disk, name})
		}
	}
	return out, nil
}

// takeSpelling renames tracked files in the index to how the disk spells them.
func (r repo) takeSpelling(ctx context.Context, docs string) error {
	files, err := r.respelled(ctx, docs)
	if err != nil || len(files) == 0 {
		return err
	}
	var info strings.Builder
	for _, f := range files {
		blob := strings.Fields(f.entry)[1]
		info.WriteString("0 " + strings.Repeat("0", len(blob)) + "\t" + f.tracked + "\x00" + f.entry + "\t" + f.renamed + "\x00")
	}
	c := r.command()
	c.stdin = info.String()
	_, err = c.run(ctx, "update-index", "-z", "--index-info")
	return err
}

// restoreSpelling renames files on the disk to how they are tracked. Git considers them
// unchanged and leaves them alone.
func (r repo) restoreSpelling(ctx context.Context, docs string) error {
	files, err := r.respelled(ctx, docs)
	if err != nil || len(files) == 0 {
		return err
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range files {
		tracked, shown, renamed := strings.Split(f.tracked, "/"), strings.Split(f.disk, "/"), strings.Split(f.renamed, "/")
		for i, part := range tracked {
			if renamed[i] == part {
				continue
			}
			folder := path.Join(tracked[:i]...)
			if err := root.Rename(path.Join(folder, shown[i]), path.Join(folder, part)); err != nil {
				return err
			}
		}
	}
	return nil
}
