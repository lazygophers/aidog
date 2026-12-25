package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDrainGate(t *testing.T) {
	g := newGate()
	release, ok := g.admit()
	if !ok || g.inflight() != 1 {
		t.Fatal("not admitted")
	}
	if !g.begin() || g.begin() {
		t.Error("only the first begin counts")
	}
	if _, ok := g.admit(); ok {
		t.Error("admitted while draining")
	}
	short, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if g.wait(short) == nil {
		t.Error("wait returned with a request in flight")
	}
	done := make(chan error, 1)
	go func() { done <- g.wait(context.Background()) }()
	release()
	release()
	select {
	case err := <-done:
		if err != nil || g.inflight() != 0 {
			t.Error(err, g.inflight())
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not return")
	}
	if !g.abort() || g.abort() {
		t.Error("only the first abort counts")
	}
	if _, ok := g.admit(); !ok {
		t.Error("not admitted after abort")
	}
}

func TestDrainingRefusesProxyRequestsOnly(t *testing.T) {
	_, s, _ := fixture(t, "openai", "", func(http.ResponseWriter, *http.Request) {})
	front := httptest.NewServer(s)
	defer front.Close()
	BeginDrain()
	defer AbortDrain()
	get := func(path string) (int, string, string) {
		resp, err := http.Get(front.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("content-type"), string(b)
	}
	status, kind, body := get("/v1/models")
	if status != 503 || kind != "application/json" || body != `{"error":{"message":"kernel is updating, retry after restart","type":"updating"}}` {
		t.Errorf("proxy request: %d %s %s", status, kind, body)
	}
	if status, _, _ := get("/proxy"); status != 200 {
		t.Errorf("health: %d", status)
	}
}
