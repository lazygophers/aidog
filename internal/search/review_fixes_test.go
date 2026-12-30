package search

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestEngineRedirectIsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := engineByID("arxiv").Run(&engineCtx{bases: map[string]string{"arxiv": srv.URL}, timeout: 5 * time.Second}, "q", 10)
	if err == nil || err.Error() != "HTTP 302" {
		t.Fatalf("err=%v", err)
	}
}

func TestKeyedRequestsUseReqwestDefaultHeadersAndBOM(t *testing.T) {
	var seen http.Header
	base := stub(t, func(r stubReq) (int, string) {
		seen = r.header
		return 200, "\ufeff" + `{"results":[{"title":"T","url":"https://u","content":"c"}]}`
	})
	hits := one(t, "tavily", base, "k", "q", -1)
	if len(hits) != 1 || seen.Get("User-Agent") != "" || seen.Get("Accept") != "*/*" {
		t.Fatalf("hits=%v headers=%v", hits, seen)
	}
}

func TestKeyedStopsTryingKeysAfterTimeout(t *testing.T) {
	var calls atomic.Int32
	base := stub(t, func(stubReq) (int, string) {
		calls.Add(1)
		time.Sleep(300 * time.Millisecond)
		return 401, "no"
	})
	cfg := DefaultConfig()
	cfg.Services = map[string][]string{"tavily": {"k1", "k2", "k3"}}
	_, rep := runSource(cfg, Env{Bases: map[string]string{"tavily": base}, Timeout: 100 * time.Millisecond}, "tavily", "q", -1)
	time.Sleep(800 * time.Millisecond)
	if rep.Error == nil || calls.Load() != 1 {
		t.Fatalf("rep=%v calls=%d", rep.Error, calls.Load())
	}
}

func TestDedupKeyLossyMatchesFrozen(t *testing.T) {
	if got := dedupKey("https://a/%FF%FE/"); got != "https://a/\ufffd\ufffd" {
		t.Fatalf("%q", got)
	}
}

func TestSplitURLRejectsBadPort(t *testing.T) {
	for raw, ok := range map[string]bool{"http://a.com:abc/": false, "http://a.com:99999/": false, "http://a.com:80/x": true, "http://a.com:/": true, "http://[::1]:8080/": true} {
		if _, got := splitURL(raw); got != ok {
			t.Errorf("%s: %v", raw, got)
		}
	}
}
