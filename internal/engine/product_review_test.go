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
	"time"

	"github.com/pliu/projectbuilder/internal/agent"
	"github.com/pliu/projectbuilder/internal/agent/simulated"
	"github.com/pliu/projectbuilder/internal/control"
	"github.com/pliu/projectbuilder/internal/project"
)

func TestProductReviewResumesQuotaSessionAfterRestart(t *testing.T) {
	b := newSerialBench(t)
	resumed := make(chan struct{})
	var output string
	var attempts int
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "product" {
			attempts++
			switch attempts {
			case 1:
				output = turn.OutputDir
				return &agent.Result{SessionID: "evaluation", ResumeState: "totals"},
					&agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(2 * time.Second)}
			case 2:
				if turn.SessionID != "evaluation" || turn.ResumeState != "totals" || turn.OutputDir != output {
					t.Error("lost the interrupted session or its output directory")
				}
				close(resumed)
				<-ctx.Done()
				return &agent.Result{SessionID: "evaluation", ResumeState: "updated totals"}, ctx.Err()
			case 3:
				if turn.SessionID != "evaluation" || turn.ResumeState != "updated totals" || turn.OutputDir != output || !strings.HasSuffix(turn.Prompt, "Continue.") {
					t.Error("lost the session or its latest usage after interrupting the resume")
				}
				return &agent.Result{SessionID: "evaluation"}, errors.New("ordinary failure")
			case 4:
				if turn.SessionID != "" || turn.ResumeState != "" {
					t.Error("ordinary failure reused the earlier quota session")
				}
				if h.Limited || turn.OutputDir == output || turn.FullPrompt != "" {
					t.Error("ordinary failure left quota instructions in a fresh session")
				}
				return nil, &agent.LimitError{Agent: simulated.Name, RetryAt: time.Now().Add(time.Millisecond)}
			case 5:
				if turn.SessionID != "" || turn.OutputDir == output || turn.FullPrompt != "" {
					t.Error("limit without a session triggered a resume")
				}
			}
		}
		return run(ctx, turn)
	}
	id := b.approved(scratch, "Resume the final evaluation")
	b.eventually("evaluation queued behind quota", func() bool {
		r := b.lastRun(id)
		return r.Kind == project.RunProduct && r.Status == project.RunQueued && !r.NotBefore.IsZero()
	})
	b.stopAndRestart()
	select {
	case <-resumed:
	case <-time.After(15 * time.Second):
		t.Fatal("evaluation did not resume")
	}
	b.stopAndRestart()
	b.completed(b.settle(id), done, done, done)
	b.equal("evaluation attempts", b.statuses(id, project.RunProduct), []project.RunStatus{limited, interrupted, interrupted, failed, limited, succeeded})
}

