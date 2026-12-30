package quota

// Aligning the stored estimates with a real query.

import (
	"encoding/json"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/router"
)

const (
	calibrateInterval = 300_000 // ms
	calibrateCount    = 100
	// openEnded is the cooldown of an exhausted quota that names no reset time (8.64e15 ms).
	openEnded = int64(8_640_000_000_000_000)
)

// estTier is one tier of platform.est_coding_plan.
type estTier struct {
	Name          string  `json:"name"`
	Util          float64 `json:"est_utilization"`
	PerToken      float64 `json:"coef_per_token"`
	PerRequest    float64 `json:"coef_per_request"`
	UtilAtReal    float64 `json:"util_at_last_real"`
	TokensSince   float64 `json:"tokens_since_real"`
	RequestsSince float64 `json:"requests_since_real"`
	HasBase       bool    `json:"has_base"`
	Limit         float64 `json:"limit"`
	WindowStart   int64   `json:"window_start"`
	WindowEnd     int64   `json:"window_end,omitempty"`
	ResetMode     string  `json:"reset_mode,omitempty"`
	Unit          string  `json:"unit"`
}

type estPlan struct {
	Tiers []estTier `json:"tiers"`
	Level *string   `json:"level"`
}

func parsePlan(s string) estPlan {
	var p estPlan
	if json.Unmarshal([]byte(s), &p) != nil {
		p = estPlan{}
	}
	if p.Tiers == nil {
		p.Tiers = []estTier{}
	}
	return p
}

// resetMillis reads an RFC 3339 time or a Unix number in seconds or milliseconds.
func resetMillis(raw *string) (int64, bool) {
	if raw == nil {
		return 0, false
	}
	s := strings.TrimSpace(*raw)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UnixMilli(), true
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1_000_000_000_000 {
			return n, true
		}
		return n * 1000, true
	}
	return 0, false
}

var cycles = map[string]int64{"five_hour": 5 * 3_600_000, "weekly_limit": 7 * 86_400_000, "seven_day": 7 * 86_400_000, "monthly": 30 * 86_400_000, "mcp_monthly": 30 * 86_400_000}

var glmLimits = map[string]map[string]float64{
	"lite": {"five_hour": 2_000, "weekly_limit": 10_000},
	"pro":  {"five_hour": 12_000, "weekly_limit": 60_000},
	"max":  {"five_hour": 28_000, "weekly_limit": 140_000},
}

// calibrateTier overwrites a tier with the real value and fits the per token or per request
// coefficient from what was spent since the last reading.
func calibrateTier(prev estTier, t Tier, limit *float64, unit string) estTier {
	next := estTier{Name: t.Name, Util: t.Utilization, UtilAtReal: t.Utilization, WindowStart: prev.WindowStart,
		WindowEnd: prev.WindowEnd, ResetMode: prev.ResetMode, Unit: unit}
	if cycle, ok := cycles[t.Name]; ok {
		if ms, ok := resetMillis(t.ResetsAt); ok {
			next.WindowStart = ms - cycle
		}
	}
	if limit != nil {
		next.HasBase, next.Limit = true, *limit
		return next
	}
	next.PerToken, next.PerRequest = prev.PerToken, prev.PerRequest
	spent := prev.TokensSince
	if unit == "prompt_count" {
		spent = prev.RequestsSince
	}
	if t.Utilization >= prev.UtilAtReal && spent > 0 {
		if fitted := (t.Utilization - prev.UtilAtReal) / spent; fitted > 0 {
			if unit == "prompt_count" {
				next.PerRequest = fitted
			} else {
				next.PerToken = fitted
			}
		}
	}
	return next
}

func calibratedPlan(prev estPlan, cp *CodingPlan, platformType string) estPlan {
	out := estPlan{Tiers: []estTier{}, Level: cp.Level}
	for _, t := range cp.Tiers {
		limit, unit := t.Limit, "tokens"
		if t.Unit != nil {
			unit = *t.Unit
		}
		if platformType == "glm_coding" && cp.Level != nil {
			if v, ok := glmLimits[strings.ToLower(*cp.Level)][t.Name]; ok {
				limit, unit = &v, "glm_points"
			}
		}
		var old estTier
		for _, p := range prev.Tiers {
			if p.Name == t.Name {
				old = p
				break
			}
		}
		out.Tiers = append(out.Tiers, calibrateTier(old, t, limit, unit))
	}
	return out
}

