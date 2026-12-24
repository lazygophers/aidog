package proxy

// Passthrough platforms (ADR 0008): the client's request relayed 1:1 to the platform base_url,
// only the auth headers rewritten. Port of Rust gateway/proxy/passthrough.rs::{handle_passthrough_platform,
// relay_passthrough, passthrough_outbound_auth}.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/router"
)

// protocolSubendpoint lists the protocol-specific endpoints a passthrough group claims first.
func protocolSubendpoint(path string) bool {
	p := strings.TrimRight(path, "/")
	if i := strings.Index(path, "/v1/"); i >= 0 && strings.HasPrefix(strings.TrimRight(path[i:], "/"), "/v1/responses/") {
		return true
	}
	for _, s := range []string{"/systemone", "/embeddings", "/rerank", "/images/generations", "/images/edits"} {
		if strings.HasSuffix(p, s) {
			return true
		}
	}
	return isCountTokens(path)
}

// stripProxyMount removes a literal /proxy mount at a segment boundary.
func stripProxyMount(pq string) string {
	rest, ok := strings.CutPrefix(pq, "/proxy")
	switch {
	case !ok:
		return pq
	case rest == "":
		return "/"
	case strings.HasPrefix(rest, "/"):
		return rest
	}
	return pq
}

// passthroughBase is the first non-empty endpoint base_url, else the platform base_url.
func passthroughBase(p *router.Platform) string {
	for _, ep := range p.Endpoints {
		if b := strings.TrimSpace(ep.BaseURL); b != "" {
			return b
		}
	}
	return strings.TrimSpace(p.BaseURL)
}

// rewriteKeyQuery drops the api_key / key parameters and appends name=value when set; other
// parameters keep their bytes.
func rewriteKeyQuery(u, name, value string) string {
	base, query, _ := strings.Cut(u, "?")
	var pairs []string
	for _, p := range strings.Split(query, "&") {
		k, _, _ := strings.Cut(p, "=")
		if p != "" && k != "api_key" && k != "key" {
			pairs = append(pairs, p)
		}
	}
	if name != "" {
		pairs = append(pairs, name+"="+url.QueryEscape(value))
	}
	if len(pairs) == 0 {
		return base
	}
	return base + "?" + strings.Join(pairs, "&")
}

// redactKeyQuery hides the values of api_key / key in a logged URL.
func redactKeyQuery(u string) string {
	base, query, ok := strings.Cut(u, "?")
	if !ok {
		return u
	}
	parts := strings.Split(query, "&")
	for i, p := range parts {
		if k, _, ok := strings.Cut(p, "="); ok && (k == "api_key" || k == "key") {
			parts[i] = k + "=[REDACTED]"
		}
	}
	return base + "?" + strings.Join(parts, "&")
}

// passthroughAuth: a platform without its own auth config and with a known key channel gets
// its key in that place (header with the client's prefix and suffix, or the query parameter);
// otherwise extra.auth_header: auth_template is injected. Returns the URL and the header to set.
func (c *call) passthroughAuth(p *router.Platform, target string) (string, string, string) {
	explicit := len(customKeyChannels([]string{p.Extra})) > 0
	inPlace := c.matched != nil && !explicit && strings.TrimSpace(p.APIKey) != ""
	var name, value string
	if inPlace && c.matched.query != "" {
		name, value = c.matched.query, p.APIKey
	}
	target = rewriteKeyQuery(target, name, value)
	switch {
	case inPlace && c.matched.headerName != "":
		return target, c.matched.headerName, c.matched.prefix + p.APIKey + c.matched.suffix
	case inPlace:
		return target, "", ""
	case strings.TrimSpace(p.APIKey) == "":
		return target, "", ""
	}
	var cfg map[string]any
	_ = json.Unmarshal([]byte(p.Extra), &cfg)
	field := func(k, def string) string {
		if s, _ := cfg[k].(string); strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		return def
	}
	return target, field("auth_header", "Authorization"), strings.ReplaceAll(field("auth_template", "Bearer {key}"), "{key}", p.APIKey)
}

