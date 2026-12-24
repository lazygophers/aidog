package router

import (
	"encoding/json"
	"github.com/lazygophers/aidog/internal/rustre"
	"log/slog"
	"slices"
	"strings"
)

// Kind is the class of a request; it decides which platforms may serve it.
type Kind int

const (
	Chat Kind = iota
	Decision
	Embedding
	Rerank
	Audio
	Image
	Tools
)

func (k Kind) noPlatform() string {
	return "no_" + [...]string{"chat", "decision", "embedding", "rerank", "audio", "image", "tools"}[k] + "_platform"
}

// Client is the caller as the per-platform whitelist sees it. Code and Category are empty
// for an unrecognised user agent.
type Client struct{ UA, Code, Category string }

// Settings is setting scheduling/settings.
type Settings struct {
	Failures      int64 `json:"breaker_failure_threshold"`
	HalfOpen      int   `json:"breaker_half_open_max"`
	Enabled       bool  `json:"enabled"`
	CacheAffinity bool  `json:"cache_affinity"`
}

// DefaultSettings are used while the setting is absent.
func DefaultSettings() Settings { return Settings{Failures: 5, HalfOpen: 2, Enabled: true} }

// Query describes one selection.
type Query struct {
	Group    Group
	Model    string
	Kind     Kind
	Settings Settings
	// Sticky is the session key; "" disables stickiness.
	Sticky string
	// Body is the client's JSON, used to estimate tokens for TPM limits; nil counts none.
	Body []byte
	// Client is nil for requests exempt from the whitelist.
	Client *Client
	// Tools reports whether a platform type serves the requested tool path (ticket 23).
	Tools func(platformType string) bool
	// Plugin returns what lets a plugin platform serve this request, nil when nothing does.
	Plugin func(*Platform) any
}

// Result is an ordered candidate list.
type Result struct {
	Routes  []Route
	Routing Snapshot
	// Inputs are reusable for the next selection of the same request; nil on shortcuts.
	Inputs *Inputs
}

type uaRule struct {
	Kind    string `json:"kind"`
	Pattern string `json:"pattern"`
}

type extra struct {
	Breaker struct {
		Failures int64 `json:"failure_threshold"`
		HalfOpen int   `json:"half_open_max"`
	} `json:"breaker"`
	DisableDuringPeak bool     `json:"disable_during_peak"`
	Direct            []string `json:"direct_models"`
	Allowed           []string `json:"allowed_clients"`
	UARules           []uaRule `json:"client_ua_rules"`
	Peak              []Window `json:"peak"`
	TimeWindows       []any    `json:"time_windows"`
}

// member is a platform with its extra parsed once per selection.
type member struct {
	p        Platform
	x        extra
	rules    []timeRule
	peak     []Window
	rate     rateCfg
	quota    []quotaWindow
	custom   []customEntry
	disabled []string
	preset   preset
}

func (s *State) member(p Platform, defs []customDef) *member {
	m := &member{p: p, preset: readPreset(s.d, p.Type), quota: parseQuota(p.Extra)}
	raw := map[string]any{}
	_ = json.Unmarshal([]byte(p.Extra), &raw)
	if json.Unmarshal([]byte(p.Extra), &m.x) != nil {
		m.x = extra{}
	}
	calendarCode, _ := raw["holiday_calendar"].(string)
	if calendarCode == "" {
		calendarCode = m.preset.Calendar
	}
	m.rules = parseTimeRules(m.x.TimeWindows, calendarCode)
	m.peak = slices.Clone(m.x.Peak)
	if len(m.peak) == 0 {
		m.peak = slices.Clone(m.preset.Peak)
	}
	injectCalendar(m.peak, calendarCode)
	m.rate = parseRate(raw, m.preset.Calendar)
	m.custom = buildCustom(defs, raw["custom_slots"])
	for _, k := range []string{"disabled_slots", "soft_disabled_slots"} {
		v, _ := raw[k].([]any)
		m.disabled = append(m.disabled, strs(v)...)
	}
	return m
}

func (m *member) imageGemini() bool {
	var v struct {
		Dialect string `json:"image_dialect"`
	}
	_ = json.Unmarshal([]byte(m.p.Extra), &v)
	return v.Dialect == "gemini"
}

func openAIFamily(p *Platform) bool {
	family := func(s string) bool { return s == "openai" || s == "openai_responses" || s == "openai_completions" }
	return family(p.Type) || slices.ContainsFunc(p.Endpoints, func(e Endpoint) bool { return family(e.Protocol) })
}

type selection struct {
	s   *State
	q   *Query
	in  *Inputs
	now int64
}

