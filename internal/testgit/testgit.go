// Package testgit sets up Git for integration tests.
package testgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// UseDirectGit avoids paying for the macOS developer tools launcher on every
// Git command. Keep developer-selected Git installations and wrappers intact.
func UseDirectGit() {
	if runtime.GOOS != "darwin" || os.Getenv("GIT_EXEC_PATH") != "" {
		return
	}
	if git, err := exec.LookPath("git"); err != nil || git != "/usr/bin/git" {
		return
	}
	out, err := exec.Command("/usr/bin/git", "--exec-path").Output()
	dir := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsAbs(dir) {
		return
	}
	if _, err := exec.LookPath(filepath.Join(dir, "git")); err == nil {
		os.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	}
}