// verdict is the quota cooldown a real answer asks for: known is false when it says nothing,
// until is 0 while quota is left.
func verdict(r Result, now int64) (until int64, known bool) {
	exhausted, latest := false, int64(0)
	if r.CodingPlan != nil {
		for _, t := range r.CodingPlan.Tiers {
			known = true
			if t.Utilization >= 100 || t.Remaining != nil && *t.Remaining <= 0 {
				exhausted = true
				if ms, ok := resetMillis(t.ResetsAt); ok && ms > now {
					latest = max(latest, ms)
				}
			}
		}
	}
	if r.Balance != nil {
		known = true
		exhausted = exhausted || r.Balance.Remaining <= 0
	}
	switch {
	case !known || !r.Success:
		return 0, false
	case !exhausted:
		return 0, true
	case latest == 0:
		return openEnded, true
	}
	return latest, true
}

// Calibrate writes a real answer into the platform row, the snapshots and the scheduler.
func Calibrate(d *db.DB, platformID int64, r Result) {
	if !r.Success {
		slog.Warn("calibration skipped: quota query failed", "platform_id", platformID)
		return
	}
	now := time.Now().UnixMilli()
	if until, known := verdict(r, now); known {
		// Without a running proxy there is no scheduler to cool down.
		if router.SetQuotaVerdict(platformID, until) {
			if until == 0 {
				stopBackoff(platformID)
			} else {
				startBackoff(d, platformID)
			}
		}
	}
	var prevJSON, platformType string
	if row, err := d.Platform.Reader.Platform.Query().Where(pt.ID(platformID)).Select(pt.FieldEstCodingPlan, pt.FieldPlatformType).First(db.Bg); err == nil {
		prevJSON, platformType = row.EstCodingPlan, row.PlatformType
	}
	isPlan := r.CodingPlan != nil
	if !isPlan && r.Balance == nil && prevJSON != "" {
		return
	}
	balance, planJSON := 0.0, prevJSON
	if isPlan {
		b, err := json.Marshal(calibratedPlan(parsePlan(prevJSON), r.CodingPlan, platformType))
		if err != nil {
			b = []byte("{}")
		}
		planJSON = string(b)
	} else if r.Balance != nil {
		balance = r.Balance.Remaining
	}
	// The source may have turned manual while the query ran (issue #383).
	written, err := d.Platform.Writer.Platform.Update().Where(pt.ID(platformID), pt.QuotaSourceNEQ("manual")).SetEstBalanceRemaining(balance).
		SetEstCodingPlan(planJSON).SetLastRealQueryAt(now).SetEstimateCount(0).Save(db.Bg)
	if err != nil {
		slog.Warn("write real quota", "platform_id", platformID, "error", err)
	}
	if written > 0 {
		router.InvalidatePlatforms(d)
	}
	if !isPlan && r.Balance != nil {
		recordCurrency(d, platformID, r.Balance.Currency)
	}
	if written > 0 {
		appctx.Emit("proxy-log-updated", platformID)
	}
	if !isPlan && r.Balance != nil {
		if err := d.Main.Writer.QuotaSnapshot.Create().SetPlatformID(platformID).SetEstBalanceRemaining(r.Balance.Remaining).
			SetCreatedAt(time.Now().UnixMilli()).Exec(db.Bg); err != nil {
			slog.Warn("insert quota snapshot", "platform_id", platformID, "error", err)
		}
	}
	if isPlan {
		insertTiers(d, platformID, r)
		scheduleReset(d, platformID, r)
	}
}

// recordCurrency keeps the balance currency for billing and display.
func recordCurrency(d *db.DB, platformID int64, currency string) {
	ccy := strings.ToUpper(strings.TrimSpace(currency))
	if ccy == "" {
		return
	}
	if ccy != "USD" && ccy != "CNY" {
		slog.Warn("unsupported balance currency; balance deducted as USD", "platform_id", platformID, "currency", ccy)
	}
	key := strconv.FormatInt(platformID, 10)
	var old string
	router.Setting(d, "balance_currency", key, &old)
	if old == ccy {
		return
	}
	value, _ := json.Marshal(ccy)
	if err := db.SetSetting(d, "balance_currency", key, string(value)); err != nil {
		slog.Warn("record balance currency", "platform_id", platformID, "error", err)
	}
	router.InvalidateSettings(d)
}

