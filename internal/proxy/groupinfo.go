package proxy

// POST /api/group-info: what the status line shows of a group.

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	entlog "github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/platform"
)

type groupInfoResp struct {
	Applicable           bool         `json:"applicable"`
	Balance              json.Number  `json:"balance"`
	Spent                json.Number  `json:"spent"`
	CodingWindowCost     json.Number  `json:"coding_window_cost"`
	CodingPlan           []codingTier `json:"coding_plan"`
	Requests             int64        `json:"requests"`
	SuccessRate          json.Number  `json:"success_rate"`
	CacheRate            json.Number  `json:"cache_rate"`
	TotalTokens          int64        `json:"total_tokens"`
	Currency             string       `json:"currency"`
	BalanceDaysRemaining *json.Number `json:"balance_days_remaining"`
	BalanceLevel         string       `json:"balance_level"`
	GroupName            *string      `json:"group_name"`
	LastPlatformName     *string      `json:"last_platform_name"`
}

type codingTier struct {
	Name        string      `json:"name"`
	Utilization json.Number `json:"utilization"`
	Pace        string      `json:"pace"`
	Level       string      `json:"level"`
	ResetAt     *int64      `json:"reset_at"`
}

var tierCycles = map[string]int64{"five_hour": 5 * 3_600_000, "weekly_limit": 7 * 86_400_000, "seven_day": 7 * 86_400_000, "monthly": 30 * 86_400_000, "mcp_monthly": 30 * 86_400_000}

var windowUnits = map[platform.WindowUnit]struct {
	short string
	ms    float64
}{"minute": {"m", 60_000}, "hour": {"h", 3_600_000}, "day": {"d", 86_400_000}, "week": {"w", 604_800_000}, "month": {"mo", 2_592_000_000}}

// tierLevel compares the used share with the elapsed share of the window (coding_tier_level).
func tierLevel(used float64, remain, cycle int64) string {
	switch {
	case math.IsNaN(used) || math.IsInf(used, 0) || used < 0 || cycle <= 0:
		return "neutral"
	case used >= 100:
		return "red"
	}
	elapsed := min(max(float64(cycle-remain)/float64(cycle)*100, 0), 100)
	switch delta := used - elapsed; {
	case delta > 3:
		return "red"
	case delta >= -3:
		return "yellow"
	}
	return "green"
}

// solePlatform is the only member, else the only enabled one.
func solePlatform(ms []platform.Member) *platform.Platform {
	if len(ms) == 1 {
		return &ms[0].Platform
	}
	var only *platform.Platform
	for i := range ms {
		if ms[i].Platform.Status == "enabled" {
			if only != nil {
				return nil
			}
			only = &ms[i].Platform
		}
	}
	return only
}

// pace of a plan tier and of a manual budget have their own thresholds.
func pace(used, fast, normal float64, inclusive bool) string {
	switch {
	case used > fast || inclusive && used == fast:
		return "fast"
	case used > normal || inclusive && used == normal:
		return "normal"
	}
	return "busy"
}

