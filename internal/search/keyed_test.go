package search

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type stubReq struct {
	method, path, body string
	header             http.Header
}

// stub starts a local fake upstream; handler returns status and body (JSON).
func stub(t *testing.T, h func(r stubReq) (int, string)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		code, body := h(stubReq{r.Method, r.URL.RequestURI(), string(b), r.Header})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func one(t *testing.T, provider, base, key, query string, count int) []Hit {
	t.Helper()
	hits, err := keyedCall(client(), provider, base, key, query, count)
	if err != nil {
		t.Fatalf("%s: %v", provider, err)
	}
	return hits
}

func TestTavilyRequestShapeAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.method != "POST" || r.path != "/search" || !strings.Contains(r.body, `"query":"rust async"`) ||
			!strings.Contains(r.body, `"api_key":"tvly-k1"`) || !strings.HasPrefix(r.header.Get("Content-Type"), "application/json") {
			t.Errorf("request %+v", r)
		}
		return 200, `{"results":[{"title":"Rust","url":"https://rust-lang.org","content":"systems lang"},{"title":"Tokio","url":"https://tokio.rs","content":"async runtime"}]}`
	})
	h := one(t, "tavily", base, "tvly-k1", "rust async", 5)
	if len(h) != 2 || h[0] != (Hit{Title: "Rust", URL: "https://rust-lang.org", Snippet: "systems lang"}) {
		t.Fatalf("%+v", h)
	}
}

func TestBraveHeaderAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.method != "GET" || !strings.HasPrefix(r.path, "/res/v1/web/search?q=rust+async") || r.header.Get("X-Subscription-Token") != "brave-k1" {
			t.Errorf("request %+v", r)
		}
		return 200, `{"web":{"results":[{"title":"B1","url":"https://b.example/1","description":"desc one","page_age":"2d"}]}}`
	})
	h := one(t, "brave", base, "brave-k1", "rust async", -1)
	if h[0].Title != "B1" || h[0].Snippet != "desc one" || *h[0].PageAge != "2d" {
		t.Fatalf("%+v", h)
	}
}

func TestBraveCountAndQueryEncoding(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/res/v1/web/search?q=a*b%7Ec&count=4" {
			t.Errorf("path %s", r.path)
		}
		return 200, `{}`
	})
	if h := one(t, "brave", base, "k", "a*b~c", 4); len(h) != 0 {
		t.Fatalf("%+v", h)
	}
}

func TestExaHeaderAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/search" || r.header.Get("X-Api-Key") != "exa-k1" || !strings.Contains(r.body, `"numResults":3`) {
			t.Errorf("request %+v", r)
		}
		return 200, `{"results":[{"title":"E1","url":"https://e.example/1","text":"body text","publishedDate":"p"},{"title":"E2","url":"https://e.example/2"}]}`
	})
	h := one(t, "exa", base, "exa-k1", "q", 3)
	if len(h) != 2 || h[0].Snippet != "body text" || *h[0].PageAge != "p" || h[1].PageAge != nil || h[1].Snippet != "" {
		t.Fatalf("%+v", h)
	}
}

func TestFirecrawlBearerAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/v1/search" || r.header.Get("Authorization") != "Bearer fc-k1" || !strings.Contains(r.body, `"limit":4`) {
			t.Errorf("request %+v", r)
		}
		return 200, `{"success":true,"data":[{"title":"F1","url":"https://f.example/1","description":"d1"},{"title":"F2","url":"https://f.example/2","markdown":"# md only"}]}`
	})
	h := one(t, "firecrawl", base, "fc-k1", "q", 4)
	if h[0].Snippet != "d1" || h[1].Snippet != "# md only" {
		t.Fatalf("%+v", h)
	}
}

func TestRotationTriesAllKeysUntilSuccess(t *testing.T) {
	var tries atomic.Int32
	base := stub(t, func(r stubReq) (int, string) {
		tries.Add(1)
		if strings.Contains(r.body, `"api_key":"good"`) {
			return 200, `{"results":[]}`
		}
		return 401, "unauthorized"
	})
	if _, err := searchWithKeys(context.Background(), "tavily", base, []string{"a1", "a2", "good"}, "q", -1); err != nil {
		t.Fatal(err)
	}
	if n := tries.Load(); n < 1 || n > 3 {
		t.Fatalf("tries %d", n)
	}
}

func TestRotationAggregatesErrorsWhenAllKeysFail(t *testing.T) {
	base := stub(t, func(stubReq) (int, string) { return 401, "unauthorized" })
	_, err := searchWithKeys(context.Background(), "tavily", base, []string{"k1", "k2"}, "q", -1)
	if err == nil {
		t.Fatal("want error")
	}
	for _, s := range []string{"全部 2 个 key 失败", "key#1", "key#2", "HTTP 401: unauthorized"} {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("err %q lacks %q", err, s)
		}
	}
}

func TestDeepseekBearerAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/v1/tools/search" || r.header.Get("Authorization") != "Bearer ds-k1" || !strings.Contains(r.body, `"count":7`) {
			t.Errorf("request %+v", r)
		}
		return 200, `{"results":[{"title":"D1","url":"https://d.example/1","snippet":"sn","summary":"long","date":"2026-06-01T00:00:00+00:00"}]}`
	})
	h := one(t, "deepseek", base, "ds-k1", "q", 7)
	if len(h) != 1 || h[0].Title != "D1" || h[0].URL != "https://d.example/1" || h[0].Snippet != "sn" || *h[0].PageAge != "2026-06-01T00:00:00+00:00" {
		t.Fatalf("%+v", h)
	}
}

func TestDeepseekCountClamped(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if !strings.Contains(r.body, `"count":50`) {
			t.Errorf("body %s", r.body)
		}
		return 200, `{}`
	})
	one(t, "deepseek", base, "k", "q", 80)
}

func TestYoucomHeaderAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/v1/search" || r.header.Get("X-Api-Key") != "yc-k1" || !strings.Contains(r.body, `"count":3`) {
			t.Errorf("request %+v", r)
		}
		return 200, `{"results":{"web":[{"title":"Y1","url":"https://y.example/1","snippets":["s0","s1"],"description":"dd","page_age":"2024-12-18T00:00:00"},{"title":"Y2","url":"https://y.example/2","description":"only desc"}]}}`
	})
	h := one(t, "youcom", base, "yc-k1", "q", 3)
	if len(h) != 2 || h[0].Snippet != "s0" || h[1].Snippet != "only desc" || *h[0].PageAge != "2024-12-18T00:00:00" || h[1].PageAge != nil {
		t.Fatalf("%+v", h)
	}
}

func TestDoubaoBearerAndParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/search_api/web_search" || r.header.Get("Authorization") != "Bearer db-k1" ||
			!strings.Contains(r.body, `"Query":"q"`) || !strings.Contains(r.body, `"SearchType":"web"`) || !strings.Contains(r.body, `"Count":5`) {
			t.Errorf("request %+v", r)
		}
		return 200, `{"ResponseMetadata":{"RequestId":"r"},"Result":{"ResultCount":2,"WebResults":[{"Title":"B1","Url":"https://b.example/1","Summary":"sum","Snippet":"snip","PublishTime":"2025-05-30T19:35:24+08:00"},{"Title":"B2","Url":"https://b.example/2","Summary":"","Snippet":"snip only"}]}}`
	})
	h := one(t, "doubao", base, "db-k1", "q", 5)
	if len(h) != 2 || h[0].Snippet != "sum" || h[1].Snippet != "snip only" || *h[0].PageAge != "2025-05-30T19:35:24+08:00" {
		t.Fatalf("%+v", h)
	}
}

func TestDoubaoHTTP200WithErrorIsFailure(t *testing.T) {
	base := stub(t, func(stubReq) (int, string) {
		return 200, `{"ResponseMetadata":{"RequestId":"r","Error":{"CodeN":10406,"Code":"10406","Message":"free quota used up"}},"Result":null}`
	})
	_, err := keyedCall(client(), "doubao", base, "k", "q", -1)
	if err == nil || err.Error() != "10406: free quota used up" {
		t.Fatalf("err %v", err)
	}
}

func TestTencentYuanbaoPagesDoubleParse(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if r.path != "/SearchPro" || r.header.Get("Authorization") != "Bearer tc-k1" || !strings.Contains(r.body, `"Cnt":20`) {
			t.Errorf("request %+v", r)
		}
		return 200, `{"Response":{"Pages":["{\"passage\":\"正文一\",\"date\":\"2024-06-07 19:00:51\",\"title\":\"T1\",\"url\":\"https://t.example/1\"}","not json","{\"passage\":\"正文二\",\"title\":\"T2\",\"url\":\"https://t.example/2\"}"]}}`
	})
	h := one(t, "tencent_yuanbao", base, "tc-k1", "q", 15)
	if len(h) != 2 || h[0].Title != "T1" || h[0].URL != "https://t.example/1" || h[0].Snippet != "正文一" || *h[0].PageAge != "2024-06-07 19:00:51" || h[1].PageAge != nil || h[1].Title != "T2" {
		t.Fatalf("%+v", h)
	}
}

func TestTencentYuanbaoNoCntUpTo10AndTruncate(t *testing.T) {
	base := stub(t, func(r stubReq) (int, string) {
		if strings.Contains(r.body, "Cnt") {
			t.Errorf("body %s", r.body)
		}
		return 200, `{"Response":{"Pages":["{\"title\":\"a\"}","{\"title\":\"b\"}","{\"title\":\"c\"}"]}}`
	})
	if h := one(t, "tencent_yuanbao", base, "k", "q", 2); len(h) != 2 {
		t.Fatalf("%+v", h)
	}
}

func TestTencentYuanbaoErrors(t *testing.T) {
	base := stub(t, func(stubReq) (int, string) { return 200, `{"Response":{"Pages":["garbage","{bad"]}}` })
	if _, err := keyedCall(client(), "tencent_yuanbao", base, "k", "q", -1); err == nil || err.Error() != "Response.Pages 条目均无法解析为 JSON" {
		t.Fatalf("err %v", err)
	}
	base = stub(t, func(stubReq) (int, string) {
		return 200, `{"Response":{"Error":{"Code":"AuthFailure","Message":"bad key"}}}`
	})
	if _, err := keyedCall(client(), "tencent_yuanbao", base, "k", "q", -1); err == nil || err.Error() != "AuthFailure: bad key" {
		t.Fatalf("err %v", err)
	}
}

func TestCallErrorTexts(t *testing.T) {
	base := stub(t, func(stubReq) (int, string) { return 200, "not json" })
	_, err := keyedCall(client(), "tavily", base, "k", "q", -1)
	if err == nil || err.Error() != "parse json: expected ident at line 1 column 2: not json" {
		t.Fatalf("err %v", err)
	}
}

func TestDedupKeyDecodingMatchesFrozen(t *testing.T) {
	for in, want := range map[string]string{"https://a/b%20c/": "https://a/b c", "https://a/%zz/": "https://a/%zz", "https://a/x+y": "https://a/x+y", "https://a//": "https://a", "https://a/b%20%zz": "https://a/b %zz", "https://a/%E4%B8%AD": "https://a/中"} {
		if got := dedupKey(in); got != want {
			t.Errorf("dedupKey(%q) = %q, want %q", in, got, want)
		}
	}
}
