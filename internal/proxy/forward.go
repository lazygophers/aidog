package proxy

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"

	"github.com/lazygophers/aidog/internal/adapter"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/pluginproto"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

const (
	maxLoggedBody  = 16 << 20
	maxSSELine     = 1 << 20
	peekBytes      = 64 << 10
	peekChunks     = 64
	pingInterval   = 30 * time.Second
	anthropicPing  = "event: ping\ndata: {\"type\":\"ping\"}\n\n"
	acceptEncoding = "zstd,gzip,deflate,br"
)

// upstreamRequest builds the outbound headers and their redacted form for the log.
func upstreamRequest(in http.Header, clientType, protocol, key, model string) (http.Header, map[string]string) {
	out, logged := http.Header{}, map[string]string{}
	for k, vs := range in {
		name := strings.ToLower(k)
		if stripped[name] {
			continue
		}
		for _, v := range vs {
			out.Add(k, v)
			if !visible(v) {
				v = ""
			}
			if sensitive(name) {
				v = redactValue(v)
			}
			logged[name] = v
		}
	}
	out.Set("Content-Type", "application/json")
	logged["Content-Type"] = "application/json"
	sim := simulations[clientType]
	// An empty value stops net/http from adding its own User-Agent.
	out["User-Agent"] = []string{""}
	if sim.UserAgent != "" {
		m := model
		if m == "" {
			m = "unknown"
		}
		ua := strings.ReplaceAll(sim.UserAgent, "{model}", m)
		out.Set("User-Agent", ua)
		logged["User-Agent"] = ua
	}
	id := uuid4()
	uuid := id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	for _, h := range authHeaders(sim, protocol, key, uuid) {
		out.Add(h.Name, h.Value)
	}
	for _, h := range authHeaders(sim, protocol, "[REDACTED]", uuid) {
		logged[h.Name] = h.Value
	}
	if out.Get("Accept") == "" {
		out.Set("Accept", "*/*")
	}
	if out.Get("Accept-Encoding") == "" && out.Get("Range") == "" {
		out.Set("Accept-Encoding", acceptEncoding)
	}
	return out, logged
}

type readCloser struct {
	io.Reader
	io.Closer
}

// decompress undoes the response's content encoding and drops the headers that described it.
func decompress(resp *http.Response) error {
	var r io.Reader
	var err error
	switch strings.ToLower(resp.Header.Get("content-encoding")) {
	case "gzip":
		r, err = gzip.NewReader(resp.Body)
	case "deflate":
		r, err = zlib.NewReader(resp.Body)
	case "br":
		r = brotli.NewReader(resp.Body)
	case "zstd":
		var d *zstd.Decoder
		if d, err = zstd.NewReader(resp.Body, zstd.WithDecoderConcurrency(1)); err == nil {
			r = d.IOReadCloser()
		}
	default:
		return nil
	}
	if err != nil {
		return err
	}
	resp.Body = readCloser{r, resp.Body}
	resp.Header.Del("content-encoding")
	resp.Header.Del("content-length")
	return nil
}

// Response headers that describe the upstream connection or encoding, not the payload.
var dropResponse = []string{"content-encoding", "content-length", "transfer-encoding", "connection", "keep-alive",
	"proxy-authenticate", "proxy-authorization", "te", "trailer", "upgrade", "x-magpie-provider"}

func clientHeaders(upstream http.Header) http.Header {
	h := upstream.Clone()
	for _, n := range dropResponse {
		h.Del(n)
	}
	return h
}

func capped(b []byte, what string) string {
	if len(b) > maxLoggedBody {
		return strings.ToValidUTF8(string(b[:maxLoggedBody]), string(utf8.RuneError)) + "\n[truncated: " + what + " body exceeded size limit]"
	}
	return strings.ToValidUTF8(string(b), string(utf8.RuneError))
}

// forward drives the attempt loop until an answer has been written to the client.
func (c *call) forward(g group, raw []byte, stream bool) {
	system := struct {
		Request int64 `json:"request_timeout_secs"`
		Connect int64 `json:"connect_timeout_secs"`
	}{}
	router.Setting(c.s.d, "proxy", "timeout", &system)
	t := resolveTimeouts(g.Group, c.mapModel, system.Request, system.Connect, stream)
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
		// The gateway runs the web tool itself unless the platform is Anthropic's own.
		if c.webTool != nil && !officialAnthropic(route.Platform.BaseURL) && c.s.workbenchEnabled("tools") {
			c.free()
			c.webTakeover(&route.Platform)
			return
		}
		if !c.loop.Acquire() {
			c.syncLog()
			continue
		}
		last := c.loop.Begin()
		retry, connectFailed := c.attempt(route, raw, stream, t, last)
		if !retry {
			return
		}
		c.loop.Failed(connectFailed)
		c.syncLog()
	}
}

type timeouts struct{ request, connect time.Duration }

