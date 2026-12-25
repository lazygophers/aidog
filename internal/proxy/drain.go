package proxy

// The update drain gate (Rust gateway/proxy/drain.rs): once an update is confirmed new proxy requests
// are refused, and the restart waits for the ones in flight. Process wide, as in Rust.

import (
	"context"
	"io"
	"net/http"
	"sync"
)

type gate struct {
	mu       sync.Mutex
	draining bool
	count    int
	empty    chan struct{} // closed when the last request leaves
}

func newGate() *gate { return &gate{} }

func (g *gate) begin() bool { return g.set(true) }

func (g *gate) abort() bool { return g.set(false) }

// set reports whether the state changed.
func (g *gate) set(draining bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	changed := g.draining != draining
	g.draining = draining
	return changed
}

// admit counts a request in; the returned release may be called more than once.
func (g *gate) admit() (func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.draining {
		return nil, false
	}
	if g.count == 0 {
		g.empty = make(chan struct{})
	}
	g.count++
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.count--; g.count == 0 {
			close(g.empty)
		}
	}), true
}

func (g *gate) inflight() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count
}

// wait blocks until nothing is in flight or ctx ends.
func (g *gate) wait(ctx context.Context) error {
	g.mu.Lock()
	empty, count := g.empty, g.count
	g.mu.Unlock()
	if count == 0 {
		return nil
	}
	select {
	case <-empty:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var drain = newGate()

// BeginDrain refuses new proxy requests from now on; false when already draining.
func BeginDrain() bool { return drain.begin() }

// AbortDrain admits requests again; false when not draining.
func AbortDrain() bool { return drain.abort() }

// Admit counts a proxy request in, false while draining.
func Admit() (func(), bool) { return drain.admit() }

// Inflight is the number of admitted requests still running.
func Inflight() int { return drain.inflight() }

// WaitEmpty blocks until every admitted request has been answered.
func WaitEmpty(ctx context.Context) error { return drain.wait(ctx) }

func refuseUpdating(w http.ResponseWriter) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, `{"error":{"message":"kernel is updating, retry after restart","type":"updating"}}`)
}