func (sel *selection) supports(m *member) bool {
	models := func() Models { return resolveTime(m.rules, m.p.Models, sel.now) }
	switch sel.q.Kind {
	case Decision:
		return len(models().Jev) > 0 || sel.firstDecision(&m.p) != ""
	case Chat:
		return !models().dedicatedOnly()
	case Embedding:
		return len(models().Embedding) > 0 && openAIFamily(&m.p)
	case Rerank:
		return len(models().Rerank) > 0 && openAIFamily(&m.p)
	case Audio:
		return openAIFamily(&m.p) && !models().dedicatedOnly()
	case Image:
		return len(models().Image) > 0 && (openAIFamily(&m.p) || m.imageGemini())
	}
	return sel.q.Tools != nil && sel.q.Tools(m.p.Type)
}

func (sel *selection) firstDecision(p *Platform) string {
	ids := sel.in.decisionModels[p.Type]
	for _, model := range p.Available {
		if ids[model] {
			return model
		}
	}
	return ""
}

func (sel *selection) peakDisabled(m *member) bool {
	return m.x.DisableDuringPeak && inWindow(m.peak, sel.now, "")
}

// state is the status verdict: reason "" means selectable, probe marks an expired auto-disable.
func (sel *selection) state(m *member) (probe bool, reason string) {
	p := &m.p
	switch {
	case p.ExpiresAt > 0 && sel.now >= p.ExpiresAt:
		return false, reasonDisabledAuto
	case sel.peakDisabled(m):
		return false, reasonPeakDisabled
	case p.Status == "disabled":
		return false, reasonDisabledManual
	case p.Status != "auto_disabled" || p.Type == "passthrough":
		return false, ""
	case sel.now >= p.AutoDisabledUntil:
		return true, ""
	}
	return false, reasonDisabledAuto
}

// effective returns the slots in force and the layer that replaced the platform's own.
func (sel *selection) effective(m *member) (Models, string) {
	if len(m.rules) > 0 {
		e := resolveTime(m.rules, m.p.Models, sel.now)
		if !e.equal(m.p.Models) {
			return e, "time-window"
		}
		return e, ""
	}
	// Embedding and rerank ignore the preset's peak branch.
	if sel.q.Kind != Embedding && sel.q.Kind != Rerank {
		if raw, ok := m.preset.Models["peak"]; ok {
			var peak Models
			b, _ := json.Marshal(raw)
			if json.Unmarshal(b, &peak) == nil && inWindow(m.peak, sel.now, sel.q.Model) {
				return peak, "preset-peak"
			}
		}
	}
	return m.p.Models, ""
}

func (sel *selection) autoReviewUnfilled(m *member) bool {
	if sel.q.Model != AutoReviewModel {
		return false
	}
	e, _ := sel.effective(m)
	return len(e.Haiku) == 0
}

// disabledSlot returns the exclusion reason when the slot this request would use is switched off.
func (sel *selection) disabledSlot(m *member, name string) string {
	var ruleOff []string
	hasRule := false
	if r := matchedRule(m.rules, sel.now); r != nil && r.disabled != nil {
		ruleOff, hasRule = r.disabled, true
	}
	if len(m.disabled) == 0 && len(ruleOff) == 0 || m.p.Type == "passthrough" {
		return ""
	}
	off := func(slot string) string {
		if hasRule && builtinSlots[slot] {
			if slices.Contains(ruleOff, slot) {
				return reasonTimeRuleSlot
			}
			return ""
		}
		if slices.Contains(m.disabled, slot) {
			return reasonModelNotOn
		}
		return ""
	}
	e, _ := sel.effective(m)
	slot := ""
	switch sel.q.Kind {
	case Chat:
		_, via := resolveChain(e, m.custom, name)
		if v, ok := strings.CutPrefix(via, "slot-custom:"); ok {
			slot = v
		} else if v, ok := strings.CutPrefix(via, "slot-"); ok {
			slot = v
		}
	case Decision:
		if len(e.Jev) > 0 {
			slot = "jev"
		}
	case Embedding:
		if len(e.Embedding) > 0 {
			slot = "embedding"
		}
	case Rerank:
		if len(e.Rerank) > 0 {
			slot = "rerank"
		}
	case Image:
		if len(e.Image) > 0 {
			slot = "image"
		}
	}
	if slot != "" {
		if r := off(slot); r != "" {
			return r
		}
	}
	if sel.q.Kind != Chat {
		return ""
	}
	lower := strings.ToLower(baseModel(name))
	for _, f := range tierFamilies {
		if strings.Contains(lower, f) {
			if r := off(f); r != "" {
				return r
			}
		}
	}
	for _, d := range sel.in.customDefs {
		if d.hits(lower) {
			if r := off(d.name); r != "" {
				return r
			}
		}
	}
	return ""
}

