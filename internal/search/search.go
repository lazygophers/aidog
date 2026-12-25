// Package search runs web_search and web_fetch: the key services, the free engines and the page
// fetcher. Port of Rust crates/aidog_search.
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/jsonerr"
	"github.com/lazygophers/aidog/internal/rustutf8"
)

// Hit is one search result; PageAge is nil when the provider gave none.
type Hit struct {
	Title, URL, Snippet string
	PageAge             *string
}

// Key service API bases.
const (
	TavilyBase         = "https://api.tavily.com"
	BraveBase          = "https://api.search.brave.com"
	ExaBase            = "https://api.exa.ai"
	FirecrawlBase      = "https://api.firecrawl.dev"
	DeepseekBase       = "https://api.deepseek.com"
	YoucomBase         = "https://ydc-index.io"
	DoubaoBase         = "https://open.feedcoopapi.com"
	TencentYuanbaoBase = "https://api.wsa.cloud.tencent.com"
)

// KeyServices is the key service part of the source list.
var KeyServices = []string{"tavily", "brave", "exa", "firecrawl", "youcom", "deepseek", "doubao", "tencent_yuanbao"}

var keyBases = map[string]string{"tavily": TavilyBase, "brave": BraveBase, "exa": ExaBase, "firecrawl": FirecrawlBase,
	"deepseek": DeepseekBase, "youcom": YoucomBase, "doubao": DoubaoBase, "tencent_yuanbao": TencentYuanbaoBase}

// rotation moves the first key tried between calls.
var rotation atomic.Uint64

const (
	EngineTimeout = 15 * time.Second
	MergeCap      = 10
	FetchMaxBytes = 1024 * 1024
	FetchTimeout  = 30 * time.Second
)

// NewClient returns the outbound client for non-platform calls (the gateway installs a proxy
// aware one). Its Timeout is set by the caller.
var NewClient = func() *http.Client { return &http.Client{} }

func client() *http.Client {
	c := *NewClient()
	c.Timeout = FetchTimeout
	return &c
}

// Config is the search part of mcp_tools/settings.
type Config struct {
	Enabled     bool
	Sources     []string
	Parallel    bool
	Services    map[string][]string
	SearxngURLs []string
}

// DefaultConfig is the config when the search key is absent.
func DefaultConfig() Config {
	var src []string
	for _, e := range Engines {
		if e.DefaultOn {
			src = append(src, e.ID)
		}
	}
	return Config{Enabled: true, Sources: src, Parallel: true}
}

// MigrateSearch rewrites the old search shape (provider / keys / enabled / engines) into the new
// one in place; it reports a change. A value that already has sources, or is not an object, is
// left alone.
func MigrateSearch(search *any) bool {
	old, ok := (*search).(map[string]any)
	if !ok {
		return false
	}
	if _, ok := old["sources"]; ok {
		return false
	}
	oldEnabled := true
	if b, ok := old["enabled"].(bool); ok {
		oldEnabled = b
	}
	provider, _ := old["provider"].(string)
	provider = strings.TrimSpace(provider)
	var keys []any
	if arr, ok := old["keys"].([]any); ok {
		for _, k := range arr {
			if s, ok := k.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					keys = append(keys, s)
				}
			}
		}
	}
	overrides, _ := old["engines"].(map[string]any)
	sources := []any{}
	for _, e := range Engines {
		on := e.DefaultOn
		if b, ok := overrides[e.ID].(bool); ok {
			on = b
		}
		if on {
			sources = append(sources, e.ID)
		}
	}
	hasKeyed := provider != "" && provider != "searxng" && len(keys) > 0
	services := map[string]any{}
	if hasKeyed {
		services[provider] = map[string]any{"keys": keys}
	}
	keyedFirst := hasKeyed && oldEnabled
	if keyedFirst {
		sources = append([]any{provider}, sources...)
	}
	urls, ok := old["searxng_base_urls"]
	if !ok {
		urls = []any{}
	}
	mode := "parallel"
	if keyedFirst {
		mode = "sequential"
	}
	*search = map[string]any{"enabled": oldEnabled || len(sources) > 0, "sources": sources, "mode": mode,
		"services": services, "searxng_base_urls": urls}
	return true
}

