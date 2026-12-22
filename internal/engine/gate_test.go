package engine

import (
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

func TestExpiredHoldClearsWhileQueued(t *testing.T) {
	b := newSerialBench(t)
	g := b.engine.gates[b.agent.Name()]
	g.free = 0
	defer g.release()
	b.start()
	id := b.create("x")
	b.eventually("queued", func() bool { return len(b.runs(id)) == 1 })
	g.hold(time.Now().Add(2 * time.Second))
	b.eventually("hold recorded", func() bool { return !b.runs(id)[0].NotBefore.IsZero() })
	b.eventually("expired hold cleared while queued", func() bool {
		run := b.runs(id)[0]
		return !time.Now().Before(g.holdUntil()) && run.Status == project.RunQueued && run.NotBefore.IsZero()
	})
}