// reqwestDefaults adds what reqwest sends on its own and keeps net/http from adding a User-Agent.
func reqwestDefaults(h http.Header) {
	if _, ok := h["User-Agent"]; !ok {
		h["User-Agent"] = []string{""}
	}
	if h.Get("Accept") == "" {
		h.Set("Accept", "*/*")
	}
	if h.Get("Accept-Encoding") == "" && h.Get("Range") == "" {
		h.Set("Accept-Encoding", acceptEncoding)
	}
}

func (c *call) passthroughPlatform(p *router.Platform) {
	c.log.PlatformID = p.ID
	if plugin.PlatformRequest(c.s.d, c.log.Model, &c.raw) {
		c.block(plugin.Blocked)
		return
	}
	target := strings.TrimRight(passthroughBase(p), "/") + stripProxyMount(c.r.URL.RequestURI())
	target, authName, authValue := c.passthroughAuth(p, target)
	c.log.SourceProtocol, c.log.TargetProtocol = "passthrough", "passthrough"
	c.log.UpstreamRequestURL = redactKeyQuery(target)

	var system struct {
		Connect int64 `json:"connect_timeout_secs"`
	}
	router.Setting(c.s.d, "proxy", "timeout", &system)
	connect := time.Duration(system.Connect) * time.Second
	if system.Connect <= 0 {
		connect = 10 * time.Second
	}
	h := c.r.Header.Clone()
	for _, n := range append([]string{"host", "content-length", "authorization", "x-api-key", "api-key", "x-goog-api-key"}, c.customHeaders...) {
		h.Del(n)
	}
	if authName != "" && visible(authValue) {
		h.Set(authName, authValue)
	}
	if c.settings.LogUpstreamRequest {
		logged := map[string]string{}
		for k, vs := range h {
			name := strings.ToLower(k)
			for _, v := range vs {
				if !visible(v) {
					continue
				}
				if sensitive(name) || strings.EqualFold(name, authName) {
					v = redactValue(v)
				}
				logged[name] = v
			}
		}
		c.log.UpstreamRequestHeaders = jsonString(logged)
		c.log.UpstreamRequestBody = strings.ToValidUTF8(string(c.raw), string(utf8.RuneError))
	}
	reqwestDefaults(h)

	ctx := context.WithValue(c.r.Context(), connectTimeout{}, connect)
	req, err := http.NewRequestWithContext(ctx, c.r.Method, target, bytes.NewReader(c.raw))
	var resp *http.Response
	ts := time.Now().UnixMilli()
	if err == nil {
		req.Header = h
		c.free()
		if resp, err = c.s.clientFor(&p.Extra).Do(req); err == nil {
			if err = decompress(resp); err != nil {
				resp.Body.Close()
			}
		}
	}
	att := router.Attempt{PlatformID: p.ID, PlatformName: p.Name, Ts: ts}
	if err != nil {
		att.Error, att.DurationMs = err.Error(), c.elapsed()
		c.log.Attempts = jsonString([]router.Attempt{att})
		msg := c.tr("upstream") + ": " + err.Error()
		c.log.ResponseBody, c.log.UserResponseBody = "upstream error: "+err.Error(), msg
		c.log.UserResponseHeaders = `{"content-type":"text/plain"}`
		c.finish(502)
		c.reply(502, "text/plain; charset=utf-8", msg)
		return
	}
	defer resp.Body.Close()
	att.StatusCode, att.DurationMs = resp.StatusCode, c.elapsed()
	ttfb := att.DurationMs
	att.TTFBMs = &ttfb
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		att.Error = "HTTP " + strconv.Itoa(resp.StatusCode)
	}
	c.log.Attempts = jsonString([]router.Attempt{att})
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	if c.settings.LogUpstreamRequest {
		logHdr := resp.Header.Clone()
		if len(resp.TransferEncoding) > 0 {
			logHdr.Set("transfer-encoding", strings.Join(resp.TransferEncoding, ", "))
		}
		c.log.UpstreamResponseHeaders = logHeaders(logHdr, false)
	}
	out := clientHeaders(resp.Header)
	if out.Get("content-type") == "" {
		out["Content-Type"] = nil // no sniffed type: Rust sends exactly the upstream headers
	}
	stream := strings.Contains(resp.Header.Get("content-type"), "text/event-stream") ||
		len(resp.TransferEncoding) > 0 && resp.TransferEncoding[0] == "chunked"
	if !stream {
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			c.log.ResponseBody = "upstream error: " + err.Error()
			c.finish(502)
			c.reply(502, "text/plain; charset=utf-8", "upstream error: "+err.Error())
			return
		}
		b = plugin.PassthroughResponse(c.s.d, resp.StatusCode, c.log.Model, b, out)
		u := bodyUsage(b)
		c.log.InputTokens, c.log.OutputTokens, c.log.CacheTokens = u.in, u.out, u.cache
		c.log.CacheWriteTokens, c.log.CacheWrite1hTokens = u.cacheWrite, u.cacheWrite1h
		if c.settings.LogUpstreamRequest {
			c.log.ResponseBody = capped(b, "non-stream")
		}
		if c.settings.LogUserRequest {
			c.log.UserResponseBody = capped(b, "non-stream")
		}
		c.log.UserResponseHeaders = c.log.UpstreamResponseHeaders
		c.finish(resp.StatusCode)
		for k, v := range out {
			c.w.Header()[k] = v
		}
		c.w.WriteHeader(resp.StatusCode)
		_ = http.NewResponseController(c.w).Flush()
		_, _ = c.w.Write(b)
		return
	}
	c.passthroughStream(resp, out)
}

