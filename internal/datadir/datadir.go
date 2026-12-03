// Package datadir prepares the data directory and makes sure that only one
// server uses it at a time.
package datadir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrInUse means another server holds the lock.
var ErrInUse = errors.New("data directory is in use by another projectbuilder server")

// Lock is held for as long as a server uses its data directory.
type Lock struct{ f *os.File }

// Open creates dir if needed and locks it. The operating system drops the
// lock when the process ends, however it ends, so a leftover lock file never
// blocks a later start.
func Open(dir string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", ErrInUse, dir)
		}
		return nil, fmt.Errorf("lock data directory: %w", err)
	}
	return &Lock{f: f}, nil
}

// Close releases the lock. The file stays, because removing it could let two
// servers lock different files with the same name.
func (l *Lock) Close() error { return l.f.Close() }
