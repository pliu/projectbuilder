// Package safefile opens files that agents have written or could have replaced, and
// creates files next to them. It opens no links and nothing that is not a regular file.
//
// Its checks are separate from the operations they protect, so nothing may be
// changing the folder meanwhile: turns end before their files are used. Whatever
// happens, os.Root keeps operations inside the folder.
package safefile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"
)

// ErrInvalid means that a file's name or the file itself is not acceptable.
var ErrInvalid = errors.New("invalid file")

// partialPrefix starts the name of a folder in which Replace works.
const partialPrefix = ".projectbuilder-partial-"

var partialName = regexp.MustCompile(`^` + regexp.QuoteMeta(partialPrefix) + `[A-Z2-7]{26}$`)

// IsPartial recognizes the folders that Replace leaves in its root if it is killed.
func IsPartial(name string) bool { return partialName.MatchString(name) }

// Replace builds a folder and swaps it in once it is complete, so a failure leaves what
// was there. The function gets a path in root at which to make the new folder.
func Replace(root *os.Root, to string, build func(tmp string) error) error {
	dir := partialPrefix + rand.Text()
	if err := root.Mkdir(dir, 0o700); err != nil {
		return err
	}
	remove := true
	defer func() {
		if remove {
			RemoveAll(root, dir) // if this fails, it is in nobody's way
		}
	}()
	built, old := path.Join(dir, "new"), path.Join(dir, "old")
	if err := build(built); err != nil {
		return err
	}
	if err := root.Rename(to, old); errors.Is(err, fs.ErrNotExist) {
		return root.Rename(built, to)
	} else if err != nil {
		return err
	}
	if err := root.Rename(built, to); err != nil {
		if undo := root.Rename(old, to); undo != nil {
			remove = false
			return fmt.Errorf("%w; the previous folder is now at %s", err, path.Join(root.Name(), old))
		}
		return err
	}
	return nil
}

// Create writes a new file. It fails if there is anything with that name.
func Create(root *os.Root, name string, content []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}

// OpenDir opens a folder, which must not be a link.
func OpenDir(dir string) (*os.Root, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", dir)
	}
	return os.OpenRoot(dir)
}

// Open opens an existing regular file.
func Open(root *os.Root, name string, flag int) (*os.File, error) {
	if err := NoLinks(root, name); err != nil {
		return nil, err
	}
	// Without O_NONBLOCK, opening a named pipe would wait for its other end.
	file, err := root.OpenFile(name, flag|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ENOTDIR) {
		err = fmt.Errorf("%q: %w", name, fs.ErrNotExist)
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: %q is not a regular file", ErrInvalid, name)
	}
	if err == nil && info.Sys().(*syscall.Stat_t).Nlink > 1 {
		err = fmt.Errorf("%w: %q is a hard link", ErrInvalid, name)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// MaxSize is the largest file that Read accepts.
const MaxSize = 1 << 20

// Read returns the content of a file up to MaxSize.
func Read(root *os.Root, name string) ([]byte, error) {
	file, err := Open(root, name, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, MaxSize+1))
	if err == nil && len(b) > MaxSize {
		return nil, fmt.Errorf("%w: %q is larger than 1 MB", ErrInvalid, name)
	}
	return b, err
}

// CheckDocumentName checks that a name is a relative path to a Markdown file.
func CheckDocumentName(name string) error {
	for part := range strings.SplitSeq(name, "/") {
		if strings.EqualFold(part, ".git") {
			return fmt.Errorf("%w: Git reserves .git in %q", ErrInvalid, name)
		}
	}
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") || path.Ext(name) != ".md" || path.Base(name) == ".md" {
		return fmt.Errorf("%w: %q must be a relative path to a .md file", ErrInvalid, name)
	}
	return nil
}

// NoLinks checks that no part of a path is a symbolic link. Links that leave the
// folder are blocked anyway; others would lead to a different place than the
// path says. The end of the path need not exist.
func NoLinks(root *os.Root, name string) error {
	for i := range len(name) + 1 {
		if i < len(name) && name[i] != '/' {
			continue
		}
		info, err := root.Lstat(name[:i])
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a link", ErrInvalid, name[:i])
		}
	}
	return nil
}

// RemoveAll removes a folder with everything in it. Some tools protect their folders
// from changes, such as Go's module cache, so it makes those writable if needed.
func RemoveAll(root *os.Root, name string) error {
	if err := root.RemoveAll(name); err == nil {
		return nil
	}
	fs.WalkDir(root.FS(), name, func(name string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			root.Chmod(name, 0o700)
		}
		return nil
	})
	return root.RemoveAll(name)
}
