// Package proxy is the gateway's HTTP handler: chat forwarding between the wire protocols and count_tokens.
// Port of Rust aidog_core/src/gateway/proxy/{handler,forward,finish}.rs; the fixed routes and the
// other endpoints are in endpoints.go, local.go, aux.go, models.go, passthrough.go and tools.go.
package proxy

import (
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

const maxRequestBody = 10 << 20

type Server struct {
	// Admin answers the management paths; the shell sets Admin.UI.
	Admin  *mgmt.Server
	d      *db.DB
	logs   *proxylog.Writer
	routes *router.State
	// clients by outbound proxy configuration (outbound.go).
	mu      sync.Mutex
	clients map[string]*http.Client
	// wait overrides the pause between retry rounds.
	wait *time.Duration
	// cpu caps the requests between reading their body and their first upstream call: under a burst the
	// rest wait holding only the raw body instead of all building their parsed and converted copies at once.
	cpu chan struct{}
}

type connectTimeout struct{}

func New(d *db.DB) *Server {
	s := &Server{Admin: mgmt.New(d), d: d, logs: proxylog.New(d), routes: router.NewState(d), clients: map[string]*http.Client{},
		cpu: make(chan struct{}, max(4, 2*runtime.GOMAXPROCS(0)))}
	s.routes.Price = billing.InputPrice(d)
	logquery.Limiter.Store(s.routes.Rate)
	s.installWebToolClients()
	s.logs.Terminal = s.logEvents
	s.logs.Cost = func(l *proxylog.Log) float64 {
		// Priced by the model the upstream reported, not the one routed to.
		model := l.ActualModel
		if model == "" {
			model = l.Model
		}
		if l.FeeState != "" && !l.IsStream {
			if m := pluginModel(d, l); m != "" {
				model = m
			}
		}
		return billing.LogCost(d, billing.Call{Model: model, Usage: usageOf(l), PlatformID: l.PlatformID, CreatedAt: l.CreatedAt, Tools: l.ToolCounts})
	}
	return s
}

func usageOf(l *proxylog.Log) billing.Usage {
	return billing.Usage{Input: l.InputTokens, Output: l.OutputTokens, CacheRead: l.CacheTokens, CacheWrite: l.CacheWriteTokens, CacheWrite1h: l.CacheWrite1hTokens}
}

// Close flushes the log queue. Call after the HTTP server has stopped.
func (s *Server) Close() { s.logs.Close() }

// call is one proxied request.
type call struct {
	s        *Server
	w        http.ResponseWriter
	r        *http.Request
	start    time.Time
	log      proxylog.Log
	settings proxylog.Settings

	loop    *router.Loop
	routing *router.Snapshot
	// extra of the platform being called; cacheKey is set while cache affinity is on.
	extra, cacheKey string
	// What the call being sent is billed as.
	platformType, routeModel string
	codingPlan               bool
	// mapModel is the model the router matched group mappings against.
	mapModel string
	// plug, billCode and chat are set while the attempt goes to a plugin platform.
	plug                *plugin.PinnedEntry
	billCode            string
	chat                *pluginChat
	quotaBase, quotaKey string // what the attempt used, for the calibration query

	// req is the parsed client request. source is the client's protocol, wire the upstream's.
	req                       *convert.Request
	source, wire              string
	passthrough, includeUsage bool
	// stream_ is what the request asked for; the upstream may answer otherwise.
	stream_ bool
	// mw holds the rules of this request; restore undoes this attempt's reversible masks.
	mw              *middleware.Engine
	restore         *middleware.Restore
	groupInjects    []middleware.Header
	injects         []middleware.Header
	observedBy      string
	disableThinking bool
	// hasTools says the last outbound body defined tools; tools4xx marks an upstream that refused them.
	hasTools, tools4xx bool
	// matched is the key the group was found by; customHeaders the custom key headers to strip.
	matched       *keyCandidate
	customHeaders []string
	body          map[string]any
	raw           []byte
	// pristine is the request body as parsed, never written; outbound clones it per attempt.
	pristine  any
	groupName string
	// noEval: the routing snapshot carries no eval_ms (aux_model.rs records the selection as is).
	noEval bool
	// toolsCall: a standalone search request.
	toolsCall bool
	// image: the attempt is an image request, whose failed row states how complete its fee is.
	image bool
	// webTool is the server web tool of an anthropic request the gateway may run itself.
	webTool *webTool
	// slot: this request holds one of Server.cpu.
	slot bool
	// release takes the request out of the update drain before the handler returns.
	release func()
}

// hold takes a CPU slot for the parse-and-build stretch; a client that goes away stops the wait.
func (c *call) hold() {
	if c.s.cpu == nil {
		return
	}
	select {
	case c.s.cpu <- struct{}{}:
		c.slot = true
	case <-c.r.Context().Done():
	}
}

// free gives the slot back; called before every network wait and when the request ends.
func (c *call) free() {
	if c.slot {
		c.slot = false
		<-c.s.cpu
	}
}

func (c *call) put() { c.s.logs.Put(c.log, c.settings) }

func (c *call) elapsed() int64 { return time.Since(c.start).Milliseconds() }

// finish writes the terminal log row.
func (c *call) finish(status int) {
	c.log.StatusCode, c.log.Done, c.log.DurationMs = int64(status), true, c.elapsed()
	c.put()
}

// reply ends the request with a body produced by the proxy itself.
func (c *call) reply(status int, contentType, body string) {
	c.w.Header().Set("content-type", contentType)
	c.w.WriteHeader(status)
	_ = http.NewResponseController(c.w).Flush() // chunked, as Rust
	_, _ = io.WriteString(c.w, body)
}

// fail logs and answers a request that never got a usable upstream response.
func (c *call) fail(status int, logged, answer string) {
	c.log.ResponseBody = logged
	c.finish(status)
	c.reply(status, "text/plain; charset=utf-8", answer)
}

func requestURL(r *http.Request) string {
	uri := r.URL.RequestURI()
	if path, query, ok := strings.Cut(uri, "?"); ok {
		parts := strings.Split(query, "&")
		for i, p := range parts {
			if k, _, ok := strings.Cut(p, "="); ok && (k == "api_key" || k == "key") {
				parts[i] = k + "=[REDACTED]"
			}
		}
		uri = path + "?" + strings.Join(parts, "&")
	}
	return "https://" + r.Host + uri
}

func sessionKey(body map[string]any, h http.Header) string {
	if uid := str(object(body["metadata"])["user_id"]); uid != "" {
		if i := strings.LastIndex(uid, "session_"); i >= 0 {
			tail := uid[i+len("session_"):]
			n := 0
			for n < len(tail) && (tail[n] == '-' || isHex(tail[n])) {
				n++
			}
			if n > 0 {
				return tail[:n]
			}
		}
	}
	for _, v := range []any{body["session_id"], object(body["metadata"])["session_id"]} {
		if s := str(v); s != "" {
			return firstRunes(s, userAgentMax)
		}
	}
	return firstRunes(header(h, "x-session-id"), userAgentMax)
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// proxy handles every request the fixed routes do not take (Rust handler.rs::handle_proxy_core).
func (s *Server) proxy(w http.ResponseWriter, r *http.Request) {
	release, admitted := Admit()
	if !admitted {
		refuseUpdating(w)
		return
	}
	defer release()
	c := &call{s: s, w: w, r: r, start: time.Now(), release: release}
	defer c.free()
	router.Setting(s.d, "proxy", "logging", &c.settings)
	custom := s.keyChannels()
	c.customHeaders = customKeyHeaders(custom)
	cands := keyCandidates(r.Header, r.URL.RawQuery, custom)
	groupHint := strings.TrimSpace(r.Header.Get("x-aidog-group"))
	now := c.start.UnixMilli()
	ua := header(r.Header, "user-agent")
	path := r.URL.Path
	c.log = proxylog.Log{
		ID: uuid4(), CreatedAt: now, UpdatedAt: now, Attempts: "[]",
		Client: detectClient(ua), UserAgent: firstRunes(ua, userAgentMax),
		RequestClass:      hint(r.Header, "x-claude-code-request-class", 64),
		AgentType:         hint(r.Header, "x-claude-code-agent-type", 64),
		PromptID:          hint(r.Header, "x-claude-code-prompt-id", 64),
		SessionID:         hint(r.Header, "x-claude-code-session-id", 64),
		AgentID:           hint(r.Header, "x-claude-code-agent-id", 64),
		ParentAgentID:     hint(r.Header, "x-claude-code-parent-agent-id", 64),
		Compaction:        hint(r.Header, "x-claude-code-compaction", 64),
		ContextCompacted:  hint(r.Header, "x-claude-code-context-compacted", 64),
		PrevToolDurations: cut(percentDecode(hint(r.Header, "x-claude-code-prev-tool-durations", 1<<20), false), 4096),
		RequestHeaders:    requestHeaders(r, c.customHeaders),
		RequestURL:        requestURL(r),
	}
	defer applog.Bind(c.log.ID)() // as Rust: the lines carry proxy_log.id
	if t, ok := w.(*tracked); ok {
		defer t.recoverPanic(r) // deferred after Bind: the error line carries proxy_log.id
	}
	if isHello(path) {
		c.hello()
		return
	}
	r.Header.Del("x-aidog-group")

	if isWebSocket(r) {
		c.webSocket(cands, groupHint)
		return
	}

	limit := int64(maxRequestBody)
	if strings.HasSuffix(strings.TrimRight(path, "/"), imageEditSpec.apiPath) {
		limit = maxImageEditBody
	}
	raw, err := readBody(w, r, limit)
	r.Body = http.NoBody
	c.raw = raw
	if err != nil {
		c.fail(400, "read body error: "+err.Error(), "读取请求体: "+err.Error())
		return
	}
	c.hold()
	if c.settings.LogUserRequest {
		c.log.RequestBody = bodyText(raw, "?")
	}
	value, parsed := parseValue(raw)
	if parsed {
		c.pristine = cloneValue(value)
	}
	body := object(value)
	c.log.Model = str(body["model"])
	c.log.SessionKey = sessionKey(body, r.Header)
	c.body = body
	if !c.deferLog() {
		c.put()
	}
	if r.Method == http.MethodGet && isModels(path) {
		c.free()
		// A passthrough group relays the list from its upstream; the probe is not whitelisted.
		if g, matched, ok := s.resolveGroup(cands, groupHint); ok {
			if p, _, _ := c.passthroughFirst(g, "", nil); p != nil {
				c.log.GroupKey, c.matched = g.Key, matched
				c.passthroughPlatform(p)
				return
			}
		}
		c.modelsList(path, cands, groupHint)
		return
	}

	g, matched, ok := s.resolveGroup(cands, groupHint)
	if !ok {
		msg := "未匹配到分组"
		if len(cands) > 0 {
			msg = "no matching group for token '[REDACTED]' or path '" + path + "'"
		}
		c.log.UserResponseHeaders = `{"content-type":"text/plain; charset=utf-8"}`
		c.log.UserResponseBody = msg
		c.finish(404)
		c.reply(404, "text/plain; charset=utf-8", msg)
		return
	}
	c.matched, c.groupName = matched, g.Name
	for _, n := range c.customHeaders {
		r.Header.Del(n)
	}
	c.log.GroupKey = g.Key
	gate := c.clientGate()
	if parsed {
		if blocked, changed := plugin.GroupRequest(s.d, c.log.Model, value, &raw); blocked {
			c.block(plugin.Blocked)
			return
		} else if changed {
			c.raw, c.pristine = raw, cloneValue(value)
		}
	}

	if protocolSubendpoint(path) && c.tryPassthrough(g, c.log.Model, gate) {
		return
	}
	if isResponsesSub(path) {
		c.responsesSub(g, raw)
		return
	}
	if isCountTokens(path) {
		c.free()
		c.countTokens(g, raw)
		return
	}
	if isDecision(path) {
		c.free()
		c.decision(g, raw)
		return
	}
	if isEmbedding(path) {
		c.free()
		c.aux(g, raw, &embeddingSpec)
		return
	}
	if isRerank(path) {
		c.free()
		c.aux(g, raw, &rerankSpec)
		return
	}
	if isImageVariation(path) {
		c.log.SourceProtocol = sourceProtocol(path)
		c.log.BlockedBy, c.log.BlockedReason = "router", "image_variations_unsupported"
		msg := c.tr("variations")
		c.log.UserResponseBody, c.log.UserResponseHeaders = msg, `{"content-type":"text/plain"}`
		c.reject(400, msg)
		return
	}
	if spec := mediaSpec(path); spec != nil {
		c.free()
		c.aux(g, raw, spec)
		return
	}
	if declared := s.toolsEndpoints(); isToolsPath(declared, path) {
		c.free()
		c.tools(g, raw, declared)
		return
	}
	c.source = sourceProtocol(path)
	c.log.SourceProtocol = c.source
	if !c.deferLog() {
		c.put()
	}
	if parsed {
		c.req, err = convert.ParseRaw(c.source, value, raw)
	}
	// Passthrough does not read the protocol: what failed to parse is still relayed.
	if (!parsed || err != nil) && c.tryPassthrough(g, c.log.Model, gate) {
		return
	}
	if !parsed {
		c.fail(400, "parse request json error: invalid JSON", c.tr("parseJson")+": invalid JSON")
		return
	}
	if err != nil {
		c.fail(400, "failed to parse request for protocol ("+c.source+"): "+err.Error(), c.tr("parseRequest"))
		return
	}
	// Gemini asks for streaming by the method in the path; frozen Rust ignores it (intended difference).
	if c.source == convert.Gemini && strings.Contains(path, ":streamGenerateContent") {
		stream := true
		c.req.Stream = &stream
	}
	c.stream_ = c.req.Stream != nil && *c.req.Stream
	if c.source == convert.Anthropic {
		c.webTool = detectWebTool(body)
	}
	c.log.IsStream = c.stream_
	if c.req.Model != "" {
		c.log.Model = c.req.Model
	} else if c.log.Model == "" && c.source == convert.Gemini {
		c.log.Model = modelFromGeminiPath(path)
	}
	c.req.Model = c.log.Model
	c.includeUsage = object(body["stream_options"])["include_usage"] == true

	c.disableThinking = body["disable_thinking"] == true
	c.loadRules()
	routeModel := c.log.Model
	if isAutoModeReview(c.log.RequestClass, body) {
		routeModel = router.AutoReviewModel
	}
	// req.Model is replaced per attempt, so the review slot goes to the router only.
	if c.groupStage(routeModel) && c.route(g, body, raw, ua) {
		c.forward(g, raw, c.stream_)
	}
}

const autoReviewPrompt = "You are a security monitor for autonomous AI coding agents"

// isAutoModeReview spots Claude Code's auto mode safety check, which goes to the haiku slot.
func isAutoModeReview(requestClass string, body map[string]any) bool {
	if requestClass != "auxiliary" {
		return false
	}
	if s, ok := body["system"].(string); ok {
		return strings.Contains(s, autoReviewPrompt)
	}
	for _, b := range list(body["system"]) {
		if strings.Contains(str(object(b)["text"]), autoReviewPrompt) {
			return true
		}
	}
	return false
}

// route makes the first selection and prepares the attempt loop.
func (c *call) route(g group, body map[string]any, raw []byte, ua string) bool {
	settings := router.DefaultSettings()
	router.Setting(c.s.d, "scheduling", "settings", &settings)
	session := ""
	for _, n := range []string{"x-session-id", "session_id", "user-agent"} {
		if v := header(c.r.Header, n); v != "" {
			session = v
			break
		}
	}
	code := detectClient(ua)
	model := c.log.Model
	if isAutoModeReview(c.log.RequestClass, body) {
		model = router.AutoReviewModel
	}
	c.mapModel = model
	q := router.Query{Group: g.Group, Model: model, Kind: router.Chat, Settings: settings, Sticky: g.Key + "|" + session,
		Body: raw, Client: &router.Client{UA: ua, Code: code, Category: clientCategory(code)}}
	q.Plugin = c.pluginHook()
	if settings.CacheAffinity {
		c.cacheKey = q.Sticky
	}
	res, fail := c.s.routes.Select(&q, nil)
	if fail != nil {
		c.routeFail(fail)
		return false
	}
	eval := c.elapsed()
	res.Routing.EvalMs = &eval
	if p := res.Routes[0].Platform; p.Type == "passthrough" {
		c.log.Routing = res.Routing.JSON()
		c.passthroughPlatform(&p)
		return false
	} else if p.Type == "mock" {
		// Answered locally from the first candidate: no upstream, no retry.
		c.log.Routing = res.Routing.JSON()
		c.mock(&res.Routes[0])
		return false
	} else if p.Type == "devin" {
		// A session API, not a forward: one candidate, no retry (devin.go).
		c.log.Routing = res.Routing.JSON()
		c.devin(&res.Routes[0])
		return false
	}
	c.loop = c.s.routes.NewLoop(q, c.log.Model, res)
	c.loop.BeforeWait = c.free
	if c.s.wait != nil {
		c.loop.Wait = *c.s.wait
	}
	c.routing = c.loop.Routing
	return true
}

func (c *call) routeFail(f *router.Fail) {
	if !c.noEval {
		eval := c.elapsed()
		f.Routing.EvalMs = &eval
	}
	c.routing = &f.Routing
	c.log.Routing = f.Routing.JSON()
	reason := f.Reason
	blocked := func(as string) { c.log.BlockedBy, c.log.BlockedReason = "router", as }
	status, msg := 400, reason
	switch {
	case reason == router.FailQuotaExhausted:
		blocked(reason)
		c.quotaExhausted(f)
		return
	case reason == router.FailPeakDisabled:
		blocked("peak")
		status = 503
	case reason == router.FailRateLimit, reason == router.FailQuotaWindow:
		blocked(reason)
		status = 429
	case reason == router.FailSlotDisabled, reason == router.FailDirectUnavailable:
		blocked(reason)
		status = 503
	case reason == router.FailUnknownProtocol:
		blocked(reason)
		status = 500
	case reason == router.FailClient:
		blocked(reason)
		status, msg = 403, "client not allowed: no platform in this group accepts this client"
	case reason == router.FailClientMixed:
		blocked(reason)
		status, msg = 503, "no available platform: some blocked by client whitelist, others unavailable"
	case f.NoPlatform():
		blocked(reason)
		status = 404
		switch reason {
		case "no_decision_platform":
			msg = "分组内没有可用的决策平台：请为平台配置 jev 决策模型槽位，或接入带 decision 能力模型的平台"
		case "no_chat_platform":
			msg = "分组内没有可用的聊天平台：平台仅支持决策请求，或模型不支持此类请求"
		case "no_tools_platform":
			msg = "分组内没有可用的搜索平台：组内平台未声明该搜索端点"
		case "no_image_platform":
			c.log.ResponseBody = "route error: " + reason
			c.finish(status)
			c.reply(status, "text/plain; charset=utf-8", c.tr("route")+": "+c.tr("noImage"))
			return
		}
		if msg != reason {
			c.log.ResponseBody = msg
			c.finish(status)
			c.reply(status, "text/plain; charset=utf-8", c.tr("route")+": "+msg)
			return
		}
	case reason == router.FailGroupNoPlatforms:
		status = 501
	case reason == router.FailCensorshipBlocked:
		status = 451
	case reason == router.FailManuallyDisabled, reason == router.FailNoAvailable:
		status = 503
	}
	c.log.ResponseBody = "route error: " + msg
	// The non-chat endpoints word the remaining reasons once more (decision.rs::route_fail_response).
	if c.noEval && (status == 501 || status == 451 || reason == router.FailManuallyDisabled || reason == router.FailNoAvailable) {
		msg = "route error: " + msg
		c.log.ResponseBody = msg
	}
	c.finish(status)
	c.retryAfter(status)
	c.reply(status, "text/plain; charset=utf-8", c.tr("route")+": "+msg)
}

func (c *call) quotaExhausted(f *router.Fail) {
	msg := c.tr("balance")
	if f.CodingPlan {
		msg = c.tr("plan")
		if f.EarliestReset > 0 {
			msg = strings.ReplaceAll(c.tr("planResume"), "{{time}}", time.UnixMilli(f.EarliestReset).Format("2006-01-02 15:04"))
		}
	}
	answer := map[string]any{"error": map[string]any{"type": "quota_exhausted", "message": msg}}
	if c.log.SourceProtocol == "anthropic" {
		answer["type"] = "error"
	}
	body := jsonString(answer)
	c.log.ResponseBody, c.log.UserResponseBody = body, body
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.finish(402)
	c.reply(402, "application/json", body)
}

// cut limits s to n bytes without splitting a rune.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
