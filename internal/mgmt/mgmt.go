// Package mgmt is the management interface on the proxy port: /api/rpc/<command>, /api/events,
// /api/ws and /ui. Port of Rust gateway/proxy/management.rs and the aidog_rpc crate.
package mgmt

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// Server answers the management paths.
type Server struct {
	// UI serves /ui/* (path already stripped of /ui); nil means no web UI.
	UI       http.Handler
	// Routes are the kernel-only paths under /api/rpc/; nil outside the kernel.
	Routes   map[string]Route
	d        *db.DB
	commands map[string]Command
}

// New builds the interface over d.
func New(d *db.DB) *Server {
	s := &Server{d: d, commands: map[string]Command{}}
	for _, c := range commands(d) {
		s.commands[c.Name] = c
	}
	return s
}

// allowed lists the methods of an escaped path, "" when the path is not one of ours.
func allowed(path string) string {
	switch {
	case len(path) > len("/api/rpc/") && strings.HasPrefix(path, "/api/rpc/"):
		return "POST"
	case path == "/ui/login":
		return "GET,HEAD,POST"
	case path == "/api/events", path == "/api/ws", path == "/ui", strings.HasPrefix(path, "/ui/"):
		return "GET,HEAD"
	}
	return ""
}

// Matches reports whether the escaped path belongs to the interface.
func Matches(path string) bool { return allowed(path) != "" }

// response is what a gated request is answered with; stream writes it itself.
type response struct {
	status int
	header map[string]string
	body   []byte
	stream func(http.ResponseWriter)
}

func jsonResponse(status int, body string) response {
	return response{status: status, header: map[string]string{"content-type": "application/json"}, body: []byte(body)}
}

func textResponse(status int, body string) response {
	return response{status: status, header: map[string]string{"content-type": "text/plain; charset=utf-8"}, body: []byte(body)}
}

// head is the first value of a header; a value with other than visible ASCII counts as absent, as Rust to_str.
func head(r *http.Request, name string) string {
	v := r.Header.Get(name)
	for i := range len(v) {
		if v[i] != '\t' && (v[i] < 32 || v[i] > 126) {
			return ""
		}
	}
	return v
}

// truncate keeps the first n characters.
func truncate(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// ServeHTTP gates and answers one request and records it in api_call_log.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.EscapedPath()
	allow := allowed(path)
	if allow == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !strings.Contains(","+allow+",", ","+r.Method+",") {
		w.Header().Set("allow", allow)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		// Not recorded: anyone on the LAN could flood the table.
		slog.Warn("management: non-loopback request rejected", "peer", r.RemoteAddr)
		w.WriteHeader(http.StatusForbidden)
		return
	}
	start := time.Now()
	command, isCommand := strings.CutPrefix(path, "/api/rpc/")
	switch {
	case isCommand:
		command = truncate(command, 64)
	case path == "/api/events":
		command, isCommand = "events", true
	}
	ua := truncate(head(r, "user-agent"), 200)
	source := "third_party"
	if head(r, "x-aidog-source") == "settings-test" {
		source = "settings_test"
	}
	resp := s.gate(w, r, path)
	if isCommand {
		if command == "middleware_redaction_list" || command == "middleware_redaction_transform" {
			w.Header().Set("cache-control", "no-store")
		}
		if err := db.InsertApiCallLog(s.d, command, resp.status, time.Since(start).Milliseconds(), ua, source); err != nil {
			slog.Warn("management: write api_call_log failed", "error", err)
		}
	}
	if resp.stream != nil {
		resp.stream(w)
		return
	}
	for k, v := range resp.header {
		if w.Header().Get(k) == "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(resp.status)
	_, _ = w.Write(resp.body)
}

// gate applies the switch and the credential, then routes.
func (s *Server) gate(w http.ResponseWriter, r *http.Request, path string) response {
	settings := LoadKernelSettings(s.d)
	if !settings.APIEnabled {
		return jsonResponse(404, `{"error":"management_api_disabled","message":"管理接口未启用（设置 → API 中打开）"}`)
	}
	isUI := path == "/ui" || strings.HasPrefix(path, "/ui/")
	if token := settings.AuthToken; strings.TrimSpace(token) != "" {
		if path == "/ui/login" && r.Method == http.MethodPost {
			return login(r, token)
		}
		if !authorized(r, token) {
			slog.Warn("management: bad or missing credential", "path", path)
			if isUI {
				return loginPage(401, false)
			}
			// A valid JSON string: the frontend transport parses every answer.
			return jsonResponse(401, `"unauthorized"`)
		}
	}
	switch {
	case path == "/ui":
		// Without the slash the UI's relative assets would resolve against the root.
		loc := "/ui/"
		if r.URL.RawQuery != "" {
			loc += "?" + r.URL.RawQuery
		}
		return response{status: 308, header: map[string]string{"location": loc}}
	case isUI:
		if s.UI == nil {
			return response{status: 404}
		}
		return s.ui(w, r)
	case path == "/api/events":
		return events(r)
	case path == "/api/ws":
		return socket(r)
	}
	return s.rpc(r, strings.TrimPrefix(path, "/api/rpc/"))
}

const sessionCookie = "aidog_ui_session"

// sessionValue is the login cookie: it holds no password and changes with it.
func sessionValue(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("aidog-ui-session"))
	return hex.EncodeToString(m.Sum(nil))
}

