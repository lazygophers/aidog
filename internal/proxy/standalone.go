package proxy

// Decision requests, standalone search endpoints and the Responses sub-endpoints.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	pp "github.com/lazygophers/aidog/internal/db/ent/maindb/platformpreset"
	"github.com/lazygophers/aidog/internal/router"
)

func isDecision(path string) bool {
	return strings.HasSuffix(strings.TrimRight(path, "/"), "/systemone")
}

func isImageVariation(path string) bool {
	return strings.HasSuffix(strings.TrimRight(path, "/"), "/images/variations")
}

func isResponsesSub(path string) bool {
	i := strings.Index(path, "/v1/")
	return i >= 0 && strings.HasPrefix(strings.TrimRight(path[i:], "/"), "/v1/responses/")
}

func (c *call) decision(g group, raw []byte) {
	c.log.SourceProtocol, c.log.TargetProtocol = "typesafe", "typesafe"
	value, ok := c.parseAux(raw)
	if !ok {
		return
	}
	order := convert.NewOrder(value, raw)
	model := str(object(value)["model"])
	c.log.Model = model
	q := router.Query{Model: model, Kind: router.Decision, Sticky: g.Key + "|decision"}
	c.relayLoop(g, q, func(route *router.Route, t timeouts, last bool) (bool, bool) {
		p := &route.Platform
		base := p.BaseURL
		if ep := endpointByOrder(p.Endpoints, router.SupportedProtocols(c.s.d, p.Type, route.Model),
			"typesafe", "openai", "openai_completions", "openai_responses"); ep != nil {
			base = ep.BaseURL
		}
		target := joinUpstream(base, "/systemone")
		if m := object(value); m != nil {
			m["model"] = route.Model
		}
		out := []byte(order.Text(value))
		u := c.begin(route, target, route.Model)
		c.log.UpstreamRequestHeaders = jsonRequestHeaders
		if c.settings.LogUpstreamRequest {
			c.log.UpstreamRequestBody = string(out)
		}
		defer func() { u.cancel() }()
		resp, err := c.post(&u, t, target, out, jsonHeaders(p.APIKey))
		if err != nil {
			return c.auxTransport(u.att, u.started, err, last)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return c.nonSuccess(resp, u.att, p, u.started, last), false
		}
		b, _ := io.ReadAll(resp.Body)
		client, cost := decisionAnswer(b)
		u.att.DurationMs = time.Since(u.started).Milliseconds()
		c.commit(u.att)
		v, _ := parseValue(b)
		usage := bodyUsageOf(object(v))
		c.log.InputTokens, c.log.OutputTokens, c.log.CacheTokens = usage.in, usage.out, usage.cache
		c.log.CacheWriteTokens, c.log.CacheWrite1hTokens = usage.cacheWrite, usage.cacheWrite1h
		c.log.ToolCounts = toolCounts(serverTools(object(v)["usage"]))
		c.log.EstCost = cost
		c.log.ResponseBody = strings.ToValidUTF8(string(b), string(utf8.RuneError))
		c.log.UserResponseBody = strings.ToValidUTF8(string(client), string(utf8.RuneError))
		c.jsonDone(200, client)
		return false, false
	})
}

// jsonDone books and sends a successful JSON answer.
func (c *call) jsonDone(status int, body []byte) {
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.finish(status)
	c.w.Header().Set("content-type", "application/json")
	chunked(c.w)
	_, _ = c.w.Write(body)
}

// decisionAnswer drops the upstream's id, provider and usage.cost, and returns that cost.
func decisionAnswer(b []byte) ([]byte, float64) {
	v, ok := parseValue(b)
	if !ok {
		return b, 0
	}
	order := convert.NewOrder(v, b)
	m := object(v)
	var cost float64
	if n, ok := object(m["usage"])["cost"].(json.Number); ok {
		cost, _ = n.Float64()
	}
	if m != nil {
		delete(m, "id")
		delete(m, "provider")
	}
	if u := object(m["usage"]); u != nil {
		delete(u, "cost")
	}
	return []byte(order.Text(v)), cost
}

// toolsEndpoints reads every platform preset's tools_endpoints: code -> key -> URL.
// Cached with the presets: every chat request asks.
func (s *Server) toolsEndpoints() map[string]map[string]string {
	return router.Cached(s.d, router.CachePresets, "tools_endpoints", s.readToolsEndpoints)
}

