package search

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func resultsBody(urls ...string) string {
	var r []map[string]string
	for _, u := range urls {
		r = append(r, map[string]string{"title": "t " + u, "url": u, "content": "c"})
	}
	b, _ := json.Marshal(map[string]any{"results": r})
	return string(b)
}

func okStub(t *testing.T, n *atomic.Int32, urls ...string) string {
	return stub(t, func(stubReq) (int, string) {
		if n != nil {
			n.Add(1)
		}
		return 200, resultsBody(urls...)
	})
}

func errStub(t *testing.T, n *atomic.Int32) string {
	return stub(t, func(stubReq) (int, string) {
		if n != nil {
			n.Add(1)
		}
		return 500, "boom"
	})
}

// hangStub accepts connections and never answers.
func hangStub(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		var held []net.Conn
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	return "http://" + l.Addr().String()
}

func cfgOf(parallel bool, sources ...string) Config {
	c := Config{Enabled: true, Sources: sources, Parallel: parallel, Services: map[string][]string{}}
	for _, s := range sources {
		c.Services[s] = []string{s + "-key"}
	}
	return c
}

func envOf(timeout time.Duration, kv ...string) Env {
	e := Env{Bases: map[string]string{}, Timeout: timeout}
	for i := 0; i < len(kv); i += 2 {
		e.Bases[kv[i]] = kv[i+1]
	}
	return e
}

func urlsOf(n int, tag string) []string {
	var u []string
	for i := 0; i < n; i++ {
		u = append(u, fmt.Sprintf("https://%s.example/%d", tag, i))
	}
	return u
}

func ids(o Outcome) []string {
	var s []string
	for _, r := range o.Engines {
		s = append(s, r.Engine)
	}
	return s
}

func TestDisabledSearchCallsNoSource(t *testing.T) {
	var n atomic.Int32
	c := cfgOf(false, "tavily")
	c.Enabled = false
	o := Search(c, "q", -1, envOf(2*time.Second, "tavily", okStub(t, &n, "https://a/")))
	if o.Error != "搜索已停用（「启用搜索」已关闭）" || o.Source != "disabled" || n.Load() != 0 || len(o.Engines) != 0 {
		t.Fatalf("%+v", o)
	}
	if o := Search(Config{Sources: []string{" ", ""}, Enabled: true}, "q", -1, DefaultEnv()); o.Error != "未启用任何搜索来源（来源列表为空）" || o.Source != "none" {
		t.Fatalf("%+v", o)
	}
}

func TestSequentialErrorSwitchesToNext(t *testing.T) {
	var nb, ng, n3 atomic.Int32
	o := Search(cfgOf(false, "tavily", "exa", "brave"), "q", -1, envOf(3*time.Second, "tavily", errStub(t, &nb), "exa", okStub(t, &ng, urlsOf(2, "e")...), "brave", okStub(t, &n3, "https://z/")))
	if o.Error != "" || len(o.Hits) != 2 || nb.Load() != 1 || ng.Load() != 1 || n3.Load() != 0 || strings.Join(ids(o), ",") != "tavily,exa" ||
		!strings.Contains(*o.Engines[0].Error, "500") || o.Engines[1].Count != 2 || o.Source != "sequential" {
		t.Fatalf("%+v", o)
	}
}

func TestSequentialZeroResultsAndAllEmpty(t *testing.T) {
	o := Search(cfgOf(false, "tavily", "exa"), "q", -1, envOf(3*time.Second, "tavily", okStub(t, nil), "exa", okStub(t, nil, "https://e/1")))
	if len(o.Hits) != 1 || len(o.Engines) != 2 || o.Engines[0].Error != nil || o.Engines[0].Count != 0 {
		t.Fatalf("%+v", o)
	}
	o = Search(cfgOf(false, "tavily", "exa"), "q", -1, envOf(3*time.Second, "tavily", okStub(t, nil), "exa", okStub(t, nil)))
	if o.Error != "" || len(o.Hits) != 0 || len(o.Engines) != 2 {
		t.Fatalf("%+v", o)
	}
}

func TestSequentialTimeoutSwitchesToNext(t *testing.T) {
	start := time.Now()
	o := Search(cfgOf(false, "tavily", "exa"), "q", -1, envOf(300*time.Millisecond, "tavily", hangStub(t), "exa", okStub(t, nil, "https://e/1")))
	if time.Since(start) > 3*time.Second || len(o.Hits) != 1 || *o.Engines[0].Error != "timeout (300ms)" {
		t.Fatalf("%+v", o)
	}
}

func TestAllFailAggregates(t *testing.T) {
	for _, par := range []bool{false, true} {
		o := Search(cfgOf(par, "tavily", "exa"), "q", -1, envOf(3*time.Second, "tavily", errStub(t, nil), "exa", errStub(t, nil)))
		if !strings.HasPrefix(o.Error, "所有来源都失败: tavily: provider `tavily` 全部 1 个 key 失败: key#1: HTTP 500: boom; exa: ") {
			t.Fatalf("%q", o.Error)
		}
	}
}

func TestUnknownSourceAndTrimmedKeys(t *testing.T) {
	o := Search(cfgOf(false, "nope", "exa"), "q", -1, envOf(3*time.Second, "exa", okStub(t, nil, "https://e/1")))
	if len(o.Hits) != 1 || *o.Engines[0].Error != "未知搜索来源 `nope`" {
		t.Fatalf("%+v", o)
	}
	var seen atomic.Value
	base := stub(t, func(r stubReq) (int, string) { seen.Store(r.body); return 200, resultsBody("https://a/") })
	c := cfgOf(false, "tavily")
	c.Services["tavily"] = []string{"  ", " real-key "}
	if o := Search(c, "q", -1, envOf(3*time.Second, "tavily", base)); o.Error != "" || !strings.Contains(seen.Load().(string), `"api_key":"real-key"`) {
		t.Fatalf("%+v %v", o, seen.Load())
	}
}

func TestParallelMergesDedupsAndCaps(t *testing.T) {
	o := Search(cfgOf(true, "tavily", "exa"), "q", -1, envOf(5*time.Second, "tavily", okStub(t, nil, "https://same.example/x", "https://a.example/1"), "exa", okStub(t, nil, "https://same.example/x/", "https://b.example/1")))
	if o.Error != "" || len(o.Hits) != 3 || o.Hits[0].URL != "https://same.example/x" || o.Hits[1].URL != "https://a.example/1" || o.Source != "parallel" {
		t.Fatalf("%+v", o)
	}
	e := envOf(3*time.Second, "tavily", okStub(t, nil, urlsOf(8, "a")...), "exa", okStub(t, nil, urlsOf(8, "b")...))
	if n := len(Search(cfgOf(true, "tavily", "exa"), "q", -1, e).Hits); n != MergeCap {
		t.Fatalf("%d", n)
	}
	if n := len(Search(cfgOf(true, "tavily", "exa"), "q", 3, e).Hits); n != 3 {
		t.Fatalf("%d", n)
	}
	if n := len(Search(cfgOf(true, "tavily", "exa"), "q", 0, e).Hits); n != 1 {
		t.Fatalf("count 0 clamps to 1, got %d", n)
	}
}

func TestParallelSlowSourceTimesOutAlone(t *testing.T) {
	o := Search(cfgOf(true, "tavily", "exa"), "q", -1, envOf(300*time.Millisecond, "tavily", hangStub(t), "exa", okStub(t, nil, urlsOf(2, "e")...)))
	if o.Error != "" || len(o.Hits) != 2 || !strings.Contains(*o.Engines[0].Error, "timeout") {
		t.Fatalf("%+v", o)
	}
}
