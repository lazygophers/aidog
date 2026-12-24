package proxy

// Embeddings and rerank: the platform's embedding / rerank slot chain, OpenAI family endpoint,
// only the model rewritten. Port of Rust gateway/proxy/aux_model.rs (EMBEDDING, RERANK).

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/router"
)

type auxSpec struct {
	kind           router.Kind
	apiPath, label string
	usage          func(body map[string]any) (in, out int64)
	// units is the billed count of a call; nil = not metered.
	units func(body map[string]any) int64
}

var embeddingSpec = auxSpec{kind: router.Embedding, apiPath: "/embeddings", label: "embeddings",
	usage: func(b map[string]any) (int64, int64) { return bodyUsageOf(b).in, 0 }}

var rerankSpec = auxSpec{kind: router.Rerank, apiPath: "/rerank", label: "rerank", usage: rerankUsage,
	units: func(b map[string]any) int64 {
		if n, ok := num(object(object(b["meta"])["billed_units"])["search_units"]); ok {
			return n
		}
		return 1
	}}

func bodyUsageOf(obj map[string]any) usage {
	if _, has := obj["usage"]; !has {
		if in, out, cached, ok := convert.GeminiUsage(obj["usageMetadata"]); ok {
			return usage{in: in, out: out, cache: cached}
		}
	}
	return readUsage(object(obj["usage"]))
}

// rerankUsage: Jina usage.total_tokens, SiliconFlow meta.tokens, Cohere meta.billed_units.
func rerankUsage(b map[string]any) (int64, int64) {
	if t, ok := num(object(b["usage"])["total_tokens"]); ok {
		return t, 0
	}
	for _, k := range []string{"tokens", "billed_units"} {
		m := object(object(b["meta"])[k])
		in, _ := num(m["input_tokens"])
		out, _ := num(m["output_tokens"])
		if m != nil && (in > 0 || out > 0) {
			return in, out
		}
	}
	return 0, 0
}

// openAIEndpoint picks openai, then completions, then responses; within the model's supported
// protocols first, all endpoints when none of those matches.
func openAIEndpoint(eps []router.Endpoint, supported []string) *router.Endpoint {
	pick := func(ok func(string) bool) *router.Endpoint {
		for _, proto := range []string{"openai", "openai_completions", "openai_responses"} {
			for i := range eps {
				if eps[i].Protocol == proto && ok(proto) {
					return &eps[i]
				}
			}
		}
		return nil
	}
	if ep := pick(func(p string) bool { return slicesContains(supported, p) }); ep != nil {
		return ep
	}
	return pick(func(string) bool { return true })
}

func slicesContains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func (c *call) aux(g group, raw []byte, spec *auxSpec) {
	c.log.SourceProtocol, c.log.TargetProtocol = spec.label, spec.label
	value, ok := parseValue(raw)
	if !ok {
		e := serdeError(raw)
		c.fail(400, "parse request json error: "+e, c.tr("parseJson")+": "+e)
		return
	}
	model := str(object(value)["model"])
	c.log.Model = model
	c.loadRules()
	settings := router.DefaultSettings()
	router.Setting(c.s.d, "scheduling", "settings", &settings)
	q := router.Query{Group: g.Group, Model: model, Kind: spec.kind, Settings: settings, Sticky: g.Key + "|" + spec.label,
		Body: raw, Client: c.clientGate()}
	res, fail := c.s.routes.Select(&q, nil)
	if fail != nil {
		c.noEval = true
		c.routeFail(fail)
		return
	}
	c.loop = c.s.routes.NewLoop(q, model, res)
	c.loop.BeforeWait = c.free
	if c.s.wait != nil {
		c.loop.Wait = *c.s.wait
	}
	c.routing = c.loop.Routing
	var system struct {
		Request int64 `json:"request_timeout_secs"`
		Connect int64 `json:"connect_timeout_secs"`
	}
	router.Setting(c.s.d, "proxy", "timeout", &system)
	t := timeouts{request: 60 * time.Second, connect: 10 * time.Second}
	if system.Request > 0 {
		t.request = time.Duration(system.Request) * time.Second
	}
	if system.Connect > 0 {
		t.connect = time.Duration(system.Connect) * time.Second
	}
	order := convert.NewOrder(value, raw)
	defer c.loop.Close()
	for {
		route := c.loop.Next(c.r.Context())
		if route == nil {
			if c.r.Context().Err() != nil {
				c.finish(499)
				return
			}
			c.exhausted()
			return
		}
		if !c.loop.Acquire() {
			c.syncLog()
			continue
		}
		last := c.loop.Begin()
		retry, connectFailed := c.auxAttempt(spec, route, value, order, t, last)
		if !retry {
			return
		}
		c.loop.Failed(connectFailed)
		c.syncLog()
	}
}