func TestProductReviewBeforePush(t *testing.T) {
	b := newBench(t)
	dir, d := remote(t)
	d.Delivery = project.DeliveryPullRequest
	var copies []string
	b.agent.hook = func(ctx context.Context, turn agent.Turn, h simulated.Header, run runFunc) (*agent.Result, error) {
		if h.Kind == "product" {
			if turn.SessionID != "" || turn.ResumeState != "" {
				t.Error("review resumed an earlier conversation")
			}
			if err := os.WriteFile(filepath.Join(turn.WorkDir, "review-scratch"), []byte("temporary"), 0600); err != nil {
				return nil, err
			}
			copies = append(copies, turn.WorkDir)
		}
		return run(ctx, turn)
	}
	id, s := b.build(d, "Save notes [sim:product-fail]")
	if s.Project.State != project.StateWaiting || s.Project.ProductReview == nil || s.Project.ProductReview.Verdict != project.VerdictFail || len(b.hosting.open) != 0 || branches(t, dir) != "trunk Theirs" {
		t.Fatalf("review did not block delivery: %+v", s.Project)
	}
	b.stopAndRestart()
	service := control.New(control.Deps{Store: b.store, Workspace: b.workspace, Agents: b.engine.Agents, Wake: b.engine.Wake, Interrupt: b.engine.Interrupt})
	decide := func(decision project.ProductDecision) error {
		return service.Do(t.Context(), id, project.DecideProductReview{Version: s.Project.Version, Decision: decision, Guidance: "Test on reload"})
	}
	if err := decide(project.ApproveDelivery); !errors.Is(err, project.ErrConflict) {
		t.Fatalf("bypassed failure: %v", err)
	}
	if err := decide(project.RequestProductFix); err != nil {
		t.Fatal(err)
	}
	s = b.expect(id, project.PhaseCompleted, project.StateFinished)
	b.stop()
	if len(copies) != 2 || copies[0] == b.repo(id) || len(s.Tasks) != 4 || s.Project.ProductReview.Verdict != project.VerdictPass || s.Project.ProductReview.Commit != s.Build().EndSHA || len(b.hosting.open) != 1 {
		t.Fatal("repair did not go through a fresh product review and delivery")
	}
	if _, err := os.Stat(filepath.Join(b.repo(id), "review-scratch")); !os.IsNotExist(err) {
		t.Fatal("review affected product checkout")
	}
	task, err := service.Task(t.Context(), id, 4)
	if err != nil || !strings.Contains(task.Document, "Test on reload") || !strings.Contains(task.Document, "reopened") {
		t.Fatal("missing repair task", err)
	}
	if runGit(t, dir, "rev-parse", s.Project.WorkBranch) != s.Project.ProductReview.Commit {
		t.Fatal("published a different commit")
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
	id, s := b.build(scratch, "Save notes [sim:product-fail] [sim:never-pass]")
	service := control.New(control.Deps{Store: b.store, Workspace: b.workspace, Agents: b.engine.Agents, Wake: b.engine.Wake, Interrupt: b.engine.Interrupt})
	if err := service.Do(t.Context(), id, project.DecideProductReview{Version: s.Project.Version, Decision: project.RequestProductFix}); err != nil {
		t.Fatal(err)
	}
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	b.stop()
	const tasks = "simulated/task-1.md simulated/task-2.md simulated/task-3.md"
	want := []string{
		"correctness 1: " + tasks,
		"correctness 2: fix-1-false.txt " + tasks,
		"correctness 3: fix-2-false.txt",
		"cleanup 1: fix-1-false.txt fix-2-false.txt fix-3-false.txt " + tasks,
		"correctness 1: simulated/task-4.md",
		"correctness 2: fix-1-true.txt simulated/task-4.md",
		"correctness 3: fix-2-true.txt",
		"cleanup 1: fix-1-true.txt fix-2-true.txt fix-3-true.txt simulated/task-4.md",
	}
	if !slices.Equal(got, want) {
		t.Errorf("reviewers saw\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestProductReviewContinuedBuild(t *testing.T) {
	b := newBench(t)
	id, first := b.build(scratch, "First")
	b.command(id, project.Continue{Revision: first.Project.CurrentRevision, Brief: "Second [sim:product-inconclusive]"})
	design := b.untilDesign(id)
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	s := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if s.Project.ProductReview.Verdict != project.VerdictInconclusive || s.Previous().ProductReview.Commit != first.Build().EndSHA {
		t.Fatal("lost review ownership")
	}
	b.command(id, project.DecideProductReview{Version: s.Project.Version, Decision: project.ApproveDelivery})
	b.expect(id, project.PhaseCompleted, project.StateFinished)
	if len(b.statuses(id, project.RunProduct)) != 2 {
		t.Fatal("unexpected number of evaluations")
	}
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
		product := a.withAuthority(project.ProductReview{Verdict: project.VerdictPass, Summary: "Good"}).(project.ProductReview)
		candidate := a.withAuthority(project.ImprovementResult{Verdict: project.VerdictPass, Summary: "Good"}).(project.ImprovementResult)
		noted := c.verdict != project.VerdictPass
		if product.Verdict != c.verdict || candidate.Verdict != c.verdict || (product.Summary != "Good") != noted || (candidate.Summary != "Good") != noted {
			t.Errorf("%+v: %+v, %+v", c.agents, product, candidate)
		}
		if got := a.withAuthority(project.ProductReview{Verdict: project.VerdictFail}).(project.ProductReview); got.Verdict != project.VerdictFail {
			t.Errorf("%+v changed a failure to %s", c.agents, got.Verdict)
		}
	}
}