func (sel *selection) clientAllowed(m *member) bool {
	c := sel.q.Client
	if c == nil || len(m.x.Allowed) == 0 && len(m.x.UARules) == 0 {
		return true
	}
	if c.Code != "" {
		return slices.ContainsFunc(m.x.Allowed, func(w string) bool { return w == c.Code || w == c.Category })
	}
	lower := strings.ToLower(c.UA)
	for _, r := range m.x.UARules {
		p := strings.ToLower(r.Pattern)
		switch r.Kind {
		case "contains":
			if strings.Contains(lower, p) {
				return true
			}
		case "prefix":
			if strings.HasPrefix(lower, p) {
				return true
			}
		case "exact":
			if lower == p {
				return true
			}
		case "regex":
			if re, err := rustre.Compile("(?i)" + r.Pattern); err == nil && re.MatchString(c.UA) {
				return true
			}
		}
	}
	return false
}

// rateFreeAt returns when the platform's limits free up, 0 while it has room.
func (sel *selection) rateFreeAt(m *member) int64 {
	if m.rate.empty() {
		return 0
	}
	var est int64
	if sel.q.Body != nil && m.rate.hasTPM() {
		est = sel.s.Tokens(sel.q.Body, sel.q.Model)
	}
	at := sel.s.Rate.fullUntil(m.p.ID, "", m.rate.platformLimits(sel.now), sel.now, est)
	if model := sel.q.Model; model != "" {
		at = max(at, sel.s.Rate.fullUntil(m.p.ID, model, m.rate.modelLimits(model, sel.now), sel.now, est))
	}
	return at
}

func (sel *selection) thresholds(m *member) thresholds {
	return sel.s.thresholds(sel.q.Settings, &m.p, sel.q.Group.Mode)
}

func (s *State) thresholds(set Settings, p *Platform, mode string) thresholds {
	var x extra
	if json.Unmarshal([]byte(p.Extra), &x) != nil {
		x = extra{}
	}
	t := thresholds{failures: x.Breaker.Failures, halfOpen: x.Breaker.HalfOpen, healthAware: mode == "health_aware"}
	if t.failures <= 0 {
		t.failures = set.Failures
	}
	if t.halfOpen <= 0 {
		t.halfOpen = set.HalfOpen
	}
	t.failures, t.halfOpen = max(t.failures, 1), max(t.halfOpen, 1)
	return t
}

type rejected struct {
	m      *member
	reason string
}

type filtered struct {
	active, probe []*member
	// breaker-open members with their probe flag, kept for the all-broken bypass
	broken   []*member
	brokenPb []bool
	excluded []rejected
	counts   map[string]int
	custom   int // excluded by the custom slot gate
	rateHit  int // excluded by live rate windows
	retryAt  int64
}

func (f *filtered) drop(m *member, reason string) {
	f.excluded = append(f.excluded, rejected{m, reason})
	f.counts[reason]++
}

func (f *filtered) retry(at int64) {
	if f.retryAt == 0 || at < f.retryAt {
		f.retryAt = at
	}
}

