package router

import (
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"unicode/utf8"
)

const rateWindowMs = 60_000

type limits struct{ concurrency, rpm, rps, tpm int64 }

func readLimits(o map[string]any) limits {
	pos := func(k string) int64 {
		f, _ := o[k].(float64)
		return max(int64(f), 0)
	}
	return limits{pos("concurrency"), pos("rpm"), pos("rps"), pos("tpm")}
}

type rateRule struct {
	models []string
	window *Window
	limits limits
}

type rateCfg struct {
	base  limits
	rules []rateRule
}

func parseRate(extra map[string]any, registryCalendar string) rateCfg {
	rl, _ := extra["rate_limits"].(map[string]any)
	if rl == nil {
		return rateCfg{}
	}
	cal, _ := extra["holiday_calendar"].(string)
	if cal == "" {
		cal = registryCalendar
	}
	c := rateCfg{base: readLimits(rl)}
	rules, _ := rl["rules"].([]any)
	for _, raw := range rules {
		o, _ := raw.(map[string]any)
		if o == nil || o["enabled"] == false {
			continue
		}
		r := rateRule{limits: readLimits(o)}
		ms, _ := o["models"].([]any)
		r.models = modelList(strs(ms)...)
		days, _ := o["days_of_week"].([]any)
		if o["start_hour"] != nil || o["end_hour"] != nil || o["day_type"] != nil || len(days) > 0 {
			w := Window{EndHour: 24, Multiplier: 1}
			tw := map[string]any{}
			for k, v := range o {
				if k != "models" {
					tw[k] = v
				}
			}
			b, _ := json.Marshal(tw)
			if json.Unmarshal(b, &w) != nil {
				continue
			}
			if _, ok := o["holiday_calendar"]; !ok {
				w.Calendar = cal
			}
			r.window = &w
		}
		if len(r.models) > 0 || r.window != nil {
			c.rules = append(c.rules, r)
		}
	}
	return c
}

func (c rateCfg) empty() bool { return c.base == limits{} && len(c.rules) == 0 }

func (c rateCfg) hasTPM() bool {
	return c.base.tpm > 0 || slices.ContainsFunc(c.rules, func(r rateRule) bool { return r.limits.tpm > 0 })
}

func (r rateRule) timeHit(now int64) bool {
	return r.window == nil || inWindow([]Window{*r.window}, now, "")
}

func (c rateCfg) platformLimits(now int64) limits {
	for _, r := range c.rules {
		if len(r.models) == 0 && r.timeHit(now) {
			return r.limits
		}
	}
	return c.base
}

func (c rateCfg) modelLimits(model string, now int64) limits {
	var fallback *limits
	for _, r := range c.rules {
		if !slices.ContainsFunc(r.models, func(p string) bool { return modelMatch(p, model) }) {
			continue
		}
		if r.window != nil {
			if r.timeHit(now) {
				return r.limits
			}
		} else if fallback == nil {
			fallback = &r.limits
		}
	}
	if fallback != nil {
		return *fallback
	}
	return limits{}
}

type tokenCell struct{ ts, n int64 }

type bucket struct {
	inFlight int64
	hits     []int64
	tokens   []*tokenCell
}

// Limiter counts concurrency, requests and tokens per (platform, model) over one minute.
type Limiter struct {
	mu      sync.Mutex
	buckets map[bucketKey]*bucket
}

type bucketKey struct {
	platform int64
	model    string
}

func (b *bucket) prune(now int64) {
	cut := now - rateWindowMs
	for len(b.hits) > 0 && b.hits[0] <= cut {
		b.hits = b.hits[1:]
	}
	for len(b.tokens) > 0 && b.tokens[0].ts <= cut {
		b.tokens = b.tokens[1:]
	}
}

func (b *bucket) used() (n int64) {
	for _, c := range b.tokens {
		n += c.n
	}
	return n
}

// after returns the first index of hits newer than t.
func (b *bucket) after(t int64) int {
	return sort.Search(len(b.hits), func(i int) bool { return b.hits[i] > t })
}

