package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/project"
)

// The reviewer checks a build in a copy that is thrown away. What it reports is repaired
// before anyone has to look, and nothing is published until the owner says so.
func TestOwnBuild(t *testing.T) {
	b := newBench(t)
	dir, d := remote(t)
	d.Delivery, d.Work.Delegated, d.Work.Check = project.DeliveryPullRequest, true, "echo ran the check"
	var copies []string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "evaluate" {
			if turn.SessionID != "" || turn.ResumeState != "" {
				t.Error("the final check resumed an earlier conversation")
			}
			if err := os.WriteFile(filepath.Join(turn.WorkDir, "review-scratch"), []byte("temporary"), 0600); err != nil {
				return nil, err
			}
			copies = append(copies, turn.WorkDir)
		}
		return run(ctx, turn)
	}
	b.start()
	id := b.createFrom(d, "Save notes [sim:one-task] [sim:fail-once]")
	s := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	c := s.Project.Work.Current()
	if s.Revision.Decision != project.DecisionApproved || c.Verdict != project.VerdictPass || c.Repairs != 1 || len(s.Tasks) != 2 || c.Before == nil || !strings.Contains(c.After.Log, "ran the check") {
		t.Fatalf("not ready for the owner: %+v", c)
	}
	if len(copies) != 2 || copies[0] == b.workspace.CandidateDir(s.Project) || copies[0] == b.repoDir(id) {
		t.Errorf("checked in %v", copies)
	}
	b.stopAndRestart()
	b.command(id, project.Operate{Operation: project.RequestBatchChanges, Text: "Test on reload"})
	s = b.expect(id, project.PhaseImplementation, project.StateWaiting)
	task, err := b.control().Task(t.Context(), id, 3)
	if err != nil || !strings.Contains(task.Document, "Test on reload") {
		t.Fatal("missing task for the feedback", err)
	}
	if b.git(id, "rev-parse", "HEAD") != s.SavedCommit() || runGit(t, b.repoDir(id), "rev-parse", "HEAD") != s.Project.BaseSHA {
		t.Error("the repo changed before the owner accepted the build")
	}
	accepted := b.operate(id, project.AcceptBatch)
	b.completed(accepted, done, done, done)
	if len(b.hosting.open) != 0 || branches(t, dir) != "trunk Theirs" {
		t.Fatal("published by itself")
	}
	published := b.operate(id, project.PublishWork)
	b.expectNowhere(id, "review-scratch")
	if len(b.hosting.open) != 1 || published.Accepted().PRURL == "" || runGit(t, dir, "rev-parse", s.Project.WorkBranch) != s.Project.Work.Current().Candidate {
		t.Fatal("published a different commit")
	}
	if inspections := b.statuses(id, project.RunInspect); len(inspections) != 0 {
		t.Errorf("inspected the project %d times", len(inspections))
	}
}

// A design that the reviewer doesn't approve goes to the owner.
func TestDelegatedDesignNeedsOwner(t *testing.T) {
	b := newBench(t)
	d := scratch
	d.Work.Delegated = true
	b.start()
	id := b.createFrom(d, "Save notes [sim:one-task] [sim:scope]")
	b.expect(id, project.PhaseApproval, project.StateWaiting)
	b.command(id, project.Approve{Revision: 1})
	b.expect(id, project.PhaseImplementation, project.StateWaiting)
	b.operate(id, project.AcceptBatch)
	b.expect(id, project.PhaseCompleted, project.StateFinished)
}

// A project whose first build was discarded is still blank, and can start over.
func TestDiscardedFirstBuild(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "First [sim:one-task] [sim:reject]")
	if c := s.Project.Work.Current(); s.Project.State != project.StateWaiting || c.Verdict != project.VerdictFail || c.Repairs != project.MaxRepairRounds {
		t.Fatalf("after all repairs: %+v", c)
	}
	base := s.Project.BaseSHA
	if s = b.operate(id, project.DiscardBatch); !s.Project.Blank() || b.git(id, "rev-parse", "HEAD") != base {
		t.Fatalf("not blank: %+v", s.Project)
	}
	b.command(id, ownWork("Second [sim:one-task]"))
	design := b.untilDesign(id)
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	s = b.expect(id, project.PhaseCompleted, project.StateFinished)
	if s.Accepted().Number != 2 || s.Project.BaseSHA != base || b.git(id, "rev-list", "--count", "HEAD") != "3" {
		t.Errorf("the second build is %+v", s.Accepted())
	}
}

