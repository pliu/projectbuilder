package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pliu/projectbuilder/internal/agent/agy"
	"github.com/pliu/projectbuilder/internal/agent/claude"
	"github.com/pliu/projectbuilder/internal/agent/codex"
	"github.com/pliu/projectbuilder/internal/project"
)

// Each build reviewer has its own checkout, output directory and fresh
// conversation. The order here also determines the order of findings.
var buildReviewers = [...]string{claude.Name, codex.Name, agy.Name}

type reviewReport struct {
	run     *project.Run
	review  project.Reviewed
	failure project.Result
	err     error
}

// A failed or quota-limited reviewer must not cause another paid review of
// the same checkpoint. A new checkpoint advances the iteration or stage.
func (a *action) completedReview(t project.Task, name string) (project.Reviewed, bool) {
	for _, r := range a.runs {
		if r.Kind != project.RunReview || r.TaskID != t.ID || r.Stage != t.Stage || r.Iteration != t.Iteration || r.Agent != name || r.Status != project.RunSucceeded {
			continue
		}
		out, err := a.readOutput(a.Workspace.RunDir(a.snapshot.Project, r.ID))
		if review, ok := out.(project.Reviewed); ok && err == nil {
			return review, true
		}
	}
	return project.Reviewed{}, false
}

func (a *action) buildReview(ctx context.Context) (project.Result, error) {
	t := a.task()
	var reports [len(buildReviewers)]reviewReport
	var pending []int
	for i, name := range buildReviewers {
		if review, ok := a.completedReview(t, name); ok {
			reports[i].review = review
			continue
		}
		ag, ok := a.Agents.Get(name)
		if !ok || !a.available(ctx, ag) {
			return nil, fmt.Errorf("build %s review requires %s: %w", t.Stage, name, errUnavailable)
		}
		pending = append(pending, i)
	}
	var group sync.WaitGroup
	for _, i := range pending {
		group.Go(func() {
			peer := *a
			peer.reviewer = buildReviewers[i]
			reports[i] = peer.reviewTurn(ctx)
		})
	}
	group.Wait()
	var failure project.Result
	var errs []error
	var combined project.Reviewed
	var summaries []string
	for i, r := range reports {
		if r.run != nil {
			a.reviewRuns = append(a.reviewRuns, *r.run)
		}
		if r.err != nil {
			errs = append(errs, fmt.Errorf("%s review: %w", buildReviewers[i], r.err))
		}
		if r.failure != nil {
			failure = r.failure
		}
		summaries = append(summaries, buildReviewers[i]+": "+r.review.Summary)
		// Give the implementer every observation with its own response ID.
		// Similar titles or a clean vote cannot erase conflicting evidence.
		for _, f := range r.review.Findings {
			f.Body = "[" + buildReviewers[i] + "] " + f.Body
			combined.Findings = append(combined.Findings, f)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	if failure != nil {
		return failure, nil
	}
	combined.Summary = strings.Join(summaries, "\n\n")
	return combined, nil
}

func (a *action) reviewTurn(ctx context.Context) (report reviewReport) {
	defer func() {
		if v := recover(); v != nil {
			report.err = a.panicked(v)
		}
		if run := a.run; run != nil {
			report.run = run
			run.FinishedAt = time.Now()
			if report.err != nil {
				run.Status, run.Error = project.RunFailed, report.err.Error()
			}
		}
	}()
	out, err := a.turn(ctx)
	if err != nil {
		report.err = err
		return
	}
	switch v := out.(type) {
	case project.Reviewed:
		a.run.Status, a.run.Summary = project.RunSucceeded, v.Summary
		report.review = v
	case project.Failed:
		a.run.Status, a.run.Error = project.RunLimited, v.Message
		report.failure = v
	case project.ImprovementResult:
		a.run.Status = project.RunInterrupted
		report.failure = v
	default:
		report.err = errors.New("reviewer returned no verdict")
	}
	return
}
