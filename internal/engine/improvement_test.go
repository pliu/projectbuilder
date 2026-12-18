package engine

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pliu/projectbuilder/internal/gitops"

	"github.com/pliu/projectbuilder/internal/project"
)

func (b *bench) improve(id, op string) project.Snapshot {
	s := b.snapshot(id)
	r := project.Improve{Version: s.Project.Version, Operation: op}
	if op == "select" {
		r.Proposal = s.Project.Improvement.Current().Proposals[0].ID
	}
	b.command(id, r)
	result := b.settle(id)
	if result.Project.State == project.StateFailed {
		b.Fatal(result.Project.Error)
	}
	return result
}

func TestImprovementCycles(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "Todo")
	base := s.Build().EndSHA
	b.command(id, project.Improve{Operation: "start", Version: s.Project.Version, Settings: project.ImprovementSettings{Mission: "Simplify [sim:reject-second]", Scope: "User journeys", Strategy: "simplify", Automatic: true, MaxCycles: 2, Minutes: 30, Check: "git rev-parse HEAD"}})
	done := b.expect(id, project.PhaseCompleted, project.StateFinished)
	i := done.Project.Improvement
	if len(i.Cycles) != 2 || i.Cycles[0].Decision != "accepted" || i.Cycles[1].Decision != "rejected" || i.Cycles[0].Base != base ||
		i.Cycles[1].Base != i.Cycles[0].Candidate || b.git(id, "rev-parse", "HEAD") != i.Cycles[0].Candidate || done.Accepted().Number != 2 {
		t.Fatalf("unexpected cycles %+v", i)
	}
	b.command(id, project.Continue{Revision: done.Project.CurrentRevision, Brief: "More changes"})
	next := b.untilDesign(id)
	if next.Project.BaseSHA != i.Cycles[0].Candidate || next.BuildNumber() != 4 {
		t.Fatal("continued the wrong build")
	}
}

func TestAssistedImprovement(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "Todo")
	dir := b.repo(id)
	b.command(id, project.Improve{Operation: "start", Version: s.Project.Version, Settings: project.ImprovementSettings{Mission: "Simplify", Scope: "User journeys", Strategy: "simplify", MaxCycles: 1, Minutes: 30}})
	b.expect(id, project.PhaseCompleted, project.StateWaiting)
	b.stopAndRestart()
	design := b.improve(id, "select")
	b.command(id, project.Approve{Revision: design.Project.CurrentRevision})
	candidate := b.expect(id, project.PhaseImplementation, project.StateWaiting)
	if candidate.Project.Improvement.Stage != "decision" || runGit(t, dir, "rev-parse", "HEAD") != s.Build().EndSHA {
		t.Fatal("baseline changed early")
	}
	b.stopAndRestart()
	accepted := b.improve(id, "accept")
	if accepted.Accepted().Number != 2 || b.git(id, "rev-parse", "HEAD") != accepted.Build().EndSHA {
		t.Fatal("promotion failed")
	}
}

func TestImprovementPublication(t *testing.T) {
	b := newBench(t)
	remoteDir, d := remote(t)
	d.GitHub = true
	id, s := b.build(d, "Todo")
	head := func() string { return runGit(t, remoteDir, "rev-parse", s.Project.WorkBranch) }
	original := head()
	session := project.Improve{Operation: "start", Version: s.Project.Version, Settings: project.ImprovementSettings{Mission: "Improve input", Scope: "Input only", Strategy: "polish", Automatic: true, MaxCycles: 1, Minutes: 30, Check: "test -f simulated/task-3.md"}}
	b.command(id, session)
	done := b.expect(id, project.PhaseCompleted, project.StateFinished)
	if head() != original || len(b.hosting.open) != 1 || done.Accepted().Number != 2 {
		t.Fatal("unexpected publication or failed candidate")
	}
	session.Settings.Mission = "New check"
	session.Settings.Check = "test ! -f simulated/task-7.md"
	session.Version = done.Project.Version
	b.command(id, session)
	rejected := b.expect(id, project.PhaseCompleted, project.StateFinished)
	c := rejected.Project.Improvement.Current()
	if c.Decision != "rejected" || c.Before.Exit != 0 || c.After.Exit != 1 || head() != original {
		t.Fatalf("failed check: %+v", c)
	}
	b.stopAndRestart()
	published := b.improve(id, "publish")
	if len(b.hosting.open) != 1 || head() != done.Build().EndSHA || len(published.Project.Improvement.Unpublished) != 0 || b.hosting.open[0].PreviousBody != s.Project.PRBody {
		t.Fatal("did not publish just the accepted commit")
	}
}

func TestImprovementNoOpAndBudget(t *testing.T) {
	b := newBench(t)
	id, s := b.build(scratch, "Todo")
	for _, test := range []struct {
		mission string
		budget  float64
		reason  string
	}{
		{"No changes [sim:no-op]", 0, "No useful change remains."},
		{"Small budget", 0.01, "Spending threshold reached"},
	} {
		b.command(id, project.Improve{Operation: "start", Version: s.Project.Version, Settings: project.ImprovementSettings{Mission: test.mission, Scope: "Input", Strategy: "balanced", Budget: test.budget, MaxCycles: 2, Minutes: 30}})
		s = b.expect(id, project.PhaseCompleted, project.StateFinished)
		if s.BuildNumber() != 1 || s.Project.Improvement.StopReason != test.reason || b.git(id, "rev-parse", "HEAD") != s.Build().EndSHA {
			t.Fatal("unexpected stop", s.Project.Improvement)
		}
	}
}

func TestImprovementCheckArtifacts(t *testing.T) {
	b := newBench(t)
	p := project.Project{DirName: "sample", Slug: "sample", Improvement: &project.Improvement{Stage: "prepare", Cycles: []project.Cycle{{Number: 1}}}}
	if err := b.workspace.Create(p); err != nil {
		t.Fatal(err)
	}
	sha, err := gitops.Init(t.Context(), b.workspace.RepoDir(p))
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var check strings.Builder
	check.WriteString("printf '")
	for _, v := range data.Bytes() {
		fmt.Fprintf(&check, "\\%03o", v)
	}
	check.WriteString("' > \"$PB_SCREENSHOT\"; printf '%10000s' x; exit 7")
	p.Improvement.Current().Settings.Check = check.String()
	a := action{Engine: b.engine, snapshot: project.Snapshot{Project: p}}
	m, err := a.measure(t.Context(), sha)
	if err != nil {
		t.Fatal(err)
	}
	if m.Exit != 7 || len(m.Log) != 8192 || m.Screenshot == "" {
		t.Fatalf("check exit %d, log bytes %d, image %q", m.Exit, len(m.Log), m.Screenshot)
	}
	got, err := os.ReadFile(filepath.Join(b.workspace.ProjectDir(p), m.Screenshot))
	if err != nil || !bytes.Equal(got, data.Bytes()) {
		t.Fatal("screenshot lost", err)
	}
}