// The commits named in each build review's prompt must exist in the reviewer's
// checkout and select just what that round covers.
func TestBuildReviewDiffs(t *testing.T) {
	b := newBench(t)
	command := regexp.MustCompile("`git diff ([0-9a-f]{40}) ([0-9a-f]{40})`")
	var got []string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.BuildReview && h.Kind == "implement" {
			name := fmt.Sprintf("fix-%d-%t.txt", h.Iteration, h.Repaired)
			if err := os.WriteFile(filepath.Join(turn.WorkDir, name), []byte(name), 0600); err != nil {
				return nil, err
			}
		}
		if h.BuildReview && h.Kind == "review" {
			m := command.FindStringSubmatch(turn.Prompt)
			if m == nil {
				return nil, errors.New("no diff in the prompt")
			}
			files := strings.Fields(runGit(t, turn.WorkDir, "diff", "--name-only", m[1], m[2]))
			got = append(got, fmt.Sprintf("%s %d: %s", h.Stage, h.Iteration, strings.Join(files, " ")))
		}
		return run(ctx, turn)
	}
	b.build(scratch, "Save notes [sim:never-pass]")
	b.stop()
	const tasks = "simulated/task-1.md simulated/task-2.md simulated/task-3.md"
	want := []string{
		"correctness 1: " + tasks,
		"correctness 2: fix-1-false.txt " + tasks,
		"correctness 3: fix-2-false.txt",
		"cleanup 1: fix-1-false.txt fix-2-false.txt fix-3-false.txt " + tasks,
		// No correctness reviewer has seen the response to the third round.
		"correctness 1: fix-1-false.txt fix-2-false.txt fix-3-false.txt simulated/task-4.md",
		"correctness 2: fix-1-false.txt fix-1-true.txt fix-2-false.txt fix-3-false.txt simulated/task-4.md",
		"correctness 3: fix-2-true.txt",
	}
	// The other repairs are like the first.
	if got = got[:min(len(got), len(want))]; !slices.Equal(got, want) {
		t.Errorf("reviewers saw\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A final check without a verdict waits for the owner, however little they want to approve.
func TestLaterBuild(t *testing.T) {
	b := newBench(t)
	id, first := b.build(scratch, "First [sim:one-task]")
	b.command(id, ownWork("Second [sim:one-task] [sim:inconclusive]"))
	design := b.untilDesign(id)
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	s := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if c := s.Project.Work.Current(); c.Verdict != project.VerdictInconclusive || c.Repairs != 0 || c.Base != first.Accepted().EndSHA {
		t.Fatalf("the second build: %+v", c)
	}
	if s = b.operate(id, project.AcceptBatch); s.Project.State != project.StateFinished || s.Accepted().Number != 2 {
		t.Errorf("accepted %+v", s.Accepted())
	}
	b.equal("final checks", b.statuses(id, project.RunEvaluate), []project.RunStatus{succeeded, succeeded})
}

func TestSimulatedEvaluatorCannotApproveRealWork(t *testing.T) {
	agents, err := agent.NewRegistry(nil, simulated.New(0), reviewAgent{testAgent: &testAgent{Agent: simulated.New(0)}, name: "real"})
	if err != nil {
		t.Fatal(err)
	}
	const real, fake = "real", simulated.Name
	for _, c := range []struct {
		agents  project.Agents
		verdict project.Verdict
	}{
		{project.Agents{Planner: real, Implementer: real, Reviewer: real}, project.VerdictPass},
		{project.Agents{Planner: fake, Implementer: fake, Reviewer: fake}, project.VerdictPass},
		{project.Agents{Planner: fake, Implementer: real, Reviewer: fake}, project.VerdictInconclusive},
	} {
		a := action{Engine: &Engine{Deps: Deps{Agents: agents}}, snapshot: project.Snapshot{Project: project.Project{Agents: c.agents}}}
		candidate := a.withAuthority(project.WorkResult{Verdict: project.VerdictPass, Summary: "Good"}).(project.WorkResult)
		noted := c.verdict != project.VerdictPass
		if candidate.Verdict != c.verdict || (candidate.Summary != "Good") != noted {
			t.Errorf("%+v: %+v", c.agents, candidate)
		}
		if got := a.withAuthority(project.WorkResult{Verdict: project.VerdictFail}).(project.WorkResult); got.Verdict != project.VerdictFail {
			t.Errorf("%+v changed a failure to %s", c.agents, got.Verdict)
		}
	}
}
