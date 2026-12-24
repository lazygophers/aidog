package proxy

import (
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// With one CPU slot, two requests must both reach the upstream at once: the slot is given back before
// the upstream call, not held for the whole request.
func TestCPUSlotFreedBeforeUpstream(t *testing.T) {
	both := make(chan struct{})
	var mu sync.Mutex
	arrived := 0
	_, srv, _ := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if arrived++; arrived == 2 {
			close(both)
		}
		mu.Unlock()
		select {
		case <-both:
		case <-time.After(3 * time.Second):
			w.WriteHeader(400) // not retried: a retry would count as the second arrival
			return
		}
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `{"type":"message","model":"m","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":1,"output_tokens":1}}`)
	})
	srv.cpu = make(chan struct{}, 1)
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range status {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status[i], _, _ = post(t, srv, "/v1/messages", "g", `{"model":"m","messages":[]}`)
		}()
	}
	wg.Wait()
	if status[0] != 200 || status[1] != 200 {
		t.Fatalf("status %v: the second request did not reach the upstream while the first waited", status)
	}
	if n := len(srv.cpu); n != 0 {
		t.Fatalf("%d slot(s) still held after the requests ended", n)
	}
}

// A request that ends before any upstream call still gives its slot back.
func TestCPUSlotFreedOnEarlyEnd(t *testing.T) {
	_, srv, _ := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) {})
	srv.cpu = make(chan struct{}, 1)
	for range 2 {
		if status, _, _ := post(t, srv, "/v1/messages", "nope", `{"model":"m","messages":[]}`); status != 404 {
			t.Fatalf("status %d", status)
		}
	}
	if n := len(srv.cpu); n != 0 {
		t.Fatalf("%d slot(s) still held", n)
	}
}
