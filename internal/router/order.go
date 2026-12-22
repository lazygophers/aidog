package router

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
)

func isCodingPlan(p *Platform) bool {
	return slices.ContainsFunc(p.Endpoints, func(e Endpoint) bool { return e.CodingPlan })
}

func expiryKey(at int64) int64 {
	if at > 0 {
		return at
	}
	return math.MaxInt64
}

func clampLevel(v int) int   { return min(max(v, 1), 10) }
func weight(p *Platform) int { return max(p.Weight, 0) * clampLevel(p.Level) }
func byExpiryID(a, b *Platform) int {
	return cmp.Or(cmp.Compare(expiryKey(a.ExpiresAt), expiryKey(b.ExpiresAt)), cmp.Compare(a.ID, b.ID))
}
func byWeight(a, b *Platform) int { return cmp.Or(cmp.Compare(weight(b), weight(a)), byExpiryID(a, b)) }

func codingFirst(ps []*Platform) {
	slices.SortStableFunc(ps, func(a, b *Platform) int {
		rank := func(p *Platform) int {
			if isCodingPlan(p) {
				return 0
			}
			return 1
		}
		return cmp.Compare(rank(a), rank(b))
	})
}

// weightedFront moves a weight-proportional pick of ps[:n] to the front.
func weightedFront(ps []*Platform, n int, seed int64) {
	total := 0
	for _, p := range ps[:n] {
		total += weight(p)
	}
	if total <= 0 {
		return
	}
	if seed < 0 {
		seed = -seed
	}
	r := int(int32(uint64(seed))) % total
	for i, p := range ps[:n] {
		if r -= weight(p); r < 0 {
			copy(ps[1:i+1], ps[:i])
			ps[0] = p
			return
		}
	}
}

func orderLoadBalance(ps []*Platform, seed int64) {
	if len(ps) <= 1 {
		return
	}
	slices.SortStableFunc(ps, byWeight)
	weightedFront(ps, len(ps), seed)
}

// healthKey: coding plans order by remaining share (more first), others by price (cheaper first).
type healthKey struct {
	coding bool
	v      float64
}

type planTier struct {
	Name        string  `json:"name"`
	Utilization float64 `json:"est_utilization"`
	Start       int64   `json:"window_start"`
	End         int64   `json:"window_end"`
}

// shortcut: qianfan calendar tiers are read as stored, without the refresh Rust applies (ticket 29).
func planTiers(plan string) []planTier {
	var v struct {
		Tiers []planTier `json:"tiers"`
	}
	_ = json.Unmarshal([]byte(plan), &v)
	return v.Tiers
}

func remaining(t planTier) float64 { return min(max(100-t.Utilization, 0), 100) / 100 }

func codingRemaining(p *Platform) float64 {
	out := 1.0
	for i, t := range planTiers(p.EstPlan) {
		if i == 0 || remaining(t) < out {
			out = remaining(t)
		}
	}
	return out
}

func orderHealthAware(ps []*Platform, seed int64, keys map[int64]healthKey) {
	if len(ps) <= 1 {
		return
	}
	key := func(p *Platform) (int, int, float64) {
		k, ok := keys[p.ID]
		if !ok {
			if isCodingPlan(p) {
				k = healthKey{true, 1}
			} else {
				k = healthKey{false, math.Inf(1)}
			}
		}
		if k.coding {
			return clampLevel(p.Level), 0, -k.v
		}
		return clampLevel(p.Level), 1, k.v
	}
	compare := func(a, b *Platform) int {
		la, ba, ka := key(a)
		lb, bb, kb := key(b)
		return cmp.Or(cmp.Compare(lb, la), cmp.Compare(ba, bb), cmp.Compare(ka, kb))
	}
	slices.SortStableFunc(ps, func(a, b *Platform) int { return cmp.Or(compare(a, b), byWeight(a, b)) })
	tied := 1
	for tied < len(ps) && compare(ps[0], ps[tied]) == 0 && weight(ps[0]) == weight(ps[tied]) &&
		expiryKey(ps[0].ExpiresAt) == expiryKey(ps[tied].ExpiresAt) {
		tied++
	}
	if tied > 1 {
		weightedFront(ps, tied, seed)
	}
}

type paceKey struct {
	reset     *int64
	remaining *float64
}

func paceKeys(ps []Platform, now int64) map[int64]paceKey {
	cycle := map[string]int64{"five_hour": 5 * 3_600_000, "weekly_limit": 7 * 86_400_000,
		"seven_day": 7 * 86_400_000, "mcp_monthly": 30 * 86_400_000}
	out := map[int64]paceKey{}
	for i := range ps {
		var k paceKey
		for _, t := range planTiers(ps[i].EstPlan) {
			if r := remaining(t); k.remaining == nil || r < *k.remaining {
				k.remaining = &r
			}
			end := t.End
			if end <= 0 {
				end = 0
				if c := cycle[t.Name]; t.Start > 0 && c > 0 {
					end = t.Start + c
				}
			}
			if end != 0 {
				if r := max(end, now); k.reset == nil || r < *k.reset {
					k.reset = &r
				}
			}
		}
		out[ps[i].ID] = k
	}
	return out
}

// noneLast compares optional values with missing ones after present ones.
func noneLast[T cmp.Ordered](a, b *T, descending bool) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case descending:
		return cmp.Compare(*b, *a)
	}
	return cmp.Compare(*a, *b)
}

func orderFailover(ps []*Platform, keys map[int64]paceKey) {
	slices.SortStableFunc(ps, func(a, b *Platform) int {
		return cmp.Or(cmp.Compare(b.Level, a.Level), cmp.Compare(expiryKey(a.ExpiresAt), expiryKey(b.ExpiresAt)),
			noneLast(keys[a.ID].remaining, keys[b.ID].remaining, true), cmp.Compare(a.ID, b.ID))
	})
}

func orderRotate(ps []*Platform, offset uint64, keys map[int64]paceKey) {
	if len(ps) <= 1 {
		return
	}
	orderFailover(ps, keys)
	for start := 0; start < len(ps); {
		end := start + 1
		for end < len(ps) && ps[end].Level == ps[start].Level {
			end++
		}
		tier := ps[start:end]
		k := int(offset % uint64(len(tier)))
		copy(tier, append(slices.Clone(tier[k:]), tier[:k]...))
		start = end
	}
}

func orderUsage(ps []*Platform, counts map[int64]int64) {
	slices.SortStableFunc(ps, func(a, b *Platform) int {
		return cmp.Or(cmp.Compare(counts[a.ID], counts[b.ID]), byWeight(a, b))
	})
}

// orderPlan orders by remaining share then reset time (pace), or the reverse (smart).
func orderPlan(ps []*Platform, keys map[int64]paceKey, resetFirst bool) {
	slices.SortStableFunc(ps, func(a, b *Platform) int {
		x, y := keys[a.ID], keys[b.ID]
		byRemaining, byReset := noneLast(x.remaining, y.remaining, true), noneLast(x.reset, y.reset, false)
		if resetFirst {
			byRemaining, byReset = byReset, byRemaining
		}
		return cmp.Or(byRemaining, byReset, byWeight(a, b))
	})
}
