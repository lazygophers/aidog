package router

import (
	"encoding/json"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
)

// Error classes of an upstream failure.
const (
	classModel   = "model"
	classService = "service"
	classUnknown = "unknown"
)

func jsonObject(body string) (map[string]any, bool) {
	var v any
	if json.Unmarshal([]byte(body), &v) != nil {
		return nil, false
	}
	o, _ := v.(map[string]any)
	return o, true
}

func field(o map[string]any, k string) map[string]any { m, _ := o[k].(map[string]any); return m }
func text(v any) string                               { s, _ := v.(string); return s }

func censored(body string) bool {
	o, _ := jsonObject(body)
	return field(o, "error")["type"] == "censorship_blocked"
}

func classify(status int, body string) string {
	if status == 401 || status == 402 || status == 403 || status == 429 || censored(body) {
		return classService
	}
	end := min(len(body), 8<<10)
	for end < len(body) && end > 0 && !utf8.RuneStart(body[end]) {
		end--
	}
	window := body[:end]
	t := window
	var v any
	if json.Unmarshal([]byte(window), &v) == nil {
		o, _ := v.(map[string]any)
		var e any = v
		if x, ok := o["error"]; ok {
			e = x
		}
		if s, ok := e.(string); ok {
			t = s
		} else {
			m, _ := e.(map[string]any)
			var parts []string
			for _, k := range []string{"message", "code", "type"} {
				if s, ok := m[k].(string); ok {
					parts = append(parts, s)
				}
			}
			t = strings.Join(parts, " ")
		}
	}
	t = strings.ToLower(t)
	hit := containsAny(t, "not_found_error", "model_not_found", "model not found", "no available channel", "无可用渠道", "invalid model", "unknown model") ||
		containsAny(t, "model", "模型") && containsAny(t, "not supported", "does not exist", "不支持", "不存在")
	switch {
	case hit:
		return classModel
	case status >= 500:
		return classService
	}
	return classUnknown
}

// classifyFor applies the platform adapters' variations of classify.
func classifyFor(wire string, status int, body string) string {
	o, ok := jsonObject(body)
	switch {
	case !ok:
	case wire == "atlascloud":
		if msg, ok := o["msg"].(string); ok {
			b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "code": o["code"]}})
			return classify(status, string(b))
		}
	case strings.HasPrefix(wire, "glm"):
		e := o
		if _, has := o["error"]; has {
			e = field(o, "error")
		}
		if status != 401 && status != 402 && status != 403 && status != 429 && (e["code"] == "1212" || e["code"] == float64(1212)) {
			return classModel
		}
	case wire == "litellm":
		e := field(o, "error")
		if e["type"] == "budget_exceeded" || e["litellm_error_type"] == "budget_exceeded" {
			return classService
		}
	}
	return classify(status, body)
}

func containsAny(s string, subs ...string) bool {
	return slices.ContainsFunc(subs, func(x string) bool { return strings.Contains(s, x) })
}

func errorMessage(body string) string {
	o, _ := jsonObject(body)
	msg, ok := field(o, "error")["message"].(string)
	if !ok {
		msg = text(o["message"])
	}
	return strings.TrimSpace(msg)
}

// Truncate shortens an upstream body for attempts.error.
func Truncate(body string) string {
	if len(body) <= 500 {
		return body
	}
	r := []rune(body)
	return string(r[:min(len(r), 500)]) + "…"
}