func (s *Server) readToolsEndpoints() (map[string]map[string]string, bool) {
	out := map[string]map[string]string{}
	rows, err := s.d.Main.Reader.PlatformPreset.Query().Where(pp.DeletedAt(0), func(sel *sql.Selector) {
		sel.Where(sql.Like(sel.C(pp.FieldPresetData), "%tools_endpoints%"))
	}).Select(pp.FieldPresetData).All(db.Bg)
	if err != nil {
		slog.Warn("read tools endpoints", "error", err)
		return out, false
	}
	for _, r := range rows {
		var p struct {
			Tools map[string]string `json:"tools_endpoints"`
		}
		if json.Unmarshal([]byte(r.PresetData), &p) == nil {
			out[r.ID] = p.Tools
		}
	}
	return out, true
}

// toolKey is the first declared tool (by key) whose URL has the request's path, /proxy tolerated.
func toolKey(tools map[string]string, path string) (key, target string) {
	p := strings.TrimRight(path, "/")
	rest, mounted := strings.CutPrefix(p, "/proxy")
	for k, u := range tools {
		declared := u
		if _, after, ok := strings.Cut(u, "://"); ok {
			declared = after
		}
		if i := strings.IndexByte(declared, '/'); i >= 0 {
			declared = declared[i:]
		} else {
			declared = "/"
		}
		if (declared == p || mounted && declared == rest) && (key == "" || k < key) {
			key, target = k, u
		}
	}
	return key, target
}

func isToolsPath(declared map[string]map[string]string, path string) bool {
	for _, tools := range declared {
		if k, _ := toolKey(tools, path); k != "" {
			return true
		}
	}
	return false
}

// toolSucceeded says whether the answer carries a result, the condition for billing the call.
func toolSucceeded(platformType, key string, body []byte) bool {
	v, _ := parseValue(body)
	o := object(v)
	array := func(k string) bool { return len(list(o[k])) > 0 }
	text := func(k string) bool { return strings.TrimSpace(str(o[k])) != "" }
	switch platformType {
	case "deepseek":
		if key == "fetch" {
			return text("content")
		}
		return array("results")
	case "kimi", "kimi_en":
		if key == "fetch" {
			return text("markdown")
		}
		return array("search_results")
	case "glm", "glm_en":
		return array("search_result")
	case "stepfun":
		return array("results")
	case "qianfan":
		return array("choices")
	}
	return false
}

func (c *call) tools(g group, raw []byte, declared map[string]map[string]string) {
	c.log.SourceProtocol, c.log.TargetProtocol, c.toolsCall = "tools", "tools", true
	path := c.r.URL.Path
	q := router.Query{Kind: router.Tools, Sticky: g.Key + "|tools", Tools: func(platformType string) bool {
		k, _ := toolKey(declared[platformType], path)
		return k != ""
	}}
	c.relayLoop(g, q, func(route *router.Route, t timeouts, last bool) (bool, bool) {
		p := &route.Platform
		key, target := toolKey(declared[p.Type], path)
		if key == "" {
			return true, false
		}
		c.log.Model = "tools:" + key
		var extra struct {
			AppBuilder string `json:"appbuilder_key"`
		}
		if p.Type == "qianfan" {
			_ = json.Unmarshal([]byte(p.Extra), &extra)
		}
		u := c.begin(route, target, "")
		h := jsonHeaders(p.APIKey)
		c.log.UpstreamRequestHeaders = jsonRequestHeaders
		if extra.AppBuilder != "" {
			h = http.Header{"Content-Type": {"application/json"}, "X-Appbuilder-Authorization": {"Bearer " + extra.AppBuilder}}
			c.log.UpstreamRequestHeaders = `{"x-appbuilder-authorization":"[REDACTED]","content-type":"application/json"}`
		}
		if c.settings.LogUpstreamRequest {
			c.log.UpstreamRequestBody = strings.ToValidUTF8(string(raw), string(utf8.RuneError))
		}
		defer func() { u.cancel() }()
		resp, err := c.post(&u, t, target, bytes.Clone(raw), h)
		if err != nil {
			return c.auxTransport(u.att, u.started, err, last)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return c.nonSuccess(resp, u.att, p, u.started, last), false
		}
		b, _ := io.ReadAll(resp.Body)
		u.att.DurationMs = time.Since(u.started).Milliseconds()
		c.commit(u.att)
		c.log.ToolCounts = nil
		if toolSucceeded(p.Type, key, b) {
			c.log.ToolCounts = []billing.ToolCount{{Name: key, N: 1}}
		}
		text := strings.ToValidUTF8(string(b), string(utf8.RuneError))
		c.log.ResponseBody, c.log.UserResponseBody = text, text
		// Quota windows do not count search calls, so the loop's usage is not recorded.
		billing.Settle(c.s.d, billing.Settlement{CodingPlan: c.codingPlan, BaseURL: c.quotaBase, APIKey: c.quotaKey, Call: billing.Call{
			Model: c.log.Model, PlatformType: c.platformType, Extra: c.extra, PlatformID: p.ID, CreatedAt: c.log.CreatedAt, Tools: c.log.ToolCounts}})
		c.jsonDone(200, b)
		return false, false
	})
}