func (b *bucket) room(l limits, now, est int64) bool {
	b.prune(now)
	if l.concurrency > 0 && b.inFlight >= l.concurrency || l.rpm > 0 && int64(len(b.hits)) >= l.rpm {
		return false
	}
	if l.rps > 0 && int64(len(b.hits)-b.after(now-1000)) >= l.rps {
		return false
	}
	if l.tpm > 0 {
		if used := b.used(); used > 0 && used+max(est, 1) > l.tpm {
			return false
		}
	}
	return true
}

func (b *bucket) freeAt(l limits, now, est int64) int64 {
	at := now
	if l.rpm > 0 {
		if over := int64(len(b.hits)) - l.rpm; over >= 0 {
			t := now
			if over < int64(len(b.hits)) {
				t = b.hits[over]
			}
			at = max(at, t+rateWindowMs)
		}
	}
	if l.rps > 0 {
		if i := int64(len(b.hits)) - l.rps; i >= int64(b.after(now-1000)) && i < int64(len(b.hits)) {
			at = max(at, b.hits[i]+1000)
		}
	}
	if l.tpm > 0 {
		if left := b.used(); left > 0 && left+max(est, 1) > l.tpm {
			for _, c := range b.tokens {
				left -= c.n
				if left <= 0 || left+max(est, 1) <= l.tpm {
					at = max(at, c.ts+rateWindowMs)
					break
				}
			}
		}
	}
	return at
}

// fullUntil returns when the bucket frees up, or 0 while it has room.
func (lim *Limiter) fullUntil(p int64, model string, l limits, now, est int64) int64 {
	if l == (limits{}) {
		return 0
	}
	lim.mu.Lock()
	defer lim.mu.Unlock()
	b := lim.buckets[bucketKey{p, model}]
	if b == nil || b.room(l, now, est) {
		return 0
	}
	return b.freeAt(l, now, est)
}

type item struct {
	b    *bucket
	cell *tokenCell
}

func (lim *Limiter) take(p int64, model string, l limits, now, est int64) *item {
	lim.mu.Lock()
	defer lim.mu.Unlock()
	if lim.buckets == nil {
		lim.buckets = map[bucketKey]*bucket{}
	}
	k := bucketKey{p, model}
	b := lim.buckets[k]
	if b == nil {
		b = &bucket{}
		lim.buckets[k] = b
	}
	if !b.room(l, now, est) {
		return nil
	}
	b.inFlight++
	b.hits = slices.Insert(b.hits, b.after(now), now)
	cell := &tokenCell{now, est}
	b.tokens = append(b.tokens, cell)
	return &item{b, cell}
}

func (lim *Limiter) release(it *item) {
	if it != nil {
		lim.mu.Lock()
		it.b.inFlight--
		lim.mu.Unlock()
	}
}

// Slot is the occupancy of one request: a platform bucket and a model bucket.
type Slot struct {
	lim             *Limiter
	platform        int64
	held            bool
	cfg             rateCfg
	whole, perModel *item
}

// Settle replaces the estimate with the tokens actually used.
func (s *Slot) Settle(tokens int64) {
	if s == nil || tokens <= 0 {
		return
	}
	s.lim.mu.Lock()
	defer s.lim.mu.Unlock()
	for _, it := range []*item{s.whole, s.perModel} {
		if it != nil {
			it.cell.n = tokens
		}
	}
}

// Release gives the concurrency slots back.
func (s *Slot) Release() {
	if s == nil || !s.held {
		return
	}
	s.lim.release(s.whole)
	s.lim.release(s.perModel)
	s.whole, s.perModel, s.held = nil, nil, false
}

// shortcut: characters / 4 stands in for the tokenizer (ticket 20).
func estimateTokens(body map[string]any, _ string) int64 {
	n := 0
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			n += utf8.RuneCountInString(x)
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	for _, k := range []string{"system", "messages", "tools"} {
		walk(body[k])
	}
	return int64(max(n/4, 1))
}
