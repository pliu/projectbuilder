package engine

import (
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

func TestLimitRetryAt(t *testing.T) {
	b, programs := reviewBench(t)
	reset := time.Date(2026, 12, 24, 8, 29, 0, 0, time.FixedZone("JST", 9*3600))
	for name := range programs {
		for _, tc := range []struct{ reported, now, want time.Time }{
			{reset, reset.Add(-time.Hour), reset.Add(time.Minute)},
			{reset, reset.Add(37 * time.Second), reset.Add(time.Minute)},
			{reset.Add(17 * time.Second), reset, reset.Add(77 * time.Second)},
			{reset, reset.Add(time.Minute), reset.Add(2 * time.Minute)},
			{time.Time{}, reset, reset.Add(b.engine.LimitCooldown)},
		} {
			if got := b.engine.limitRetryAt(name, tc.reported, tc.now); !got.Equal(tc.want) {
				t.Errorf("%s reset %v at %v: got %v, want %v", name, tc.reported, tc.now, got, tc.want)
			}
		}
	}
}

// Without a free slot, a turn stays queued but no longer shows a time.
func TestLiftedHoldClearsWhileQueued(t *testing.T) {
	b := newBench(t)
	g := b.engine.gates[b.agent.Name()]
	g.free = 0
	b.start()
	id := b.create("x")
	g.hold(time.Now().Add(time.Hour))
	b.eventually("held", func() bool { r := b.runs(id); return len(r) == 1 && !r[0].NotBefore.IsZero() })
	if err := b.engine.LiftHold(t.Context(), b.agent.Name()); err != nil {
		t.Fatal(err)
	}
	b.eventually("hold cleared", func() bool { return b.runs(id)[0].NotBefore.IsZero() })
	if r := b.runs(id)[0]; r.Status != project.RunQueued {
		t.Errorf("the turn is %s without a slot", r.Status)
	}
	g.release()
	b.expect(id, project.PhasePlanning, project.StateWaiting)
}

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
