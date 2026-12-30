package proxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
)

type eventShell struct{}

func (eventShell) Emit(event string, payload any) { appctx.Publish(event, payload) }
func (eventShell) ShowPopup(_, _ string) bool     { return false }

var installShell = sync.OnceFunc(func() { appctx.Install(eventShell{}) })

// Management paths are answered before group resolution, and the hello probe and billing emit.
func TestManagementRouteAndEvents(t *testing.T) {
	installShell()
	_, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":11,"completion_tokens":7}}`))
	})
	ch, cancel := appctx.Subscribe()
	defer cancel()
	seen := map[string]string{}
	wait := func(name string) {
		t.Helper()
		for end := time.After(3 * time.Second); seen[name] == ""; {
			select {
			case e := <-ch:
				seen[e.Name] = string(e.Payload)
			case <-end:
				t.Errorf("no %s event, got %v", name, seen)
				return
			}
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/rpc/kernel_settings_get", strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("content-type", "application/json")
	srv.ServeHTTP(rec, req)
	eq(t, "rpc", rec.Body.String(), `{"api_enabled":true,"auth_token":""}`)
	post(t, srv, "/proxy/api/hello", "", "")
	wait("proxy-log-updated")
	eq(t, "hello payload", seen["proxy-log-updated"], "0")
	post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[{"role":"user","content":"x"}]}`)
	wait("tray-refresh")
	eq(t, "tray payload", seen["tray-refresh"], "null")
}
