package engine

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/gitops"
	"github.com/pliu/projectbuilder/internal/project"
)

// The primary owns the task's review conversation. The additional reviewer
// works from the same checkpoint, in a disposable checkout and fresh session.
func (a *action) correctnessReview(ctx context.Context, primary func() (project.Result, error)) (project.Result, error) {
	if a.run.Agent == agy.Name || a.Agents.TestOnly(a.run.Agent) {
		return primary()
	}
	t := a.task()
	var reason string
	if t.Iteration == 1 {
		diff, err := gitops.ReviewDiff(ctx, a.repo(), t.BaseSHA, t.CheckpointSHA)
		if err != nil {
			return nil, err
		}
		if score, why := reviewRisk(diff); score >= parallelReviewThreshold {
			reason = why
		}
	} else if slices.ContainsFunc(a.snapshot.FindingsToAddress(t), func(f project.Finding) bool {
		return f.ResponseAction == project.ResponseDisputed
	}) {
		reason = "disputed finding"
	}

	// Start immediately when the diff warrants it. On other tasks a reviewer
	// can request a second opinion after investigating a specific uncertainty.
	var first project.Result
	var err error
	if reason == "" {
		first, err = primary()
		r, ok := first.(project.Reviewed)
		if err != nil || !ok || !r.SecondOpinion {
			return first, err
		}
		reason = "primary reviewer requested a second opinion"
		if i := a.snapshot.Project.Improvement; i.Live() {
			if limit := i.Limit(time.Now(), append(a.runs, *a.run)); limit != project.NoLimit {
				r.Summary += "\nSecond review skipped. " + limit.Message()
				return r, nil
			}
		}
	}
	if !a.Agents.Available(agy.Name) || a.gates[agy.Name].holdUntil().After(time.Now()) {
		if first == nil {
			first, err = primary()
		}
		if r, ok := first.(project.Reviewed); ok {
			r.Summary += "\nSecond review skipped (" + reason + "). agy is unavailable or waiting for quota."
			first = r
		}
		return first, err
	}

	peer := *a
	peer.run, peer.secondReviewer = nil, agy.Name
	peerCtx, cancel := context.WithCancel(ctx)
	var other project.Result
	var peerErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if v := recover(); v != nil {
				peerErr = peer.panicked(v)
			}
		}()
		other, peerErr = peer.turn(peerCtx)
	}()
	// Join even on a panic before the shared checkout can be reset.
	defer func() {
		cancel()
		<-done
		a.secondRun = peer.run
		if peer.run != nil && !peer.run.Ended() {
			peer.run.Status, peer.run.FinishedAt = project.RunInterrupted, time.Now()
		}
	}()
	if first == nil {
		first, err = primary()
	}
	r, ok := first.(project.Reviewed)
	if err != nil || !ok {
		cancel()
	}
	<-done
	if errors.Is(peerErr, errNotSaved) {
		return nil, peerErr
	}
	if ctx.Err() != nil || err != nil || !ok {
		return first, err
	}
	if peer.run != nil {
		peer.run.FinishedAt = time.Now()
	}
	switch v := other.(type) {
	case project.Reviewed:
		peer.run.Status, peer.run.Summary = project.RunSucceeded, v.Summary
		return mergeReviews(r, v, a.run.Agent, reason), nil
	case project.Failed:
		peer.run.Status, peer.run.Error = project.RunLimited, v.Message
		peerErr = errors.New(v.Message)
	case project.ImprovementResult:
		peer.run.Status = project.RunInterrupted
		peerErr = errors.New(v.Limit.Message())
	default:
		if peerErr == nil {
			peerErr = errors.New("missing review")
		}
		if peer.run != nil {
			peer.run.Status, peer.run.Error = project.RunFailed, peerErr.Error()
		}
	}
	// An optional agent outage must not invalidate an already-paid review.
	a.log.Warn("second review unavailable", "reason", reason, "error", peerErr)
	r.Summary += "\nSecond review incomplete (" + reason + "). Only " + a.run.Agent + " reviewed this change."
	return r, nil
}

// Keep the primary order and retain any distinct evidence. A clean verdict
// never cancels out a defect from the other reviewer.
func mergeReviews(first, second project.Reviewed, primary, reason string) project.Reviewed {
	first.Summary = fmt.Sprintf("%s: %s\nagy (%s): %s", primary, first.Summary, reason, second.Summary)
	n := len(first.Findings)
	for _, f := range second.Findings {
		index := slices.IndexFunc(first.Findings[:n], func(old project.Finding) bool {
			return path.Clean(old.File) == path.Clean(f.File) && (old.Line == f.Line || old.Line == 0 || f.Line == 0) &&
				findingKey(old.Title) == findingKey(f.Title)
		})
		if index < 0 {
			f.Body = "[agy] " + f.Body
			first.Findings = append(first.Findings, f)
			continue
		}
		old := &first.Findings[index]
		if old.Line == 0 {
			old.Line = f.Line
		}
		if old.Body != f.Body {
			old.Body += "\n\n[agy] " + f.Body
		}
	}
	return first
}

func findingKey(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	}), " ")
}
