package router

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
)

type pair struct {
	platform int64
	model    string
}

// Loop drives the upstream calls of one request: every call re-ranks what is not excluded yet.
type Loop struct {
	// Wait separates rounds (one second).
	Wait time.Duration
	// BeforeWait runs before that pause.
	BeforeWait func()
	// Routing is the request's proxy_log.routing; Attempts its proxy_log.attempts.
	Routing  *Snapshot
	Attempts []Attempt
	// Blocked is proxy_log.blocked_reason set by rate or quota placeholders ("" = none).
	Blocked string

	s     *State
	q     Query
	in    *Inputs
	first []Route

	max, used, round    int
	excludedPlatforms   map[int64]bool
	excludedPairs       map[pair]bool
	dead                map[string]bool
	cur                 *Route
	total               int
	modelAlt            bool
	sawRate, sawQuota   bool
	rateSeen, quotaSeen bool
	retryAt             int64
	slot                Slot
}

// NewLoop starts from the first selection; model is the requested model used by later rounds.
func (s *State) NewLoop(q Query, model string, res *Result) *Loop {
	q.Model = model
	return &Loop{Wait: time.Second, Routing: &res.Routing, s: s, q: q, in: res.Inputs, first: res.Routes,
		max: max(q.Group.MaxRetries, 1), round: 1,
		excludedPlatforms: map[int64]bool{}, excludedPairs: map[pair]bool{}, dead: map[string]bool{}, slot: Slot{lim: s.Rate}}
}

// Close releases the rate-limit occupancy once the response is done.
func (l *Loop) Close() { l.slot.Release() }

// Occupancy is the rate slot of the current platform.
func (l *Loop) Occupancy() *Slot { return &l.slot }

func (l *Loop) rank() ([]Route, *Fail) {
	if l.first != nil {
		r := l.first
		l.first = nil
		return r, nil
	}
	if l.in == nil {
		in, fail := Load(l.s.d, l.q.Group, l.q.Kind)
		if fail != nil {
			return nil, fail
		}
		in.admit(l.q.Plugin)
		l.in = in
	}
	res, fail := l.s.Select(&l.q, l.in)
	snap := (*Snapshot)(nil)
	if fail != nil {
		snap = &fail.Routing
		l.sawQuota = l.sawQuota || fail.Reason == FailQuotaWindow
		l.retryAt = snap.RetryAtS * 1000
		return nil, fail
	}
	snap = &res.Routing
	has := func(reason string) bool {
		return slices.ContainsFunc(snap.Entries, func(c Candidate) bool { return c.Reason == reason })
	}
	l.sawRate, l.sawQuota, l.retryAt = has(reasonRateLimited), has(reasonQuotaWindow), snap.RetryAtS*1000
	return res.Routes, nil
}

func (l *Loop) newRound(ctx context.Context) bool {
	if l.round >= l.max {
		return false
	}
	if l.Wait > 0 {
		if l.BeforeWait != nil {
			l.BeforeWait()
		}
		select {
		case <-time.After(l.Wait):
		case <-ctx.Done():
			return false
		}
	}
	clear(l.excludedPlatforms)
	clear(l.excludedPairs)
	clear(l.dead)
	l.round++
	l.Routing.RoundStarts = append(l.Routing.RoundStarts, len(l.Attempts))
	return true
}

func (l *Loop) giveUp() {
	switch {
	case l.rateSeen:
		l.Blocked = FailRateLimit
	case l.quotaSeen:
		l.Blocked = FailQuotaWindow
	default:
		return
	}
	l.Routing.NoteRetryAt(l.retryAt)
}

