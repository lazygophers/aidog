package proxy

// Where the rules and the platform adapters meet the forwarding path
// (Rust handler.rs, forward.rs::prepare_outbound, finish.rs).

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/router"
)

// float writes a number the way serde_json writes an f64: integral values keep ".0".
func float(f float64) json.Number {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return json.Number(s)
}

// errorBody is an upstream failure in the client's protocol.
func errorBody(client, kind, message string) map[string]any {
	switch client {
	case convert.OpenAI, convert.Responses, convert.Completions:
		return map[string]any{"error": map[string]any{"message": message, "type": "server_error", "code": 502}}
	case convert.Gemini:
		return map[string]any{"error": map[string]any{"code": 502, "message": message, "status": "UNAVAILABLE"}}
	}
	return map[string]any{"type": "error", "error": map[string]any{"type": kind, "message": message}}
}

// loadRules reads the rules of this request.
func (c *call) loadRules() {
	c.mw = middleware.Load(c.s.d)
	c.mw.OnFixed = func(id int64, name string) {
		if err := c.s.d.RecordFixedMask(c.log.ID, id, name, time.Now().Unix()); err != nil {
			slog.Warn("could not store fixed mask event", "error", err)
		}
	}
}

func (c *call) scope(platform int64) middleware.Scope {
	return middleware.Scope{Group: c.log.GroupKey, Platform: platform, Model: c.log.Model}
}

func (c *call) observed(by string) {
	if by == "" {
		return
	}
	if c.observedBy != "" {
		by = c.observedBy + "; " + by
	}
	c.observedBy = by
	c.log.BlockedBy, c.log.BlockedReason = by, "observe"
}

// refuse answers with a body the proxy wrote and finishes the row.
func (c *call) refuse(status int, body string) {
	c.log.ResponseBody, c.log.UserResponseBody = body, body
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.finish(status)
	c.reply(status, "application/json", body)
}

func (c *call) block(b *middleware.Block) {
	slog.Warn("middleware inbound: request blocked (403)", "blocked_by", b.By, "reason", b.Reason)
	c.log.BlockedBy, c.log.BlockedReason = b.By, b.Reason
	c.refuse(403, jsonString(map[string]any{"error": map[string]any{
		"type": "middleware_blocked", "message": c.tr("blocked"), "blocked_by": b.By, "blocked_reason": b.Reason}}))
}

// groupStage runs the rules and budget gates that apply before routing; false means answered.
func (c *call) groupStage(routeModel string) bool {
	model := c.req.Model
	c.req.Model = routeModel
	defer func() { c.req.Model = model }()
	blocked, observed := c.mw.Group(c.req, c.scope(0), c.log.RequestHeaders, &c.groupInjects)
	if blocked == nil {
		c.observed(observed)
		scope := c.scope(0)
		scope.Model = c.req.Model
		blocked = c.mw.Budget(c.req, scope, c.log.RequestHeaders)
	}
	if blocked != nil {
		c.block(blocked)
		return false
	}
	return true
}

// platformStage runs the rules, budget gates and manual budgets of the chosen platform; false
// means the request has been answered.
func (c *call) platformStage(route *router.Route, att router.Attempt, started time.Time) bool {
	p := &route.Platform
	c.injects = append([]middleware.Header(nil), c.groupInjects...)
	blocked, observed := c.mw.Platform(c.req, c.scope(p.ID), c.log.RequestHeaders, &c.injects)
	if blocked == nil {
		c.observed(observed)
		scope := c.scope(p.ID)
		scope.Model = route.Model
		blocked = c.mw.Budget(c.req, scope, c.log.RequestHeaders)
	}
	if blocked != nil {
		// The row of a refused request lists no attempts, as in Rust.
		c.log.Attempts, c.log.RetryCount = "[]", 0
		c.block(blocked)
		return false
	}
	kind, unit, amount, depleted := billing.Depleted(c.s.d, p.ID)
	if !depleted {
		return true
	}
	hint := map[string]string{"daily": "budgetDaily", "rolling": "budgetRolling", "fixed": "budgetFixed"}[kind]
	if hint == "" {
		hint = "budgetTotal"
	}
	body := jsonString(map[string]any{"error": map[string]any{
		"type": "manual_budget_exhausted",
		"message": c.tr("budget") + " (kind=" + kind + ", unit=" + unit + ", amount=" + strconv.FormatFloat(amount, 'f', -1, 64) + "). " +
			c.tr(hint),
		"budget_kind": kind, "budget_unit": unit, "budget_amount": float(amount),
	}})
	att.StatusCode, att.Error, att.DurationMs = 402, "manual budget exhausted", time.Since(started).Milliseconds()
	c.loop.Attempts = append(c.loop.Attempts, att)
	c.syncLog()
	c.refuse(402, body)
	return false
}

// Headers a rule may not set: credentials and the ones the proxy owns.
var injectDenied = map[string]bool{"authorization": true, "api-key": true, "x-api-key": true, "x-goog-api-key": true,
	"host": true, "content-length": true, "content-type": true, "user-agent": true, "connection": true, "keep-alive": true,
	"proxy-authenticate": true, "te": true, "trailer": true, "trailers": true, "transfer-encoding": true, "upgrade": true}

func isToken(s string) bool {
	for _, r := range s {
		if !asciiAlnum(r) && !strings.ContainsRune("!#$%&'*+-.^_`|~", r) {
			return false
		}
	}
	return s != ""
}

// setHeader sets a header on the outbound request and its logged form.
func setHeader(out http.Header, logged map[string]string, name, value, shown string) {
	for k := range logged {
		if strings.EqualFold(k, name) {
			delete(logged, k)
		}
	}
	out.Set(name, value)
	logged[strings.ToLower(name)] = shown
}

func (c *call) injectHeaders(out http.Header, logged map[string]string) {
	for _, h := range c.injects {
		name := strings.ToLower(h.Name)
		if injectDenied[name] || !isToken(h.Name) || strings.ContainsFunc(h.Value, func(r rune) bool { return r < 32 && r != '\t' || r == 127 }) {
			slog.Warn("middleware inject header_set: skipped", "header", h.Name)
			continue
		}
		shown := h.Value
		if !visible(shown) {
			shown = ""
		}
		if name == "cookie" {
			shown = "[REDACTED]"
		}
		setHeader(out, logged, name, h.Value, shown)
	}
}
