package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

func BenchmarkProjectSummaries(b *testing.B) {
	ctx := b.Context()
	db, err := Open(ctx, filepath.Join(b.TempDir(), "history.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	p, ev, err := project.New(project.Draft{
		Details: project.Details{Name: "Sample"}, Brief: "Benchmark", Source: project.SourceNew, Delivery: project.DeliveryNone,
		Agents: project.Agents{Planner: "a", Implementer: "a", Reviewer: "a"},
	}, "owner", now)
	if err != nil {
		b.Fatal(err)
	}
	if err := db.CreateProject(ctx, p, ev); err != nil {
		b.Fatal(err)
	}
	_, err = db.db.Exec(`WITH RECURSIVE history(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM history WHERE n < 2000)
 INSERT INTO runs (id,project_id,kind,agent,status,summary,error,created_at,started_at,finished_at,duration_ms,cost_usd,cost_source,session,batch,build,output_run_id)
 SELECT printf('run%d',n),?,'review','a','succeeded',printf('%02048d',n),'',?,?,?,123,1.25,'reported','',0,1,printf('run%d',n) FROM history`, p.ID, ts(now), ts(now), ts(now))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		rows, err := db.ListProjects(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Usage.Turns != 2000 {
			b.Fatalf("unexpected project summaries: %+v", rows)
		}
	}
}