func (s *Server) groupInfo(w http.ResponseWriter, r *http.Request) {
	g, key, ok := s.keyedGroup(w, r, "group-info")
	if !ok {
		return
	}
	zero := float(0)
	resp := groupInfoResp{CodingPlan: []codingTier{}, BalanceLevel: "neutral", Balance: zero, Spent: zero, CodingWindowCost: zero,
		SuccessRate: zero, CacheRate: zero}
	answer := func() {
		b, _ := json.Marshal(resp)
		writeJSON(w, http.StatusOK, string(b))
	}
	if g.ID == 0 {
		answer()
		return
	}
	members, err := platform.Members(s.d, uint64(g.ID))
	if err != nil {
		answer()
		return
	}
	p := solePlatform(members)
	if p == nil {
		// Several platforms: the one that answered last is the active one.
		row, err := s.d.Log.Reader.ProxyLog.Query().Where(entlog.GroupKey(key), entlog.StatusCodeGTE(200), entlog.StatusCodeLT(300),
			entlog.DeletedAt(0)).Order(entlog.ByCreatedAt(sql.OrderDesc())).Select(entlog.FieldPlatformID).First(db.Bg)
		if err == nil {
			if i := slices.IndexFunc(members, func(m platform.Member) bool { return m.Platform.ID == uint64(row.PlatformID) }); i >= 0 {
				p = &members[i].Platform
			}
		}
	}
	resp.GroupName = &g.Name
	if p == nil {
		answer()
		return
	}
	resp.Applicable, resp.LastPlatformName = true, &p.Name
	stats, err := logquery.GroupUsage(s.d, g.Key)
	if err != nil {
		stats = logquery.UsageStats{}
	}
	resp.Spent, resp.Requests, resp.CacheRate = float(stats.TotalCost), stats.TotalRequests, float(stats.CacheRate)
	resp.TotalTokens = stats.TotalInputTokens + stats.TotalOutputTokens + stats.TotalCacheTokens
	if stats.TotalRequests > 0 {
		resp.SuccessRate = float(float64(stats.SuccessCount) / float64(stats.TotalRequests) * 100)
	}

	now := time.Now().UnixMilli()
	var since int64
	for _, t := range platform.CurrentPlan(p, now).Tiers {
		tier := codingTier{Name: t.Name, Utilization: float(t.EstUtilization), Pace: "normal", Level: "neutral"}
		if t.EstUtilization >= 0 {
			tier.Pace = pace(t.EstUtilization, 80, 40, true)
		}
		cycle := tierCycles[t.Name]
		if t.WindowEnd > t.WindowStart && t.WindowStart > 0 {
			cycle = t.WindowEnd - t.WindowStart
		}
		if t.WindowStart > 0 && cycle > 0 {
			tier.Level = tierLevel(t.EstUtilization, t.WindowStart+cycle-now, cycle)
		}
		switch {
		case t.WindowEnd > 0:
			reset := t.WindowEnd / 1000
			tier.ResetAt = &reset
		case tierCycles[t.Name] > 0 && t.WindowStart > 0:
			reset := (t.WindowStart + tierCycles[t.Name]) / 1000
			tier.ResetAt = &reset
		}
		if since == 0 && t.WindowStart > 0 {
			since = t.WindowStart
		}
		resp.CodingPlan = append(resp.CodingPlan, tier)
	}

	// Window budgets are listed as tiers, total budgets count as balance.
	total := math.Copysign(0, -1) // empty sum, visible in the answer as -0.0
	for _, b := range p.ManualBudgets {
		if !b.Enabled {
			continue
		}
		if b.Kind == "total" {
			total += b.Amount - b.Consumed
			continue
		}
		used := 0.0
		if b.Amount > 0 {
			used = min(b.Consumed/b.Amount*100, 100)
		}
		size := 1.0
		if b.WindowHours != nil {
			size = *b.WindowHours
		}
		unit := windowUnits[b.WindowUnit]
		tier := codingTier{Name: strconv.FormatFloat(size, 'f', -1, 64) + unit.short, Utilization: float(used), Pace: pace(used, 80, 50, false), Level: "neutral"}
		if b.WindowHours != nil && b.WindowStartAt != nil {
			if dur := int64(*b.WindowHours * unit.ms); dur > 0 {
				tier.Level = tierLevel(used, *b.WindowStartAt+dur-now, dur)
			}
		}
		resp.CodingPlan = append(resp.CodingPlan, tier)
	}
	balance := max(platform.BalanceUSD(s.d, p), total)
	resp.Balance = float(balance)
	if rate, ok := logquery.GroupHourlyRate(s.d, g.Key); ok && rate > 0 && balance > 0 {
		days := balance / rate / 24
		n := float(days)
		resp.BalanceDaysRemaining, resp.BalanceLevel = &n, platform.BalanceLevel(days)
	}
	resp.CodingWindowCost = float(logquery.CostSince(s.d, p.ID, since))
	answer()
}