// resolveTimeouts takes each timeout from the mapping of the routed model, then the group,
// then the system setting, then 300s / 10s; 0 inherits. A stream has no request timeout.
func resolveTimeouts(g router.Group, model string, systemReq, systemConn int64, stream bool) timeouts {
	var m router.Mapping
	if i := slices.IndexFunc(g.Mappings, func(m router.Mapping) bool { return m.Source == model }); i >= 0 {
		m = g.Mappings[i]
	}
	pick := func(vs ...int64) time.Duration {
		for _, v := range vs {
			if v > 0 {
				return time.Duration(v) * time.Second
			}
		}
		return 0
	}
	t := timeouts{connect: pick(m.ConnectTimeout, g.ConnectTimeout, systemConn, 10)}
	if !stream {
		t.request = pick(m.RequestTimeout, g.RequestTimeout, systemReq, 300)
	}
	return t
}

// syncLog copies the loop's routing state into the log row.
func (c *call) syncLog() {
	c.log.Routing = c.loop.Routing.JSON()
	c.log.Attempts = "[]"
	if len(c.loop.Attempts) > 0 {
		c.log.Attempts = jsonString(c.loop.Attempts)
		if c.toolsCall { // Rust records the empty model of a search call
			c.log.Attempts = strings.ReplaceAll(c.log.Attempts, `,"ts":`, `,"model":"","ts":`)
		}
	}
	c.log.RetryCount = router.RetryCount(c.loop.Attempts)
	c.log.BlockedBy, c.log.BlockedReason = "", c.loop.Blocked
	switch {
	case c.loop.Blocked != "":
		c.log.BlockedBy = "router"
	case c.observedBy != "":
		c.log.BlockedBy, c.log.BlockedReason = c.observedBy, "observe"
	case c.tools4xx:
		c.log.BlockedBy, c.log.BlockedReason = "upstream", "tools_4xx"
	}
}

func (c *call) retryAfter(status int) {
	if status == 429 && c.routing != nil && c.routing.RetryAtS > 0 {
		ms := max(c.routing.RetryAtS*1000-c.s.routes.Now(), 0)
		c.w.Header().Set("retry-after", strconv.FormatInt(max((ms+999)/1000, 1), 10))
	}
}

func (c *call) exhausted() {
	c.syncLog()
	status := 503
	if c.loop.Blocked != "" {
		status = 429
	}
	answer := c.tr("upstream") + ": all candidates exhausted"
	c.log.ResponseBody, c.log.UserResponseBody = "all candidates exhausted", answer
	c.log.UserResponseHeaders = `{"content-type":"text/plain"}`
	c.finish(status)
	c.retryAfter(status)
	c.reply(status, "text/plain; charset=utf-8", answer)
}

