package search

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fx(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/engines/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func matchOracle(t *testing.T, hits []Hit, expected string) {
	t.Helper()
	var want []struct{ URL, Title, Snippet string }
	if err := json.Unmarshal([]byte(fx(t, expected)), &want); err != nil {
		t.Fatal(err)
	}
	if len(hits) != len(want) {
		t.Fatalf("%s: got %d hits, want %d", expected, len(hits), len(want))
	}
	for i, w := range want {
		if h := hits[i]; h.URL != w.URL || h.Title != w.Title || h.Snippet != w.Snippet {
			t.Fatalf("%s[%d]:\n got %q %q %q\nwant %q %q %q", expected, i, h.URL, h.Title, h.Snippet, w.URL, w.Title, w.Snippet)
		}
	}
}

// pageStub serves handler(path) on a local server.
func pageStub(t *testing.T, h func(w http.ResponseWriter, path string)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r.URL.RequestURI()) }))
	t.Cleanup(srv.Close)
	return srv.URL
}

// bodyStub checks the path prefix and serves body.
func bodyStub(t *testing.T, prefix, body string) string {
	return pageStub(t, func(w http.ResponseWriter, p string) {
		if !strings.HasPrefix(p, prefix) {
			t.Errorf("path %s, want prefix %s", p, prefix)
		}
		io.WriteString(w, body)
	})
}

func run(id, base, query string, count int) Outcome {
	return Search(cfgOf(true, id), query, count, envOf(5*time.Second, id, base))
}

func TestParseDDGMatchesOracle(t *testing.T) {
	matchOracle(t, parseDDG(fx(t, "ddg.html")), "ddg.expected.json")
}
func TestParseBingMatchesOracle(t *testing.T) {
	matchOracle(t, parseBing(fx(t, "bing.html")), "bing.expected.json")
}
func TestParseGoogleHandmadeMatchesOracleAndSkipsGoogleAndRelative(t *testing.T) {
	h := parseGoogle(fx(t, "google_handmade.html"))
	matchOracle(t, h, "google_handmade.expected.json")
	if len(h) != 2 {
		t.Fatal(len(h))
	}
}
func TestParseGoogleJSWallIsEmpty(t *testing.T) {
	if h := parseGoogle(fx(t, "google_jswall_captured.html")); len(h) != 0 {
		t.Fatalf("%+v", h)
	}
}
func TestParseGithubMatchesOracle(t *testing.T) {
	matchOracle(t, parseGithub(fx(t, "github.html")), "github.expected.json")
}
func TestParseWikipediaMatchesOracle(t *testing.T) {
	matchOracle(t, parseWikipedia(fx(t, "wikipedia_zh.json"), "zh"), "wikipedia_zh.expected.json")
}
func TestParseArxivMatchesOracle(t *testing.T) {
	matchOracle(t, parseArxiv(fx(t, "arxiv.xml")), "arxiv.expected.json")
}
func TestParseSearxMatchesOracle(t *testing.T) {
	matchOracle(t, parseSearx(fx(t, "searxng.json")), "searxng.expected.json")
}

func TestDefaultEnginesAreTheScriptDefaults(t *testing.T) {
	on := DefaultConfig().Sources
	slices.Sort(on)
	if strings.Join(on, ",") != "arxiv,bing,ddg,github,google,searxng,wikipedia" {
		t.Fatal(on)
	}
}

func TestParallelEnginesMergeDedupCapAndReports(t *testing.T) {
	p1 := bodyStub(t, "/html/?q=rust", fx(t, "ddg.html"))
	p2 := bodyStub(t, "/search?q=rust", fx(t, "bing.html"))
	o := Search(cfgOf(true, "ddg", "bing"), "rust", -1, envOf(5*time.Second, "ddg", p1, "bing", p2))
	if o.Error != "" || o.Source != "parallel" || len(o.Hits) != MergeCap || len(o.Engines) != 2 {
		t.Fatalf("%+v", o)
	}
	seen := map[string]bool{}
	for _, h := range o.Hits {
		seen[h.URL] = true
	}
	for _, r := range o.Engines {
		if r.Error != nil || r.Count != 10 {
			t.Fatalf("%+v", r)
		}
	}
	if len(seen) != MergeCap || o.Hits[0].URL != parseDDG(fx(t, "ddg.html"))[0].URL || o.Hits[1].URL != parseBing(fx(t, "bing.html"))[0].URL {
		t.Fatalf("%+v", o.Hits)
	}
}

func TestCountCapsEngineResultLength(t *testing.T) {
	if o := run("ddg", bodyStub(t, "/html/", fx(t, "ddg.html")), "rust", 3); len(o.Hits) != 3 {
		t.Fatalf("%+v", o)
	}
}