func (c *call) auxAttempt(spec *auxSpec, route *router.Route, value any, order convert.Order, t timeouts, last bool) (retry, connectFailed bool) {
	p := &route.Platform
	base := p.BaseURL
	if ep := openAIEndpoint(p.Endpoints, router.SupportedProtocols(c.s.d, p.Type, route.Model)); ep != nil {
		base = ep.BaseURL
	}
	target := joinUpstream(base, spec.apiPath)
	if m := object(value); m != nil {
		m["model"] = route.Model
	}
	out := []byte(order.Text(value))
	c.extra, c.platformType, c.routeModel = p.Extra, p.Type, route.Model
	c.codingPlan = false
	c.quotaBase, c.quotaKey = p.BaseURL, apiKey(p)
	for _, ep := range p.Endpoints {
		c.codingPlan = c.codingPlan || ep.CodingPlan
	}
	c.log.PlatformID, c.log.ActualModel, c.log.UpstreamRequestURL = p.ID, route.Model, target
	c.log.UpstreamRequestHeaders = `{"authorization":"[REDACTED]","content-type":"application/json"}`
	if c.settings.LogUpstreamRequest {
		c.log.UpstreamRequestBody = string(out)
	}
	started := time.Now()
	att := router.Attempt{PlatformID: p.ID, PlatformName: p.Name, Ts: started.UnixMilli(), Model: route.Model}

	ctx, cancel := context.WithTimeout(context.WithValue(c.r.Context(), connectTimeout{}, t.connect), t.request)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &releaseBody{b: out})
	var resp *http.Response
	if err == nil {
		req.ContentLength = int64(len(out))
		req.Header = http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer " + p.APIKey}}
		reqwestDefaults(req.Header)
		c.free()
		if resp, err = c.s.clientFor(&p.Extra).Do(req); err == nil {
			if err = decompress(resp); err != nil {
				resp.Body.Close()
			}
		}
	}
	if err != nil {
		return c.auxTransport(att, started, err, last)
	}
	defer resp.Body.Close()
	att.StatusCode = resp.StatusCode
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	if c.settings.LogUpstreamRequest {
		logHdr := resp.Header.Clone()
		if len(resp.TransferEncoding) > 0 {
			logHdr.Set("transfer-encoding", strings.Join(resp.TransferEncoding, ", "))
		}
		c.log.UpstreamResponseHeaders = logHeaders(logHdr, false)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return c.nonSuccess(resp, att, p, started, last), false
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return c.auxTransport(att, started, err, last)
	}
	ct := resp.Header.Get("content-type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	answer := b
	if requested := c.log.Model; requested != "" {
		answer = replaceModel(b, requested)
	}
	att.DurationMs = time.Since(started).Milliseconds()
	c.commit(att)
	v, _ := parseValue(b)
	obj := object(v)
	c.log.InputTokens, c.log.OutputTokens = spec.usage(obj)
	c.log.ToolCounts = nil
	if spec.units != nil {
		c.log.ToolCounts = []billing.ToolCount{{Name: billing.SearchUnits, N: spec.units(obj)}}
	}
	text := strings.ToValidUTF8(string(b), "\uFFFD")
	c.log.ResponseBody, c.log.UserResponseBody = text, text
	c.log.UserResponseHeaders = jsonString(map[string]string{"content-type": ct})
	c.account(c.log)
	c.finish(200)
	c.w.Header().Set("content-type", ct)
	chunked(c.w)
	_, _ = c.w.Write(answer)
	return false, false
}

func (c *call) auxTransport(att router.Attempt, started time.Time, err error, last bool) (bool, bool) {
	if c.r.Context().Err() != nil {
		c.syncLog()
		c.finish(499)
		return false, false
	}
	var op *net.OpError
	connect := errors.As(err, &op) && op.Op == "dial"
	att.Error, att.DurationMs = "upstream error: "+err.Error(), time.Since(started).Milliseconds()
	c.loop.TransportFailed(att, connect, last)
	if !last {
		return true, connect
	}
	c.syncLog()
	c.fail(502, att.Error, c.tr("upstream")+": "+err.Error())
	return false, false
}

// replaceModel sets "model" of a JSON object answer to the client's name (stream.rs::replace_model_in_json).
func replaceModel(b []byte, model string) []byte {
	v, ok := parseValue(b)
	if !ok {
		return b
	}
	order := convert.NewOrder(v, b)
	if m := object(v); m != nil {
		if str(m["model"]) == model {
			return b
		}
		m["model"] = model
	}
	return []byte(order.Text(v))
}