// attempt sends one upstream call; retry reports that nothing was written to the client.
func (c *call) attempt(route *router.Route, raw []byte, stream bool, t timeouts, last bool) (retry, connectFailed bool) {
	p := &route.Platform
	ep := c.target(p, router.SupportedProtocols(c.s.d, p.Type, route.Model))
	c.passthrough, c.wire = ep.passthrough, ep.protocol
	c.extra, c.platformType, c.routeModel, c.codingPlan = p.Extra, p.Type, route.Model, ep.codingPlan
	c.quotaBase, c.quotaKey = ep.baseURL, apiKey(p)
	c.log.PlatformID, c.log.ActualModel, c.log.TargetProtocol = p.ID, route.Model, ep.protocol
	c.plug, c.chat, c.billCode = nil, nil, ""
	if pe, ok := p.Plugin.(*plugin.PinnedEntry); ok {
		c.plug, c.billCode = pe, p.Code
	}
	started := time.Now()
	att := router.Attempt{PlatformID: p.ID, PlatformName: p.Name, Ts: started.UnixMilli(), Model: route.Model}
	if !isWire(ep.protocol) && ep.raw == "" {
		c.log.TargetProtocol = ""
		att.Error = "invalid target protocol: " + ep.protocol
		if ep.protocol == "unknown" {
			att.Error = "invalid target protocol: Unknown"
		}
		c.loop.Attempts = append(c.loop.Attempts, att)
		c.s.routes.SetLastError(p.ID, att.Error)
		if !last {
			return true, false
		}
		c.syncLog()
		c.fail(502, att.Error, c.tr("upstream")+": endpoint selection failed (no valid wire protocol)")
		return false, false
	}
	if strings.TrimSpace(ep.baseURL) == "" {
		att.Error = "base_url missing"
		c.loop.Attempts = append(c.loop.Attempts, att)
		c.s.routes.SetLastError(p.ID, att.Error)
		if !last {
			return true, false
		}
		c.syncLog()
		c.fail(502, att.Error, c.tr("upstream")+": base_url 缺失")
		return false, false
	}
	c.syncLog()
	c.put()

	limits := c.modelLimits(cmp.Or(c.billCode, p.Type), route.Model)
	capped := c.capRequest(limits)
	if !c.platformStage(route, att, started) {
		return false, false
	}
	c.restore = nil
	if c.plug != nil && !ep.passthrough && ep.protocol != c.source && c.pluginRequest(route, att, started, ep, raw) {
		return false, false
	}
	out, target := c.outbound(ep, route.Model, raw, stream, limits, capped)
	if plugin.PlatformRequest(c.s.d, route.Model, &out) {
		c.block(plugin.Blocked)
		return false, false
	}
	headers, logged := upstreamRequest(c.r.Header, ep.clientType, ep.protocol, apiKey(p), route.Model)
	c.injectHeaders(headers, logged)
	for name, value := range adapter.Headers(adapterCode(p.Type, ep.protocol), ep.protocol, stream) {
		setHeader(headers, logged, name, value, value)
	}
	c.log.UpstreamRequestURL = target
	if c.settings.LogUpstreamRequest {
		c.log.UpstreamRequestHeaders = jsonString(logged)
		c.log.UpstreamRequestBody = sharedText(out)
	}

	ctx := context.WithValue(c.r.Context(), connectTimeout{}, t.connect)
	if t.request > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t.request)
		defer cancel()
	}
	do := func(h http.Header) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, &releaseBody{b: out})
		if err != nil {
			return nil, err
		}
		req.ContentLength = int64(len(out))
		req.Header = h
		c.free()
		return c.s.clientFor(&p.Extra).Do(req)
	}
	var resp *http.Response
	var err error
	for try := 0; ; try++ {
		sent := time.Now()
		if resp, err = do(headers.Clone()); err == nil || try >= transportRetries || c.r.Context().Err() != nil ||
			errors.Is(err, context.DeadlineExceeded) || isTimeout(err) || time.Since(sent) >= transportFastFail {
			break
		}
		slog.Warn("upstream transport error, retrying same platform", "url", target, "error", err, "retry", try+1)
		r := att
		r.Kind, r.Error, r.DurationMs = "retry", "upstream error (retrying): "+err.Error(), time.Since(started).Milliseconds()
		c.loop.Attempts = append(c.loop.Attempts, r)
		time.Sleep(200 * time.Millisecond << try)
	}
	// Third-party relays may reject anthropic-beta with a 400: try once without it.
	if err == nil && resp.StatusCode == 400 && c.r.Header.Get("anthropic-beta") != "" && host(target) != "api.anthropic.com" {
		a := att
		a.Kind, a.StatusCode, a.Error, a.DurationMs = "beta_downgrade", 400, "400 with anthropic-beta (retrying without it)", time.Since(started).Milliseconds()
		c.loop.Attempts = append(c.loop.Attempts, a)
		h := headers.Clone()
		h.Del("anthropic-beta")
		if again, e := do(h); e == nil {
			resp.Body.Close()
			resp = again
		}
	}
	if err == nil {
		err = decompress(resp)
		if err != nil {
			resp.Body.Close()
		}
	}
	if err != nil {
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
	defer resp.Body.Close()
	ttfb := time.Since(started).Milliseconds()
	att.TTFBMs, att.StatusCode = &ttfb, resp.StatusCode
	c.log.UpstreamStatusCode = int64(resp.StatusCode)
	// Lets the UI find models that probably lack tool support.
	c.tools4xx = c.tools4xx || c.hasTools && resp.StatusCode >= 400 && resp.StatusCode <= 499
	if c.settings.LogUpstreamRequest {
		logHdr := resp.Header.Clone()
		if len(resp.TransferEncoding) > 0 {
			logHdr.Set("transfer-encoding", strings.Join(resp.TransferEncoding, ", "))
		}
		c.log.UpstreamResponseHeaders = logHeaders(logHdr, false)
	}
	stream = stream || strings.Contains(resp.Header.Get("content-type"), "text/event-stream")
	c.log.IsStream = stream

	switch {
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return c.nonSuccess(resp, att, p, started, last), false
	case !stream:
		b, _ := io.ReadAll(resp.Body)
		if c.r.Context().Err() != nil {
			c.syncLog()
			c.finish(499)
			return false, false
		}
		att.DurationMs = time.Since(started).Milliseconds()
		if !validBody(b) {
			return c.emptyUpstream(att, "200 but empty/invalid body", string(b), last), false
		}
		c.commit(att)
		billing.RecordHeaders(c.s.d, p.ID, resp.Header)
		c.finishBody(resp, b)
	default:
		return c.relay(resp, att, started, last), false
	}
	return false, false
}

func isTimeout(err error) bool {
	var t net.Error
	return errors.As(err, &t) && t.Timeout()
}

const (
	transportRetries  = 2
	transportFastFail = 15 * time.Second
)

// normalizeRetryAfter turns an HTTP date into seconds; an unreadable value is dropped.
func normalizeRetryAfter(h http.Header) {
	v := strings.TrimSpace(h.Get("retry-after"))
	if v == "" {
		return
	}
	if _, err := strconv.ParseInt(v, 10, 64); err == nil {
		return
	}
	if at, err := http.ParseTime(v); err == nil {
		h.Set("retry-after", strconv.FormatInt(max(int64(time.Until(at).Seconds()), 0), 10))
		return
	}
	h.Del("retry-after")
}

