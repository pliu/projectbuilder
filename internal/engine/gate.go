package engine

import (
	"context"
	"sync"
	"time"
)

// gate limits how many turns an agent runs at once, and can be held until a usage
// limit resets.
type gate struct {
	mu      sync.Mutex
	free    int
	until   time.Time
	changed chan struct{} // closed and replaced when something above changes
}

func newGate(slots int) *gate { return &gate{free: slots, changed: make(chan struct{})} }

// acquire waits for a slot, which the caller must release. While it waits for a
// limit, it calls held with the time each time that becomes known or changes,
// or zero when only capacity is still blocking the turn. Closing abandoned, if it is
// not nil, ends the wait for a limit, but not for capacity.
func (g *gate) acquire(ctx context.Context, reported time.Time, held func(until time.Time), abandoned <-chan struct{}) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		g.mu.Lock()
		wait := time.Until(g.until)
		if wait <= 0 && g.free > 0 {
			g.free--
			g.mu.Unlock()
			return nil
		}
		until, changed := g.until, g.changed
		g.mu.Unlock()

		var reset <-chan time.Time
		var giveUp <-chan struct{}
		if wait > 0 {
			// Timers stand still while the computer sleeps, so look again often.
			reset = time.After(min(wait, 30*time.Second))
			giveUp = abandoned
		} else {
			until = time.Time{}
		}
		if !until.Equal(reported) {
			held(until)
			reported = until
		}
		select {
		case <-ctx.Done():
		case <-giveUp:
			return errAbandoned
		case <-changed:
		case <-reset:
		}
	}
}

func (g *gate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.free++
	g.notify()
}

// hold stops new turns until a time. Only lift ends a hold early.
func (g *gate) hold(until time.Time) {
	until = until.Round(0) // compare by the clock on the wall, which goes on during sleep
	g.mu.Lock()
	defer g.mu.Unlock()
	if until.After(g.until) {
		g.until = until
		g.notify()
	}
}

// lift ends a hold, so that waiting turns can start.
func (g *gate) lift() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.until = time.Time{}
	g.notify()
}

func (g *gate) holdUntil() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.until
}

func (g *gate) notify() {
	close(g.changed)
	g.changed = make(chan struct{})
}
