package sqlite

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

func historyFixture(t testing.TB, n int) (*Store, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "worker.db")
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, ev, err := project.New(project.Draft{Details: project.Details{Name: "Example"}, Source: project.SourceNew, Brief: "First", Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"}}, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.Phase = project.PhaseCompleted
	p.Improvement = &project.Improvement{Stage: project.ImprovementRank}
	for j := 1; j <= n; j++ {
		p.Improvement.Cycles = append(p.Improvement.Cycles, project.Cycle{Number: j, Build: j, Decision: project.CycleAccepted, Base: "base", Candidate: "head", Selected: "selected", Proposals: []project.Proposal{{ID: "selected", Title: "Keep this"}}, Diff: strings.Repeat("a", 24000), After: &project.Measurement{Log: strings.Repeat("b", 8192)}})
	}
	p.Improvement.Cycles = append(p.Improvement.Cycles, project.Cycle{Session: "new", Number: 1})
	if err := db.CreateProject(t.Context(), p, ev); err != nil {
		t.Fatal(err)
	}
	return db, p.ID, path
}

func TestWorkKeepsProposalsWithoutEvidence(t *testing.T) {
	db, id, _ := historyFixture(t, 1)
	r, err := db.Work(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Project.Improvement.Cycles[0]
	if c.Build != 1 || c.Base != "base" || c.Candidate != "head" || c.Decision != project.CycleAccepted || c.SelectedProposal() == nil || c.SelectedProposal().Title != "Keep this" || c.Diff != "" || c.After != nil {
		t.Fatal(c)
	}
}

func TestWorkerCommitsPreserveArchivedEvidence(t *testing.T) {
	db, id, path := historyFixture(t, 100)
	for range 2 {
		r, err := db.Work(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		p := r.Project
		p.Version++
		if err := db.Commit(t.Context(), id, project.Change{Project: p, BaseVersion: p.Version - 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path)
	r, err := db.Records(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	cycles := r.Project.Improvement.Cycles
	if len(cycles) != 101 || cycles[99].Number != 100 || len(cycles[0].Diff) != 24000 || cycles[99].After == nil || len(cycles[99].After.Log) != 8192 || cycles[100].Session != "new" {
		t.Fatal("lost or reordered history")
	}
}

func BenchmarkCycleHistory(b *testing.B) {
	for _, n := range []int{1, 10, 100} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			db, id, _ := historyFixture(b, n)
			for _, method := range []string{"Snapshot", "Work"} {
				b.Run(method, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						var err error
						if method == "Work" {
							_, err = db.Work(b.Context(), id)
						} else {
							_, err = db.Snapshot(b.Context(), id)
						}
						if err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
