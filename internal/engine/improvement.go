package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/markdown"
	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/safefile"
	"github.com/pliu/projectbuilder/internal/workspace"
)

func (a *action) improvement(ctx context.Context) (project.Result, error) {
	p := a.snapshot.Project
	c := p.Improvement.Current()
	accepted := p
	accepted.Improvement = nil
	main := a.Workspace.RepoDir(accepted)
	clean := func() error {
		if err := gitops.CheckContinuation(ctx, main, p.WorkBranch, c.Base, p.DocsDir()); err != nil {
			return fmt.Errorf("%w: %v", errCheckout, err)
		}
		return nil
	}
	r := project.ImprovementResult{Action: a.Kind}
	switch a.Kind {
	case project.InspectProduct, project.RankProposals, project.EvaluateCandidate:
		return a.turn(ctx)
	case project.CheckScope:
		rev := *a.snapshot.Revision
		build := a.snapshot.BuildNumber()
		for _, d := range rev.Documents {
			data, err := a.Workspace.ReadDesign(p, build, rev, d.Path)
			if err != nil {
				return nil, err
			}
			rev.Hashes = append(rev.Hashes, workspace.DocumentHash(d.Path, data))
		}
		result, err := a.turn(ctx)
		checked, ok := result.(project.ImprovementResult)
		if !ok || err != nil || checked.Verdict != "pass" {
			return result, err
		}
		if err := gitops.CheckContinuation(ctx, a.repo(), p.WorkBranch, c.Base, p.DocsDir()); err != nil {
			return nil, fmt.Errorf("%w: %v", errCheckout, err)
		}
		checked.Hashes = rev.Hashes
		return checked, a.Workspace.SaveApproval(p, build, rev)
	case project.PrepareCandidate:
		if err := clean(); err != nil {
			return nil, err
		}
		m, err := a.measure(ctx, c.Base)
		if err != nil {
			return nil, err
		}
		// At this step the candidate build has not yet been allocated.
		dir := workspace.CandidateDir(a.Workspace, p)
		if err = gitops.Candidate(ctx, main, dir, p.WorkBranch, c.Base); err != nil {
			return nil, err
		}
		if err = workspace.ClearCandidateReset(a.Workspace, p); err != nil {
			return nil, err
		}
		if err = clean(); err != nil {
			return nil, err
		}
		r.Measurement = m
		r.Summary = "Recorded baseline and prepared candidate checkout"
	case project.MeasureCandidate:
		r.Candidate = savedCommit(a.snapshot)
		diff, err := gitops.CandidateDiff(ctx, a.repo(), c.Base, r.Candidate, p.DocsDir())
		if err != nil {
			return nil, err
		}
		r.Diff = markdown.Shorten(diff, 24000)
		r.Measurement, err = a.measure(ctx, r.Candidate)
		if err != nil {
			return nil, err
		}
		r.Summary = "Checked candidate " + r.Candidate
	case project.PromoteCandidate:
		if err := gitops.Promote(context.WithoutCancel(ctx), main, a.repo(), p.WorkBranch, c.Base, c.Candidate, p.DocsDir()); err != nil {
			return nil, fmt.Errorf("%w: %v", errCheckout, err)
		}
		r.Summary = "Promoted " + c.Candidate
	case project.PublishAccepted:
		delivered, err := a.deliver(ctx)
		if err != nil {
			return nil, err
		}
		r.Published = delivered.(project.Delivered)
		r.Summary = "Prepared accepted improvements for delivery"
	}
	return r, nil
}

type checkLog struct{ data bytes.Buffer }

func (l *checkLog) Write(p []byte) (int, error) {
	n := len(p)
	if left := 8192 - l.data.Len(); left > 0 {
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
	dir, cleanup, err := a.Workspace.PlannerDir(p)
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
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var log checkLog
	cmd.Stdout, cmd.Stderr = &log, &log
	start := time.Now()
	err = cmd.Run()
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
	root, err := safefile.OpenDir(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if data, e := safefile.Read(root, screenshot); e == nil {
		if cfg, e := png.DecodeConfig(bytes.NewReader(data)); e != nil || cfg.Width > 8192 || cfg.Height > 8192 {
			return nil, errors.New("check screenshot must be a PNG up to 8192 pixels per side")
		}
		m.Screenshot = "check-" + project.NewID() + ".png"
		dest, e := safefile.OpenDir(a.Workspace.ProjectDir(p))
		if e != nil {
			return nil, e
		}
		defer dest.Close()
		if e = safefile.Create(dest, m.Screenshot, data); e != nil {
			return nil, e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	return m, nil
}
