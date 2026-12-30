package router

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	phs "github.com/lazygophers/aidog/internal/db/ent/platformdb/platformhealthstate"
	"github.com/lazygophers/aidog/internal/tokenizer"
)

const (
	authCooldownMs     = 5 * 60 * 1000
	breakerOpenFixedMs = 60 * 1000
	breakerBaseMs      = 1000
	breakerMaxMs       = 10 * 60 * 1000
	breakerResetMs     = 60 * 60 * 1000
	rateCooldownBaseMs = 1000
	rateCooldownMaxMs  = 600 * 1000
	connectWindowMs    = 60 * 1000
	penaltyClientMs    = 30 * 1000
	penaltyServerMs    = 60 * 1000
	penaltyMaxMs       = 10 * 60 * 1000
	stickyTTLMs        = 30 * 60 * 1000
	stickyCap          = 4096
)

type health struct {
	breakerFails, breakerLastFail, breakerHint        int64
	probes                                            int
	quotaUntil, verdictUntil, authUntil, balanceUntil int64
	rateUntil, rateFails, lastConnectFail             int64
	penaltyUntil, penaltyRuns                         int64
}

type binding struct{ platform, seen int64 }

type cacheSignal struct {
	streak int
	seen   int64
}

// State is the process-wide scheduling memory: health, rate windows, sticky bindings.
type State struct {
	// Now is the clock in unix milliseconds.
	Now func() int64
	// Price is the input price per token used to order pay-as-you-go platforms.
	// The default is the fallback price; the proxy plugs in billing.InputPrice.
	Price func(platformType, model string, nowMs int64, isPeak bool, multiplier float64) float64
	// Tokens estimates request tokens for TPM limits.
	Tokens func(body []byte, model string) int64
	Rate   *Limiter

	d      *db.DB
	mu     sync.Mutex
	health map[int64]*health
	sticky map[string]*binding
	cache  map[string]*cacheSignal
	rotate map[int64]uint64
}

var live atomic.Pointer[State]

// LiveHealth are the running scheduler's deadlines: quota, rate, balance, auth, breaker.
func LiveHealth() (out map[int64][5]int64) {
	if s := live.Load(); s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		out = map[int64][5]int64{}
		for id, h := range s.health {
			out[id] = [5]int64{h.quotaCooldown(), h.rateUntil, h.balanceUntil, h.authUntil, h.breakerHint}
		}
	}
	return out
}

// NewState restores persisted cooldowns from platform.db.
func NewState(d *db.DB) *State {
	s := &State{d: d, Now: func() int64 { return time.Now().UnixMilli() }, Rate: &Limiter{},
		health: map[int64]*health{}, sticky: map[string]*binding{}, cache: map[string]*cacheSignal{}, rotate: map[int64]uint64{}}
	s.Price = func(string, string, int64, bool, float64) float64 {
		var v struct {
			Input float64 `json:"fallback_input_price"`
		}
		v.Input = 3
		Setting(d, "pricing", "sync", &v)
		return v.Input / 1e6
	}
	s.Tokens = tokenizer.Estimate
	s.restore()
	live.Store(s)
	return s
}

func (s *State) restore() {
	rows, err := s.d.Platform.Reader.PlatformHealthState.Query().All(db.Bg)
	if err != nil {
		slog.Warn("restore platform_health_state", "error", err)
		return
	}
	now := s.Now()
	future := func(v int64) int64 {
		if v > now {
			return v
		}
		return 0
	}
	for _, r := range rows {
		id, until, quota, verdict := r.ID, r.BreakerUntilMs, r.QuotaCooldownUntilMs, r.QuotaVerdictUntilMs
		auth, balance, connect := r.AuthCooldownUntilMs, r.BalanceCooldownUntilMs, r.LastConnectFailMs
		fails, last := r.BreakerFails, r.BreakerLastFailMs
		h := health{quotaUntil: future(quota), verdictUntil: future(verdict), authUntil: future(auth), balanceUntil: future(balance)}
		if fails > 0 && last > 0 && now-last <= breakerResetMs {
			h.breakerFails, h.breakerLastFail, h.breakerHint = fails, last, future(until)
		}
		if connect > 0 && now-connect < connectWindowMs {
			h.lastConnectFail = connect
		}
		if h != (health{}) {
			s.health[id] = &h
		}
	}
}

