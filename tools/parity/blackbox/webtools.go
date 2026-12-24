package main

// -endpoints: web_search / web_fetch against local fakes (a SearXNG instance and plain pages),
// over HTTP MCP and the gateway takeover, direct and through a fake HTTP proxy. Only loopback:
// the one key service used has no key, so it fails before sending anything.

import (
	"compress/gzip"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

// webFake is the pages + SearXNG server and the HTTP proxy in front of it.
type webFake struct {
	mu         sync.Mutex
	seen       []string
	viaProxy   int
	web, proxy string // 127.0.0.1:port
}

const fakePage = `<!DOCTYPE html><html><head><title>T</title><style>p{color:red}</style><script>var a = "<p>no</p>";</script></head>
<body><h1>Head &amp; Title</h1><p>Hello <a href="http://example.invalid/x">link text</a> &#19990;&#x754c;</p><ul><li>one</li><li>two</li></ul></body></html>`

const fakeSearx = `{"query":"rust","results":[{"title":"  Rust   Lang ","url":"https://www.rust-lang.org/","content":"A language\nempowering everyone"},{"title":"No URL","url":"ftp://x/y","content":"skip"},{"title":"Tokio","url":"https://tokio.rs/","content":"async runtime"}]}`

func (f *webFake) record(line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, line)
}

// describe is the request line and, except for searches (browser headers may differ), the headers.
func describe(who string, r *http.Request) string {
	line := who + " " + r.Method + " " + r.URL.String()
	if r.URL.Path == "/search" {
		return line
	}
	var hs []string
	for k, vs := range r.Header {
		hs = append(hs, strings.ToLower(k)+": "+strings.Join(vs, ","))
	}
	sort.Strings(hs)
	return line + " [" + strings.Join(hs, " | ") + "]"
}

func (f *webFake) page(w http.ResponseWriter, r *http.Request) {
	f.record(describe("web", r))
	w.Header().Set("content-type", "text/html; charset=utf-8")
	switch r.URL.Path {
	case "/search":
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, fakeSearx)
	case "/page":
		io.WriteString(w, fakePage)
	case "/gzip":
		w.Header().Set("content-encoding", "gzip")
		z := gzip.NewWriter(w)
		io.WriteString(z, fakePage)
		z.Close()
	case "/json":
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, `  {"a":"<b>x</b>"}  `)
	default:
		w.WriteHeader(404)
		io.WriteString(w, "gone")
	}
}

