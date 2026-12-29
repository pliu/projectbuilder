package gitops

import (
	"fmt"
	"io/fs"
	"syscall"
)

// since returns when a file was created, which stays the same if it is renamed or edited.
func since(_ fs.FileInfo, stat *syscall.Stat_t) string {
	return fmt.Sprint(stat.Birthtimespec.Sec, " ", stat.Birthtimespec.Nsec)
}