func (s *State) entry(id int64) *health {
	h := s.health[id]
	if h == nil {
		h = &health{}
		s.health[id] = h
	}
	return h
}

// persist writes the platform's row; call with mu held.
func (s *State) persist(id int64) {
	h := s.entry(id)
	state := "closed"
	if h.breakerHint > 0 {
		state = "open"
	}
	if err := s.d.Platform.Writer.PlatformHealthState.Create().SetID(id).SetBreakerState(state).SetBreakerUntilMs(h.breakerHint).
		SetQuotaCooldownUntilMs(h.quotaUntil).SetQuotaVerdictUntilMs(h.verdictUntil).SetAuthCooldownUntilMs(h.authUntil).
		SetBalanceCooldownUntilMs(h.balanceUntil).SetLastConnectFailMs(h.lastConnectFail).SetUpdatedAt(s.Now()).
		SetBreakerFails(h.breakerFails).SetBreakerLastFailMs(h.breakerLastFail).
		OnConflictColumns(phs.FieldID).Update(func(u *platformdb.PlatformHealthStateUpsert) {
		u.UpdateBreakerState().UpdateBreakerUntilMs().UpdateQuotaCooldownUntilMs().UpdateQuotaVerdictUntilMs().UpdateAuthCooldownUntilMs().
			UpdateBalanceCooldownUntilMs().UpdateLastConnectFailMs().UpdateUpdatedAt().UpdateBreakerFails().UpdateBreakerLastFailMs()
	}).Exec(db.Bg); err != nil {
		slog.Warn("persist platform_health_state", "error", err)
	}
}

// thresholds of the breaker for one platform in one routing mode.
type thresholds struct {
	failures    int64
	halfOpen    int
	healthAware bool
}

func (h *health) resetStale(now int64) {
	if h.breakerFails > 0 && now-h.breakerLastFail > breakerResetMs {
		h.breakerFails, h.probes, h.breakerHint = 0, 0, 0
	}
}

// blockedUntil is 0 while the breaker is closed.
func (h *health) blockedUntil(t thresholds) int64 {
	switch {
	case h.breakerFails == 0:
		return 0
	case t.healthAware:
		return h.breakerLastFail + min(int64(breakerBaseMs)<<min(h.breakerFails-1, 20), breakerMaxMs)
	case h.breakerFails >= t.failures:
		return h.breakerLastFail + breakerOpenFixedMs
	}
	return 0
}

// admit reports whether the breaker lets a request through, taking a half-open probe slot.
func (s *State) admit(id int64, t thresholds, now int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.entry(id)
	h.resetStale(now)
	until := h.blockedUntil(t)
	switch {
	case until == 0:
		return true
	case now < until:
		return false
	case t.healthAware:
		return true
	case h.probes < t.halfOpen:
		h.probes++
		return true
	}
	return false
}

func (s *State) snapshot(id int64) health {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.health[id]; h != nil {
		return *h
	}
	return health{}
}

// SetQuotaVerdict overwrites the verdict cooldown (0 lifts it); false without a scheduler.
func SetQuotaVerdict(platform, until int64) bool {
	s := live.Load()
	if s != nil {
		s.update(platform, true, func(h *health) { h.verdictUntil = until })
	}
	return s != nil
}

func (h health) quotaCooldown() int64 { return max(h.quotaUntil, h.verdictUntil) }

func (s *State) update(id int64, persist bool, f func(h *health)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s.entry(id))
	if persist {
		s.persist(id)
	}
}

func (s *State) success(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.entry(id)
	dirty := h.breakerFails > 0 || h.quotaUntil > 0 || h.verdictUntil > 0 || h.authUntil > 0 ||
		h.balanceUntil > 0 || h.rateUntil > 0 || h.lastConnectFail > 0
	if h.breakerFails > 0 {
		BreakerEvent(s.d, id, "breaker_off")
	}
	*h = health{quotaUntil: h.quotaUntil, verdictUntil: h.verdictUntil, authUntil: h.authUntil, balanceUntil: h.balanceUntil}
	if dirty {
		s.persist(id)
	}
}