// filter runs every exclusion rule in Rust's order. slotModel "" skips the slot switches.
func (sel *selection) filter(members []*member, model, slotModel string, gate []string) filtered {
	f := filtered{counts: map[string]int{}}
	s, now := sel.s, sel.now
	for _, m := range members {
		if !protocols[m.p.Type] && m.p.Plugin == nil {
			f.drop(m, reasonUnknownProtocol)
			continue
		}
		if !sel.supports(m) {
			f.drop(m, reasonKindUnsupported)
			continue
		}
		probe, reason := sel.state(m)
		if reason != "" {
			f.drop(m, reason)
			continue
		}
		if !sel.clientAllowed(m) {
			f.drop(m, reasonClient)
			continue
		}
		if sel.autoReviewUnfilled(m) {
			f.drop(m, reasonModelNotOn)
			f.counts["slot"]++
			continue
		}
		if m.p.Type == "passthrough" {
			f.active = append(f.active, m)
			continue
		}
		if usage, ok := sel.in.quota[m.p.ID]; ok {
			if at := exhaustedUntil(m.quota, usage, now); at > 0 {
				f.retry(at)
				f.drop(m, reasonQuotaWindow)
				continue
			}
		}
		if slotModel != "" {
			if r := sel.disabledSlot(m, slotModel); r != "" {
				f.drop(m, r)
				f.counts["slot"]++
				continue
			}
		}
		if gate != nil && !slices.ContainsFunc(m.custom, func(e customEntry) bool { return slices.Contains(gate, e.name) }) {
			f.drop(m, reasonModelNotOn)
			f.custom++
			continue
		}
		if at := sel.rateFreeAt(m); at > 0 {
			f.retry(at)
			f.drop(m, reasonRateLimited)
			f.rateHit++
			continue
		}
		h := s.snapshot(m.p.ID)
		quota, rate, auth := h.quotaCooldown() > now, h.rateUntil > now, h.authUntil > now || h.balanceUntil > now
		if quota || rate || auth {
			switch {
			case auth && !quota && !rate:
				f.drop(m, reasonAuthCooldown)
			case h.rateUntil > h.quotaCooldown():
				f.retry(h.rateUntil)
				f.drop(m, reasonRateCooldown)
			default:
				f.drop(m, reasonQuotaCooldown)
			}
			continue
		}
		if sel.q.Settings.Enabled && !s.admit(m.p.ID, sel.thresholds(m), now) {
			f.broken, f.brokenPb = append(f.broken, m), append(f.brokenPb, probe)
			continue
		}
		if probe {
			f.probe = append(f.probe, m)
		} else {
			f.active = append(f.active, m)
		}
	}
	return f
}

func (sel *selection) healthKeys(members []*member) map[int64]healthKey {
	keys := map[int64]healthKey{}
	for _, m := range members {
		if isCodingPlan(&m.p) {
			keys[m.p.ID] = healthKey{true, codingRemaining(&m.p)}
			continue
		}
		price := sel.s.Price(m.p.Type, sel.q.Model, sel.now, inWindow(m.peak, sel.now, sel.q.Model), multiplier(m.peak, sel.now, sel.q.Model))
		keys[m.p.ID] = healthKey{false, price}
	}
	return keys
}

// order sorts active and probe in place by the group's routing mode, then moves demoted
// platforms to the back of active.
func (sel *selection) order(members []*member, f *filtered) (sticky int64, demoted map[int64]bool) {
	mode, now, s := sel.q.Group.Mode, sel.now, sel.s
	platforms := func(ms []*member) []*Platform {
		out := make([]*Platform, len(ms))
		for i, m := range ms {
			out[i] = &m.p
		}
		return out
	}
	active, probe := platforms(f.active), platforms(f.probe)
	all := make([]Platform, len(members))
	for i, m := range members {
		all[i] = m.p
	}
	var health map[int64]healthKey
	if mode == "health_aware" || mode == "smart" {
		health = sel.healthKeys(members)
	}
	var counts map[int64]int64
	if mode == "usage" || mode == "pace" {
		counts = successCounts(s.d, now)
	}
	plan := map[int64]paceKey{}
	switch mode {
	case "pace", "smart", "failover", "rotate":
		plan = paceKeys(all, now)
	}
	both := func(f func([]*Platform)) { f(active); f(probe) }
	switch mode {
	case "failover":
		both(func(ps []*Platform) { orderFailover(ps, plan); codingFirst(ps) })
	case "health_aware":
		both(func(ps []*Platform) { orderHealthAware(ps, now, health) })
	case "rotate":
		offset := s.nextRotate(sel.q.Group.ID)
		both(func(ps []*Platform) { orderRotate(ps, offset, plan) })
	case "usage":
		both(func(ps []*Platform) { orderUsage(ps, counts) })
	case "pace":
		if !slices.ContainsFunc(active, func(p *Platform) bool { return plan[p.ID].remaining != nil }) {
			both(func(ps []*Platform) { orderUsage(ps, counts) })
		} else {
			both(func(ps []*Platform) { orderPlan(ps, plan, false) })
		}
	case "smart":
		if !slices.ContainsFunc(active, func(p *Platform) bool { return plan[p.ID].reset != nil }) {
			both(func(ps []*Platform) { orderHealthAware(ps, now, health) })
		} else {
			both(func(ps []*Platform) { orderPlan(ps, plan, true) })
		}
	default: // load_balance, sticky
		both(func(ps []*Platform) { orderLoadBalance(ps, now); codingFirst(ps) })
	}
	if mode == "sticky" {
		sticky = sel.applySticky(active)
	}
	demoted = map[int64]bool{}
	var back []*Platform
	front := active[:0:0]
	for _, p := range active {
		if s.snapshot(p.ID).penaltyUntil > now {
			demoted[p.ID] = true
			back = append(back, p)
		} else {
			front = append(front, p)
		}
	}
	byID := map[int64]*member{}
	for _, m := range members {
		byID[m.p.ID] = m
	}
	remap := func(ps []*Platform) []*member {
		out := make([]*member, len(ps))
		for i, p := range ps {
			out[i] = byID[p.ID]
		}
		return out
	}
	f.active, f.probe = remap(append(front, back...)), remap(probe)
	return sticky, demoted
}

