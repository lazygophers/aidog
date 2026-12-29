package mgmt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
)

func fixture(t *testing.T) (*db.DB, *Server, *httptest.Server) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("CODEX_HOME", "")    // commands write config files: keep them inside HOME
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	s := New(d)
	front := httptest.NewServer(s)
	t.Cleanup(front.Close)
	return d, s, front
}

var client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type answer struct {
	status int
	header http.Header
	body   string
}

func do(t *testing.T, method, url, body string, header ...string) answer {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == "POST" {
		req.Header.Set("content-type", "application/json")
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, resp.Header, string(b)}
}

func want(t *testing.T, what string, got answer, status int, body string) {
	t.Helper()
	if got.status != status || got.body != body {
		t.Errorf("%s = %d %q, want %d %q", what, got.status, got.body, status, body)
	}
}

func TestCommandsAndArguments(t *testing.T) {
	_, _, f := fixture(t)
	rpc := f.URL + "/api/rpc/"
	want(t, "get default", do(t, "POST", rpc+"kernel_settings_get", "{}"), 200, `{"api_enabled":true,"auth_token":""}`)
	want(t, "unknown", do(t, "POST", rpc+"nope", "{}"), 404, "")
	want(t, "content type", do(t, "POST", rpc+"kernel_settings_get", "{}", "content-type", "text/plain"), 415,
		"Expected request with `Content-Type: application/json`")
	want(t, "syntax", do(t, "POST", rpc+"kernel_settings_get", ""), 400,
		"Failed to parse the request body as JSON: EOF while parsing a value at line 1 column 0")
	want(t, "missing", do(t, "POST", rpc+"kernel_settings_set", "{}"), 400,
		`"invalid args `+"`settings`"+`: invalid type: null, expected struct KernelSettings"`)
	want(t, "limit type", do(t, "POST", rpc+"api_call_log_list", `{"limit":"5"}`), 400,
		`"invalid args `+"`limit`"+`: invalid type: string \"5\", expected i64"`)
	got := do(t, "POST", rpc+"export_to_file", "{}")
	if got.status != 403 || !strings.Contains(got.body, `"error":"exports_secret_forbidden"`) {
		t.Errorf("export = %d %q", got.status, got.body)
	}
	got = do(t, "GET", rpc+"kernel_settings_get", "")
	if got.status != 405 || got.header.Get("allow") != "POST" {
		t.Errorf("GET rpc = %d allow %q", got.status, got.header.Get("allow"))
	}
}

func TestAuthLoginAndSecrets(t *testing.T) {
	d, _, f := fixture(t)
	rpc := f.URL + "/api/rpc/"
	want(t, "set", do(t, "POST", rpc+"kernel_settings_set", `{"settings":{"auth_token":"s3cret"}}`), 200, "null")
	want(t, "no credential", do(t, "POST", rpc+"kernel_settings_get", "{}"), 401, `"unauthorized"`)
	bearer := []string{"authorization", "Bearer s3cret"}
	want(t, "masked", do(t, "POST", rpc+"kernel_settings_get", "{}", bearer...), 200, `{"api_enabled":true,"auth_token":"***"}`)
	want(t, "keep", do(t, "POST", rpc+"kernel_settings_set", `{"settings":{"api_enabled":true,"auth_token":"***"}}`, bearer...), 200, "null")
	var stored string
	if err := d.Main.Read.QueryRow("SELECT value FROM setting WHERE scope='kernel' AND key='settings'").Scan(&stored); err != nil || stored != `{"api_enabled":true,"auth_token":"s3cret"}` {
		t.Errorf("stored %q %v", stored, err)
	}

	page := do(t, "GET", f.URL+"/ui/", "")
	if page.status != 401 || !strings.HasPrefix(page.body, "<!doctype html>") || page.header.Get("cache-control") != "no-store" {
		t.Errorf("ui without credential = %d %v", page.status, page.header)
	}
	form := []string{"content-type", "application/x-www-form-urlencoded"}
	bad := do(t, "POST", f.URL+"/ui/login", "token=nope", form...)
	if bad.status != 401 || !strings.Contains(bad.body, "口令不正确") {
		t.Errorf("bad login = %d", bad.status)
	}
	ok := do(t, "POST", f.URL+"/ui/login", "token=s3cret", form...)
	// HMAC-SHA256("s3cret", "aidog-ui-session")
	cookie := ok.header.Get("set-cookie")
	if ok.status != 303 || ok.header.Get("location") != "/ui/" || cookie != "aidog_ui_session="+sessionValue("s3cret")+"; HttpOnly; SameSite=Strict; Path=/" || len(sessionValue("s3cret")) != 64 {
		t.Errorf("login = %d %q", ok.status, cookie)
	}
	session, _, _ := strings.Cut(cookie, ";")
	if got := do(t, "POST", rpc+"kernel_settings_get", "{}", "cookie", "a=1; "+session); got.status != 200 {
		t.Errorf("cookie = %d", got.status)
	}
	redirect := do(t, "GET", f.URL+"/ui?x=1", "", bearer...)
	if redirect.status != 308 || redirect.header.Get("location") != "/ui/?x=1" {
		t.Errorf("redirect = %d %q", redirect.status, redirect.header.Get("location"))
	}
}