// failureWire is the protocol whose error codes apply: a plugin platform has only its endpoint's.
func (c *call) failureWire(p *router.Platform) string {
	if p.Code != "" {
		return c.wire
	}
	return ""
}

// thinkingOnly answers 502 when stripping the thinking left nothing to deliver.
func (c *call) thinkingOnly(resp *http.Response, stop string) {
	body := jsonString(errorBody(c.source, "api_error", adapter.ThinkingOnly(stop)))
	c.log.UserResponseBody, c.log.UserResponseHeaders = body, `{"content-type":"application/json"}`
	c.account(c.log)
	c.finish(502)
	c.reply(502, "application/json", body)
}

func anthropicWire(protocol string) bool {
	return protocol != convert.OpenAI && protocol != convert.Responses && protocol != convert.Completions && protocol != convert.Gemini
}

// commit records the successful attempt before the answer is relayed.
func (c *call) commit(att router.Attempt) {
	c.loop.Succeeded(att)
	c.syncLog()
}

// account settles the rate and quota windows and the platform's estimates after an answer.
// shortcut: Rust does this on a background task; here the few writes happen before the reply.
func (c *call) account(row proxylog.Log) {
	c.loop.Occupancy().Settle(row.InputTokens + row.OutputTokens)
	tokens, usd, ok := billing.Settle(c.s.d, billing.Settlement{CodingPlan: c.codingPlan, BaseURL: c.quotaBase, APIKey: c.quotaKey, Call: billing.Call{
		Model: c.routeModel, PlatformType: cmp.Or(c.billCode, c.platformType), Extra: c.extra, Usage: usageOf(&row),
		PlatformID: row.PlatformID, CreatedAt: row.CreatedAt, Tools: row.ToolCounts}})
	if ok {
		c.s.routes.RecordUsage(row.PlatformID, c.extra, tokens, usd)
	}
}

// toolCounts reads the server tool counts of a usage object.
func toolCounts(search, fetch int64) (out []billing.ToolCount) {
	if search > 0 {
		out = append(out, billing.ToolCount{Name: "web_search", N: search})
	}
	if fetch > 0 {
		out = append(out, billing.ToolCount{Name: "web_fetch", N: fetch})
	}
	return out
}

func serverTools(usage any) (search, fetch int64) {
	m := object(object(usage)["server_tool_use"])
	search, _ = num(m["web_search_requests"])
	fetch, _ = num(m["web_fetch_requests"])
	return search, fetch
}

func (c *call) send(h http.Header, status int, body []byte) {
	for k, v := range h {
		c.w.Header()[k] = v
	}
	c.w.WriteHeader(status)
	// Rust wraps every body in a stream, so answers go out chunked.
	_ = http.NewResponseController(c.w).Flush()
	_, _ = c.w.Write(body)
}

// emptyUpstream records an empty 2xx and reports whether another call follows.
func (c *call) emptyUpstream(att router.Attempt, reason, text string, last bool) bool {
	c.loop.Empty(att, reason)
	if !last {
		return true
	}
	c.syncLog()
	answer := c.tr("upstream") + ": 200 but empty/invalid response"
	if text == "" {
		text = reason
	} else if len(text) > 4096 {
		n := 4096
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n] + "…[truncated " + strconv.Itoa(len(text)-n) + " bytes]"
	}
	c.log.ResponseBody, c.log.UserResponseBody = text, answer
	c.log.UserResponseHeaders = `{"content-type":"text/plain"}`
	c.finish(502)
	c.reply(502, "text/plain; charset=utf-8", answer)
	return false
}