// BreakerEvent reports breaker_on / breaker_off; it is called under the state lock and must not block.
var BreakerEvent = func(d *db.DB, platform int64, event string) {}

func (s *State) breakerFailure(h *health, t thresholds, now int64) {
	h.resetStale(now)
	h.breakerFails++
	h.breakerLastFail, h.probes = now, 0
	h.breakerHint = h.blockedUntil(t)
}

// countFailure is breakerFailure plus the event when it opens a closed breaker.
func (s *State) countFailure(id int64, h *health, t thresholds, now int64) {
	h.resetStale(now)
	closed := h.blockedUntil(t) == 0
	if s.breakerFailure(h, t, now); closed && h.breakerHint != 0 {
		BreakerEvent(s.d, id, "breaker_on")
	}
}

func (s *State) recordFailure(id int64, t thresholds, now int64) {
	s.update(id, true, func(h *health) { s.countFailure(id, h, t, now) })
}

// connectFailure counts a connect error unless half of the candidates failed to connect
// recently, which points at the local network. It reports whether it was counted.
func (s *State) connectFailure(id int64, total int, t thresholds, now int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := func(h *health) bool { return h.lastConnectFail > 0 && now-h.lastConnectFail < connectWindowMs }
	n := 0
	for _, h := range s.health {
		if recent(h) {
			n++
		}
	}
	h := s.entry(id)
	if !recent(h) {
		n++
	}
	h.lastConnectFail = now
	if n*2 >= max(total, 1) {
		return false
	}
	s.countFailure(id, h, t, now)
	s.persist(id)
	return true
}

func (s *State) penalty(id int64, server bool, now int64) {
	base := int64(penaltyClientMs)
	if server {
		base = penaltyServerMs
	}
	s.update(id, false, func(h *health) {
		h.penaltyRuns++
		h.penaltyUntil = max(h.penaltyUntil, now+min(base<<min(h.penaltyRuns-1, 20), penaltyMaxMs))
	})
}

func (s *State) rateCooldown(id, now int64, explicit *int64) {
	s.update(id, false, func(h *health) {
		h.rateFails++
		win := min(int64(rateCooldownBaseMs)<<min(h.rateFails-1, 20), int64(rateCooldownMaxMs))
		if explicit != nil {
			win = *explicit
		}
		h.rateUntil = max(h.rateUntil, now+win)
	})
}

// bound returns the sticky platform of key, refreshing its lifetime.
func (s *State) bound(key string, now int64) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.sticky[key]
	if b == nil {
		return 0, false
	}
	if now-b.seen > stickyTTLMs {
		delete(s.sticky, key)
		return 0, false
	}
	b.seen = now
	return b.platform, true
}

func (s *State) bind(key string, id, now int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sticky) >= stickyCap && s.sticky[key] == nil {
		oldest, at := "", int64(0)
		for k, b := range s.sticky {
			if oldest == "" || b.seen < at {
				oldest, at = k, b.seen
			}
		}
		delete(s.sticky, oldest)
	}
	s.sticky[key] = &binding{id, now}
}

// CacheSignal records whether a response of the session used the prompt cache.
func (s *State) CacheSignal(key string, hasCache bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	e := s.cache[key]
	if e == nil || now-e.seen > stickyTTLMs {
		if len(s.cache) >= stickyCap && e == nil {
			oldest, at := "", int64(0)
			for k, v := range s.cache {
				if oldest == "" || v.seen < at {
					oldest, at = k, v.seen
				}
			}
			delete(s.cache, oldest)
		}
		e = &cacheSignal{}
		s.cache[key] = e
	}
	e.seen = now
	if hasCache {
		e.streak = 0
	} else {
		e.streak = min(e.streak+1, 2)
	}
}

func (s *State) worthKeeping(key string, now int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.cache[key]
	if e != nil && now-e.seen > stickyTTLMs {
		delete(s.cache, key)
		return true
	}
	return e == nil || e.streak < 2
}

func (s *State) nextRotate(group int64) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.rotate[group]
	s.rotate[group] = n + 1
	return n
}