func tokenEqual(presented, token string) bool {
	return hmac.Equal([]byte(sessionValue(presented)), []byte(sessionValue(token)))
}

// authorized accepts the Bearer token or the login cookie.
func authorized(r *http.Request, token string) bool {
	if p, ok := strings.CutPrefix(head(r, "authorization"), "Bearer "); ok && tokenEqual(strings.TrimSpace(p), token) {
		return true
	}
	for _, kv := range strings.Split(head(r, "cookie"), ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(kv), sessionCookie+"="); ok && hmac.Equal([]byte(v), []byte(sessionValue(token))) {
			return true
		}
	}
	return false
}

func loginPage(status int, failed bool) response {
	msg := ""
	if failed {
		msg = `<p style="color:#c0392b">口令不正确</p>`
	}
	html := `<!doctype html><html lang="zh"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>AiDog</title></head>` +
		`<body style="font-family:system-ui,sans-serif;display:flex;justify-content:center;margin-top:20vh">` +
		`<form method="post" action="/ui/login" style="display:flex;flex-direction:column;gap:12px;width:280px">` +
		`<h3>AiDog 管理界面</h3><label>访问口令</label>` +
		`<input type="password" name="token" autofocus autocomplete="current-password" style="padding:8px">` + msg +
		`<button type="submit" style="padding:8px">登录</button></form></body></html>`
	return response{status: status, header: map[string]string{"content-type": "text/html; charset=utf-8", "cache-control": "no-store"}, body: []byte(html)}
}

// login answers POST /ui/login. The password is never logged.
func login(r *http.Request, token string) response {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	if err != nil || len(body) > 4096 {
		return loginPage(400, true)
	}
	if !tokenEqual(formValue(string(body), "token"), token) {
		slog.Warn("management: ui login rejected")
		return loginPage(401, true)
	}
	return response{status: 303, header: map[string]string{
		"location":   "/ui/",
		"set-cookie": sessionCookie + "=" + sessionValue(token) + "; HttpOnly; SameSite=Strict; Path=/",
	}}
}

// formValue is the first value of name in a form body, decoded leniently as Rust form_urlencoded
// (url.ParseQuery rejects semicolons and stray percent signs).
func formValue(body, name string) string {
	decode := func(s string) string {
		s = strings.ReplaceAll(s, "+", " ")
		if !strings.Contains(s, "%") {
			return s
		}
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			if s[i] == '%' && i+2 < len(s) {
				if v, err := url.PathUnescape(s[i : i+3]); err == nil {
					b.WriteString(v)
					i += 2
					continue
				}
			}
			b.WriteByte(s[i])
		}
		return b.String()
	}
	for _, kv := range strings.Split(body, "&") {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		if decode(k) == name {
			return strings.ToValidUTF8(decode(v), "\uFFFD")
		}
	}
	return ""
}
