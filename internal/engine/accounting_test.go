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
	b := newBench(t)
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

func TestShutdownDuringInterruptionRetry(t *testing.T) {
	b := newBench(t)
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
