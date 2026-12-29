package billing

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// Settlement is what a finished call takes out of the platform's estimates.
type Settlement struct {
	Call
	// CodingPlan says the call went to a coding plan endpoint.
	CodingPlan      bool
	BaseURL, APIKey string // what the call used, for the calibration query
}

var AfterSettle = func(d *db.DB, platform int64, baseURL, apiKey string) {} // after a call was billed
// Settle updates the balance or coding plan estimate and the manual budgets. It returns the
// tokens and USD the call used, for the quota windows; ok is false when there was nothing to bill.
func Settle(d *db.DB, s Settlement) (tokens, usd float64, ok bool) {
	at := s.CreatedAt
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	r, _, mult := priced(d, s.Call, router.PeakFor(d, s.PlatformType, s.Extra), at)
	units := searchUnits(s.Tools)
	fee, tools := r.RequestFee(units), toolFee(d, s.PlatformType, s.Tools)
	u := s.Usage
	qianfan := s.CodingPlan && s.PlatformType == "qianfan_coding"
	if !router.HasQuotaWindows(s.Extra) && !qianfan &&
		u.Input <= 0 && u.Output <= 0 && u.CacheRead <= 0 && u.CacheWrite <= 0 && u.CacheWrite1h <= 0 &&
		tools <= 0 && units <= 0 && fee <= 0 {
		return 0, 0, false
	}
	tokens = float64(u.total())
	usd = float64(tokenCost(u, r.Price)*mult) + tools + fee
	if s.CodingPlan {
		amount, ok := glmPoints(s.PlatformType, s.Model, u, at)
		if !ok {
			amount = tokens
		}
		applyPlan(d, s.PlatformID, s.PlatformType, amount, at)
	} else {
		// The balance is in the platform's own currency.
		spent := float64(usd * balanceRate(d, s.PlatformID, r.SourceCNY))
		record(d, s.PlatformID, func(u *platformdb.PlatformUpdate) { u.AddEstBalanceRemaining(-spent).AddEstimateCount(1) })
	}
	applyBudgets(d, s.PlatformID, usd, tokens, time.Now().UnixMilli())
	appctx.Emit("tray-refresh", nil)
	AfterSettle(d, s.PlatformID, s.BaseURL, s.APIKey)
	return tokens, usd, true
}

// record writes one estimate of a platform.
func record(d *db.DB, platform int64, set func(*platformdb.PlatformUpdate)) {
	u := d.Platform.Writer.Platform.Update().Where(pt.ID(platform))
	set(u)
	if _, err := u.Save(db.Bg); err != nil {
		slog.Warn("record estimate", "error", err)
	}
	router.InvalidatePlatforms(d)
}

// balanceRate converts USD into the currency of the last real balance query; until there is
// one, the currency of the price entry stands in.
func balanceRate(d *db.DB, platform int64, entryCNY bool) float64 {
	var ccy string
	router.Setting(d, "balance_currency", strconv.FormatInt(platform, 10), &ccy)
	if ccy == "CNY" || ccy == "" && entryCNY {
		return CNYPerUSD
	}
	return 1
}

// glmPoints converts usage into GLM coding plan points; false for other platforms.
func glmPoints(platformType, model string, u Usage, at int64) (float64, bool) {
	if platformType != "glm_coding" {
		return 0, false
	}
	var in, cache, out float64
	switch model {
	case "glm-5.4":
		in, cache, out = 4.6, 1.1, 16
	case "glm-5.3":
		in, cache, out = 6.9, 1.7, 24
	case "glm-5.3-flash":
		in, cache, out = 2.3, 0.56, 8
	default:
		return 0, true
	}
	t := time.UnixMilli(at).In(beijing)
	minute := t.Hour()*60 + t.Minute()
	points := (float64(float64(max(u.Input, 0)+max(u.CacheWrite, 0))*in) +
		float64(float64(max(u.CacheRead, 0))*cache) +
		float64(float64(max(u.Output, 0))*out)) / 10_000
	if t.Weekday() >= time.Monday && t.Weekday() <= time.Friday && minute >= 14*60 && minute < 18*60 {
		return points, true
	}
	return float64(points * 0.5), true
}

