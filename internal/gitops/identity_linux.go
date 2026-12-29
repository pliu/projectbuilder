package gitops

import (
	"fmt"
	"io/fs"
	"syscall"
)

// since distinguishes a file from a later one. The creation time is not available here, so
// a file that was renamed and also edited is not recognized.
func since(info fs.FileInfo, _ *syscall.Stat_t) string {
	return fmt.Sprint(info.Size(), " ", info.ModTime().UnixNano())
}
