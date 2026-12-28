package proxy

import (
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// webStubs serves a SearXNG JSON answer and a gzip encoded HTML page, and records request headers.
func webStubs(t *testing.T) (searx, page string, seen *http.Header) {
	t.Helper()
	fx, err := os.ReadFile("../search/testdata/engines/searxng.json")
	if err != nil {
		t.Fatal(err)
	}
	seen = &http.Header{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			w.Header().Set("Content-Type", "application/json")
			w.Write(fx)
			return
		}
		*seen = r.Header.Clone()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		io.WriteString(gz, "<html><body><h1>Title A</h1><script>alert(1)</script><p>Hello <a href=\"https://example.com/x\">link</a></p></body></html>")
		gz.Close()
	}))
	t.Cleanup(s.Close)
	return s.URL, s.URL + "/page", seen
}

func mcpCall(srv *Server, name, args string) string {
	return local(srv, "/mcp", "127.0.0.1:1", "g", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`).Body.String()
}

func TestMCPWebSearchAndFetchRun(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	searx, page, seen := webStubs(t)
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('mcp_tools', 'settings', ?)`,
		`{"search":{"sources":["searxng"],"searxng_base_urls":["`+searx+`"]}}`)
	got := mcpCall(srv, "web_search", `{"query":"rust","count":1}`)
	if strings.Contains(got, `"isError":true`) || !strings.Contains(got, "1. Rust Lang") || strings.Contains(got, "Tokio") {
		t.Fatalf("web_search: %s", got)
	}
	got = mcpCall(srv, "web_fetch", `{"url":"`+page+`"}`)
	if strings.Contains(got, `"isError":true`) || !strings.Contains(got, "# Title A") || !strings.Contains(got, "[link](https://example.com/x)") || strings.Contains(got, "alert") {
		t.Fatalf("web_fetch: %s", got)
	}
	if seen.Get("Accept-Encoding") != acceptEncoding || seen.Get("User-Agent") != "" || seen.Get("Accept") != "*/*" {
		t.Errorf("fetch headers: %v", *seen)
	}
	rows, err := d.Log.Read.Query("SELECT tool, query, result_count, engines, success FROM tool_log ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var logged []string
	for rows.Next() {
		var tool, query, engines string
		var n int
		var ok bool
		rows.Scan(&tool, &query, &n, &engines, &ok)
		logged = append(logged, tool+"|"+query+"|"+itoa(n)+"|"+strings.SplitN(engines, `"latency_ms"`, 2)[0]+"|"+map[bool]string{true: "ok"}[ok])
	}
	want := []string{`web_search|rust|1|[{"engine":"searxng","count":2,|ok`, "web_fetch|" + page + "|1|[]|ok"}
	if strings.Join(logged, "\n") != strings.Join(want, "\n") {
		t.Errorf("tool_log:\n%s", strings.Join(logged, "\n"))
	}
}

func TestDomainFilterAcceptsStrayPercent(t *testing.T) {
	w := &webTool{search: true, blocked: []string{"b.com"}}
	if !w.allows("https://a.com/50%off") || w.allows("https://b.com/50%off") {
		t.Fatal("stray % must not break URL parsing for the domain filter")
	}
}

func TestFetchEmptyGzipBodyIsEmpty(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	_ = d
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Encoding", "gzip")
	}))
	t.Cleanup(s.Close)
	if got := mcpCall(srv, "web_fetch", `{"url":"`+s.URL+`/x"}`); !strings.Contains(got, `"content":[{"type":"text","text":""}]`) {
		t.Fatalf("%s", got)
	}
}

func TestToolSettingsWritesBackMigratedShape(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('mcp_tools', 'settings', '{"search":{"provider":"tavily","keys":["k1"]},"fetch":{"enabled":false}}')`)
	mcpCall(srv, "web_fetch", `{"url":"http://127.0.0.1:1/x"}`)
	var v string
	d.Main.Read.QueryRow("SELECT value FROM setting WHERE scope = 'mcp_tools' AND key = 'settings'").Scan(&v)
	if !strings.Contains(v, `"services":{"tavily":{"keys":["k1"]}}`) || strings.Contains(v, `"provider"`) || !strings.Contains(v, `"fetch":{"enabled":false}`) {
		t.Fatalf("not migrated: %s", v)
	}
}

func TestWebSearchTakeoverRunsEngines(t *testing.T) {
	var calls atomic.Int32
	d, srv, _ := fixture(t, "anthropic", logAll, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	searx, _, _ := webStubs(t)
	dbExec(t, d, true, `INSERT INTO setting (scope, key, value) VALUES ('mcp_tools', 'settings', ?)`,
		`{"search":{"sources":["searxng"],"searxng_base_urls":["`+searx+`"]}}`)
	body := `{"model":"claude-x","max_tokens":8,"tools":[{"type":"web_search_20250305","name":"web_search","blocked_domains":["tokio.rs"]}],"messages":[{"role":"user","content":"Perform a web search for the query: rust"}]}`
	_, _, got := post(t, srv, "/v1/messages", "g", body)
	if !strings.Contains(got, `{"type":"web_search_result","title":"Rust Lang","url":"https://www.rust-lang.org/","page_age":null}`) ||
		strings.Contains(got, "tokio.rs/") || !strings.Contains(got, `"web_search_requests":1`) || calls.Load() != 0 {
		t.Fatalf("takeover: %s calls=%d", got, calls.Load())
	}
}

// fakeHTTPProxy forwards absolute-form requests and counts them.
func fakeHTTPProxy(t *testing.T, hits *atomic.Int32) (host, port string) {
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "" {
			w.WriteHeader(400)
			return
		}
		hits.Add(1)
		out, _ := http.NewRequest(r.Method, r.URL.String(), r.Body)
		out.Header = r.Header.Clone()
		resp, err := (&http.Transport{DisableCompression: true}).RoundTrip(out)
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
	}))
	t.Cleanup(p.Close)
	u, _ := url.Parse(p.URL)
	host, port, _ = net.SplitHostPort(u.Host)
	return host, port
}

func TestWebFetchFollowsOtherRequestsProxy(t *testing.T) {
	var hits atomic.Int32
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	_, page, _ := webStubs(t)
	host, port := fakeHTTPProxy(t, &hits)
	set := func(v string) {
		dbExec(t, d, true, `INSERT OR REPLACE INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?)`, v)
	}
	fetch := func(stage string, want int32) {
		t.Helper()
		got := mcpCall(srv, "web_fetch", `{"url":"`+page+`"}`)
		if !strings.Contains(got, "# Title A") || hits.Load() != want {
			t.Fatalf("%s: hits=%d %s", stage, hits.Load(), got)
		}
	}
	base := `"proxy_type":"http","host":"` + host + `","port":` + port
	set(`{` + base + `,"no_proxy":"example.invalid"}`)
	fetch("others off", 0)
	set(`{` + base + `,"no_proxy":"example.invalid","others_enabled":true}`)
	fetch("others on", 1)
	set(`{` + base + `,"no_proxy":"example.invalid,127.0.0.1","others_enabled":true}`)
	fetch("no_proxy host", 1)
}