func TestFailingEngineIsSkippedAndRecorded(t *testing.T) {
	ok := bodyStub(t, "/html/", fx(t, "ddg.html"))
	o := Search(cfgOf(true, "ddg", "bing"), "rust", -1, envOf(5*time.Second, "ddg", ok, "bing", errStub(t, nil)))
	if o.Error != "" || len(o.Hits) != 10 || o.Engines[1].Engine != "bing" || o.Engines[1].Error == nil || *o.Engines[1].Error != "HTTP 500" || o.Engines[1].Count != 0 {
		t.Fatalf("%+v", o)
	}
}

func TestAllEnginesFailingIsAnErrorWithReports(t *testing.T) {
	bad := errStub(t, nil)
	o := Search(cfgOf(true, "ddg", "bing"), "rust", -1, envOf(5*time.Second, "ddg", bad, "bing", bad))
	if o.Error != "所有来源都失败: ddg: HTTP 500; bing: HTTP 500" || len(o.Engines) != 2 {
		t.Fatalf("%+v", o)
	}
}

func TestEngineTimeoutIsEnforced(t *testing.T) {
	start := time.Now()
	o := Search(cfgOf(true, "ddg"), "rust", -1, envOf(300*time.Millisecond, "ddg", hangStub(t)))
	if time.Since(start) > 3*time.Second || o.Error == "" || *o.Engines[0].Error != "timeout (300ms)" {
		t.Fatalf("%+v", o)
	}
}

func TestWikipediaFallsBackToEnWhenZhEmpty(t *testing.T) {
	var n atomic.Int32
	body := fx(t, "wikipedia_zh.json")
	base := pageStub(t, func(w http.ResponseWriter, p string) {
		if p != "/w/api.php?action=query&list=search&format=json&srlimit=10&sroffset=0&srsearch=Rust" {
			t.Errorf("path %s", p)
		}
		if n.Add(1) == 1 {
			io.WriteString(w, `{"query":{"search":[]}}`)
			return
		}
		io.WriteString(w, body)
	})
	o := run("wikipedia", base, "Rust", -1)
	if n.Load() != 2 || len(o.Hits) != 10 || !strings.Contains(o.Hits[0].URL, "en.wikipedia.org") {
		t.Fatalf("%d %+v", n.Load(), o)
	}
}

func TestSearxngEngineUsesUserInstancesAndTriesNextOnFailure(t *testing.T) {
	c := cfgOf(true, "searxng")
	c.SearxngURLs = []string{errStub(t, nil), bodyStub(t, "/search?q=hi&format=json&language=auto&pageno=1", fx(t, "searxng.json")) + "/"}
	o := Search(c, "hi", -1, DefaultEnv())
	if o.Error != "" || len(o.Hits) != 2 {
		t.Fatalf("%+v", o)
	}
}

func TestSearxngErrorKeepsLastTwoInstances(t *testing.T) {
	a, b, d := errStub(t, nil), errStub(t, nil), errStub(t, nil)
	c := cfgOf(true, "searxng")
	c.SearxngURLs = []string{a, b + "/", d}
	o := Search(c, "hi", -1, DefaultEnv())
	if *o.Engines[0].Error != b+"/: HTTP 500; "+d+": HTTP 500" {
		t.Fatal(*o.Engines[0].Error)
	}
	c.SearxngURLs = []string{okStub(t, nil)}
	if o := Search(c, "hi", -1, DefaultEnv()); *o.Engines[0].Error != "无可用实例" {
		t.Fatal(*o.Engines[0].Error)
	}
}

func TestSearxngWithoutInstancesReportsError(t *testing.T) {
	o := Search(cfgOf(true, "searxng"), "hi", -1, DefaultEnv())
	if *o.Engines[0].Error != "searxng: 未配置实例（在「工具」页填写或从 searx.space 列表选择）" {
		t.Fatal(o.Error)
	}
}

func TestKeyedProviderWinsOverEngines(t *testing.T) {
	// ddg has no base override: the sequential run must stop at the key service.
	o := Search(cfgOf(false, "tavily", "ddg"), "q", -1, envOf(5*time.Second, "tavily", okStub(t, nil, "https://k.example/")))
	if o.Source != "sequential" || len(o.Hits) != 1 || len(o.Engines) != 1 || o.Engines[0].Engine != "tavily" {
		t.Fatalf("%+v", o)
	}
}

func TestUnlistedKeyedServiceIsNotCalled(t *testing.T) {
	c := cfgOf(true, "ddg")
	c.Services["tavily"] = []string{"k"}
	o := Search(c, "q", -1, envOf(5*time.Second, "ddg", bodyStub(t, "/html/", fx(t, "ddg.html"))))
	if len(o.Engines) != 1 || len(o.Hits) != 10 {
		t.Fatalf("%+v", o)
	}
}

func TestQuotePlusMatchesPython(t *testing.T) {
	if got := quotePlus("a b&c/é~*"); got != "a+b%26c%2F%C3%A9~%2A" {
		t.Fatal(got)
	}
}

func TestDefaultConfigIsEnabled(t *testing.T) {
	if !DefaultConfig().Enabled {
		t.Fatal("disabled")
	}
}
