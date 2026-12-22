// Package proxy is the gateway's HTTP handler: same-protocol forwarding for openai and anthropic.
// Port of the single-platform path of Rust aidog_core/src/gateway/proxy/{handler,forward,finish}.rs.
// Protocol conversion, routing, retries, middleware and billing are not here yet.
package proxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/proxylog"
)

const maxRequestBody = 10 << 20

type Server struct {
	d      *db.DB
	logs   *proxylog.Writer
	client *http.Client
}

type connectTimeout struct{}

func New(d *db.DB) *Server {
	t := &http.Transport{
		// Compression is negotiated by hand so the client's Accept-Encoding passes through.
		DisableCompression:  true,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialer := net.Dialer{KeepAlive: 30 * time.Second}
			dialer.Timeout, _ = ctx.Value(connectTimeout{}).(time.Duration)
			return dialer.DialContext(ctx, network, addr)
		},
	}
	return &Server{d: d, logs: proxylog.New(d), client: &http.Client{Transport: t}}
}

// Close flushes the log queue. Call after the HTTP server has stopped.
func (s *Server) Close() { s.logs.Close() }

// setting decodes the JSON value of setting scope/key into v; v keeps its value when absent or invalid.
func setting(d *db.DB, scope, key string, v any) {
	var raw string
	err := d.Main.Read.QueryRow("SELECT value FROM setting WHERE scope = ? AND key = ? AND deleted_at = 0", scope, key).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), v)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn("read setting", "scope", scope, "key", key, "error", err)
	}
}

// call is one proxied request.
type call struct {
	s        *Server
	w        http.ResponseWriter
	r        *http.Request
	start    time.Time
	log      proxylog.Log
	settings proxylog.Settings
}

func (c *call) put() { c.s.logs.Put(c.log, c.settings) }

func (c *call) elapsed() int64 { return time.Since(c.start).Milliseconds() }

// finish writes the terminal log row.
func (c *call) finish(status int) {
	c.log.StatusCode, c.log.Done, c.log.DurationMs = int64(status), true, c.elapsed()
	c.put()
}

// reply ends the request with a body produced by the proxy itself.
func (c *call) reply(status int, contentType, body string) {
	c.w.Header().Set("content-type", contentType)
	c.w.WriteHeader(status)
	_ = http.NewResponseController(c.w).Flush() // chunked, as Rust
	_, _ = io.WriteString(c.w, body)
}

// fail logs and answers a request that never got a usable upstream response.
func (c *call) fail(status int, logged, answer string) {
	c.log.ResponseBody = logged
	c.finish(status)
	c.reply(status, "text/plain; charset=utf-8", answer)
}

func requestURL(r *http.Request) string {
	uri := r.URL.RequestURI()
	if path, query, ok := strings.Cut(uri, "?"); ok {
		parts := strings.Split(query, "&")
		for i, p := range parts {
			if k, _, ok := strings.Cut(p, "="); ok && (k == "api_key" || k == "key") {
				parts[i] = k + "=[REDACTED]"
			}
		}
		uri = path + "?" + strings.Join(parts, "&")
	}
	return "https://" + r.Host + uri
}

func sessionKey(body map[string]any, h http.Header) string {
	if uid := str(object(body["metadata"])["user_id"]); uid != "" {
		if i := strings.LastIndex(uid, "session_"); i >= 0 {
			tail := uid[i+len("session_"):]
			n := 0
			for n < len(tail) && (tail[n] == '-' || isHex(tail[n])) {
				n++
			}
			if n > 0 {
				return tail[:n]
			}
		}
	}
	for _, v := range []any{body["session_id"], object(body["metadata"])["session_id"]} {
		if s := str(v); s != "" {
			return firstRunes(s, userAgentMax)
		}
	}
	return firstRunes(header(h, "x-session-id"), userAgentMax)
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := &call{s: s, w: w, r: r, start: time.Now()}
	setting(s.d, "proxy", "logging", &c.settings)
	now := c.start.UnixMilli()
	ua := header(r.Header, "user-agent")
	headers := r.Header.Clone()
	headers.Set("host", r.Host)
	path := r.URL.Path
	c.log = proxylog.Log{
		ID: uuid4(), CreatedAt: now, UpdatedAt: now, Attempts: "[]",
		Client: detectClient(ua), UserAgent: firstRunes(ua, userAgentMax),
		RequestClass:      hint(r.Header, "x-claude-code-request-class", 64),
		AgentType:         hint(r.Header, "x-claude-code-agent-type", 64),
		PromptID:          hint(r.Header, "x-claude-code-prompt-id", 64),
		SessionID:         hint(r.Header, "x-claude-code-session-id", 64),
		AgentID:           hint(r.Header, "x-claude-code-agent-id", 64),
		ParentAgentID:     hint(r.Header, "x-claude-code-parent-agent-id", 64),
		Compaction:        hint(r.Header, "x-claude-code-compaction", 64),
		ContextCompacted:  hint(r.Header, "x-claude-code-context-compacted", 64),
		PrevToolDurations: cut(percentDecode(hint(r.Header, "x-claude-code-prev-tool-durations", 1<<20), false), 4096),
		RequestHeaders:    logHeaders(headers, true),
		RequestURL:        requestURL(r),
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	r.Body = http.NoBody
	if err != nil {
		c.fail(400, "read body error: "+err.Error(), "读取请求体: "+err.Error())
		return
	}
	if c.settings.LogUserRequest {
		c.log.RequestBody = strings.ToValidUTF8(string(raw), "?")
	}
	value, parsed := parseValue(raw)
	body := object(value)
	c.log.Model = str(body["model"])
	c.log.SessionKey = sessionKey(body, r.Header)
	c.put()

	g, token, ok := s.resolveGroup(r)
	if !ok {
		msg := "未匹配到分组"
		if token != "" {
			msg = "no matching group for token '[REDACTED]' or path '" + path + "'"
		}
		c.log.UserResponseHeaders = `{"content-type":"text/plain; charset=utf-8"}`
		c.log.UserResponseBody = msg
		c.finish(404)
		c.reply(404, "text/plain; charset=utf-8", msg)
		return
	}
	r.Header.Del("x-aidog-group")
	c.log.GroupKey = g.key

	var protocol, apiPath string
	switch p := strings.TrimRight(path, "/"); {
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/chat/completions"):
		protocol, apiPath = "openai", "/chat/completions"
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/messages"):
		protocol, apiPath = "anthropic", "/v1/messages"
	default:
		c.fail(501, "endpoint not ported yet", "endpoint not ported yet: "+path)
		return
	}
	c.log.SourceProtocol = protocol
	c.put()
	if !parsed || body == nil {
		c.fail(400, "parse request json error: invalid JSON", "JSON 解析失败: invalid JSON")
		return
	}
	stream, _ := body["stream"].(bool)
	c.log.IsStream = stream

	p, err := s.platform(g.id)
	if err != nil {
		c.fail(503, "route error: "+err.Error(), "路由: "+err.Error())
		return
	}
	c.forward(g, p, protocol, apiPath, body, stream)
}

// cut limits s to n bytes without splitting a rune.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
