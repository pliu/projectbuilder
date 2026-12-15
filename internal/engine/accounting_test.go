package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
	"github.com/pliu/projectbuilder/internal/store"
)

type interruptedWriter struct {
	store.Store
	failed int
}

func (w *interruptedWriter) UpdateRun(ctx context.Context, r project.Run, ev project.Event) error {
	if r.Status == project.RunInterrupted && w.failed < storeAttempts {
		w.failed++
		return errors.New("temporary failure")
	}
	return w.Store.UpdateRun(ctx, r, ev)
}

func TestLostInterruption(t *testing.T) {
	b := newSerialBench(t)
	b.engine.Store = &interruptedWriter{Store: b.store}
	begun := b.blockOnce()
	b.start()
	id := b.create("x")
	<-begun
	b.command(id, project.Pause{})
	b.eventually("worker exits", func() bool { return !b.engine.Busy(id) })
	b.command(id, project.Resume{})
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	runs := b.runs(id)
	if runs[0].Status != project.RunInterrupted || project.NewUsageReport(runs).Total.Turns != len(runs) {
		t.Fatalf("earlier run is %s, duration %v, %d of %d turns counted", runs[0].Status, runs[0].Duration, project.NewUsageReport(runs).Total.Turns, len(runs))
	}
}

// Simulate a stop between refusing the slot and waiting for another one.
func TestHoldBeforeStart(t *testing.T) {
	b := newSerialBench(t)
	id := b.create("x")
	r := project.Run{ID: project.NewID(), ProjectID: id, Kind: project.RunPlan, Agent: b.agent.Name(), Status: project.RunQueued, CreatedAt: time.Now()}
	if err := b.store.CreateRun(t.Context(), r, runEvent(r)); err != nil {
		t.Fatal(err)
	}
	g := newGate(1)
	if err := g.acquire(t.Context(), time.Time{}, func(time.Time) {}); err != nil {
		t.Fatal(err)
	}
	b.engine.Store = failingStore{Store: b.store, updated: func(r project.Run) {
		if r.Status == project.RunRunning {
			g.hold(time.Now().Add(time.Hour))
		}
	}}
	a := action{Engine: b.engine, run: &r, log: b.engine.Log}
	started, err := a.tryBegin(t.Context(), b.agent, g)
	if started || err != nil {
		t.Fatalf("started %v, error %v", started, err)
	}
	if err := b.store.InterruptOpenRuns(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := project.NewUsageReport(b.runs(id)).Total.Turns; n != 0 {
		t.Errorf("counted %d turns when none ran", n)
	}
}

func TestShutdownDuringInterruptionRetry(t *testing.T) {
	b := newSerialBench(t)
	b.engine.storeDelay = time.Minute
	writer := &interruptedWriter{Store: b.store}
	b.engine.Store = writer
	begun := b.blockOnce()
	b.start()
	id := b.create("x")
	<-begun
	b.stop()
	if writer.failed != 1 {
		t.Fatalf("made %d failed writes at shutdown", writer.failed)
	}
	b.restart()
	b.start()
	b.expect(id, project.PhasePlanning, project.StateWaiting)
	if runs := b.runs(id); len(runs) != 2 || runs[0].Status != project.RunInterrupted {
		t.Fatalf("startup missed the interrupted turn: %+v", runs)
	}
}
