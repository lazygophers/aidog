// Package router picks the platform and model of every upstream call, and keeps the health
// state those picks depend on. Port of Rust aidog_core/src/gateway/{router,scheduling,
// quota_window,rate_limit,peak,time_windows} and proxy/{attempt_plan,failure_verdict}.rs.
package router

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
)

// Models are the ten model slots of a platform; each value is an ordered chain, first = primary.
type Models struct {
	Default, Sonnet, Opus, Fable, Haiku, GPT, Jev, Embedding, Rerank, Image []string
}

// Slots are the built-in slot names.
var builtinSlots = map[string]bool{"default": true, "opus": true, "sonnet": true, "haiku": true, "gpt": true,
	"jev": true, "embedding": true, "rerank": true, "image": true, "fable": true}

func modelList(vs ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// UnmarshalJSON accepts a string, an array or null for every slot.
func (m *Models) UnmarshalJSON(b []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	for name, dst := range map[string]*[]string{"default": &m.Default, "sonnet": &m.Sonnet, "opus": &m.Opus, "fable": &m.Fable,
		"haiku": &m.Haiku, "gpt": &m.GPT, "jev": &m.Jev, "embedding": &m.Embedding, "rerank": &m.Rerank, "image": &m.Image} {
		switch v := raw[name].(type) {
		case string:
			*dst = modelList(v)
		case []any:
			*dst = modelList(strs(v)...)
		}
	}
	return nil
}

func strs(v []any) []string {
	var out []string
	for _, x := range v {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (m Models) hasChat() bool {
	return len(m.Default)+len(m.Sonnet)+len(m.Opus)+len(m.Fable)+len(m.Haiku)+len(m.GPT) > 0
}

func (m Models) dedicatedOnly() bool {
	return len(m.Jev)+len(m.Embedding)+len(m.Rerank)+len(m.Image) > 0 && !m.hasChat()
}

func (m Models) equal(o Models) bool {
	a, _ := json.Marshal([]any{m.Default, m.Sonnet, m.Opus, m.Fable, m.Haiku, m.GPT, m.Jev, m.Embedding, m.Rerank, m.Image})
	b, _ := json.Marshal([]any{o.Default, o.Sonnet, o.Opus, o.Fable, o.Haiku, o.GPT, o.Jev, o.Embedding, o.Rerank, o.Image})
	return string(a) == string(b)
}

// Endpoint is one protocol endpoint of a platform.
type Endpoint struct {
	Protocol   string `json:"protocol"`
	BaseURL    string `json:"base_url"`
	ClientType string `json:"client_type"`
	CodingPlan bool   `json:"coding_plan"`
}

// Platform is a group member: the platform row plus its binding.
type Platform struct {
	ID                                int64
	Name, Type, BaseURL, APIKey       string
	Extra, Status, LastError, EstPlan string
	Models                            Models
	Available                         []string
	Endpoints                         []Endpoint
	AutoDisabledUntil, ExpiresAt      int64

	Priority, Weight, Level int

	// Code is the stored platform_type when it is outside the wire vocabulary (Type is then
	// "unknown", as Rust Protocol::Unknown); Plugin is set when a plugin lets it serve this request.
	Code   string
	Plugin any
}

// Mapping redirects a requested model.
type Mapping struct {
	Source     string `json:"source_model"`
	Target     string `json:"target_model"`
	PlatformID int64  `json:"target_platform_id"`
	// 0 inherits the group's timeout.
	RequestTimeout int64 `json:"request_timeout_secs"`
	ConnectTimeout int64 `json:"connect_timeout_secs"`
}

// Group is the part of a group row routing needs.
type Group struct {
	ID                             int64
	Key, Mode                      string
	Mappings                       []Mapping
	MaxRetries                     int
	RequestTimeout, ConnectTimeout int64
}

// Route is one selected platform with its model chain.
type Route struct {
	Platform  Platform
	Model     string
	Fallbacks []string
}

// Attempt is one entry of proxy_log.attempts.
type Attempt struct {
	PlatformID   int64    `json:"platform_id"`
	PlatformName string   `json:"platform_name"`
	StatusCode   int      `json:"status_code"`
	Error        string   `json:"error"`
	DurationMs   int64    `json:"duration_ms"`
	Ts           int64    `json:"ts"`
	Model        string   `json:"model,omitempty"`
	ChainStop    string   `json:"chain_stop,omitempty"`
	TTFBMs       *int64   `json:"ttfb_ms,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	ErrorClass   string   `json:"error_class,omitempty"`
	CodeMeaning  string   `json:"code_meaning,omitempty"`
	ErrorRule    string   `json:"error_rule,omitempty"`
	Effects      []string `json:"effects,omitempty"`
	Exclusion    string   `json:"exclusion,omitempty"`
}

// Exclusion scopes.
const (
	ExcludePlatform = "platform"
	ExcludePair     = "pair"
)

// RetryCount counts the calls after the first; rate-limit placeholders never reached upstream.
func RetryCount(attempts []Attempt) int64 {
	n := 0
	for _, a := range attempts {
		if !strings.HasPrefix(a.Kind, "rate_limit") {
			n++
		}
	}
	return int64(max(n-1, 0))
}

// Candidate is one platform in the routing snapshot.
type Candidate struct {
	Order      int      `json:"order"`
	Platform   string   `json:"platform"`
	PlatformID int64    `json:"platform_id"`
	Level      int      `json:"level_priority"`
	Priority   int      `json:"priority"`
	Reason     string   `json:"reason"`
	Target     *string  `json:"target_model,omitempty"` // set (possibly "") once the platform is chosen
	Tags       []string `json:"tags,omitempty"`
	Via        []string `json:"model_via,omitempty"`
	Chain      []string `json:"model_chain,omitempty"`
}

// Shortcut describes the single-platform bypass.
type Shortcut struct {
	Literal  bool     `json:"literal"`
	Bypassed []string `json:"bypassed,omitempty"`
}

// Snapshot is proxy_log.routing.
type Snapshot struct {
	Mode        string      `json:"mode,omitempty"`
	Entries     []Candidate `json:"entries"`
	EvalMs      *int64      `json:"eval_ms,omitempty"`
	Shortcut    *Shortcut   `json:"shortcut,omitempty"`
	MaxRetries  int         `json:"max_retries,omitempty"`
	RoundStarts []int       `json:"round_starts,omitempty"`
	RetryAtS    int64       `json:"retry_at_s,omitempty"`
}

// JSON renders the column value; a nil snapshot is the empty string.
func (s *Snapshot) JSON() string {
	if s == nil {
		return ""
	}
	c := *s
	if c.Entries == nil {
		c.Entries = []Candidate{}
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// NoteRetryAt keeps the earliest time (unix ms) something frees up.
func (s *Snapshot) NoteRetryAt(atMs int64) {
	if s == nil || atMs <= 0 {
		return
	}
	if at := (atMs + 999) / 1000; s.RetryAtS == 0 || at < s.RetryAtS {
		s.RetryAtS = at
	}
}

func (s *Snapshot) remark(reason string, match func(int64) bool) {
	if s == nil {
		return
	}
	for i := range s.Entries {
		if s.Entries[i].Reason == reasonSelected && match(s.Entries[i].PlatformID) {
			s.Entries[i].Reason = reason
		}
	}
}

// Route reasons (kebab-case as stored).
const (
	reasonSelected        = "selected"
	reasonDisabledManual  = "disabled-manual"
	reasonDisabledAuto    = "disabled-auto"
	reasonPeakDisabled    = "peak-disabled"
	reasonBreaker         = "breaker"
	reasonQuotaCooldown   = "quota-cooldown"
	reasonAuthCooldown    = "auth-cooldown"
	reasonRateCooldown    = "rate-limit-cooldown"
	reasonUnknownProtocol = "unknown-protocol"
	reasonKindUnsupported = "kind-unsupported"
	reasonClient          = "client-not-allowed"
	reasonRateLimited     = "rate-limited"
	reasonModelNotOn      = "model-not-on-platform"
	reasonTimeRuleSlot    = "time-rule-slot-disabled"
	reasonDeadUpstream    = "skipped-dead-upstream"
	reasonNotDeclared     = "not-declared"
	reasonQuotaWindow     = "quota-window-exhausted"
	reasonRetryLimit      = "retry-limit"
)

// Failure kinds of a route selection, as Rust's RouteFailReason::wire_str.
const (
	FailUnknownProtocol   = "unknown_protocol"
	FailPeakDisabled      = "peak_disabled"
	FailSlotDisabled      = "slot_disabled"
	FailRateLimit         = "rate_limit"
	FailQuotaWindow       = "quota_window_exhausted"
	FailQuotaExhausted    = "quota_exhausted"
	FailClient            = "client_not_allowed"
	FailClientMixed       = "client_not_allowed_mixed"
	FailDirectUnavailable = "direct_model_unavailable"
	FailGroupNoPlatforms  = "group has no platforms"
	FailManuallyDisabled  = "group's only platform is manually disabled"
	FailCensorshipBlocked = "group's only platform is censorship-blocked"
	FailNoAvailable       = "no available platform (all disabled, backing off, or circuit-broken)"
	FailInternalRead      = "internal_read"
)

// Fail is a route selection that found nothing to call.
type Fail struct {
	Reason string // one of the Fail* values, "no_<kind>_platform", or a read error text
	// Quota exhaustion details, set for FailQuotaExhausted.
	CodingPlan    bool
	EarliestReset int64
	Routing       Snapshot
}

// NoPlatform reports whether the reason is one of the "no_<kind>_platform" values.
func (f *Fail) NoPlatform() bool {
	return strings.HasPrefix(f.Reason, "no_") && strings.HasSuffix(f.Reason, "_platform")
}

// ConfigEmpty marks reasons that another round cannot change.
func (f *Fail) ConfigEmpty() bool {
	switch f.Reason {
	case FailUnknownProtocol, FailPeakDisabled, FailSlotDisabled, FailClient, FailClientMixed,
		FailGroupNoPlatforms, FailManuallyDisabled, FailCensorshipBlocked:
		return true
	}
	return f.NoPlatform()
}

// ChatValues are the chain values of the chat slots and jev, deduplicated in slot order
// (PlatformModels::all_values: the model discovery list).
func (m Models) ChatValues() []string {
	var out []string
	for _, l := range [][]string{m.Default, m.Sonnet, m.Opus, m.Fable, m.Haiku, m.GPT, m.Jev} {
		for _, v := range l {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// ModelConfigs are the platform models followed by the models of each enabled time rule
// (time_windows.rs::model_configs).
func ModelConfigs(def Models, extra string) []Models {
	out := []Models{def}
	var x struct {
		TimeWindows []map[string]any `json:"time_windows"`
	}
	_ = json.Unmarshal([]byte(extra), &x)
	for _, r := range x.TimeWindows {
		if r["enabled"] == false || r["models"] == nil {
			continue
		}
		b, _ := json.Marshal(r["models"])
		var m Models
		if json.Unmarshal(b, &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// GroupPlatforms are the platforms of a group in priority order.
func GroupPlatforms(d *db.DB, group int64) ([]Platform, error) { return loadPlatforms(d, group) }

// DirectModels is extra.direct_models.
func DirectModels(extra string) []string {
	var x struct {
		Direct []string `json:"direct_models"`
	}
	_ = json.Unmarshal([]byte(extra), &x)
	return x.Direct
}