type tier struct {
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

type codingPlan struct {
	Tiers []tier  `json:"tiers"`
	Level *string `json:"level"`
}

func parsePlan(s string) codingPlan {
	var p codingPlan
	if json.Unmarshal([]byte(s), &p) != nil {
		p = codingPlan{}
	}
	if p.Tiers == nil {
		p.Tiers = []tier{}
	}
	return p
}

// add counts one request of amount tokens (or points) into the tier's utilization.
func (t *tier) add(amount float64) {
	switch {
	case t.Unit == "mcp_time" || t.Unit == "" && t.Name == "mcp_monthly":
		return
	case t.Unit == "prompt_count":
		t.RequestsSince++
		if t.HasBase && t.Limit > 0 {
			t.Util += 100 / t.Limit
		} else if t.PerRequest > 0 {
			t.Util = t.UtilAtReal + float64(t.RequestsSince*t.PerRequest)
		} else {
			return
		}
	case amount <= 0:
		return
	case t.HasBase && t.Limit > 0:
		t.Util += float64(amount * (100 / t.Limit))
	default:
		t.TokensSince += amount
		if t.PerToken <= 0 {
			return
		}
		t.Util = t.UtilAtReal + float64(t.TokensSince*t.PerToken)
	}
	t.Util = min(t.Util, 100)
}

var glmLimits = map[string]map[string]float64{
	"lite": {"five_hour": 2_000, "weekly_limit": 10_000},
	"pro":  {"five_hour": 12_000, "weekly_limit": 60_000},
	"max":  {"five_hour": 28_000, "weekly_limit": 140_000},
}

// planAnchors are the official count quotas of the preset's first plan, for platforms whose
// quota cannot be queried.
func planAnchors(d *db.DB, code string) []tier {
	plans, _ := presetData(d, code)["plan_quotas"].([]any)
	for _, p := range plans {
		budgets, _ := object(p)["budgets"].([]any)
		if len(budgets) == 0 {
			continue
		}
		var out []tier
		for _, v := range budgets {
			b := object(v)
			if b["unit"] != "count" || number(b["amount"]) <= 0 {
				continue
			}
			name := ""
			switch unit, _ := b["window_unit"].(string); {
			case unit == "hour" && number(b["window_hours"]) == 5:
				name = "five_hour"
			case unit == "week":
				name = "weekly_limit"
			case unit == "month":
				name = "monthly"
			default:
				continue
			}
			mode, _ := b["reset_mode"].(string)
			out = append(out, tier{Name: name, HasBase: true, Limit: number(b["amount"]), Unit: "prompt_count", ResetMode: mode})
		}
		return out
	}
	return nil
}

func PlanAnchorsJSON(d *db.DB, code string) (string, bool) { // the preset's official quotas as est_coding_plan
	t := planAnchors(d, code)
	b, err := json.Marshal(codingPlan{Tiers: t})
	return string(b), err == nil && len(t) > 0
}

var beijing = time.FixedZone("UTC+8", 8*3600)

// calendarBounds is the Beijing time week or subscription month holding now.
func calendarBounds(name, subscription string, now int64) (start, end int64, ok bool) {
	t := time.UnixMilli(now).In(beijing)
	today := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, beijing)
	switch name {
	case "weekly_limit":
		monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
		return monday.UnixMilli(), monday.AddDate(0, 0, 7).UnixMilli(), true
	case "monthly":
	default:
		return 0, 0, false
	}
	anchor, err := time.ParseInLocation("2006-01-02", subscription, beijing)
	if err != nil || today.Before(anchor) {
		return 0, 0, false
	}
	// The subscription's day of the month, or the month's last day when it is shorter.
	at := func(month int) time.Time {
		first := time.Date(today.Year(), time.Month(month), 1, 0, 0, 0, 0, beijing)
		return first.AddDate(0, 0, min(anchor.Day(), first.AddDate(0, 1, -1).Day())-1)
	}
	month := int(today.Month())
	if today.Before(at(month)) {
		month--
	}
	return at(month).UnixMilli(), at(month + 1).UnixMilli(), true
}

// CalendarBounds is calendarBounds for the display of qianfan's plan.
func CalendarBounds(name, subscription string, now int64) (int64, int64, bool) {
	return calendarBounds(name, subscription, now)
}

// refreshCalendar resets a qianfan tier that entered a new period; false drops the tier.
func refreshCalendar(t *tier, subscription string, now int64) bool {
	start, end, ok := calendarBounds(t.Name, subscription, now)
	if !ok {
		t.WindowStart, t.WindowEnd, t.Util, t.RequestsSince = 0, 0, 0, 0
		return false
	}
	legacy := t.WindowEnd == 0 && t.WindowStart >= start && t.WindowStart < end
	if !legacy && (t.WindowStart != start || t.WindowEnd != end) {
		t.Util, t.UtilAtReal, t.RequestsSince, t.TokensSince = 0, 0, 0, 0
	}
	t.WindowStart, t.WindowEnd = start, end
	return true
}