func TestDisabledAndNonLoopback(t *testing.T) {
	_, s, f := fixture(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/rpc/kernel_settings_get", strings.NewReader("{}"))
	req.RemoteAddr = "192.168.1.9:5000"
	s.ServeHTTP(rec, req)
	if rec.Code != 403 || rec.Body.Len() != 0 {
		t.Errorf("non-loopback = %d %q", rec.Code, rec.Body)
	}
	rpc := f.URL + "/api/rpc/"
	list := do(t, "POST", rpc+"api_call_log_list", "{}")
	want(t, "rejected call not logged", list, 200, "[]")
	do(t, "POST", rpc+"kernel_settings_set", `{"settings":{"api_enabled":false}}`)
	want(t, "disabled", do(t, "POST", rpc+"kernel_settings_get", "{}"), 404,
		`{"error":"management_api_disabled","message":"管理接口未启用（设置 → API 中打开）"}`)
}

func TestCallLog(t *testing.T) {
	d, _, f := fixture(t)
	rpc := f.URL + "/api/rpc/"
	do(t, "POST", rpc+strings.Repeat("a", 70), "{}", "user-agent", strings.Repeat("u", 210), "x-aidog-source", "settings-test")
	got := do(t, "POST", rpc+"middleware_redaction_list", "{}")
	if got.header.Get("cache-control") != "no-store" {
		t.Errorf("redaction command without no-store: %v", got.header)
	}
	var cmd, ua, source string
	var status, success int
	if err := d.Log.Read.QueryRow("SELECT command, user_agent, source, status_code, success FROM api_call_log ORDER BY id LIMIT 1").Scan(&cmd, &ua, &source, &status, &success); err != nil {
		t.Fatal(err)
	}
	if len(cmd) != 64 || len(ua) != 200 || source != "settings_test" || status != 404 || success != 0 {
		t.Errorf("row %q %d %q %d %d", cmd, len(ua), source, status, success)
	}
	list := do(t, "POST", rpc+"api_call_log_list", `{"limit":1}`)
	if list.status != 200 || !strings.Contains(list.body, `"command":"middleware_redaction_list"`) {
		t.Errorf("list = %d %s", list.status, list.body)
	}
}

func TestEventStreams(t *testing.T) {
	_, _, f := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", f.URL+"/api/events", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("content-type") != "text/event-stream" || resp.Header.Get("cache-control") != "no-cache" {
		t.Fatalf("sse = %d %v", resp.StatusCode, resp.Header)
	}
	ws, _, err := websocket.Dial(ctx, f.URL+"/api/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"subscribe":"sessions"}`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	appctx.Publish("other", 1)
	appctx.Publish("sessions", map[string]any{"session_key": "s1"})
	_, msg, err := ws.Read(ctx)
	if err != nil || string(msg) != `{"data":{"session_key":"s1"},"topic":"sessions"}` {
		t.Errorf("ws = %s %v", msg, err)
	}
	want := "event: other\ndata: 1\n\nevent: sessions\ndata: {\"session_key\":\"s1\"}\n\n"
	buf := make([]byte, len(want))
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != want {
		t.Errorf("sse = %q %v", buf, err)
	}
	got := do(t, "GET", f.URL+"/api/ws", "")
	wantUpgrade := "Connection header did not include 'upgrade'"
	if got.status != 400 || got.body != wantUpgrade {
		t.Errorf("plain ws = %d %q", got.status, got.body)
	}
}

func TestDirUI(t *testing.T) {
	_, s, f := fixture(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<index>"), 0o644)
	os.WriteFile(filepath.Join(dir, "assets", "a.js"), []byte("js"), 0o644)
	want(t, "no ui", do(t, "GET", f.URL+"/ui/", ""), 404, "")
	s.UI = DirUI(dir)
	for path, body := range map[string]string{"/ui/": "<index>", "/ui/assets/a.js": "js", "/ui/settings/api": "<index>", "/ui/%2e%2e/%2e%2e/etc/hosts": "<index>"} {
		want(t, path, do(t, "GET", f.URL+path, ""), 200, body)
	}
	if ct := do(t, "GET", f.URL+"/ui/assets/a.js", "").header.Get("content-type"); ct != "text/javascript" {
		t.Errorf("content-type %q", ct)
	}
}