// Next returns the platform and model of the next call, or nil when nothing is left.
// Fallbacks of the returned route are cleared: one call sends one model.
func (l *Loop) Next(ctx context.Context) *Route {
	l.rateSeen, l.quotaSeen = false, false
	for l.used < l.max {
		ranked, fail := l.rank()
		if fail != nil {
			l.rateSeen = l.rateSeen || fail.Reason == FailRateLimit
			l.quotaSeen = l.quotaSeen || fail.Reason == FailQuotaWindow
			if fail.ConfigEmpty() || !l.newRound(ctx) {
				l.giveUp()
				return nil
			}
			continue
		}
		var live []Route
		for _, r := range ranked {
			id := r.Platform.ID
			if l.excludedPlatforms[id] {
				continue
			}
			chain := slices.DeleteFunc(append([]string{r.Model}, r.Fallbacks...), func(m string) bool { return l.excludedPairs[pair{id, m}] })
			if len(chain) == 0 {
				continue
			}
			r.Model, r.Fallbacks = chain[0], chain[1:]
			if l.dead[r.Platform.BaseURL] {
				slog.Warn("same-base_url sibling already failed to connect, skipping", "platform", r.Platform.Name)
				l.Routing.remark(reasonDeadUpstream, func(p int64) bool { return p == id })
				continue
			}
			live = append(live, r)
		}
		if len(live) > 0 {
			r := live[0]
			l.total, l.modelAlt, r.Fallbacks = len(live), len(r.Fallbacks) > 0, nil
			l.cur = &r
			return &r
		}
		l.rateSeen = l.rateSeen || l.sawRate
		l.quotaSeen = l.quotaSeen || l.sawQuota
		if !l.newRound(ctx) {
			l.giveUp()
			return nil
		}
	}
	return nil
}

func (l *Loop) placeholder(kind, chainStop, msg, scope string) {
	r := l.cur
	a := Attempt{Kind: kind, PlatformID: r.Platform.ID, PlatformName: r.Platform.Name, Error: msg, Ts: l.s.Now(), Model: r.Model, Exclusion: scope}
	if l.modelAlt {
		a.ChainStop = chainStop
	}
	l.Attempts = append(l.Attempts, a)
}

// Acquire takes the rate-limit and quota-window occupancy of the picked route. false means
// the route was refused and already excluded.
func (l *Loop) Acquire() bool {
	if l.q.Kind == Decision || l.q.Kind == Tools {
		return true
	}
	p, model, now := &l.cur.Platform, l.cur.Model, l.s.Now()
	if l.Blocked == FailRateLimit {
		l.Blocked = ""
	}
	m := l.s.member(*p, nil)
	var est int64
	if m.rate.hasTPM() {
		est = l.s.Tokens(l.q.Body, l.q.Model)
	}
	if !l.slot.held || l.slot.platform != p.ID {
		l.slot.Release()
		var whole *item
		if lim := m.rate.platformLimits(now); !m.rate.empty() && lim != (limits{}) {
			if whole = l.s.Rate.take(p.ID, "", lim, now, est); whole == nil {
				l.placeholder("rate_limit_platform", "rate_limit", "platform rate limit reached", ExcludePlatform)
				l.Blocked = FailRateLimit
				l.Failed(false)
				return false
			}
		}
		l.slot = Slot{lim: l.s.Rate, platform: p.ID, held: true, cfg: m.rate, whole: whole}
	}
	if !l.slot.cfg.empty() {
		l.s.Rate.release(l.slot.perModel)
		l.slot.perModel = nil
		if lim := m.rate.modelLimits(model, now); lim != (limits{}) {
			if l.slot.perModel = l.s.Rate.take(p.ID, model, lim, now, est); l.slot.perModel == nil {
				// A model refusal excludes the pair and carries no chain stop.
				l.placeholder("rate_limit_model", "", "model rate limit reached", ExcludePair)
				l.Blocked = FailRateLimit
				l.Failed(false)
				return false
			}
		}
	}
	if p.Type == "passthrough" {
		return true
	}
	if l.Blocked == FailQuotaWindow {
		l.Blocked = ""
	}
	if at := reserve(l.s.d, p.ID, p.Extra, now); at > 0 {
		l.placeholder("quota_window_platform", "quota_window", "quota window exhausted", ExcludePlatform)
		l.Blocked = FailQuotaWindow
		l.Routing.NoteRetryAt(at)
		l.Failed(false)
		return false
	}
	return true
}

// Begin counts the upstream call about to be made; last reports that the budget ends with it.
func (l *Loop) Begin() (last bool) {
	l.used++
	if last = l.used >= l.max; !last {
		return false
	}
	tried := map[int64]bool{l.cur.Platform.ID: true}
	for _, a := range l.Attempts {
		tried[a.PlatformID] = true
	}
	l.Routing.MaxRetries = l.max
	l.Routing.remark(reasonRetryLimit, func(p int64) bool { return !tried[p] })
	return true
}

// HasNextModel reports whether the current platform has another model to try.
func (l *Loop) HasNextModel(last bool) bool { return l.modelAlt && !last }

// Candidates is the number of platforms the current pick was made from.
func (l *Loop) Candidates() int { return l.total }

func (l *Loop) thresholds() thresholds {
	return l.s.thresholds(l.q.Settings, &l.cur.Platform, l.q.Group.Mode)
}