// forward relays an absolute-URI request to loopback; CONNECT is recorded and refused.
func (f *webFake) forward(w http.ResponseWriter, r *http.Request) {
	// Start-up fetches (plugin catalog, MCP recommendations) follow the persisted proxy settings and
	// fire only on the side the harness restarts: they are not part of any case.
	if r.Method == http.MethodConnect && (r.Host == "raw.githubusercontent.com:443" || r.Host == "cdn.jsdelivr.net:443") {
		w.WriteHeader(403)
		return
	}
	f.mu.Lock()
	f.viaProxy++
	f.mu.Unlock()
	if r.Method == http.MethodConnect {
		f.record("proxy CONNECT " + r.Host)
		w.WriteHeader(403)
		return
	}
	f.record(describe("proxy", r))
	if r.URL.Scheme != "http" || r.URL.Hostname() != "127.0.0.1" {
		w.WriteHeader(403)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Connection")
	if out.Header.Get("User-Agent") == "" {
		out.Header.Set("User-Agent", "")
	}
	resp, err := (&http.Transport{DisableCompression: true, DisableKeepAlives: true}).RoundTrip(out)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	defer resp.Body.Close()
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func startWebFake() (*webFake, error) {
	f := &webFake{}
	for _, s := range []struct {
		addr *string
		h    http.HandlerFunc
	}{{&f.web, f.page}, {&f.proxy, f.forward}} {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		*s.addr = lis.Addr().String()
		go http.Serve(lis, s.h)
	}
	return f, nil
}

func (f *webFake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	head := fmt.Sprintf("web requests=%d via http proxy=%d", len(f.seen)-f.viaProxy, f.viaProxy)
	fmt.Println("state:", head)
	out := append([]string{head}, f.seen...)
	f.seen, f.viaProxy = nil, 0
	return out
}

// cases returns the web tool requests and the settings written before each of them.
func (f *webFake) cases() ([]harness.Request, map[string][][3]string) {
	base := "http://" + f.web
	host, portStr, _ := net.SplitHostPort(f.proxy)
	port, _ := strconv.Atoi(portStr)
	var reqs []harness.Request
	before := map[string][][3]string{}
	tools := func(format, sources string) [3]string {
		return [3]string{"mcp_tools", "settings", fmt.Sprintf(`{"search":{"sources":[%s],"mode":"sequential","searxng_base_urls":["%s"]},"fetch":{"enabled":true,"format":"%s"}}`, sources, base, format)}
	}
	proxy := func(others bool, noProxy string) [3]string {
		return [3]string{"proxy", "proxy_client", fmt.Sprintf(`{"proxy_type":"http","host":"%s","port":%d,"others_enabled":%v,"no_proxy":"%s"}`, host, port, others, noProxy)}
	}
	add := func(r harness.Request, settings ...[3]string) {
		r.Method = "POST"
		before[r.Name] = settings
		reqs = append(reqs, r)
	}
	mcp := func(name, tool string, args map[string]any, settings ...[3]string) {
		add(harness.Request{Name: "nolog:" + name, Path: "/mcp", Headers: map[string]string{"authorization": "Bearer e-emb", "user-agent": "bbox/1.0"},
			Body: map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}}}, settings...)
	}
	fetch := func(name, url string, settings ...[3]string) {
		mcp(name, "web_fetch", map[string]any{"url": url}, settings...)
	}
	takeover := func(name, kind, text string, stream bool, blocked []any, settings ...[3]string) {
		tool := map[string]any{"type": kind + "_20250305", "name": kind}
		if blocked != nil {
			tool["blocked_domains"] = blocked
		}
		add(harness.Request{Name: "nolog:" + name, Path: "/v1/messages",
			Headers: map[string]string{"authorization": "Bearer e-web", "user-agent": "bbox/1.0", "anthropic-version": "2023-06-01"},
			Body: map[string]any{"model": "claude-x", "max_tokens": 16, "stream": stream, "tools": []any{tool},
				"messages": []any{map[string]any{"role": "user", "content": text}}}}, settings...)
	}
	md, searx := tools("markdown", `"searxng"`), `"tavily","searxng"`

	mcp("mcp-search-searxng", "web_search", map[string]any{"query": "rust lang 世界"}, md)
	mcp("mcp-search-count", "web_search", map[string]any{"query": "rust", "count": 1}, md)
	mcp("mcp-search-keyed-no-key-then-searxng", "web_search", map[string]any{"query": "rust"}, tools("markdown", searx))
	mcp("mcp-search-keyed-no-key-only", "web_search", map[string]any{"query": "rust"}, tools("markdown", `"tavily"`))
	fetch("mcp-fetch-markdown", base+"/page", md)
	fetch("mcp-fetch-markdown-gzip", base+"/gzip", md)
	fetch("mcp-fetch-json", base+"/json", md)
	fetch("mcp-fetch-404", base+"/missing", md)
	fetch("mcp-fetch-ftp", "ftp://127.0.0.1/file", md)
	fetch("mcp-fetch-text", base+"/page", tools("text", `"searxng"`))
	fetch("mcp-fetch-html", base+"/page", tools("html", `"searxng"`))
	takeover("takeover-search", "web_search", "Perform a web search for the query: rust", false, []any{"tokio.rs"}, md)
	takeover("takeover-search-stream", "web_search", "rust", true, []any{"tokio.rs"}, md)
	takeover("takeover-fetch", "web_fetch", "read "+base+"/page.", false, nil, md)
	takeover("takeover-fetch-stream", "web_fetch", "read "+base+"/json", true, nil, md)
	// outbound HTTP proxy for non-platform calls
	on := proxy(true, "example.invalid")
	fetch("proxy-http-fetch", base+"/page", md, on)
	mcp("proxy-http-search", "web_search", map[string]any{"query": "rust"}, md, on)
	fetch("proxy-http-connect", "https://"+f.web+"/tls", md, on)
	fetch("proxy-http-no-proxy-host", base+"/page", md, proxy(true, "127.0.0.1"))
	fetch("proxy-http-others-off", base+"/page", md, proxy(false, "example.invalid"))
	return reqs, before
}