// responsesSub relays retrieve / cancel / delete / compact / input_items to a Responses platform.
func (c *call) responsesSub(g group, raw []byte) {
	c.log.SourceProtocol, c.log.TargetProtocol = convert.Responses, convert.Responses
	all, err := router.GroupPlatforms(c.s.d, g.ID)
	if err != nil {
		c.fail(500, "group platforms error: "+err.Error(), c.tr("route")+": "+err.Error())
		return
	}
	probe := c.clientGate()
	var platforms []router.Platform
	rejected := false
	for _, p := range all {
		enabled := p.Status != "disabled" && p.Status != "auto_disabled"
		if enabled && !router.ClientAllowed(p.Extra, probe) {
			rejected = true
			continue
		}
		if enabled {
			platforms = append(platforms, p)
		}
	}
	if rejected && len(platforms) == 0 {
		c.noEval = true
		c.routeFail(&router.Fail{Reason: router.FailClient})
		return
	}
	if len(platforms) == 0 {
		c.fail(503, "no responses-capable or enabled platform for responses subendpoint", c.tr("route"))
		return
	}
	p, base := platforms[0], platforms[0].BaseURL
	if len(p.Endpoints) > 0 {
		base = p.Endpoints[0].BaseURL
	}
find:
	for _, candidate := range platforms {
		for _, ep := range candidate.Endpoints {
			if ep.Protocol == convert.Responses {
				p, base = candidate, ep.BaseURL
				break find
			}
		}
	}
	c.log.PlatformID = p.ID
	if strings.TrimSpace(base) == "" {
		msg := c.tr("upstream") + ": base_url 缺失"
		c.log.UserResponseHeaders, c.log.UserResponseBody = `{"content-type":"text/plain"}`, msg
		c.fail(502, "base_url missing", msg)
		return
	}
	path := c.r.URL.Path
	target := strings.TrimRight(base, "/") + path[strings.Index(path, "/v1/")+len("/v1"):]
	c.log.UpstreamRequestURL = target
	c.log.UpstreamRequestHeaders = `{"authorization":"[REDACTED]","openai-beta":"responses=experimental"}`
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
	req, err := http.NewRequestWithContext(ctx, c.r.Method, target, bytes.NewReader(raw))
	var resp *http.Response
	if err == nil {
		req.Header = http.Header{"Authorization": {"Bearer " + p.APIKey}, "Openai-Beta": {"responses=experimental"}}
		if len(raw) > 0 {
			req.Header.Set("Content-Type", "application/json")
			c.log.UpstreamRequestBody = strings.ToValidUTF8(string(raw), string(utf8.RuneError))
		}
		reqwestDefaults(req.Header)
		c.free()
		if resp, err = c.s.clientFor(&p.Extra).Do(req); err == nil {
			if err = decompress(resp); err != nil {
				resp.Body.Close()
			}
		}
	}
	if err != nil {
		msg := c.tr("upstream") + ": " + err.Error()
		c.log.UserResponseBody = msg
		c.fail(502, "upstream error: "+err.Error(), msg)
		return
	}
	defer resp.Body.Close()
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	contentType := resp.Header.Get("content-type")
	if contentType == "" {
		contentType = "application/json"
	}
	b, _ := io.ReadAll(resp.Body)
	text := strings.ToValidUTF8(string(b), string(utf8.RuneError))
	c.log.ResponseBody, c.log.UserResponseBody = text, text
	c.log.UserResponseHeaders = `{"content-type":"` + contentType + `"}`
	c.finish(resp.StatusCode)
	c.w.Header().Set("content-type", contentType)
	c.w.WriteHeader(resp.StatusCode)
	_ = http.NewResponseController(c.w).Flush()
	_, _ = c.w.Write(b)
}