// Failed excludes what just failed: the pair or the platform the last attempt names.
func (l *Loop) Failed(connectFailed bool) {
	if l.cur == nil {
		return
	}
	if connectFailed {
		l.dead[l.cur.Platform.BaseURL] = true
	}
	scope := ExcludePlatform
	if n := len(l.Attempts); n > 0 {
		if l.Attempts[n-1].Exclusion == "" {
			l.Attempts[n-1].Exclusion = ExcludePlatform
		}
		scope = l.Attempts[n-1].Exclusion
	}
	if scope == ExcludePair {
		l.excludedPairs[pair{l.cur.Platform.ID, l.cur.Model}] = true
	} else {
		l.excludedPlatforms[l.cur.Platform.ID] = true
	}
	l.cur = nil
}

// Outcome of an HTTP non-success answer.
type Outcome struct {
	Retry bool
	// Status is the code to answer the client with when Retry is false.
	Status int
}

// NonSuccess records a non-2xx answer as the attempt's verdict and applies its effects.
func (l *Loop) NonSuccess(a Attempt, f Failure, last bool) Outcome {
	p := l.cur.Platform
	if f.Wire == "" {
		f.Wire = p.Type
	}
	f.CodeMeaning = CodeMeaning(l.s.d, f.Wire, f.Body)
	th := l.thresholds()
	v := judge(f, judgeCtx{healthAware: th.healthAware, hasNextModel: l.HasNextModel(last), last: last, ruleNonRetryable: f.RuleFinal, image: l.q.Kind == Image, now: l.s.Now()})
	if l.HasNextModel(last) && v.next != switchModel {
		if v.class == classService {
			a.ChainStop = "service"
		} else {
			a.ChainStop = "rule"
		}
	}
	a.ErrorClass, a.CodeMeaning, a.Error = v.class, f.CodeMeaning, Truncate(f.Body)
	a.Effects = l.s.apply(v, f, &p, th, l.total)
	if v.next != respond {
		a.Exclusion = v.scope
		l.Attempts = append(l.Attempts, a)
		return Outcome{Retry: true}
	}
	l.Attempts = append(l.Attempts, a)
	status := f.Status
	if status == 529 && (p.Type == "glm" || p.Type == "glm_coding" || p.Type == "glm_en" || p.Type == "glm_coding_en") {
		status = 429
	}
	return Outcome{Status: status}
}

// TransportFailed records a request that got no answer.
func (l *Loop) TransportFailed(a Attempt, connect, last bool) {
	f := Failure{Transport: true, IsConnect: connect}
	th := l.thresholds()
	v := judge(f, judgeCtx{healthAware: th.healthAware, last: last, now: l.s.Now()})
	if l.HasNextModel(last) {
		a.ChainStop = "service"
	}
	a.ErrorClass = v.class
	p := l.cur.Platform
	a.Effects = l.s.apply(v, f, &p, th, l.total)
	l.Attempts = append(l.Attempts, a)
	l.s.SetLastError(p.ID, a.Error)
}

// Empty records a 2xx whose body or stream carried nothing.
func (l *Loop) Empty(a Attempt, reason string) {
	id := l.cur.Platform.ID
	l.s.penalty(id, true, l.s.Now())
	if l.HasNextModel(l.used >= l.max) {
		a.ChainStop = "service"
	}
	a.Kind, a.ErrorClass, a.Effects, a.Error = "empty_200", classService, []string{"penalty_server"}, reason
	l.Attempts = append(l.Attempts, a)
	l.s.SetLastError(id, "HTTP 200: "+reason)
}

// Succeeded records a 2xx answer and clears the platform's failures.
func (l *Loop) Succeeded(a Attempt) {
	p := l.cur.Platform
	l.s.success(p.ID)
	l.s.SetLastError(p.ID, "")
	l.Attempts = append(l.Attempts, a)
	if p.Status == "auto_disabled" {
		if _, err := l.s.d.Platform.Writer.Platform.Update().Where(pt.ID(p.ID), pt.Status("auto_disabled")).SetStatus("enabled").
			SetEnabled(true).SetAutoDisableStrikes(0).SetAutoDisabledUntil(0).SetUpdatedAt(l.s.Now()).Save(db.Bg); err != nil {
			slog.Error("recover auto-disabled platform", "platform_id", p.ID, "error", err)
		} else {
			appctx.Emit("proxy-log-updated", p.ID)
		}
		InvalidatePlatforms(l.s.d)
	}
}