func applyPlan(d *db.DB, platform int64, platformType string, amount float64, at int64) {
	// One write transaction: two calls must not overwrite each other's counts.
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		slog.Warn("record coding plan", "error", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	row, err := tx.Platform.Query().Where(pt.ID(platform)).Select(pt.FieldEstCodingPlan, pt.FieldExtra).First(db.Bg)
	if err != nil {
		slog.Warn("record coding plan", "error", err)
		return
	}
	raw, extra := row.EstCodingPlan, row.Extra
	plan := parsePlan(raw)
	qianfan := platformType == "qianfan_coding"
	var sub struct {
		Date string `json:"subscription_start_date"`
	}
	_ = json.Unmarshal([]byte(extra), &sub)
	if qianfan {
		for _, a := range planAnchors(d, platformType) {
			missing := true
			for _, t := range plan.Tiers {
				missing = missing && t.Name != a.Name
			}
			if missing {
				plan.Tiers = append(plan.Tiers, a)
			}
		}
		kept := []tier{}
		for _, t := range plan.Tiers {
			switch t.Name {
			case "weekly_limit":
				t.ResetMode = "calendar_week"
			case "monthly":
				t.ResetMode = "subscription_month"
			default:
				kept = append(kept, t)
				continue
			}
			if refreshCalendar(&t, sub.Date, time.Now().UnixMilli()) {
				kept = append(kept, t)
			}
		}
		plan.Tiers = kept
	}
	for i := range plan.Tiers {
		t := &plan.Tiers[i]
		if qianfan && t.ResetMode != "" {
			start, end, ok := calendarBounds(t.Name, sub.Date, at)
			if !ok || start != t.WindowStart || end != t.WindowEnd {
				continue
			}
		}
		if platformType == "glm_coding" && plan.Level != nil {
			if limit, ok := glmLimits[strings.ToLower(*plan.Level)][t.Name]; ok {
				t.Unit, t.HasBase, t.Limit = "glm_points", true, limit
			}
		}
		t.add(amount)
	}
	out, err := json.Marshal(plan)
	if err == nil {
		_, err = tx.Platform.Update().Where(pt.ID(platform)).SetEstCodingPlan(string(out)).AddEstimateCount(1).Save(db.Bg)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		slog.Warn("record coding plan", "error", err)
	}
	router.InvalidatePlatforms(d)
	AfterPlan(d, platform, platformType)
}

// AfterPlan runs after a coding plan estimate changed.
var AfterPlan = func(d *db.DB, platform int64, platformType string) {}

// budget is one entry of platform.manual_budgets.
type budget struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Unit        string   `json:"unit"`
	Amount      float64  `json:"amount"`
	WindowHours *float64 `json:"window_hours"`
	WindowUnit  string   `json:"window_unit"`
	Consumed    float64  `json:"consumed"`
	Start       *int64   `json:"window_start_at"`
	Enabled     bool     `json:"enabled"`
}

var windowUnits = map[string]float64{"minute": 60_000, "hour": 3_600_000, "day": 86_400_000, "week": 604_800_000, "month": 2_592_000_000}

// parseBudgets reads the list, or nothing when any entry is malformed.
func parseBudgets(s string) []budget {
	var raws []json.RawMessage
	if json.Unmarshal([]byte(s), &raws) != nil {
		return nil
	}
	out := make([]budget, 0, len(raws))
	for _, raw := range raws {
		b := budget{WindowUnit: "hour", Enabled: true}
		var have map[string]any
		if json.Unmarshal(raw, &b) != nil || json.Unmarshal(raw, &have) != nil ||
			have["id"] == nil || have["kind"] == nil || have["unit"] == nil || have["amount"] == nil || windowUnits[b.WindowUnit] == 0 {
			return nil
		}
		out = append(out, b)
	}
	return out
}

// reset empties a budget whose window has passed.
func (b *budget) reset(now int64) {
	var width int64
	if b.WindowHours != nil {
		width = int64(float64(*b.WindowHours * windowUnits[b.WindowUnit]))
	}
	y, m, day := time.UnixMilli(now).Date()
	midnight := time.Date(y, m, day, 0, 0, 0, 0, time.Local).UnixMilli()
	var start int64
	switch b.Kind {
	case "rolling":
		start = now
		if b.Start != nil && (width <= 0 || now-*b.Start < width) {
			return
		}
	case "fixed":
		start = midnight
		if width > 0 {
			start += max(now-midnight, 0) / width * width
		}
		if b.Start != nil && start <= *b.Start {
			return
		}
	case "daily":
		start = midnight
		if b.Start != nil && start <= *b.Start {
			return
		}
	default:
		return
	}
	if b.Start != nil {
		b.Consumed = 0
	}
	b.Start = &start
}

// storedBudgets is the manual_budgets column, false without the platform.
func storedBudgets(c *platformdb.PlatformClient, platform int64) (string, bool) {
	raws, err := c.Query().Where(pt.ID(platform)).Select(pt.FieldManualBudgets).Strings(db.Bg)
	if err != nil || len(raws) == 0 {
		return "", false
	}
	return raws[0], true
}

func applyBudgets(d *db.DB, platform int64, usd, tokens float64, now int64) {
	raw, ok := storedBudgets(d.Platform.Reader.Platform, platform)
	if !ok || len(parseBudgets(raw)) == 0 {
		return
	}
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		slog.Warn("record manual budgets", "error", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if raw, ok = storedBudgets(tx.Platform, platform); !ok {
		return
	}
	budgets := parseBudgets(raw)
	for i := range budgets {
		b := &budgets[i]
		if !b.Enabled {
			continue
		}
		b.reset(now)
		switch b.Unit {
		case "usd":
			b.Consumed += usd
		case "count":
			b.Consumed++
		default:
			b.Consumed += tokens
		}
	}
	out, err := json.Marshal(budgets)
	if err == nil {
		_, err = tx.Platform.Update().Where(pt.ID(platform)).SetManualBudgets(string(out)).Save(db.Bg)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		slog.Warn("record manual budgets", "error", err)
	}
	router.InvalidatePlatforms(d)
}
