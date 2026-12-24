package proxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/router"
)

// emitted runs one chat request and returns every event as "name payload", sessions decoded apart.
func emitted(t *testing.T, srv *Server, ch <-chan appctx.Event) (names []string, session map[string]any) {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"x"}]}`))
	req.Header.Set("authorization", "Bearer g")
	req.Header.Set("x-session-id", "sess-1")
	srv.ServeHTTP(httptest.NewRecorder(), req)
	for {
		select {
		case e := <-ch:
			if e.Name == "sessions" {
				_ = json.Unmarshal(e.Payload, &session)
				names = append(names, e.Name)
			} else {
				names = append(names, e.Name+" "+string(e.Payload))
			}
		case <-time.After(300 * time.Millisecond):
			slices.Sort(names)
			return names, session
		}
	}
}

func TestEmitTerminalRateAndRecovery(t *testing.T) {
	installShell()
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":11,"completion_tokens":7}}`))
	})
	if _, err := d.Platform.Write.Exec(`UPDATE platform SET status='auto_disabled', auto_disabled_until=0, extra='{"rate_limits":{"rpm":100}}'`); err != nil {
		t.Fatal(err)
	}
	ch, cancel := appctx.Subscribe()
	defer cancel()
	names, session := emitted(t, srv, ch)
	// rate: occupy, settle, release; proxy-log-updated: recovery and the terminal row; tray: billing and the row.
	eq(t, "events", strings.Join(names, ","), "proxy-log-updated 1,proxy-log-updated 1,rate-occupancy-updated null,rate-occupancy-updated null,rate-occupancy-updated null,sessions,tray-refresh null,tray-refresh null")
	for k, want := range map[string]any{"session_key": "sess-1", "group_key": "g", "input_tokens": 11.0, "output_tokens": 7.0, "cache_tokens": 0.0} {
		if session[k] != want {
			t.Errorf("sessions %s = %v, want %v", k, session[k], want)
		}
	}
	for _, k := range []string{"client", "session_id", "est_cost", "ts", "request_id"} {
		if _, ok := session[k]; !ok {
			t.Errorf("sessions payload without %s: %v", k, session)
		}
	}

	if _, err := d.Main.Write.Exec(`INSERT INTO setting (scope, key, value) VALUES ('global', 'workbench_enabled', 'false')`); err != nil {
		t.Fatal(err)
	}
	router.InvalidateSettings(d)
	if names, _ := emitted(t, srv, ch); slices.Contains(names, "sessions") {
		t.Errorf("sessions emitted with the feature off: %v", names)
	}
}

func TestEmitCensorshipDisable(t *testing.T) {
	installShell()
	_, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"type":"censorship_blocked","message":"no"}}`))
	})
	ch, cancel := appctx.Subscribe()
	defer cancel()
	names, _ := emitted(t, srv, ch)
	got := 0
	for _, n := range names {
		if n == "proxy-log-updated 1" {
			got++
		}
	}
	if got != 2 {
		t.Errorf("want disable + terminal row, got %v", names)
	}
}