func (c *call) finishBody(resp *http.Response, b []byte) {
	requested := c.log.Model
	value, ok := parseValue(b)
	obj := object(value)
	u := readUsage(object(obj["usage"]))
	if _, has := obj["usage"]; !has {
		if in, out, cached, ok := convert.GeminiUsage(obj["usageMetadata"]); ok {
			u = usage{in: in, out: out, cache: cached}
		}
	}
	c.log.InputTokens, c.log.OutputTokens, c.log.CacheTokens = u.in, u.out, u.cache
	c.log.CacheWriteTokens, c.log.CacheWrite1hTokens = u.cacheWrite, u.cacheWrite1h
	c.log.ToolCounts = toolCounts(serverTools(obj["usage"]))
	if c.plug != nil {
		c.log.FeeState = pluginFeeState(obj, u)
	}
	actual := resp.Header.Get("x-magpie-provider")
	if actual == "" {
		actual = responseModel(obj)
	}
	if actual == "" {
		actual = requested
	}
	c.log.ActualModel = actual
	if c.settings.LogUpstreamRequest {
		c.log.ResponseBody = capped(b, "non-stream")
	}
	// A per-request price applies without any usage, which the log writer would not price.
	if c.plug != nil {
		c.log.EstCost = c.s.logs.Cost(&c.log)
	}
	code := adapterCode(c.platformType, c.wire)
	if c.chat != nil {
		converted, done := c.pluginAnswer(b)
		if !done {
			return
		}
		b = []byte(jsonString(converted))
		obj, ok = object(converted), true
	} else if !c.passthrough {
		c.log.FieldTrace = appendTrace(c.log.FieldTrace, responseDrops(value, c.wire, c.source))
		fresh, _ := parseValue(b)
		if converted, done := convert.ResponseRaw(adapter.NormalizeReasoning(code, c.wire, fresh), b, c.wire, c.source, requested); done {
			obj, ok = converted, true
			b = []byte(jsonString(converted))
		}
	}
	if c.disableThinking {
		if v, valid := parseValue(b); valid {
			if m := object(v); adapter.StripThinking(m, c.source) {
				if adapter.Contentless(m, c.source) {
					c.thinkingOnly(resp, str(m["stop_reason"]))
					return
				}
				obj, b = m, []byte(jsonString(m))
			}
		}
	}
	if anthropicWire(c.source) {
		order := convert.Order{}
		if v, valid := order.Parsed(string(b)); valid {
			if m := object(v); adapter.ConvertDSML(m, order) {
				obj, b = m, []byte(jsonString(m))
			}
		}
	}
	// The client sees the model name it asked for.
	if ok && obj != nil && requested != "" && str(obj["model"]) != requested {
		obj["model"] = requested
		b = []byte(jsonString(obj))
	}
	if text := c.mw.Outbound(string(b), c.scope(c.log.PlatformID), logHeaders(resp.Header, false)); text != string(b) {
		b = []byte(text)
	}
	b = plugin.Response(c.s.d, requested, b)
	if c.settings.LogUserRequest {
		c.log.UserResponseBody = capped(b, "non-stream")
	}
	if c.restore != nil {
		b = []byte(c.restore.JSON(string(b)))
	}
	h := clientHeaders(resp.Header)
	if h.Get("content-type") == "" {
		h.Set("content-type", "application/json")
	}
	c.log.UserResponseHeaders = logHeaders(h, false)
	c.account(c.log)
	c.finish(200)
	c.send(h, 200, b)
}

type chunk struct {
	b   []byte
	err error
}

func (c *call) relay(resp *http.Response, att router.Attempt, started time.Time, last bool) (retry bool) {
	chunks, stop := make(chan chunk), make(chan struct{})
	defer close(stop)
	go func() {
		defer func() { // a panic must still end the stream, or relay waits for ever
			if p := recover(); p != nil {
				applog.Report(p)
				slog.Error("upstream reader panicked", "panic", p)
				select {
				case chunks <- chunk{err: fmt.Errorf("read upstream: %v", p)}:
				case <-stop:
				}
			}
		}()
		for {
			buf := make([]byte, 32<<10)
			n, err := resp.Body.Read(buf)
			if n > 0 {
				select {
				case chunks <- chunk{b: buf[:n]}:
				case <-stop:
					return
				}
			}
			if err != nil {
				select {
				case chunks <- chunk{err: err}:
				case <-stop:
				}
				return
			}
		}
	}()

	// Peek until the stream shows content, so an empty 2xx is reported as a failure.
	var head [][]byte
	var text strings.Builder
	var ended error
	// A plugin platform's stream is committed at once: the probe does not know its events.
	decision := needMore
	if c.plug != nil {
		decision = meaningful
	}
	for decision != meaningful {
		var k chunk
		select {
		case k = <-chunks:
		case <-c.r.Context().Done():
			c.syncLog()
			c.finish(499)
			return false
		}
		if k.err != nil {
			ended = k.err
			if k.err != io.EOF || classifyStreamStart(text.String(), true) != meaningful {
				return c.emptyUpstream(att, "200 but empty/invalid stream", text.String(), last)
			}
			break
		}
		head = append(head, k.b)
		text.Write(k.b)
		decision = classifyStreamStart(text.String(), false)
		if decision == emptyOrError {
			return c.emptyUpstream(att, "200 but empty/invalid stream", text.String(), last)
		}
		if decision == needMore && (text.Len() >= peekBytes || len(head) >= peekChunks) {
			decision = meaningful
		}
	}
	att.DurationMs = time.Since(started).Milliseconds()
	c.commit(att)
	billing.RecordHeaders(c.s.d, c.log.PlatformID, resp.Header)

	// The terminal row is built from the state before the client headers are recorded, as Rust does.
	s := &sse{call: c, row: c.log, requested: c.log.Model, boundary: true}
	if !c.passthrough {
		s.conv = convert.NewStream(c.source, c.log.Model, c.includeUsage)
	}
	if c.chat != nil {
		s.framer = &pluginproto.Framer{}
	}
	s.masker = c.mw.Stream(c.scope(c.log.PlatformID))
	if c.restore != nil {
		s.coalescer = c.restore.Coalescer()
	}
	if c.disableThinking {
		s.stripper = adapter.NewStripper(c.source)
	}
	if c.passthrough && anthropicWire(c.source) {
		s.dsml = adapter.NewDSMLRewriter()
	}
	h := clientHeaders(resp.Header)
	h.Set("content-type", "text/event-stream")
	h.Set("cache-control", "no-cache")
	h.Set("connection", "keep-alive")
	c.log.StatusCode, c.log.DurationMs = 200, c.elapsed()
	c.log.UserResponseHeaders = logHeaders(h, false)
	c.put()
	for k, v := range h {
		c.w.Header()[k] = v
	}
	c.w.WriteHeader(200)
	// The answer is committed: no attempt follows that would rebuild the body from it, so the parsed
	// request goes now instead of living as long as the stream (about half the memory of a large request).
	c.pristine, c.req, c.body = nil, nil, nil
	flusher := http.NewResponseController(c.w)
	_ = flusher.Flush()

	// A plugin stream that cannot be converted is cut off.
	abort := func() {
		s.done(502)
		panic(http.ErrAbortHandler)
	}
	write := func(b []byte) bool {
		if s.failed {
			abort()
		}
		if len(b) > 0 && c.restore != nil {
			b = []byte(c.restore.Frames(string(b)))
		}
		if len(b) == 0 {
			return true
		}
		if _, err := c.w.Write(b); err != nil || flusher.Flush() != nil {
			s.done(499)
			return false
		}
		s.boundary = bytes.HasSuffix(b, []byte("\n\n"))
		return true
	}
	for _, b := range head {
		if !write(s.feed(b)) {
			return false
		}
	}
	ping := time.NewTimer(pingInterval)
	defer ping.Stop()
	for ended == nil {
		select {
		case k := <-chunks:
			if k.err != nil {
				ended = k.err
				continue
			}
			if !write(s.feed(k.b)) {
				return false
			}
		case <-ping.C:
			if c.source == convert.Anthropic && s.boundary && !write([]byte(anthropicPing)) {
				return false
			}
		case <-c.r.Context().Done():
			s.done(499)
			return false
		}
		ping.Reset(pingInterval)
	}
	broken := ended != io.EOF
	if broken && c.r.Context().Err() != nil {
		s.done(499)
		return false
	}
	if !broken {
		if s.framer != nil && s.framer.Incomplete() {
			abort()
		}
		if write([]byte(s.end())) {
			s.done(200)
		}
		return false
	}
	// As Rust: the error frame is followed by a normal stop, and neither is logged.
	tail := s.masker.Finish()
	if c.settings.LogUserRequest {
		keepUpTo(&s.client, []byte(tail))
	}
	if s.coalescer != nil {
		tail = s.coalescer.Push(tail) + s.coalescer.Finish()
	}
	if s.conv != nil {
		s.conv.MarkDone()
		s.conv.Flush()
	}
	s.done(502)
	write([]byte(tail + convert.ErrorFrame(c.source, "overloaded_error", "upstream stream interrupted") + convert.StopFrame(c.source, s.requested)))
	return false
}

