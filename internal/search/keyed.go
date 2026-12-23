package search

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// formEncode is application/x-www-form-urlencoded as reqwest's query() writes it.
func formEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("*-._", c) >= 0:
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func bearer(req *http.Request, key string) *http.Request {
	req.Header.Set("Authorization", "Bearer "+key)
	return req
}

func with(req *http.Request, k, v string) *http.Request {
	req.Header.Set(k, v)
	return req
}

func s(v any) string { x, _ := v.(string); return x }

// age is a provider's page age: present only when the field is a string.
func age(v any) *string {
	if x, ok := v.(string); ok {
		return &x
	}
	return nil
}

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

func arr(v any) []any { a, _ := v.([]any); return a }

// keyedCall runs one key service request (lib.rs tavily_search … tencent_yuanbao_search); count < 0 = not given.
func keyedCall(c *http.Client, provider, base, key, query string, count int) ([]Hit, error) {
	body := map[string]any{"query": query}
	var req *http.Request
	var list func(map[string]any) []any
	var hit func(map[string]any) Hit
	switch provider {
	case "tavily":
		body["api_key"] = key
		if count >= 0 {
			body["max_results"] = count
		}
		req = postJSON(base, "/search", body)
		list = func(v map[string]any) []any { return arr(v["results"]) }
		hit = func(r map[string]any) Hit {
			return Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: s(r["content"])}
		}
	case "brave":
		u := base + "/res/v1/web/search?q=" + formEncode(query)
		if count >= 0 {
			u += fmt.Sprintf("&count=%d", count)
		}
		req, _ = http.NewRequest("GET", u, nil)
		with(with(req, "X-Subscription-Token", key), "Accept", "application/json")
		list = func(v map[string]any) []any { return arr(obj(v["web"])["results"]) }
		hit = func(r map[string]any) Hit {
			return Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: s(r["description"]), PageAge: age(r["page_age"])}
		}
	case "exa":
		if count >= 0 {
			body["numResults"] = count
		}
		req = with(postJSON(base, "/search", body), "x-api-key", key)
		list = func(v map[string]any) []any { return arr(v["results"]) }
		hit = func(r map[string]any) Hit {
			return Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: s(r["text"]), PageAge: age(r["publishedDate"])}
		}
	case "firecrawl":
		if count >= 0 {
			body["limit"] = count
		}
		req = bearer(postJSON(base, "/v1/search", body), key)
		list = func(v map[string]any) []any { return arr(v["data"]) }
		hit = func(r map[string]any) Hit {
			sn, ok := r["description"].(string)
			if !ok {
				sn = s(r["markdown"])
			}
			return Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: sn}
		}
	case "deepseek":
		if count >= 0 {
			body["count"] = min(max(count, 1), 50)
		}
		req = bearer(postJSON(base, "/v1/tools/search", body), key)
		list = func(v map[string]any) []any { return arr(v["results"]) }
		hit = func(r map[string]any) Hit {
			return Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: s(r["snippet"]), PageAge: age(r["date"])}
		}
	case "youcom":
		if count >= 0 {
			body["count"] = min(max(count, 1), 100)
		}
		req = with(postJSON(base, "/v1/search", body), "X-API-Key", key)
		list = func(v map[string]any) []any { return arr(obj(v["results"])["web"]) }
		hit = func(r map[string]any) Hit {
			var first any
			if a := arr(r["snippets"]); len(a) > 0 {
				first = a[0]
			}
			sn, ok := first.(string)
			if !ok {
				sn = s(r["description"])
			}
			return Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: sn, PageAge: age(r["page_age"])}
		}
	case "doubao":
		body = map[string]any{"Query": query, "SearchType": "web"}
		if count >= 0 {
			body["Count"] = min(max(count, 1), 50)
		}
		v, err := call(c, bearer(postJSON(base, "/search_api/web_search", body), key))
		if err != nil {
			return nil, err
		}
		if e := obj(obj(v["ResponseMetadata"])["Error"]); e != nil {
			return nil, fmt.Errorf("%s: %s", s(e["Code"]), s(e["Message"]))
		}
		var hits []Hit
		for _, x := range arr(obj(v["Result"])["WebResults"]) {
			r := obj(x)
			sn, ok := r["Summary"].(string)
			if !ok || sn == "" {
				sn = s(r["Snippet"])
			}
			hits = append(hits, Hit{Title: s(r["Title"]), URL: s(r["Url"]), Snippet: sn, PageAge: age(r["PublishTime"])})
		}
		return hits, nil
	case "tencent_yuanbao":
		body = map[string]any{"Query": query}
		if count > 10 { // ≤10 sends no Cnt: the fast edition rejects it and defaults to 10
			body["Cnt"] = min((count+9)/10, 5) * 10
		}
		v, err := call(c, bearer(postJSON(base, "/SearchPro", body), key))
		if err != nil {
			return nil, err
		}
		resp := obj(v["Response"])
		if e := obj(resp["Error"]); e != nil {
			return nil, fmt.Errorf("%s: %s", s(e["Code"]), s(e["Message"]))
		}
		pages := arr(resp["Pages"])
		var hits []Hit
		for _, p := range pages {
			str, ok := p.(string)
			var pv any
			if !ok || json.Unmarshal([]byte(str), &pv) != nil {
				continue
			}
			r := obj(pv)
			hits = append(hits, Hit{Title: s(r["title"]), URL: s(r["url"]), Snippet: s(r["passage"]), PageAge: age(r["date"])})
		}
		if len(hits) == 0 && len(pages) > 0 {
			return nil, fmt.Errorf("Response.Pages 条目均无法解析为 JSON")
		}
		if count >= 0 && len(hits) > count {
			hits = hits[:count]
		}
		return hits, nil
	default:
		return nil, fmt.Errorf("unknown provider `%s`", provider)
	}
	v, err := call(c, req)
	if err != nil {
		return nil, err
	}
	var hits []Hit
	for _, x := range list(v) {
		hits = append(hits, hit(obj(x)))
	}
	return hits, nil
}