func (sel *selection) applySticky(ps []*Platform) int64 {
	key, s := sel.q.Sticky, sel.s
	if key == "" || len(ps) == 0 || sel.q.Settings.CacheAffinity && !s.worthKeeping(key, sel.now) {
		return 0
	}
	if id, ok := s.bound(key, sel.now); ok {
		if i := slices.IndexFunc(ps, func(p *Platform) bool { return p.ID == id }); i >= 0 {
			ps[0], ps[i] = ps[i], ps[0]
			return id
		}
	}
	s.bind(key, ps[0].ID, sel.now)
	return 0
}

func (sel *selection) chain(m *member, name string) []string {
	if m.p.Type == "passthrough" {
		return []string{name}
	}
	var models Models
	if sel.q.Kind == Embedding || sel.q.Kind == Rerank {
		models = resolveTime(m.rules, m.p.Models, sel.now)
	} else {
		models, _ = sel.effective(m)
	}
	or := func(slot []string, fallback string) []string {
		if len(slot) > 0 {
			return slices.Clone(slot)
		}
		return []string{fallback}
	}
	var chain []string
	switch sel.q.Kind {
	case Decision:
		fallback := name
		if base := baseModel(name); base != "" && slices.Contains(m.p.Available, base) {
			fallback = base
		} else if first := sel.firstDecision(&m.p); first != "" {
			fallback = first
		} else {
			fallback = base
		}
		chain = or(models.Jev, fallback)
	case Chat:
		chain, _ = resolveChain(models, m.custom, name)
	case Embedding:
		chain = or(models.Embedding, name)
	case Rerank:
		chain = or(models.Rerank, name)
	case Image:
		chain = or(models.Image, name)
	default:
		chain = []string{name}
	}
	if sel.q.Kind == Tools || len(m.p.Endpoints) == 0 {
		return chain
	}
	return slices.DeleteFunc(chain, func(model string) bool {
		list := supported(sel.s.d, m.p.Type, model)
		return len(list) > 0 && !slices.ContainsFunc(m.p.Endpoints, func(e Endpoint) bool { return slices.Contains(list, e.Protocol) })
	})
}

func (sel *selection) via(m *member, mapped bool, name string) []string {
	var out []string
	if mapped {
		out = append(out, "mapped")
	}
	if m.p.Type == "passthrough" {
		return append(out, "passthrough")
	}
	e, layer := sel.effective(m)
	if sel.q.Kind == Embedding || sel.q.Kind == Rerank {
		e = resolveTime(m.rules, m.p.Models, sel.now)
		layer = ""
		if len(m.rules) > 0 && !e.equal(m.p.Models) {
			layer = "time-window"
		}
	}
	if layer != "" {
		out = append(out, layer)
	}
	last := "passthrough"
	switch {
	case sel.q.Kind == Chat:
		_, last = resolveChain(e, m.custom, name)
	case sel.q.Kind == Decision, sel.q.Kind == Embedding && len(e.Embedding) > 0, sel.q.Kind == Rerank && len(e.Rerank) > 0:
		last = "dedicated-slot"
	}
	return append(out, last)
}

func candidate(order int, m *member, reason string) Candidate {
	return Candidate{Order: order, Platform: m.p.Name, PlatformID: m.p.ID, Level: m.p.Level, Priority: m.p.Priority, Reason: reason}
}

func fullChain(model string, fallbacks []string) []string {
	if len(fallbacks) == 0 {
		return nil
	}
	return append([]string{model}, fallbacks...)
}

// Select filters and orders the group's platforms for one request. in may be nil.
func (s *State) Select(q *Query, in *Inputs) (*Result, *Fail) {
	res, fail := s.selectCandidates(q, in)
	if fail != nil {
		fail.Routing.MaxRetries = q.Group.MaxRetries
		return nil, fail
	}
	res.Routing.MaxRetries = q.Group.MaxRetries
	return res, nil
}