// EngineReport is one source's call in the tool log.
type EngineReport struct {
	Engine    string  `json:"engine"`
	Count     int     `json:"count"`
	LatencyMs int64   `json:"latency_ms"`
	Error     *string `json:"error"`
}

// Outcome is a whole search: hits, per-source reports and the overall error ("" = success).
type Outcome struct {
	Hits    []Hit
	Engines []EngineReport
	Source  string
	Error   string
}

// EnginesJSON is the tool_log engines column.
func EnginesJSON(r []EngineReport) string {
	if len(r) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(r)
	return string(b)
}

// Env carries test overrides: source id to base URL, and the per-source timeout.
type Env struct {
	Bases   map[string]string
	Timeout time.Duration
}

// DefaultEnv is the production environment.
func DefaultEnv() Env { return Env{Timeout: EngineTimeout} }

// Search runs the configured sources in order (sequential) or all at once (parallel); count < 0 = none given.
func Search(cfg Config, query string, count int, env Env) Outcome {
	var out Outcome
	if !cfg.Enabled {
		out.Source, out.Error = "disabled", "搜索已停用（「启用搜索」已关闭）"
		return out
	}
	var ids []string
	for _, s := range cfg.Sources {
		if s = strings.TrimSpace(s); s != "" && !contains(ids, s) {
			ids = append(ids, s)
		}
	}
	if len(ids) == 0 {
		out.Source, out.Error = "none", "未启用任何搜索来源（来源列表为空）"
		return out
	}
	limit := MergeCap
	if count >= 0 {
		limit = min(max(count, 1), MergeCap)
	}
	var lists [][]Hit
	if !cfg.Parallel {
		out.Source = "sequential"
		for _, id := range ids {
			hits, rep := runSource(cfg, env, id, query, count)
			out.Engines = append(out.Engines, rep)
			if rep.Error == nil && len(hits) > 0 {
				lists = append(lists, hits)
				break
			}
		}
	} else {
		out.Source = "parallel"
		type res struct {
			hits []Hit
			rep  EngineReport
		}
		all := make([]res, len(ids))
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer applog.Keep()
				all[i].hits, all[i].rep = runSource(cfg, env, id, query, count)
			}()
		}
		wg.Wait()
		for _, r := range all {
			out.Engines = append(out.Engines, r.rep)
			if r.rep.Error == nil {
				lists = append(lists, r.hits)
			}
		}
	}
	out.Hits = mergeHits(lists, limit)
	allFailed := true
	for _, r := range out.Engines {
		if r.Error == nil {
			allFailed = false
		}
	}
	if allFailed {
		var errs []string
		for _, r := range out.Engines {
			errs = append(errs, r.Engine+": "+*r.Error)
		}
		out.Error = "所有来源都失败: " + strings.Join(errs, "; ")
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func runSource(cfg Config, env Env, id, query string, count int) ([]Hit, EngineReport) {
	start := time.Now()
	type res struct {
		hits []Hit
		err  error
	}
	ch := make(chan res, 1)
	ctx, cancel := context.WithTimeout(context.Background(), env.Timeout)
	defer cancel()
	go func() {
		defer applog.Keep()
		var r res
		switch e := engineByID(id); {
		case contains(KeyServices, id):
			r.hits, r.err = keyedSearch(ctx, cfg, env, id, query, count)
		case e != nil:
			var urls []string
			for _, u := range cfg.SearxngURLs {
				if u = strings.TrimSpace(u); u != "" {
					urls = append(urls, u)
				}
			}
			r.hits, r.err = e.Run(&engineCtx{bases: env.Bases, searxng: urls, timeout: env.Timeout}, query, MergeCap)
		default:
			r.err = fmt.Errorf("未知搜索来源 `%s`", id)
		}
		ch <- r
	}()
	var r res
	select {
	case r = <-ch:
	case <-time.After(env.Timeout):
		r.err = fmt.Errorf("timeout (%dms)", env.Timeout.Milliseconds())
	}
	rep := EngineReport{Engine: id, Count: len(r.hits), LatencyMs: time.Since(start).Milliseconds()}
	if r.err != nil {
		msg := r.err.Error()
		rep.Error, rep.Count, r.hits = &msg, 0, nil
	}
	return r.hits, rep
}

func keyedSearch(ctx context.Context, cfg Config, env Env, p, query string, count int) ([]Hit, error) {
	base, ok := env.Bases[p]
	if !ok {
		base = keyBases[p]
	}
	var keys []string
	for _, k := range cfg.Services[p] {
		if k = strings.TrimSpace(k); k != "" {
			keys = append(keys, k)
		}
	}
	return searchWithKeys(ctx, p, base, keys, query, count)
}

// dedupKey: percent-decoded (invalid escapes kept), trailing slashes trimmed.
func dedupKey(u string) string {
	b := make([]byte, 0, len(u))
	for i := 0; i < len(u); i++ {
		if u[i] == '%' && i+2 < len(u) && isHex(u[i+1]) && isHex(u[i+2]) {
			b = append(b, unhex(u[i+1])<<4|unhex(u[i+2]))
			i += 2
			continue
		}
		b = append(b, u[i])
	}
	return strings.TrimRight(rustutf8.Lossy(b), "/")
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// mergeHits interleaves the lists round robin, drops repeated URLs and stops at limit.
func mergeHits(lists [][]Hit, limit int) []Hit {
	var hits []Hit
	seen := map[string]bool{}
	longest := 0
	for _, l := range lists {
		longest = max(longest, len(l))
	}
	for i := 0; i < longest; i++ {
		for _, l := range lists {
			if i < len(l) && !seen[dedupKey(l[i].URL)] {
				seen[dedupKey(l[i].URL)] = true
				hits = append(hits, l[i])
				if len(hits) >= limit {
					return hits
				}
			}
		}
	}
	return hits
}

// searchWithKeys stops when ctx ends, as dropping the Rust future did.
func searchWithKeys(ctx context.Context, provider, base string, keys []string, query string, count int) ([]Hit, error) {
	if len(keys) == 0 {
		return nil, fmt.Errorf("provider `%s` 未配置 API key", provider)
	}
	c := client()
	c.Transport = ctxTransport{ctx, c.Transport}
	start := int((rotation.Add(1) - 1) % uint64(len(keys)))
	var errs []string
	for i := range keys {
		idx := (start + i) % len(keys)
		hits, err := keyedCall(c, provider, base, keys[idx], query, count)
		if err == nil {
			return hits, nil
		}
		errs = append(errs, fmt.Sprintf("key#%d: %s", idx+1, err))
	}
	return nil, fmt.Errorf("provider `%s` 全部 %d 个 key 失败: %s", provider, len(keys), strings.Join(errs, "; "))
}

// ctxTransport binds every request to ctx.
type ctxTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t ctxTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b := t.base
	if b == nil {
		b = http.DefaultTransport
	}
	return b.RoundTrip(r.WithContext(t.ctx))
}

// sendErr words a transport failure as the Rust client did.
func sendErr(req *http.Request, err error) error {
	if errors.Is(err, errBodyRead) {
		return err
	}
	return fmt.Errorf("request: error sending request for url (%s)", req.URL.String())
}

var errBodyRead = errors.New("read body")

// call sends req and decodes a 2xx JSON answer.
func call(c *http.Client, req *http.Request) (map[string]any, error) {
	// reqwest's defaults: Accept */*, no User-Agent.
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	if _, ok := req.Header["User-Agent"]; !ok {
		req.Header.Set("User-Agent", "")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, sendErr(req, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: error decoding response body")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, TruncateChars(string(body), 200))
	}
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")) // reqwest text() drops a UTF-8 BOM
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, fmt.Errorf("parse json: %s: %s", jsonerr.Serde(body), TruncateChars(string(body), 200))
	}
	m, _ := v.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// TruncateChars keeps the first n characters.
func TruncateChars(s string, n int) string {
	i := 0
	for p := range s {
		if i == n {
			return s[:p]
		}
		i++
	}
	return s
}

func postJSON(base, path string, body any) *http.Request {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", base+path, bytes.NewReader(b))
	req.Header.Set("content-type", "application/json")
	return req
}

// FormatHits renders hits as the tool's text result.
func FormatHits(hits []Hit) string {
	if len(hits) == 0 {
		return "（无结果）"
	}
	parts := make([]string, len(hits))
	for i, h := range hits {
		s := fmt.Sprintf("%d. %s\n   %s", i+1, h.Title, h.URL)
		if h.Snippet != "" {
			s += "\n   " + strings.ReplaceAll(h.Snippet, "\n", " ")
		}
		parts[i] = s
	}
	return strings.Join(parts, "\n\n")
}
