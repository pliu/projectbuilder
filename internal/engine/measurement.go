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
	"github.com/pliu/projectbuilder/internal/workspace"
)

const (
	checkLogLimit = 8192
	exitTimedOut  = 124 // what the timeout command returns
)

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
	check := p.Work.Current().Settings.Check
	m := &project.Measurement{}
	if strings.TrimSpace(check) == "" {
		m.Log = "No owner check configured"
		return m, nil
	}
	dir, cleanup, err := a.Workspace.TurnDir(p, "")
	if err != nil {
		return nil, err
	}
	defer cleanup(false)
	if err = gitops.DisposableCheckout(ctx, a.Workspace.SavedDir(p), dir, p.DocsDir(), sha); err != nil {
		return nil, err
	}
	limited, cancel := context.WithTimeout(ctx, a.CheckTimeout)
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
	start := time.Now()
	err = subprocess.Run(limited, cmd, syscall.SIGKILL)
	m.Milliseconds = time.Since(start).Milliseconds()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("check interrupted: %w", ctx.Err())
	}
	m.Log = strings.ToValidUTF8(log.data.String(), "�")
	note := func(text string) {
		text = "\n" + text
		m.Log = strings.ToValidUTF8(m.Log[:min(len(m.Log), max(0, checkLogLimit-len(text)))], "") + text
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case limited.Err() != nil: // its own limit, so repeating it would take as long
		m.Exit = exitTimedOut
		note(fmt.Sprintf("Stopped after the limit of %s", a.CheckTimeout))
	case errors.As(err, &exit):
		m.Exit = exit.ExitCode()
	default:
		return nil, err
	}
	m.Screenshot, err = a.Workspace.ImportScreenshot(p, dir, screenshot)
	if err != nil {
		if m.Exit == 0 {
			if !errors.Is(err, workspace.ErrInvalidFile) {
				return nil, err
			}
			m.Exit = 1
		}
		m.Screenshot = ""
		note("Screenshot unavailable: " + err.Error())
	}
	return m, nil
}