func (s *State) selectCandidates(q *Query, in *Inputs) (*Result, *Fail) {
	if in == nil {
		var fail *Fail
		if in, fail = Load(s.d, q.Group, q.Kind); fail != nil {
			return nil, fail
		}
		in.admit(q.Plugin)
	}
	sel := &selection{s: s, q: q, in: in, now: s.Now()}
	var target string
	var mappedID int64
	mapped := false
	if i := slices.IndexFunc(q.Group.Mappings, func(m Mapping) bool { return m.Source == q.Model }); i >= 0 {
		target, mappedID, mapped = q.Group.Mappings[i].Target, q.Group.Mappings[i].PlatformID, true
	}
	name := q.Model
	if mapped {
		name = target
	}
	if len(in.platforms) == 0 {
		return nil, &Fail{Reason: FailGroupNoPlatforms}
	}
	members := make([]*member, len(in.platforms))
	for i, p := range in.platforms {
		members[i] = s.member(p, in.customDefs)
	}
	if mappedID != 0 {
		if i := slices.IndexFunc(members, func(m *member) bool { return m.p.ID == mappedID }); i >= 0 && !sel.supports(members[i]) {
			slog.Warn("mapped target platform does not support this request kind", "group", q.Group.Key, "platform_id", mappedID)
			return nil, &Fail{Reason: q.Kind.noPlatform()}
		}
	}
	direct := map[int64]bool{}
	for _, m := range members {
		if slices.Contains(m.x.Direct, name) {
			direct[m.p.ID] = true
		}
	}
	if len(direct) > 0 && len(members) > 1 && q.Kind != Embedding && q.Kind != Rerank && q.Kind != Image {
		return sel.direct(members, direct, name, mapped)
	}
	// One member, or one enabled member among several, skips the health filters.
	if only := sole(members); only != nil {
		return sel.single(only, len(members) == 1, name, mapped)
	}
	var gate []string
	for _, d := range in.customDefs {
		if d.hits(strings.ToLower(baseModel(name))) {
			gate = append(gate, d.name)
		}
	}
	if !slices.ContainsFunc(members, func(m *member) bool {
		return slices.ContainsFunc(m.custom, func(e customEntry) bool { return slices.Contains(gate, e.name) })
	}) {
		gate = nil
	}
	f := sel.filter(members, q.Model, name, gate)
	backfill := map[int64]bool{}
	if len(f.active) == 0 && len(f.probe) == 0 && len(f.broken) > 0 {
		slog.Warn("all candidates circuit-broken; bypassing breaker", "group", q.Group.Key, "rejected", len(f.broken))
		for i, m := range f.broken {
			backfill[m.p.ID] = true
			if f.brokenPb[i] {
				f.probe = append(f.probe, m)
			} else {
				f.active = append(f.active, m)
			}
		}
	} else {
		for _, m := range f.broken {
			f.excluded = append(f.excluded, rejected{m, reasonBreaker})
		}
	}
	sticky, demoted := sel.order(members, &f)
	probes := map[int64]bool{}
	for _, m := range f.probe {
		probes[m.p.ID] = true
	}
	ordered := append(slices.Clone(f.active), f.probe...)
	if i := slices.IndexFunc(ordered, func(m *member) bool { return mappedID != 0 && m.p.ID == mappedID }); i > 0 {
		m := ordered[i]
		copy(ordered[1:i+1], ordered[:i])
		ordered[0] = m
	}
	routing := Snapshot{Mode: q.Group.Mode}
	for i, m := range ordered {
		c := candidate(i+1, m, reasonSelected)
		for _, t := range []struct {
			on   bool
			name string
		}{{mappedID != 0 && m.p.ID == mappedID, "mapping-promoted"}, {isCodingPlan(&m.p), "coding-plan"}, {demoted[m.p.ID], "demoted"},
			{sticky != 0 && m.p.ID == sticky, "sticky"}, {probes[m.p.ID], "probe"}, {backfill[m.p.ID], "breaker-backfill"}} {
			if t.on {
				c.Tags = append(c.Tags, t.name)
			}
		}
		routing.Entries = append(routing.Entries, c)
	}
	for i, r := range f.excluded {
		routing.Entries = append(routing.Entries, candidate(len(ordered)+i+1, r.m, r.reason))
	}
	routing.NoteRetryAt(f.retryAt)
	if len(ordered) == 0 {
		fail := sel.why(members, &f)
		fail.Routing = routing
		return nil, fail
	}
	var routes []Route
	for _, m := range ordered {
		if chain := sel.chain(m, name); len(chain) > 0 {
			routes = append(routes, Route{m.p, chain[0], chain[1:]})
		}
	}
	if len(routes) == 0 {
		return nil, &Fail{Reason: FailNoAvailable, Routing: routing}
	}
	for i := range routing.Entries {
		e := &routing.Entries[i]
		j := slices.IndexFunc(routes, func(r Route) bool { return r.Platform.ID == e.PlatformID })
		if e.Reason != reasonSelected || j < 0 {
			continue
		}
		e.Target, e.Chain = ptr(routes[j].Model), fullChain(routes[j].Model, routes[j].Fallbacks)
		k := slices.IndexFunc(members, func(m *member) bool { return m.p.ID == e.PlatformID })
		e.Via = sel.via(members[k], mapped, name)
	}
	return &Result{Routes: routes, Routing: routing, Inputs: in}, nil
}

