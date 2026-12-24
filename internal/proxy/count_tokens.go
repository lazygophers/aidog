package proxy

// POST /v1/messages/count_tokens: asked upstream, estimated locally when that fails.
// Port of Rust aidog_core/src/gateway/proxy/count_tokens.rs.

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/tokenizer"
)

func isCountTokens(path string) bool {
	i := strings.Index(path, "/v1/")
	return i >= 0 && strings.HasSuffix(strings.TrimRight(path[i:], "/"), "/v1/messages/count_tokens")
}

func (c *call) countTokens(g group, raw []byte) {
	value, _ := parseValue(raw)
	body := object(value)
	model := str(body["model"])
	c.log.SourceProtocol, c.log.TargetProtocol, c.log.Model = "anthropic", "anthropic", model

	answer := func(status int, b []byte) {
		c.w.Header().Set("content-type", "application/json")
		c.w.WriteHeader(status)
		_ = http.NewResponseController(c.w).Flush() // chunked, as Rust
		_, _ = c.w.Write(b)
	}
	estimate := func(why string) {
		n := tokenizer.Estimate(raw, model)
		out := []byte(`{"input_tokens":` + strconv.FormatInt(n, 10) + `}`)
		c.log.ResponseBody = why
		c.log.InputTokens = n
		c.log.UserResponseBody = string(out)
		c.log.UserResponseHeaders = `{"content-type":"application/json"}`
		c.finish(200)
		answer(200, out)
	}

	settings := router.DefaultSettings()
	router.Setting(c.s.d, "scheduling", "settings", &settings)
	ua := header(c.r.Header, "user-agent")
	code := detectClient(ua)
	q := router.Query{Group: g.Group, Model: model, Kind: router.Chat, Settings: settings, Sticky: g.Key + "|count_tokens",
		Client: &router.Client{UA: ua, Code: code, Category: clientCategory(code)}}
	res, fail := c.s.routes.Select(&q, nil)
	if fail != nil {
		c.log.Routing = fail.Routing.JSON()
		estimate("route error (local estimate fallback): " + fail.Reason)
		return
	}
	c.log.Routing = res.Routing.JSON()
	if len(res.Routes) == 0 {
		estimate("no candidate platform (local estimate fallback)")
		return
	}
	p := &res.Routes[0].Platform
	c.log.PlatformID, c.log.ActualModel = p.ID, res.Routes[0].Model
	base := p.BaseURL
	for _, e := range p.Endpoints {
		if e.Protocol == "anthropic" {
			base = e.BaseURL
			break
		}
	}
	url := joinUpstream(base, "/v1/messages/count_tokens")
	c.log.UpstreamRequestURL = url
	c.log.UpstreamRequestHeaders = `{"x-api-key":"[REDACTED]","anthropic-version":"2023-06-01"}`
	if body != nil {
		body["model"] = res.Routes[0].Model
		value = body
	}
	out := []byte(jsonString(value))
	if c.settings.LogUpstreamRequest {
		c.log.UpstreamRequestBody = string(out)
	}

	var system struct {
		Request int64 `json:"request_timeout_secs"`
		Connect int64 `json:"connect_timeout_secs"`
	}
	router.Setting(c.s.d, "proxy", "timeout", &system)
	if system.Request <= 0 {
		system.Request = 60
	}
	if system.Connect <= 0 {
		system.Connect = 10
	}
	ctx := context.WithValue(c.r.Context(), connectTimeout{}, time.Duration(system.Connect)*time.Second)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(system.Request)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &releaseBody{b: out})
	var resp *http.Response
	if err == nil {
		req.ContentLength = int64(len(out))
		req.Header = http.Header{"Content-Type": {"application/json"}, "X-Api-Key": {p.APIKey}, "Anthropic-Version": {"2023-06-01"},
			"Accept": {"*/*"}, "Accept-Encoding": {acceptEncoding}, "User-Agent": {""}}
		c.free()
		if resp, err = c.s.clientFor(&p.Extra).Do(req); err == nil {
			defer resp.Body.Close()
			err = decompress(resp)
		}
	}
	if err != nil {
		estimate("upstream error (local estimate fallback): " + err.Error())
		return
	}
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	b, _ := io.ReadAll(resp.Body)
	text := strings.ToValidUTF8(string(b), string(utf8.RuneError))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		estimate("upstream " + strconv.Itoa(resp.StatusCode) + " (local estimate fallback): " + text)
		return
	}
	c.log.ResponseBody, c.log.UserResponseBody = text, text
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	v, _ := parseValue(b)
	c.log.InputTokens, _ = num(object(v)["input_tokens"])
	c.finish(resp.StatusCode)
	answer(200, b)
}
