package proxy

// The non-chat endpoints that walk a route loop: embeddings, rerank, images and audio. Port of
// Rust gateway/proxy/aux_model.rs.

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/router"
)

type auxSpec struct {
	kind           router.Kind
	apiPath, label string
	usage          func(body map[string]any) (in, out int64)
	// units is the billed count of a call; nil = not metered.
	units                            func(req, body map[string]any) int64
	multipart, binary, streamCapable bool
}

var embeddingSpec = auxSpec{kind: router.Embedding, apiPath: "/embeddings", label: "embeddings",
	usage: func(b map[string]any) (int64, int64) { return bodyUsageOf(b).in, 0 }}

var rerankSpec = auxSpec{kind: router.Rerank, apiPath: "/rerank", label: "rerank", usage: rerankUsage,
	units: func(_, b map[string]any) int64 {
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
	return endpointByOrder(eps, supported, "openai", "openai_completions", "openai_responses")
}

func endpointByOrder(eps []router.Endpoint, supported []string, order ...string) *router.Endpoint {
	pick := func(ok func(string) bool) *router.Endpoint {
		for _, proto := range order {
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

// parseAux parses the JSON body of a non-chat endpoint; a bad body is answered here.
func (c *call) parseAux(raw []byte) (any, bool) {
	value, ok := parseValue(raw)
	if !ok {
		e := serdeError(raw)
		c.fail(400, "parse request json error: "+e, c.tr("parseJson")+": "+e)
		return nil, false
	}
	return value, true
}

// relayLoop selects the group's platforms of one request kind and calls attempt for each try.
func (c *call) relayLoop(g group, q router.Query, attempt func(route *router.Route, t timeouts, last bool) (retry, connectFailed bool)) {
	c.loadRules()
	c.noEval = true
	q.Group, q.Settings, q.Client = g.Group, router.DefaultSettings(), c.clientGate()
	router.Setting(c.s.d, "scheduling", "settings", &q.Settings)
	res, fail := c.s.routes.Select(&q, nil)
	if fail != nil {
		c.routeFail(fail)
		return
	}
	c.loop = c.s.routes.NewLoop(q, q.Model, res)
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
		retry, connectFailed := attempt(route, t, c.loop.Begin())
		if !retry {
			return
		}
		c.loop.Failed(connectFailed)
		c.syncLog()
	}
}

// upstreamCall is one request to the platform of an attempt.
type upstreamCall struct {
	p       *router.Platform
	att     router.Attempt
	started time.Time
	cancel  context.CancelFunc
}

// begin fills the log and billing fields of an attempt.
func (c *call) begin(route *router.Route, target, model string) upstreamCall {
	p := &route.Platform
	c.extra, c.platformType, c.routeModel = p.Extra, p.Type, route.Model
	c.codingPlan = false
	c.quotaBase, c.quotaKey = p.BaseURL, apiKey(p)
	for _, ep := range p.Endpoints {
		c.codingPlan = c.codingPlan || ep.CodingPlan
	}
	c.log.PlatformID, c.log.ActualModel, c.log.UpstreamRequestURL = p.ID, model, target
	started := time.Now()
	return upstreamCall{p: p, started: started, cancel: func() {},
		att: router.Attempt{PlatformID: p.ID, PlatformName: p.Name, Ts: started.UnixMilli(), Model: route.Model}}
}

// post sends the upstream request and records the status and headers of the answer. The caller
// closes the body and calls u.cancel.
func (c *call) post(u *upstreamCall, t timeouts, target string, body []byte, h http.Header) (*http.Response, error) {
	ctx := context.WithValue(c.r.Context(), connectTimeout{}, t.connect)
	ctx, u.cancel = context.WithTimeout(ctx, t.request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &releaseBody{b: body})
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(body))
	req.Header = h
	reqwestDefaults(req.Header)
	c.free()
	resp, err := c.s.clientFor(&u.p.Extra).Do(req)
	if err != nil {
		return nil, err
	}
	if err = decompress(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	u.att.StatusCode = resp.StatusCode
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	if c.settings.LogUpstreamRequest {
		logHdr := resp.Header.Clone()
		if len(resp.TransferEncoding) > 0 {
			logHdr.Set("transfer-encoding", strings.Join(resp.TransferEncoding, ", "))
		}
		c.log.UpstreamResponseHeaders = logHeaders(logHdr, false)
	}
	return resp, nil
}

func jsonHeaders(key string) http.Header {
	return http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer " + key}}
}

const jsonRequestHeaders = `{"authorization":"[REDACTED]","content-type":"application/json"}`

func (c *call) aux(g group, raw []byte, spec *auxSpec) {
	c.log.SourceProtocol, c.log.TargetProtocol = spec.label, spec.label
	var value any
	if !spec.multipart {
		var ok bool
		if value, ok = c.parseAux(raw); !ok {
			return
		}
	}
	a := &auxRequest{spec: spec, value: value, raw: raw, contentType: c.r.Header.Get("content-type")}
	if !spec.multipart {
		a.order = convert.NewOrder(value, raw)
		a.model = str(object(value)["model"])
		a.fields = object(cloneValue(value))
	} else {
		a.model = formField(raw, "model")
	}
	c.log.Model = a.model
	if spec.apiPath == "/images/edits" {
		if msg := validateImageEdit(raw, a.contentType); msg != "" {
			c.reject(400, msg)
			return
		}
	}
	if spec.kind == router.Image {
		if format := a.streamFormatConflict(); format != "" {
			c.reject(400, "streaming is unsupported for output_format="+format)
			return
		}
	}
	q := router.Query{Model: a.model, Kind: spec.kind, Sticky: g.Key + "|" + spec.label}
	if !spec.multipart {
		q.Body = raw
	}
	c.relayLoop(g, q, func(route *router.Route, t timeouts, last bool) (bool, bool) {
		return c.auxAttempt(a, route, t, last)
	})
}

// reject refuses a request the gateway checks itself.
func (c *call) reject(status int, msg string) {
	c.log.ResponseBody = msg
	c.finish(status)
	c.reply(status, "text/plain; charset=utf-8", msg)
}

type auxRequest struct {
	spec  *auxSpec
	value any
	// fields is the request as received; value gets the routed model written into it.
	fields      map[string]any
	order       convert.Order
	raw         []byte
	model       string
	contentType string
}

func (c *call) auxAttempt(a *auxRequest, route *router.Route, t timeouts, last bool) (retry, connectFailed bool) {
	spec, p := a.spec, &route.Platform
	stream := spec.streamCapable && a.streamRequested()
	gemini := spec.kind == router.Image && imageGeminiDialect(p.Extra)
	if gemini && stream {
		att := router.Attempt{Kind: "stream_unsupported", Exclusion: router.ExcludePlatform, PlatformID: p.ID, PlatformName: p.Name,
			Error: "gemini image dialect does not support streaming partial images (Interactions API has no partial-image events)",
			Ts:    time.Now().UnixMilli(), Model: route.Model}
		c.loop.Unsupported(att, false)
		if !last {
			return true, false
		}
		c.imageTerminal(p.ID, 501, "image streaming not supported by gemini dialect (no intermediate images available)")
		return false, false
	}
	base, path := p.BaseURL, spec.apiPath
	if gemini {
		path = geminiAPIPath
	} else if ep := openAIEndpoint(p.Endpoints, router.SupportedProtocols(c.s.d, p.Type, route.Model)); ep != nil {
		base = ep.BaseURL
	}
	target := joinUpstream(base, path)
	contentType := "application/json"
	if spec.multipart && !gemini {
		if contentType = a.contentType; contentType == "" {
			contentType = "multipart/form-data"
		}
	}
	var out []byte
	switch {
	case gemini:
		var v string
		var msg string
		if spec.multipart {
			v, msg = editToGemini(a.raw, boundaryOf(a.contentType), route.Model)
		} else {
			v, msg = generationToGemini(a.fields, a.raw, route.Model)
		}
		if msg != "" {
			att := router.Attempt{Kind: "param_incompatible", Exclusion: router.ExcludePlatform, PlatformID: p.ID, PlatformName: p.Name,
				Error: msg, Ts: time.Now().UnixMilli(), Model: route.Model}
			c.loop.Unsupported(att, false)
			if !last {
				return true, false
			}
			c.imageTerminal(p.ID, 400, msg)
			return false, false
		}
		out = []byte(v)
	case spec.multipart:
		out = a.raw
		if spec.kind == router.Image {
			out = rewriteFormModel(a.raw, route.Model)
		}
	default:
		if m := object(a.value); m != nil {
			m["model"] = route.Model
		}
		out = []byte(a.order.Text(a.value))
	}
	u := c.begin(route, target, route.Model)
	h := http.Header{"Content-Type": {contentType}}
	if gemini {
		h.Set("x-goog-api-key", p.APIKey)
		h.Set("Api-Revision", geminiAPIRevision)
		c.log.UpstreamRequestHeaders = `{"x-goog-api-key":"[REDACTED]","content-type":"` + contentType + `","api-revision":"` + geminiAPIRevision + `"}`
	} else {
		h.Set("Authorization", "Bearer "+p.APIKey)
		c.log.UpstreamRequestHeaders = `{"authorization":"[REDACTED]","content-type":"` + contentType + `"}`
	}
	c.log.UpstreamRequestBody = ""
	if c.settings.LogUpstreamRequest && (!spec.multipart || gemini) {
		c.log.UpstreamRequestBody = strings.ToValidUTF8(string(out), string(utf8.RuneError))
	}
	defer func() { u.cancel() }()
	resp, err := c.post(&u, t, target, out, h)
	if err != nil {
		return c.auxTransport(u.att, u.started, err, last)
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("content-type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		c.image = spec.kind == router.Image
		return c.nonSuccess(resp, u.att, p, u.started, last), false
	}
	if stream {
		if !strings.Contains(ct, "text/event-stream") {
			att := u.att
			att.Kind, att.ErrorClass, att.Effects = "stream_unsupported", "service", []string{"penalty_server"}
			att.Error, att.DurationMs = "upstream returned non-stream response for stream=true ("+ct+")", time.Since(u.started).Milliseconds()
			c.loop.Unsupported(att, true)
			if !last {
				return true, false
			}
			c.imageTerminal(p.ID, 501, "image streaming not supported by upstream (no intermediate images available)")
			return false, false
		}
		u.att.DurationMs = time.Since(u.started).Milliseconds()
		c.commit(u.att)
		c.imageStream(resp, ct)
		return false, false
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return c.auxTransport(u.att, u.started, err, last)
	}
	if gemini {
		converted, msg := interactionToOpenAI(b, route.Model)
		if msg != "" {
			msg = "gemini interaction response not convertible: " + msg
			att := u.att
			att.Kind, att.ErrorClass, att.Exclusion, att.Effects = "response_unconvertible", "service", router.ExcludePlatform, []string{"penalty_server"}
			att.Error, att.DurationMs = msg, time.Since(u.started).Milliseconds()
			c.loop.Unsupported(att, true)
			if !last {
				return true, false
			}
			c.imageTerminal(p.ID, 502, msg)
			return false, false
		}
		b = converted
	}
	answer := b
	if !spec.binary && a.model != "" {
		answer = replaceModel(b, a.model)
	}
	u.att.DurationMs = time.Since(u.started).Milliseconds()
	c.commit(u.att)
	v, _ := parseValue(b)
	obj := object(v)
	c.log.InputTokens, c.log.OutputTokens = spec.usage(obj)
	if spec.kind == router.Image {
		state := "estimated"
		if c.log.InputTokens > 0 || c.log.OutputTokens > 0 || len(list(obj["data"])) > 0 {
			state = "known"
		}
		c.setFeeState(state)
	}
	c.log.ToolCounts = nil
	if spec.units != nil {
		c.log.ToolCounts = []billing.ToolCount{{Name: billing.SearchUnits, N: spec.units(a.fields, obj)}}
	}
	text := strings.ToValidUTF8(string(b), "\uFFFD")
	if spec.binary {
		text = binaryNote(len(b))
	}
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
