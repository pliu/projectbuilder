package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/subprocess"
)

const checkLogLimit = 8192

var errCheckExpired = errors.New("improvement deadline reached before verification")

type checkLog struct{ data bytes.Buffer }

func (l *checkLog) Write(p []byte) (int, error) {
	n := len(p)
	if left := checkLogLimit - l.data.Len(); left > 0 {
		l.data.Write(p[:min(n, left)])
	}
	return n, nil
}

// Only the owner's command is executed. Each side starts from a new clone.
func (a *action) measure(ctx context.Context, sha string) (*project.Measurement, error) {
	p := a.snapshot.Project
	check := p.Improvement.Current().Settings.Check
	m := &project.Measurement{}
	if strings.TrimSpace(check) == "" {
		m.Log = "No owner check configured"
		return m, nil
	}
	dir, cleanup, err := a.Workspace.TurnDir(p, "")
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if err = gitops.PlannerCheckout(ctx, a.repo(), dir, sha, p.DocsDir()); err != nil {
		return nil, err
	}
	limited, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(limited, "/bin/sh", "-c", check)
	cmd.Dir = dir
	screenshot := ".pb-" + project.NewID() + ".png"
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(k string) bool {
		return strings.HasPrefix(k, "GITHUB_TOKEN=") || strings.HasPrefix(k, "PB_SCREENSHOT=")
	}), "PB_SCREENSHOT="+dir+"/"+screenshot)
	cmd.WaitDelay = time.Second
	var log checkLog
	cmd.Stdout, cmd.Stderr = &log, &log
	// Diff generation and checkout may have used the remaining time.
	// A concurrent extension causes save to retry from fresh state.
	start := time.Now()
	if p.Improvement.Expired(start) {
		return nil, errCheckExpired
	}
	err = subprocess.Run(limited, cmd, syscall.SIGKILL)
	m.Milliseconds = time.Since(start).Milliseconds()
	if limited.Err() != nil {
		return nil, fmt.Errorf("check interrupted: %w", limited.Err())
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, err
		}
		m.Exit = exit.ExitCode()
	}
	m.Log = strings.ToValidUTF8(log.data.String(), "�")
	m.Screenshot, err = a.Workspace.ImportScreenshot(p, dir, screenshot)
	if err != nil && m.Exit != 0 {
		// Preserve the veto even if a secondary artifact could not be saved.
		m.Screenshot = ""
		warning := "\nScreenshot unavailable: " + err.Error()
		m.Log = strings.ToValidUTF8(m.Log[:min(len(m.Log), max(0, checkLogLimit-len(warning)))], "") + warning
		return m, nil
	}
	return m, err
}
