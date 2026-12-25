package proxy

// The fixed routes in front of the gateway, as Rust gateway/proxy/mod.rs::build_router:
// group-info, notify, HTTP MCP and the health endpoints; everything else is proxied.

import (
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

const healthBody = `{"service":"aidog","ok":true}`

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer applog.Bind("")() // one trace id for the request's log lines
	t := &tracked{ResponseWriter: w}
	defer t.recoverPanic(r)
	w = t
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	// The management interface comes before group resolution; absolute-form requests are proxied.
	if !r.URL.IsAbs() && mgmt.Matches(r.URL.EscapedPath()) {
		s.Admin.ServeHTTP(w, r)
		return
	}
	switch r.URL.Path {
	case "/api/group-info":
		if r.Method != http.MethodPost {
			notAllowed(w, "POST")
			return
		}
		s.groupInfo(w, r)
	case "/api/notify":
		if r.Method != http.MethodPost {
			notAllowed(w, "POST")
			return
		}
		s.notify(w, r)
	case "/mcp":
		switch {
		case r.Method == http.MethodPost:
			s.mcp(w, r)
		case get:
			// No server push stream (Streamable HTTP allows 405).
			w.WriteHeader(http.StatusMethodNotAllowed)
		default:
			notAllowed(w, "POST,GET,HEAD")
		}
	case "/":
		if !get {
			notAllowed(w, "GET,HEAD")
			return
		}
		if strings.Contains(r.Header.Get("accept"), "text/html") {
			w.Header().Set("location", "/ui")
			w.WriteHeader(http.StatusFound)
			return
		}
		health(w)
	case "/proxy":
		if !get {
			notAllowed(w, "GET,HEAD")
			return
		}
		health(w)
	default:
		s.proxy(w, r)
	}
}

// notAllowed is axum's answer for a known path with another method.
func notAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("allow", allow)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func health(w http.ResponseWriter) {
	w.Header().Set("content-type", "application/json")
	_, _ = io.WriteString(w, healthBody)
}

// loopback reports whether the request comes from this machine; the local endpoints answer 403 otherwise.
func loopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// bearer is the trimmed value after "Bearer " (case-sensitive, as Rust strip_prefix).
func bearer(r *http.Request) string {
	v, ok := strings.CutPrefix(r.Header.Get("authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func isHello(path string) bool { return strings.HasSuffix(strings.TrimRight(path, "/"), "/api/hello") }

func isModels(path string) bool { return strings.HasSuffix(strings.TrimRight(path, "/"), "/models") }

func isEmbedding(path string) bool {
	return strings.HasSuffix(strings.TrimRight(path, "/"), "/embeddings")
}

func isRerank(path string) bool { return strings.HasSuffix(strings.TrimRight(path, "/"), "/rerank") }

// hostURL is scheme://host + path?query as Rust build_url_from_host ("" without a Host).
func hostURL(r *http.Request) string {
	if strings.TrimSpace(r.Host) == "" {
		return r.URL.RequestURI()
	}
	return "https://" + strings.TrimSpace(r.Host) + r.URL.RequestURI()
}

// hello answers Claude Code's connection probe and records it in request_log (kind probe).
func (c *call) hello() {
	c.log.SourceProtocol = "probe"
	c.log.RequestURL = hostURL(c.r)
	c.log.StatusCode, c.log.UpstreamStatusCode = 200, 200
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.log.UserResponseBody, c.log.ResponseBody = healthBody, healthBody
	c.log.Done = true
	c.log.DurationMs = c.elapsed()
	proxylog.WriteRequestLog(c.s.d, c.log, c.settings)
	appctx.Emit("proxy-log-updated", 0)
	c.w.Header().Set("content-type", "application/json")
	chunked(c.w)
	_, _ = io.WriteString(c.w, healthBody)
}

// chunked sends the headers now: answers of the proxy handler go out chunked, as Rust streams them.
func chunked(w http.ResponseWriter) {
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
}

// requestHeaders is the request_headers column: the custom key channels are redacted too.
func requestHeaders(r *http.Request, custom []string) string {
	h := r.Header.Clone()
	h.Set("host", r.Host)
	for _, n := range custom {
		if vs := h.Values(n); len(vs) > 0 {
			for i, v := range vs {
				vs[i] = redactValue(v)
			}
		}
	}
	return logHeaders(h, true)
}

// passthroughFirst returns the group's first candidate when it is a passthrough platform.
// A whitelist refusal of the whole group is returned as the failure; other failures are no.
func (c *call) passthroughFirst(g group, model string, gate *router.Client) (*router.Platform, *router.Snapshot, *router.Fail) {
	q := router.Query{Group: g.Group, Model: model, Kind: router.Chat, Settings: router.DefaultSettings()}
	router.Setting(c.s.d, "scheduling", "settings", &q.Settings)
	q.Plugin = c.pluginHook()
	res, fail := c.s.routes.Select(&q, nil)
	if fail != nil || len(res.Routes) == 0 || res.Routes[0].Platform.Type != "passthrough" {
		return nil, nil, nil
	}
	q.Client = gate
	res, fail = c.s.routes.Select(&q, nil)
	if fail != nil {
		if fail.Reason == router.FailClient || fail.Reason == router.FailClientMixed {
			return nil, nil, fail
		}
		return nil, nil, nil
	}
	if p := res.Routes[0].Platform; p.Type == "passthrough" {
		return &p, &res.Routing, nil
	}
	return nil, nil, nil
}

// tryPassthrough relays to the group's passthrough platform when it is first; it reports
// whether the request was answered.
func (c *call) tryPassthrough(g group, model string, gate *router.Client) bool {
	p, routing, fail := c.passthroughFirst(g, model, gate)
	if fail != nil {
		c.routeFail(fail)
		return true
	}
	if p == nil {
		return false
	}
	eval := c.elapsed()
	routing.EvalMs = &eval
	c.log.Routing = routing.JSON()
	c.passthroughPlatform(p)
	return true
}

func (c *call) clientGate() *router.Client {
	ua := header(c.r.Header, "user-agent")
	code := detectClient(ua)
	return &router.Client{UA: ua, Code: code, Category: clientCategory(code)}
}
