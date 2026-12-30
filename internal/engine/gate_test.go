package engine

import (
	"testing"
	"testing/synctest"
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

// The time is also cleared when the hold ends by itself.
func TestExpiredHoldClearsWhileQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGate(0)
		until := time.Now().Add(45 * time.Second) // longer than one wait
		g.hold(until)
		var reported []time.Time
		done := make(chan error, 1)
		go func() {
			done <- g.acquire(t.Context(), time.Time{}, func(at time.Time) { reported = append(reported, at) }, nil)
		}()
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(reported) != 2 || !reported[0].Equal(until) || !reported[1].IsZero() || len(done) != 0 {
			t.Errorf("reported %v, %d results without a slot", reported, len(done))
		}
		g.release()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// A time with a monotonic part would be late after the computer has slept.
func TestHoldFollowsTheClock(t *testing.T) {
	g := newGate(1)
	g.hold(time.Now().Add(time.Hour))
	if g.until != g.until.Round(0) {
		t.Errorf("held until %v", g.until)
	}
}