// earliestReset is the first reset between thirty seconds and a day from now.
func earliestReset(r Result, now int64) (int64, bool) {
	best := int64(math.MaxInt64)
	for _, t := range r.CodingPlan.Tiers {
		if ms, ok := resetMillis(t.ResetsAt); ok && ms > now+30_000 && ms < now+24*3_600_000 {
			best = min(best, ms)
		}
	}
	return best, best != math.MaxInt64
}

func scheduleReset(d *db.DB, platformID int64, r Result) {
	at, ok := earliestReset(r, time.Now().UnixMilli())
	if !ok {
		return
	}
	if p := stored(d, uint64(platformID)); p != nil {
		refreshAt(d, platformID, p.BaseURL, p.APIKey, at)
	}
}

// Timers and claims live in memory; a restart drops them and ColdStart arms them again.
var (
	mu       sync.Mutex
	resets   = map[int64]int64{} // platform -> scheduled reset time
	attempts = map[int64]int64{} // platform -> last calibration attempt
	chains   = map[int64]*time.Timer{}
)

// claimReset refuses a second timer within a minute of one still pending.
func claimReset(platformID, at, now int64) bool {
	mu.Lock()
	defer mu.Unlock()
	if old, ok := resets[platformID]; ok && old > now && old-at < 60_000 && at-old < 60_000 {
		return false
	}
	resets[platformID] = at
	return true
}

// refreshAt queries once when the quota window resets, so a cooled down platform comes back.
func refreshAt(d *db.DB, platformID int64, baseURL, apiKey string, at int64) {
	now := time.Now().UnixMilli()
	if !claimReset(platformID, at, now) {
		return
	}
	time.AfterFunc(time.Duration(max(at-now, 0)+2_000)*time.Millisecond, func() {
		defer applog.Keep()
		Calibrate(d, platformID, queryByScripts(d, baseURL, apiKey, uint64(platformID), nil))
		appctx.Emit("tray-refresh", nil)
	})
}

// claimAttempt keeps a failing calibration from being retried on every request.
func claimAttempt(platformID, now int64) bool {
	mu.Lock()
	defer mu.Unlock()
	if last, ok := attempts[platformID]; ok && now-last < calibrateInterval {
		return false
	}
	attempts[platformID] = now
	return true
}

func afterSettle(d *db.DB, platformID int64, baseURL, apiKey string) {
	row, err := d.Platform.Reader.Platform.Query().Where(pt.ID(platformID)).Select(pt.FieldLastRealQueryAt, pt.FieldEstimateCount).First(db.Bg)
	if err != nil {
		return
	}
	last, count := row.LastRealQueryAt, row.EstimateCount
	now := time.Now().UnixMilli()
	if now-last <= calibrateInterval && count < calibrateCount || !claimAttempt(platformID, now) {
		return
	}
	r := queryByScripts(d, baseURL, apiKey, uint64(platformID), nil)
	if r.Success {
		mu.Lock()
		delete(attempts, platformID)
		mu.Unlock()
	}
	Calibrate(d, platformID, r)
}

// backoffDelay is the wait before probe number attempt: 30s doubling to 30 minutes.
func backoffDelay(attempt int) time.Duration {
	return min(30*time.Second<<min(attempt, 6), 30*time.Minute)
}

// startBackoff begins probing an exhausted platform; one chain per platform.
func startBackoff(d *db.DB, platformID int64) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := chains[platformID]; ok {
		return
	}
	// The timer is the chain's identity: a probe whose timer was replaced stops.
	var arm func(attempt int)
	arm = func(attempt int) {
		var timer *time.Timer
		timer = time.AfterFunc(backoffDelay(attempt), func() {
			defer applog.Keep()
			mu.Lock()
			current := chains[platformID] == timer
			mu.Unlock()
			if !current {
				return
			}
			p := stored(d, uint64(platformID))
			if p == nil {
				stopBackoff(platformID)
				return
			}
			Calibrate(d, platformID, queryByScripts(d, p.BaseURL, p.APIKey, p.ID, nil))
			mu.Lock()
			defer mu.Unlock()
			if chains[platformID] == timer {
				arm(attempt + 1)
			}
		})
		chains[platformID] = timer
	}
	arm(0)
}

func stopBackoff(platformID int64) {
	mu.Lock()
	defer mu.Unlock()
	if t := chains[platformID]; t != nil {
		t.Stop()
		delete(chains, platformID)
	}
}