// why names the reason an empty candidate list is empty, most specific first.
func (sel *selection) why(members []*member, f *filtered) *Fail {
	n, c := len(members), f.counts
	all := func(reason string) bool { return c[reason] > 0 && c[reason] == n }
	switch {
	case all(reasonUnknownProtocol):
		return &Fail{Reason: FailUnknownProtocol}
	case all(reasonPeakDisabled):
		return &Fail{Reason: FailPeakDisabled}
	case c["slot"] > 0 && c["slot"]+c[reasonPeakDisabled]+f.custom == n:
		return &Fail{Reason: FailSlotDisabled}
	case f.rateHit+c[reasonRateCooldown] > 0:
		return &Fail{Reason: FailRateLimit}
	case all(reasonQuotaWindow):
		return &Fail{Reason: FailQuotaWindow}
	case len(f.excluded) == n && all(reasonQuotaCooldown):
		return sel.quotaFail(f.excluded)
	case all(reasonKindUnsupported):
		return &Fail{Reason: sel.q.Kind.noPlatform()}
	case all(reasonClient):
		return &Fail{Reason: FailClient}
	case c[reasonClient] > 0:
		return &Fail{Reason: FailClientMixed}
	}
	return &Fail{Reason: FailNoAvailable}
}

// openEnded mirrors Rust's QUOTA_OPEN_ENDED_UNTIL_MS: a cooldown with no known reset.
const openEnded = int64(4102444800000)

func (sel *selection) quotaFail(ms []rejected) *Fail {
	f := &Fail{Reason: FailQuotaExhausted}
	for _, r := range ms {
		f.CodingPlan = f.CodingPlan || isCodingPlan(&r.m.p)
		h := sel.s.snapshot(r.m.p.ID)
		if u := h.quotaCooldown(); u < openEnded && (f.EarliestReset == 0 || u < f.EarliestReset) {
			f.EarliestReset = u
		}
	}
	return f
}

func sole(ms []*member) *member {
	if len(ms) == 1 {
		return ms[0]
	}
	var found *member
	for _, m := range ms {
		if m.p.Status != "disabled" && m.p.Status != "auto_disabled" {
			if found != nil {
				return nil
			}
			found = m
		}
	}
	return found
}

// direct serves a model a platform declares as its own: the name goes out unchanged.
func (sel *selection) direct(members []*member, ids map[int64]bool, model string, mapped bool) (*Result, *Fail) {
	f := sel.filter(members, model, "", nil)
	keep := func(ms []*member) []*member {
		return slices.DeleteFunc(ms, func(m *member) bool { return !ids[m.p.ID] })
	}
	f.excluded = slices.DeleteFunc(f.excluded, func(r rejected) bool { return !ids[r.m.p.ID] })
	for _, m := range f.broken {
		if ids[m.p.ID] {
			f.excluded = append(f.excluded, rejected{m, reasonBreaker})
		}
	}
	f.active, f.probe = keep(f.active), keep(f.probe)
	var quota []rejected
	clients, windows := 0, 0
	for _, r := range f.excluded {
		switch r.reason {
		case reasonQuotaCooldown:
			quota = append(quota, r)
		case reasonClient:
			clients++
		case reasonQuotaWindow:
			windows++
		}
	}
	sticky, demoted := sel.order(members, &f)
	probes := map[int64]bool{}
	for _, m := range f.probe {
		probes[m.p.ID] = true
	}
	ordered := append(slices.Clone(f.active), f.probe...)
	routing := Snapshot{Mode: sel.q.Group.Mode}
	for i, m := range ordered {
		c := candidate(i+1, m, reasonSelected)
		if isCodingPlan(&m.p) {
			c.Tags = append(c.Tags, "coding-plan")
		}
		if demoted[m.p.ID] {
			c.Tags = append(c.Tags, "demoted")
		}
		if sticky != 0 && m.p.ID == sticky {
			c.Tags = append(c.Tags, "sticky")
		}
		if probes[m.p.ID] {
			c.Tags = append(c.Tags, "probe")
		}
		routing.Entries = append(routing.Entries, c)
	}
	excluded := f.excluded
	for _, m := range members {
		if !ids[m.p.ID] {
			excluded = append(excluded, rejected{m, reasonNotDeclared})
		}
	}
	for i, r := range excluded {
		routing.Entries = append(routing.Entries, candidate(len(ordered)+i+1, r.m, r.reason))
	}
	routing.NoteRetryAt(f.retryAt)
	if len(ordered) == 0 {
		fail := &Fail{Reason: FailDirectUnavailable}
		switch {
		case clients > 0 && clients == len(ids):
			fail = &Fail{Reason: FailClient}
		case len(quota) > 0 && len(quota) == len(ids):
			fail = sel.quotaFail(quota)
		case windows > 0 && windows == len(ids):
			fail = &Fail{Reason: FailQuotaWindow}
		}
		fail.Routing = routing
		return nil, fail
	}
	var routes []Route
	for i, m := range ordered {
		routes = append(routes, Route{Platform: m.p, Model: model})
		routing.Entries[i].Target = ptr(model)
		if mapped {
			routing.Entries[i].Via = []string{"mapped"}
		}
		routing.Entries[i].Via = append(routing.Entries[i].Via, "passthrough")
	}
	return &Result{Routes: routes, Routing: routing}, nil
}