var (
	retryHint = regexp.MustCompile(`(?i)(?:try\s+again\s+in|retry\s+(?:after|in)|again\s+(?:in|after)|please\s+wait|wait\s*(?:for)?|请|稍后|重试|再试)[^0-9]{0,16}((?:\d+\s*(?:hours?|hrs?|h|小时))|(?:\d+\s*(?:minutes?|mins?|m|分钟|分))|(?:\d+\s*(?:seconds?|secs?|s|秒)))((?:\s*\d+\s*(?:minutes?|mins?|m|分钟|分))?(?:\s*\d+\s*(?:seconds?|secs?|s|秒))?)?`)
	hours     = regexp.MustCompile(`(\d+)\s*(?:hours?|hrs?|h|小时)`)
	minutes   = regexp.MustCompile(`(\d+)\s*(?:minutes?|mins?|m|分钟|分)`)
	seconds   = regexp.MustCompile(`(\d+)\s*(?:seconds?|secs?|s|秒)`)
	dateTime  = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2}:\d{2})`)
)

const maxQuotaCooldownMs = 24 * 60 * 60 * 1000

func retryHintMs(s string) *int64 {
	m := retryHint.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	seg := m[1] + " " + m[2]
	num := func(re *regexp.Regexp) int64 {
		if x := re.FindStringSubmatch(seg); x != nil {
			n, _ := strconv.ParseInt(x[1], 10, 64)
			return n
		}
		return 0
	}
	ms := (num(hours)*3600 + num(minutes)*60 + num(seconds)) * 1000
	if ms <= 0 {
		return nil
	}
	ms = min(ms, maxQuotaCooldownMs)
	return &ms
}

// quotaResetAt reads the reset time from Retry-After or a local date in the body.
func quotaResetAt(retryAfter, body string, now int64) int64 {
	var at int64
	if n, err := strconv.ParseInt(strings.TrimSpace(retryAfter), 10, 64); err == nil {
		at = now + n*1000
	} else if m := dateTime.FindStringSubmatch(body); m != nil {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1]+" "+m[2], time.Local); err == nil {
			at = t.UnixMilli()
		}
	}
	if at > now && at-now <= maxQuotaCooldownMs {
		return at
	}
	return 0
}

// Failure is what went wrong with one upstream call: an HTTP answer, or a transport error.
type Failure struct {
	Transport, IsConnect bool
	Status               int
	Body, RetryAfter     string
	CodeMeaning, Wire    string
	// RuleFinal is set when a middleware error rule marks the failure as not retryable.
	RuleFinal bool
}

type judgeCtx struct {
	healthAware, hasNextModel, last, ruleNonRetryable, image bool
	now                                                      int64
}

type next int

const (
	switchModel next = iota
	switchPlatform
	respond
)

type effect struct {
	name  string
	until int64
	hint  *int64
}

type verdict struct {
	class, scope  string
	blame         bool
	effects       []effect
	next          next
	connectFailed bool
}

func pick(c bool, a, b next) next {
	if c {
		return a
	}
	return b
}

func judge(f Failure, c judgeCtx) verdict {
	if f.Transport {
		var fx []effect
		if f.IsConnect {
			fx = append(fx, effect{name: "breaker_count"})
		}
		return verdict{class: classService, scope: ExcludePlatform, blame: true, effects: append(fx, effect{name: "penalty_server"}),
			next: pick(c.last, respond, switchPlatform), connectFailed: f.IsConnect}
	}
	code, body := f.Status, f.Body
	var class string
	if f.CodeMeaning == "rate_limit" || f.CodeMeaning == "overloaded" {
		class = classService
	} else {
		class = classifyFor(f.Wire, code, body)
	}
	if c.image && !c.ruleNonRetryable {
		e := field(mustObject(body), "error")
		moderated := e["code"] == "moderation_blocked" || e["code"] == "content_policy_violation" ||
			e["type"] == "moderation_blocked" || e["type"] == "content_policy_violation" || e["type"] == "censorship_blocked"
		if moderated {
			return verdict{class: classModel, scope: ExcludePair, next: pick(c.hasNextModel, switchModel, pick(c.last, respond, switchPlatform))}
		}
	}
	if c.hasNextModel && class != classService && !c.ruleNonRetryable {
		return verdict{class: class, scope: ExcludePair, next: switchModel}
	}
	if class == classModel && !c.hasNextModel && !c.ruleNonRetryable && !c.last {
		return verdict{class: class, scope: ExcludePair, next: switchPlatform}
	}
	msg := errorMessage(body)
	if msg == "" {
		msg = body
	}
	lower := strings.ToLower(msg)
	rateCode, overloaded := f.CodeMeaning == "rate_limit", f.CodeMeaning == "overloaded"
	exhausted := code == 429 && !rateCode && containsAny(lower, "quota exhausted", "用量上限", "使用上限", "使用限制", "token plan", "insufficient", "余额", "积分")
	perMinute := rateCode || code == 429 && !exhausted && containsAny(lower, "/min", "per minute", "每分钟")
	var resetAt int64
	if exhausted {
		resetAt = quotaResetAt(f.RetryAfter, body, c.now)
	}
	limited := code == 529 || overloaded || code == 429 && !perMinute && resetAt == 0
	censor := censored(body)
	auth := (code == 401 || code == 403) && !containsAny(lower, "not available in your country", "not available in your region",
		"not available in this region", "country, region", "country not supported", "region not supported", "unsupported country",
		"unsupported region", "geo-restrict", "geo restrict", "service area", "地区不支持", "地区限制", "区域限制", "国家或地区")
	noBlame := class == classModel && !c.ruleNonRetryable
	var fx []effect
	add := func(e effect) { fx = append(fx, e) }
	if auth && c.healthAware {
		add(effect{name: "breaker_count"})
	}
	if !noBlame && !censor && !perMinute {
		if code == 429 || code >= 500 {
			add(effect{name: "penalty_server"})
		} else {
			add(effect{name: "penalty_client"})
		}
	}
	if perMinute {
		add(effect{name: "cooldown_minute", until: (c.now/60_000 + 1) * 60_000})
	}
	if resetAt > 0 {
		add(effect{name: "cooldown_quota", until: resetAt})
	}
	var hint *int64
	if n, err := strconv.ParseInt(strings.TrimSpace(f.RetryAfter), 10, 64); err == nil {
		ms := n * 1000
		hint = &ms
	} else {
		hint = retryHintMs(body)
	}
	if limited || !noBlame && code >= 500 {
		add(effect{name: "cooldown_rate_limit", hint: hint})
	}
	if code == 402 {
		add(effect{name: "cooldown_balance"})
	} else if auth && !c.healthAware {
		add(effect{name: "cooldown_auth"})
	}
	if censor {
		add(effect{name: "disabled_censorship"})
	}
	retryable := code != 400 && code != 422 || censor || overloaded
	ruled := !censor && c.ruleNonRetryable
	scope := ExcludePair
	if class == classService {
		scope = ExcludePlatform
	}
	return verdict{class: class, scope: scope, blame: !noBlame, effects: fx, next: pick(retryable && !ruled && !c.last, switchPlatform, respond)}
}

func mustObject(body string) map[string]any { o, _ := jsonObject(body); return o }

// SetLastError records or, with "", clears platform.last_error.
func (s *State) SetLastError(id int64, msg string) {
	u := s.d.Platform.Writer.Platform.Update()
	if msg == "" {
		u.Where(pt.ID(id), pt.LastErrorNEQ("")).SetLastError("").SetLastErrorAt(0)
	} else {
		u.Where(pt.ID(id)).SetLastError(msg).SetLastErrorAt(s.Now())
	}
	_, err := u.Save(db.Bg)
	if err != nil {
		slog.Warn("platform last_error", "platform_id", id, "error", err)
	}
}

// QuotaExhausted runs when a 429 names the time the quota comes back.
var QuotaExhausted = func(d *db.DB, platform, until int64) {}

// apply performs the health effects of a verdict and returns the names that took effect.
func (s *State) apply(v verdict, f Failure, p *Platform, th thresholds, total int) []string {
	id, now := p.ID, s.Now()
	counted := false
	if v.next != switchModel && slices.ContainsFunc(v.effects, func(e effect) bool { return e.name == "breaker_count" }) {
		if f.Transport {
			counted = s.connectFailure(id, total, th, now)
		} else {
			s.recordFailure(id, th, now)
			counted = true
		}
	}
	if !f.Transport && v.blame {
		detail := errorMessage(f.Body)
		if detail == "" {
			detail = Truncate(f.Body)
		}
		s.SetLastError(id, "HTTP "+strconv.Itoa(f.Status)+": "+detail)
	}
	var names []string
	for _, e := range v.effects {
		if e.name != "breaker_count" || counted || !f.Transport {
			names = append(names, e.name)
		}
		switch e.name {
		case "penalty_server", "penalty_client":
			s.penalty(id, e.name == "penalty_server", now)
		case "cooldown_minute", "cooldown_quota":
			s.update(id, true, func(h *health) { h.quotaUntil = max(h.quotaUntil, e.until) })
			if e.name == "cooldown_quota" {
				QuotaExhausted(s.d, id, e.until)
			}
		case "cooldown_rate_limit":
			s.rateCooldown(id, now, e.hint)
		case "cooldown_balance":
			s.update(id, true, func(h *health) { h.balanceUntil = max(h.balanceUntil, now+authCooldownMs) })
		case "cooldown_auth":
			s.update(id, true, func(h *health) { h.authUntil = max(h.authUntil, now+authCooldownMs) })
		case "disabled_censorship":
			if _, err := s.d.Platform.Writer.Platform.Update().Where(pt.ID(id), pt.StatusNEQ("disabled")).SetStatus("auto_disabled").
				SetEnabled(false).SetAutoDisabledUntil(now + 60*60*1000).SetLastError("HTTP 400 [censorship_blocked]").
				SetLastErrorAt(now).SetUpdatedAt(now).Save(db.Bg); err != nil {
				slog.Error("disable censorship-blocked platform", "platform_id", id, "error", err)
			}
			InvalidatePlatforms(s.d)
			appctx.Emit("proxy-log-updated", id)
		}
	}
	return names
}