// end is what is still to be sent when the upstream stream closes normally.
func (s *sse) end() string {
	tail := s.masker.Finish()
	if s.stripper != nil {
		pending := string(s.line)
		s.line = nil
		s.usageLines(pending)
		tail += s.stripper.Push(pending) + s.stripper.Finish()
		s.filtered = s.filtered || s.stripper.Errored
	}
	if s.disableThinking && !s.passthrough && !s.saw && !s.stopError {
		s.filtered = true
		s.conv.MarkDone()
		tail += convert.ErrorFrame(s.source, "api_error", adapter.ThinkingOnly(""))
	}
	var flushed string
	if s.conv != nil {
		flushed = s.conv.Flush()
	}
	if s.coalescer != nil {
		// Rust does not log the tail in this case.
		return s.coalescer.Push(tail) + flushed + s.coalescer.Finish()
	}
	if s.settings.LogUserRequest {
		keepUpTo(&s.client, []byte(tail+flushed))
	}
	return tail + flushed
}

func (s *sse) usageLines(ready string) {
	for _, l := range strings.Split(ready, "\n") {
		if o := s.frame(l); o != nil {
			s.observe(o)
		}
	}
}

// sse relays complete lines and gathers usage and the logged bodies.
type sse struct {
	*call
	row               proxylog.Log
	requested, served string
	line              []byte
	upstream, client  bytes.Buffer
	usage             usage
	search, fetch     int64
	boundary, flushed bool
	// conv renders the client's protocol; nil when the upstream already speaks it.
	conv  *convert.Stream
	split convert.Splitter
	drops []string

	masker    *middleware.Masker
	coalescer *middleware.SSERestorer
	stripper  *adapter.Stripper
	dsml      *adapter.DSMLRewriter
	// saw: the client got content. stopError, filtered: a thinking-only answer became an error.
	saw, stopError, filtered bool
	// framer is set while a plugin's parse_sse produces the events.
	framer                          *pluginproto.Framer
	stopSeen, stopPublished, failed bool
}

// keepUpTo appends b while the buffer is under the logged-body limit.
func keepUpTo(buf *bytes.Buffer, b []byte) {
	if buf.Len() <= maxLoggedBody {
		buf.Write(b)
	}
}

