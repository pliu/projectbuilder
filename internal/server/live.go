package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/pliu/projectbuilder/internal/project"
)

const streamTimeout = 10 * time.Second // for one write to a slow browser

// Variables for tests.
var (
	pollInterval = 250 * time.Millisecond // between looks at the timeline
	keepAlive    = 15 * time.Second
)

// live streams the types of new events. It reads them from the store, so nothing
// waits for a browser, and a browser that reconnects misses nothing.
func (a *api) live(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	last, err := a.Control.LastEventID(ctx)
	if err != nil {
		return err
	}
	if id := r.Header.Get("Last-Event-ID"); id != "" {
		seen, err := strconv.ParseInt(id, 10, 64)
		if err != nil || seen < 0 {
			return &project.InvalidError{Fields: map[string]string{"Last-Event-ID": "must be the id of an event"}}
		}
		last = min(last, seen) // a higher one is from another database
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return nil
	}

	control := http.NewResponseController(w)
	ctx, cancel := context.WithCancel(ctx)
	var interrupter sync.WaitGroup
	interrupter.Go(func() {
		select {
		case <-ctx.Done():
		case <-a.Done:
			_ = control.SetWriteDeadline(time.Now()) // ends a write that the browser doesn't read
			cancel()
		}
	})
	defer interrupter.Wait()
	defer cancel()
	send := func(text string) bool {
		if err := control.SetWriteDeadline(time.Now().Add(streamTimeout)); err != nil {
			return false
		}
		select {
		case <-a.Done: // this deadline may have replaced the interrupter's
			return false
		default:
		}
		_, err := fmt.Fprint(w, text)
		return err == nil && control.Flush() == nil
	}
	// An id without data is no message, but the browser sends it when it reconnects.
	if !send(fmt.Sprintf("id: %d\n\n", last)) {
		return nil
	}
	sent := time.Now()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		events, err := a.Control.EventsAfter(ctx, last, 100)
		if err != nil {
			if ctx.Err() == nil {
				a.Log.Error("the event stream ended", "error", err)
			}
			return nil // the browser will reconnect
		}
		text := ""
		for _, e := range events {
			data, err := json.Marshal(LiveEvent{ProjectID: e.ProjectID, Type: e.Type})
			if err != nil {
				return nil
			}
			text += fmt.Sprintf("id: %d\ndata: %s\n\n", e.ID, data)
			last = e.ID
		}
		if text == "" && time.Since(sent) >= keepAlive {
			text = ": keep-alive\n\n"
		}
		if text != "" {
			if !send(text) {
				return nil
			}
			sent = time.Now()
			if len(events) > 0 {
				continue // there may be more
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