// passthroughStream relays the bytes as they come; usage and bodies are gathered on the side.
func (c *call) passthroughStream(resp *http.Response, out http.Header) {
	c.log.IsStream = true
	c.log.StatusCode = int64(resp.StatusCode)
	c.log.DurationMs = c.elapsed()
	// Rust's terminal row is a copy taken before user_response_headers is set, so it stays empty.
	row := c.log
	c.put()
	for k, v := range out {
		c.w.Header()[k] = v
	}
	c.w.WriteHeader(resp.StatusCode)
	flusher := http.NewResponseController(c.w)
	_ = flusher.Flush()
	s := &sse{call: c, masker: &middleware.Masker{}}
	var line []byte
	flushed := false
	done := func(status int) {
		if flushed {
			return
		}
		flushed = true
		r := row
		r.ActualModel = s.served
		if r.ActualModel == "" {
			r.ActualModel = r.Model
		}
		r.InputTokens, r.OutputTokens, r.CacheTokens = s.usage.in, s.usage.out, s.usage.cache
		r.CacheWriteTokens, r.CacheWrite1hTokens = s.usage.cacheWrite, s.usage.cacheWrite1h
		r.ToolCounts = toolCounts(s.search, s.fetch)
		r.StatusCode, r.Done, r.DurationMs = int64(status), true, c.elapsed()
		r.ResponseBody = ""
		if c.settings.LogUpstreamRequest {
			r.ResponseBody = capped(s.upstream.Bytes(), "stream")
		}
		if c.settings.LogUserRequest {
			r.UserResponseBody = capped(s.client.Bytes(), "stream")
		}
		c.s.logs.Put(r, c.settings)
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			b := buf[:n]
			if c.settings.LogUpstreamRequest {
				keepUpTo(&s.upstream, b)
			}
			if c.settings.LogUserRequest {
				keepUpTo(&s.client, b)
			}
			line = append(line, b...)
			end := bytes.LastIndexByte(line, '\n') + 1
			s.usageLines(string(line[:end]))
			line = append([]byte(nil), line[end:]...)
			if len(line) > maxSSELine {
				line = nil
			}
			if hasTerminator(string(b)) {
				done(200)
			}
			if _, werr := c.w.Write(b); werr != nil || flusher.Flush() != nil {
				done(499)
				return
			}
		}
		if err == io.EOF {
			done(200)
			return
		}
		if err != nil {
			if c.r.Context().Err() != nil {
				done(499)
			} else {
				done(502)
			}
			return
		}
	}
}

// bodyUsage is the usage of a non-stream JSON answer (stream.rs::extract_usage).
func bodyUsage(b []byte) usage {
	v, _ := parseValue(b)
	obj := object(v)
	if _, has := obj["usage"]; !has {
		if in, out, cached, ok := convert.GeminiUsage(obj["usageMetadata"]); ok {
			return usage{in: in, out: out, cache: cached}
		}
	}
	return readUsage(object(obj["usage"]))
}