func (sel *selection) single(m *member, literal bool, name string, mapped bool) (*Result, *Fail) {
	q, p, s := sel.q, &m.p, sel.s
	fail := func(failReason, entryReason string) (*Result, *Fail) {
		return nil, &Fail{Reason: failReason, Routing: Snapshot{Mode: q.Group.Mode, Entries: []Candidate{candidate(1, m, entryReason)}}}
	}
	passthrough := p.Type == "passthrough"
	switch {
	case !protocols[p.Type] && p.Plugin == nil:
		return fail(FailUnknownProtocol, reasonUnknownProtocol)
	case !sel.supports(m):
		return fail(q.Kind.noPlatform(), reasonKindUnsupported)
	case p.Status == "disabled":
		return fail(FailManuallyDisabled, reasonDisabledManual)
	case !passthrough && p.Status == "auto_disabled" && p.AutoDisabledUntil > sel.now && strings.Contains(p.LastError, "[censorship_blocked]"):
		return fail(FailCensorshipBlocked, reasonDisabledAuto)
	case sel.peakDisabled(m):
		return fail(FailPeakDisabled, reasonPeakDisabled)
	case sel.autoReviewUnfilled(m):
		return fail(FailSlotDisabled, reasonModelNotOn)
	}
	if r := sel.disabledSlot(m, name); r != "" {
		return fail(FailSlotDisabled, r)
	}
	if !sel.clientAllowed(m) {
		return fail(FailClient, reasonClient)
	}
	if !passthrough {
		if at := sel.rateFreeAt(m); at > 0 {
			_, f := fail(FailRateLimit, reasonRateLimited)
			f.Routing.NoteRetryAt(at)
			return nil, f
		}
	}
	chain := sel.chain(m, name)
	if len(chain) == 0 {
		return fail(FailSlotDisabled, reasonModelNotOn)
	}
	short := &Shortcut{Literal: literal}
	h := s.snapshot(p.ID)
	bypass := func(on bool, name string) {
		if on {
			short.Bypassed = append(short.Bypassed, name)
		}
	}
	bypass(p.Status == "auto_disabled" && p.AutoDisabledUntil > sel.now && !passthrough, "auto-disabled")
	bypass(p.ExpiresAt > 0 && sel.now >= p.ExpiresAt, "expired")
	if !passthrough {
		th := sel.thresholds(m)
		open := h.breakerFails > 0 && sel.now-h.breakerLastFail <= breakerResetMs && sel.now < h.blockedUntil(th)
		bypass(q.Settings.Enabled && open, "breaker")
		bypass(h.quotaCooldown() > sel.now, "quota-cooldown")
		bypass(h.authUntil > sel.now || h.balanceUntil > sel.now, "auth-cooldown")
	}
	c := candidate(1, m, reasonSelected)
	c.Target, c.Chain, c.Via = ptr(chain[0]), fullChain(chain[0], chain[1:]), sel.via(m, mapped, name)
	return &Result{Routes: []Route{{m.p, chain[0], chain[1:]}}, Routing: Snapshot{Mode: q.Group.Mode, Entries: []Candidate{c}, Shortcut: short}}, nil
}

func ptr(s string) *string { return &s }