// feed takes one upstream chunk and returns what to send on.
func (s *sse) feed(b []byte) []byte {
	if s.settings.LogUpstreamRequest {
		keepUpTo(&s.upstream, b)
	}
	s.line = append(s.line, b...)
	end := bytes.LastIndexByte(s.line, '\n') + 1
	ready := string(s.line[:end])
	s.line = append([]byte(nil), s.line[end:]...)
	if len(s.line) > maxSSELine {
		s.line = nil
	}
	terminated := hasTerminator(string(b))
	if s.framer != nil {
		ready = s.convertPlugin(b)
		terminated = terminated || s.stopSeen
	} else if s.conv != nil {
		ready = s.convert(ready)
	} else {
		s.usageLines(ready)
		if s.stripper != nil {
			last := strings.Contains(ready, "[DONE]") || strings.Contains(ready, "message_stop")
			ready = s.stripper.Push(ready)
			if last {
				ready += s.stripper.Finish()
			}
			s.filtered = s.filtered || s.stripper.Errored
		}
		if s.dsml != nil {
			last := strings.Contains(ready, "message_stop")
			ready = s.dsml.Push(ready)
			if last {
				ready += s.dsml.Finish()
			}
		}
		if s.requested != "" && s.served != s.requested && strings.Contains(ready, `"model"`) {
			ready = sseModel.ReplaceAllLiteralString(ready, `"model":`+jsonString(s.requested))
		}
	}
	if s.masker.Active() {
		ready = s.masker.Push([]byte(ready))
		if terminated {
			ready += s.masker.Finish()
		}
	}
	if s.settings.LogUserRequest {
		keepUpTo(&s.client, []byte(ready))
	}
	if s.coalescer != nil {
		ready = s.coalescer.Push(ready)
		if terminated {
			ready += s.coalescer.Finish()
		}
	}
	if s.framer != nil {
		s.stopPublished = s.stopPublished || s.stopSeen && hasTerminator(ready)
	} else if terminated {
		// Logged before the bytes are sent: the client may hang up as soon as it sees the end.
		s.done(200)
	}
	return []byte(ready)
}

// frame decodes a data line that may carry usage or the served model.
func (s *sse) frame(line string) map[string]any {
	data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
	if !ok || !strings.Contains(data, "usage") && (s.served != "" || !strings.Contains(data, "model")) {
		return nil
	}
	v, _ := parseValue([]byte(strings.TrimSpace(data)))
	return object(v)
}

// observe keeps the largest token counts seen so far (stream.rs::accumulate_sse_usage).
func (s *sse) observe(o map[string]any) {
	if s.served == "" {
		s.served = responseModel(o)
	}
	for _, u := range []any{o["usage"], object(o["message"])["usage"], o["usageMetadata"], object(o["response"])["usage"]} {
		m := object(u)
		if m == nil {
			continue
		}
		search, fetch := serverTools(m)
		s.search, s.fetch = max(s.search, search), max(s.fetch, fetch)
		if _, out, cached, ok := convert.GeminiUsage(m); ok {
			prompt, _ := num(m["promptTokenCount"])
			previous := s.usage.cache
			in := max(prompt-max(previous, cached), 0)
			if cached > 0 || previous > 0 {
				s.usage.in = in
			} else {
				s.usage.in = max(s.usage.in, in)
			}
			s.usage.cache, s.usage.out = max(previous, cached), max(s.usage.out, out)
			return
		}
		n := readUsage(m)
		s.usage = usage{max(s.usage.in, n.in), max(s.usage.out, n.out), max(s.usage.cache, n.cache),
			max(s.usage.cacheWrite, n.cacheWrite), max(s.usage.cacheWrite1h, n.cacheWrite1h)}
		return
	}
}

// convert turns complete upstream lines into the client's frames.
func (s *sse) convert(ready string) string {
	if s.wire == convert.Gemini && (strings.Contains(ready, "executableCode") || strings.Contains(ready, "codeExecutionResult")) {
		var names []string
		for _, l := range strings.Split(ready, "\n") {
			if data, ok := strings.CutPrefix(l, "data: "); ok {
				v, _ := parseValue([]byte(strings.TrimSpace(data)))
				_, _, unknown := convert.ServerToolEvents(v, s.wire)
				names = append(names, unknown...)
			}
		}
		slices.Sort(names)
		for _, n := range slices.Compact(names) {
			s.drops = append(s.drops, "drop:resp:"+n)
		}
	}
	var out strings.Builder
	for _, l := range strings.Split(ready, "\n") {
		data, ok := strings.CutPrefix(strings.TrimSuffix(l, "\r"), "data: ")
		if !ok {
			continue
		}
		var events []convert.Event
		if data = strings.TrimSpace(data); data == "[DONE]" {
			events = []convert.Event{convert.StopEvent("end_turn")}
		} else {
			v, ok := parseValue([]byte(data))
			if !ok {
				continue
			}
			if o := object(v); o != nil && (strings.Contains(data, "usage") || s.served == "") {
				s.observe(o)
			}
			v = adapter.NormalizeReasoning(adapterCode(s.platformType, s.wire), s.wire, v)
			events = convert.ParseSSERaw(v, []byte(data), s.wire)
		}
		for _, e := range events {
			s.render(&out, e)
		}
	}
	return out.String()
}

