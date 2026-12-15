package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	refreshInterval = time.Minute
	checkTimeout    = 30 * time.Second
)

// Registry holds the agents and knows which of them can be used right now.
type Registry struct {
	agents []Agent // by name

	refreshing chan struct{} // holds one value during a refresh

	mu        sync.RWMutex
	available map[string]bool
}

// NewRegistry checks the agents' names and that each default is one of them.
// All agents count as unavailable until the first Refresh.
func NewRegistry(defaults []string, agents ...Agent) (*Registry, error) {
	r := &Registry{agents: slices.Clone(agents), refreshing: make(chan struct{}, 1), available: map[string]bool{}}
	slices.SortFunc(r.agents, func(a, b Agent) int { return strings.Compare(a.Name(), b.Name()) })
	var errs []error
	var names []string
	for i, a := range r.agents {
		names = append(names, a.Name())
		if a.Name() == "" {
			errs = append(errs, fmt.Errorf("agent %T has no name", a))
		} else if i > 0 && r.agents[i-1].Name() == a.Name() {
			errs = append(errs, fmt.Errorf("two agents are named %q", a.Name()))
		}
	}
	for _, name := range defaults {
		if _, ok := r.Get(name); !ok {
			errs = append(errs, fmt.Errorf("unknown default agent %q; the agents are %v", name, names))
		}
	}
	return r, errors.Join(errs...)
}

// Get returns an agent by name, whether or not it is available.
func (r *Registry) Get(name string) (Agent, bool) {
	for _, a := range r.agents {
		if a.Name() == name && name != "" {
			return a, true
		}
	}
	return nil, false
}

// Status is an agent's name and availability.
type Status struct {
	Name      string
	Available bool
	TestOnly  bool
}

// TestOnly identifies agents that produce placeholder work. Ordinary agents
// need no extra methods.
func (r *Registry) TestOnly(name string) bool {
	a, _ := r.Get(name)
	return testOnly(a)
}

func testOnly(a Agent) bool {
	t, ok := a.(interface{ TestOnly() bool })
	return ok && t.TestOnly()
}

// List returns all agents by name. It never waits for a check.
func (r *Registry) List() []Status {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Status, len(r.agents))
	for i, a := range r.agents {
		out[i] = Status{Name: a.Name(), Available: r.available[a.Name()], TestOnly: testOnly(a)}
	}
	return out
}

// Available reports whether an agent could be used at the last check.
func (r *Registry) Available(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.available[name]
}

// Refresh checks all agents at once and returns when every check is done. Each
// result counts as soon as it is known.
func (r *Registry) Refresh(ctx context.Context) {
	// One at a time, so that an older check never replaces a newer one.
	select {
	case r.refreshing <- struct{}{}:
		defer func() { <-r.refreshing }()
	case <-ctx.Done():
		return
	}
	var wg sync.WaitGroup
	for _, a := range r.agents {
		wg.Go(func() {
			checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
			defer cancel()
			ok := safelyAvailable(checkCtx, a)
			if ctx.Err() != nil {
				return // the check was cut short and says nothing
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			r.available[a.Name()] = ok
		})
	}
	wg.Wait()
}

// safelyAvailable counts an agent whose check panics as unavailable.
func safelyAvailable(ctx context.Context, a Agent) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return a.Available(ctx)
}

// KeepFresh repeats Refresh every minute until the context ends, so that
// installing an agent or logging in is noticed without a restart.
func (r *Registry) KeepFresh(ctx context.Context) {
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.Refresh(ctx)
		}
	}
}