// render writes one upstream event as the client's frames.
func (s *sse) render(out *strings.Builder, e convert.Event) {
	if e.Type == "server_tool_result" && s.source != convert.Anthropic {
		for _, b := range e.Blocks {
			if str(object(b)["type"]) == "server_tool_use" {
				s.drops = append(s.drops, "drop:resp:"+str(object(b)["name"]))
			}
		}
	}
	if e.Type == "start" && s.requested != "" {
		e.Model = s.requested
	}
	for _, e := range s.split.Split(e) {
		if s.disableThinking {
			switch {
			case e.Type == "reasoning_delta":
				continue
			case e.Type == "delta" && e.Text != "" || e.Type == "tool_delta":
				s.saw = true
			case e.Type == "stop" && !s.saw:
				s.stopError, s.filtered = true, true
				s.conv.MarkDone()
				var reason string
				if e.Finish != nil {
					reason = *e.Finish
				}
				out.WriteString(convert.ErrorFrame(s.source, "api_error", adapter.ThinkingOnly(reason)))
				continue
			}
		}
		if s.framer != nil && e.Type == "stop" {
			s.stopSeen = true
		}
		out.WriteString(s.conv.Push(e))
	}
}

// done writes the terminal row once.
func (s *sse) done(status int) {
	if s.flushed {
		return
	}
	s.flushed = true
	if s.filtered && status == 200 {
		status = 502
	}
	if s.stopPublished {
		if s.framer.Incomplete() {
			status = 502
		} else if status == 499 {
			status = 200
		}
	}
	row := s.row
	row.ActualModel = s.served
	if row.ActualModel == "" {
		row.ActualModel = row.Model
	}
	row.InputTokens, row.OutputTokens, row.CacheTokens = s.usage.in, s.usage.out, s.usage.cache
	row.CacheWriteTokens, row.CacheWrite1hTokens = s.usage.cacheWrite, s.usage.cacheWrite1h
	row.ToolCounts = toolCounts(s.search, s.fetch)
	row.StatusCode, row.Done, row.DurationMs = int64(status), true, s.elapsed()
	row.FieldTrace = appendTrace(row.FieldTrace, s.drops)
	row.ResponseBody = capped(s.upstream.Bytes(), "stream")
	if s.settings.LogUserRequest {
		row.UserResponseBody = capped(s.client.Bytes(), "stream")
	}
	// A broken or abandoned stream is billed too: the upstream has done the work.
	if s.cacheKey != "" {
		s.s.routes.CacheSignal(s.cacheKey, row.CacheTokens > 0 || row.CacheWriteTokens > 0 || row.CacheWrite1hTokens > 0)
	}
	s.account(row)
	s.s.logs.Put(row, s.settings)
}

// nonSuccess answers or retries a non-2xx upstream answer (non_success.rs::handle_non_success);
// retry reports that another call follows.
func (c *call) nonSuccess(resp *http.Response, att router.Attempt, p *router.Platform, started time.Time, last bool) (retry bool) {
	b, _ := io.ReadAll(resp.Body)
	text := strings.ToValidUTF8(string(b), string(utf8.RuneError))
	att.DurationMs = time.Since(started).Milliseconds()
	billing.RecordHeaders(c.s.d, p.ID, resp.Header)
	class := c.mw.Classify(resp.StatusCode, text, c.scope(p.ID), logHeaders(resp.Header, false))
	class = plugin.Classify(c.s.d, class, c.log.Model, resp.StatusCode, text)
	if class != nil {
		att.ErrorRule = class.By
	}
	o := c.loop.NonSuccess(att, router.Failure{Status: resp.StatusCode, Body: text, RetryAfter: resp.Header.Get("retry-after"),
		RuleFinal: class != nil && !class.Retryable,
		Wire:      c.failureWire(p)}, last)
	if o.Retry {
		return true
	}
	h := clientHeaders(resp.Header)
	status, shown := o.Status, text
	if class != nil {
		if class.OverrideStatus != nil {
			status = int(*class.OverrideStatus)
			if status == 529 && strings.HasPrefix(p.Type, "glm") {
				status = 429
			}
		}
		if class.OverrideBody != nil {
			shown, b = *class.OverrideBody, []byte(*class.OverrideBody)
			h.Del("content-type")
		}
	}
	if h.Get("content-type") == "" {
		h.Set("content-type", "application/json")
	}
	normalizeRetryAfter(h)
	c.syncLog()
	c.log.ResponseBody, c.log.UserResponseBody = text, shown
	c.log.UserResponseHeaders = logHeaders(h, false)
	if c.image {
		c.setFeeState(failureFeeState(c.log.InputTokens, c.log.OutputTokens))
	}
	c.finish(status)
	c.send(h, status, b)
	return false
}
