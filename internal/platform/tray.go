package platform

// Tray and popover settings and the data of the popover (no drawing).

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/billing"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/predicate"
	sh "github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/router"
)

type TrayColor struct {
	Mode  string `json:"mode"`
	Value string `json:"value"`
}

func (c *TrayColor) defaults() { c.Mode = "follow" }

type TrayItem struct {
	ItemType     string    `json:"item_type"`
	PlatformID   *uint64   `json:"platform_id"`
	Display      string    `json:"display"`
	Metric       *string   `json:"metric"`
	Label        *string   `json:"label"`
	Decimals     *uint32   `json:"decimals"`
	Metrics      *[]string `json:"metrics"`
	Unit         *string   `json:"unit"`
	ResetFormat  *string   `json:"reset_format"`
	UnitPosition *string   `json:"unit_position"`
	Color        TrayColor `json:"color"`
	FontSize     float64   `json:"font_size"`
	LineMode     string    `json:"line_mode"`
	Align        string    `json:"align"`
	AlignRow2    *string   `json:"align_row2"`
	Enabled      bool      `json:"enabled"`
	Order        int32     `json:"order"`
}

func (i *TrayItem) defaults() {
	*i = TrayItem{ItemType: "platform", Display: "balance", Color: TrayColor{Mode: "follow"}, FontSize: 9, LineMode: "two", Align: "left", Enabled: true}
}

type TrayConfig struct {
	Separator string     `json:"separator"`
	Items     []TrayItem `json:"items"`
}

func (c *TrayConfig) defaults() { c.Separator, c.Items = "  ", []TrayItem{} }

type PopoverItem struct {
	ID         string    `json:"id"`
	ItemType   string    `json:"item_type"`
	Visible    bool      `json:"visible"`
	Order      int32     `json:"order"`
	Scope      string    `json:"scope"`
	ScopeRef   *string   `json:"scope_ref"`
	TimeWindow string    `json:"time_window"`
	Row        int32     `json:"row"`
	Size       string    `json:"size"`
	Color      TrayColor `json:"color"`
}

func (i *PopoverItem) defaults() {
	*i = PopoverItem{ItemType: "today_cost", Visible: true, Scope: "overall", TimeWindow: "7d", Size: "m", Color: TrayColor{Mode: "follow"}}
}

type RowMeta struct {
	Cols int32 `json:"cols"`
}

func (r *RowMeta) defaults() { r.Cols = 1 }

type PopoverConfig struct {
	Items []PopoverItem `json:"items"`
	Rows  []RowMeta     `json:"rows"`
}

func (c *PopoverConfig) defaults() { c.Items, c.Rows = []PopoverItem{}, []RowMeta{} }

// setting is the parsed stored value, nil when absent or unreadable.
func setting(d *db.DB, scope, key string) any {
	raw, ok := router.RawSetting(d, scope, key)
	if !ok {
		return nil
	}
	v, _ := jsonValue(raw)
	return v
}

func saveSetting(d *db.DB, scope, key string, v any) error {
	if err := db.SetSetting(d, scope, key, string(marshal(v))); err != nil {
		return fmt.Errorf("upsert setting: %w", err)
	}
	router.InvalidateSettings(d)
	return nil
}

// dedupSeparators disables an enabled separator that follows another.
func dedupSeparators(c *TrayConfig) (changed bool) {
	var idx []int
	for i, it := range c.Items {
		if it.Enabled {
			idx = append(idx, i)
		}
	}
	slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(c.Items[a].Order, c.Items[b].Order) })
	prev := false
	for _, i := range idx {
		sep := c.Items[i].ItemType == "separator"
		if sep && prev {
			c.Items[i].Enabled, changed = false, true
			continue
		}
		prev = sep
	}
	return changed
}

// TrayConfigSet stores the tray layout.
func TrayConfigSet(d *db.DB, c TrayConfig) error {
	c.Items = append([]TrayItem{}, c.Items...)
	dedupSeparators(&c)
	return saveSetting(d, "tray", "config", c)
}

// TrayConfigGet is the stored layout; without one the legacy tray platform is migrated.
func TrayConfigGet(d *db.DB) (TrayConfig, error) {
	var c TrayConfig
	if v := setting(d, "tray", "config"); v != nil {
		if Decode(v, &c) != nil {
			c.defaults()
		}
		// The old layout key decides every item's line mode.
		if o, ok := v.(map[string]any); ok {
			if l, ok := o["layout"].(string); ok {
				for i := range c.Items {
					c.Items[i].LineMode = map[bool]string{true: "two", false: "single"}[l == "two_line"]
				}
			}
		}
		if dedupSeparators(&c) {
			return c, TrayConfigSet(d, c)
		}
		return c, nil
	}
	c.defaults()
	for i, s := range []struct{ kind, metric string }{{"today_usage", "cost"}, {"routed_platform", ""}, {"peak", ""}} {
		it := TrayItem{ItemType: s.kind, Color: TrayColor{Mode: "follow"}, FontSize: 9, LineMode: "single", Align: "left", Enabled: true, Order: int32(i)}
		if s.metric != "" {
			it.Metric = &s.metric
		}
		c.Items = append(c.Items, it)
	}
	ps, err := queryPlatforms(d, live(d, pt.ShowInTray(true)).Limit(1))
	if err != nil {
		return c, err
	}
	if len(ps) > 0 {
		c.Items[1].ItemType, c.Items[1].PlatformID, c.Items[1].Display = "platform", &ps[0].ID, "balance"
		if ps[0].TrayDisplay == "coding" {
			c.Items[1].Display = "coding"
		}
	}
	return c, TrayConfigSet(d, c)
}

// PopoverConfigGet is the stored popover layout or the default one.
func PopoverConfigGet(d *db.DB) (PopoverConfig, error) {
	var c PopoverConfig
	if v := setting(d, "popover", "config"); v != nil && Decode(v, &c) == nil {
		return c, nil
	}
	c.defaults()
	for i, t := range []string{"proxy_status", "platform_balance", "today_cost", "today_cache_rate", "today_tokens", "platform_today"} {
		c.Items = append(c.Items, PopoverItem{ID: "popover-" + t, ItemType: t, Visible: true, Order: int32(i), Scope: "overall",
			TimeWindow: "7d", Row: int32(i), Size: "m", Color: TrayColor{Mode: "follow"}})
	}
	return c, nil
}

// PopoverConfigSet stores the popover layout.
func PopoverConfigSet(d *db.DB, c PopoverConfig) error {
	c.Items, c.Rows = orEmpty(c.Items), orEmpty(c.Rows)
	return saveSetting(d, "popover", "config", c)
}

// ---- usage figures

const hourKey = "2006-01-02 15:00:00"

type TodayStats struct {
	Tokens        int64   `json:"tokens"`
	InputTokens   int64   `json:"input_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	CacheTokens   int64   `json:"cache_tokens"`
	CacheRate     float64 `json:"cache_rate"`
	Cost          float64 `json:"cost"`
	TotalRequests int64   `json:"total_requests"`
}

type PlatformToday struct {
	PlatformID   uint64  `json:"platform_id"`
	PlatformName string  `json:"platform_name"`
	Tokens       int64   `json:"tokens"`
	Cost         float64 `json:"cost"`
	Requests     int64   `json:"requests"`
}

func today() string { return time.Now().Format("2006-01-02") + " 00:00:00" }

// Today is today_stats over the hourly aggregate.
func Today(d *db.DB) (TodayStats, error) { return todayStats(d) }

func todayStats(d *db.DB) (s TodayStats, err error) {
	var rows []struct {
		Input    int64   `sql:"input"`
		Output   int64   `sql:"output"`
		Cache    int64   `sql:"cache"`
		Requests int64   `sql:"requests"`
		Cost     float64 `sql:"cost"`
	}
	err = hourly(d, sh.TimeHourGTE(today())).Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Sum(s, sh.FieldSumInputTokens, "input"), db.Sum(s, sh.FieldSumOutputTokens, "output"),
			db.Sum(s, sh.FieldSumCacheTokens, "cache"), db.Sum(s, sh.FieldRequestCount, "requests"), db.Sum(s, sh.FieldSumEstCost, "cost"))
	}).Scan(db.Bg, &rows)
	if err == nil {
		r := rows[0]
		s.InputTokens, s.OutputTokens, s.CacheTokens, s.TotalRequests, s.Cost = r.Input, r.Output, r.Cache, r.Requests, r.Cost
	}
	if err != nil {
		return s, fmt.Errorf("today stats: %w", err)
	}
	s.Tokens = s.InputTokens + s.OutputTokens
	if n := s.InputTokens + s.CacheTokens; n > 0 {
		s.CacheRate = float64(s.CacheTokens) / float64(n) * 100
	}
	return s, nil
}

// TodayByPlatform is today's usage per platform.
func TodayByPlatform(d *db.DB) ([]PlatformToday, error) {
	names := map[int64]string{}
	platforms, err := d.Platform.Reader.Platform.Query().Select(pt.FieldName).All(db.Bg)
	if err != nil {
		return nil, fmt.Errorf("today platform stats names: %w", err)
	}
	for _, p := range platforms {
		names[p.ID] = p.Name
	}
	var rows []struct {
		ID       int64   `sql:"platform_id"`
		Tokens   int64   `sql:"tokens"`
		Cost     float64 `sql:"cost"`
		Requests int64   `sql:"requests"`
	}
	err = hourly(d, sh.TimeHourGTE(today())).Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Col(s, sh.FieldPlatformID, "platform_id"), db.SumOf(s.C(sh.FieldSumInputTokens)+" + "+s.C(sh.FieldSumOutputTokens), "tokens"),
			db.Sum(s, sh.FieldSumEstCost, "cost"), db.Sum(s, sh.FieldRequestCount, "requests")).
			GroupBy(s.C(sh.FieldPlatformID)).OrderBy(sql.Desc("cost"), sql.Desc("tokens"))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, fmt.Errorf("today platform stats agg: %w", err)
	}
	out := []PlatformToday{}
	for _, r := range rows {
		out = append(out, PlatformToday{uint64(max(r.ID, 0)), names[r.ID], r.Tokens, r.Cost, r.Requests})
	}
	return out, nil
}

// hourly queries the live rows of the hourly aggregate.
func hourly(d *db.DB, more ...predicate.StatsAggHourly) *maindb.StatsAggHourlyQuery {
	return d.Main.Reader.StatsAggHourly.Query().Where(sh.DeletedAt(0)).Where(more...)
}

func costSince(d *db.DB, platform uint64, since int64) float64 {
	var rows []struct {
		Total float64 `sql:"total"`
	}
	err := hourly(d, sh.TimeHourGTE(time.UnixMilli(since).Format(hourKey)), sh.PlatformID(int64(platform))).Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Sum(s, sh.FieldSumEstCost, "total"))
	}).Scan(db.Bg, &rows)
	if err != nil || len(rows) == 0 {
		return 0
	}
	return rows[0].Total
}

// hourlyRate is the average spend per hour over at most 7 days, false without any.
func hourlyRate(d *db.DB, platform uint64) (float64, bool) {
	const minSpan, maxSpan = 5 * 60 * 1000, int64(7 * 24 * 60 * 60 * 1000)
	now := nowMs()
	from := time.UnixMilli(now - maxSpan).Format(hourKey)
	var rows []struct {
		First *string `sql:"first"`
		Total float64 `sql:"total"`
	}
	err := hourly(d, sh.TimeHourGTE(from), sh.PlatformID(int64(platform))).Modify(func(s *sql.Selector) {
		s.SelectExpr(sql.Raw("MIN(CASE WHEN "+s.C(sh.FieldSumEstCost)+" > 0 THEN "+s.C(sh.FieldTimeHour)+" END) AS `first`"),
			db.Sum(s, sh.FieldSumEstCost, "total"))
	}).Scan(db.Bg, &rows)
	if err != nil || len(rows) == 0 || rows[0].First == nil || rows[0].Total <= 0 {
		return 0, false
	}
	first, total := rows[0].First, rows[0].Total
	start := now
	if t, err := time.ParseInLocation(hourKey, *first, time.Local); err == nil {
		start = t.UnixMilli()
	}
	return total / (float64(min(max(now-start, minSpan), maxSpan)) / 3_600_000), true
}

func balanceLevel(days float64) string {
	switch {
	case math.IsNaN(days) || math.IsInf(days, 0) || days < 0:
		return "neutral"
	case days < 1:
		return "red"
	case days < 3:
		return "yellow"
	}
	return "green"
}

// HourlyRate is shared with the menu bar state.
var HourlyRate = hourlyRate

// CurrentPlan, BalanceLevel and BalanceUSD are what /api/group-info shares with the tray.
func CurrentPlan(p *Platform, now int64) estPlan { return currentPlan(p, now) }

func BalanceLevel(days float64) string { return balanceLevel(days) }

func BalanceUSD(d *db.DB, p *Platform) float64 {
	ccy, _ := setting(d, "balance_currency", strconv.FormatUint(p.ID, 10)).(string)
	return displayCurrency(d).balanceUSD(p.EstBalanceRemaining, ccy)
}

// ---- coding plan as shown

type estTier struct {
	Name              string  `json:"name" serde:"req"`
	EstUtilization    float64 `json:"est_utilization" serde:"req"`
	CoefPerToken      float64 `json:"coef_per_token"`
	CoefPerRequest    float64 `json:"coef_per_request"`
	UtilAtLastReal    float64 `json:"util_at_last_real"`
	TokensSinceReal   float64 `json:"tokens_since_real"`
	RequestsSinceReal float64 `json:"requests_since_real"`
	HasBase           bool    `json:"has_base"`
	Limit             float64 `json:"limit"`
	WindowStart       int64   `json:"window_start"`
	WindowEnd         int64   `json:"window_end,omitempty"`
	ResetMode         string  `json:"reset_mode,omitempty"`
	Unit              string  `json:"unit"`
}

type estPlan struct {
	Tiers []estTier `json:"tiers"`
	Level *string   `json:"level"`
}

func parsePlan(raw string) estPlan {
	p := stored[estPlan](raw)
	p.Tiers = orEmpty(p.Tiers)
	return p
}

// currentPlan resets qianfan's calendar tiers that entered a new period; a tier without one is dropped.
func currentPlan(p *Platform, now int64) estPlan {
	plan := parsePlan(p.EstCodingPlan)
	if p.PlatformType != "qianfan_coding" {
		return plan
	}
	date := extraString(p.Extra, "subscription_start_date")
	kept := []estTier{}
	for _, t := range plan.Tiers {
		mode := map[string]string{"weekly_limit": "calendar_week", "monthly": "subscription_month"}[t.Name]
		if mode != "" {
			start, end, ok := billing.CalendarBounds(t.Name, date, now)
			if !ok {
				continue
			}
			legacy := t.WindowEnd == 0 && t.WindowStart >= start && t.WindowStart < end
			if !legacy && (t.WindowStart != start || t.WindowEnd != end) {
				t.EstUtilization, t.UtilAtLastReal, t.RequestsSinceReal, t.TokensSinceReal = 0, 0, 0, 0
			}
			t.ResetMode, t.WindowStart, t.WindowEnd = mode, start, end
		}
		kept = append(kept, t)
	}
	plan.Tiers = kept
	return plan
}

func currentPlanJSON(p *Platform, now int64) string { return string(marshal(currentPlan(p, now))) }

// ---- popover

type currency struct {
	symbol      string
	decimals    int
	rate, cnyUS float64
}

const cnyPerUSD = 6.6675

func displayCurrency(d *db.DB) currency {
	var s struct {
		Code  string         `json:"code"`
		Rates map[string]any `json:"rates"`
	}
	_ = Decode(setting(d, "display", "currency"), &s)
	defs := []struct {
		code, symbol string
		decimals     int
		rate         float64
	}{{"USD", "$", 2, 1}, {"CNY", "¥", 2, cnyPerUSD}, {"EUR", "€", 2, 0.8985}, {"JPY", "JP¥", 0, 158.06},
		{"GBP", "£", 2, 0.7509}, {"HKD", "HK$", 2, 7.8464}, {"CHF", "CHF ", 2, 0.8286}, {"RUB", "₽", 2, 80.6761}}
	rate := func(code string, def float64) float64 {
		if n, ok := s.Rates[code].(json.Number); ok && code != "USD" {
			if r, err := n.Float64(); err == nil && r > 0 {
				return r
			}
		}
		return def
	}
	c := defs[0]
	for _, x := range defs {
		if x.code == s.Code {
			c = x
		}
	}
	return currency{c.symbol, c.decimals, rate(c.code, c.rate), rate("CNY", cnyPerUSD)}
}

func trimZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	return cmp.Or(strings.TrimRight(strings.TrimRight(s, "0"), "."), "0")
}

func (c currency) number(usd float64, decimals int) string {
	if c.decimals == 0 {
		decimals = 0
	}
	return trimZeros(strconv.FormatFloat(usd*c.rate, 'f', decimals, 64))
}

func (c currency) money(usd float64, decimals int) string { return c.symbol + c.number(usd, decimals) }

func (c currency) moneyUnit(usd float64, decimals int, unit string, pos *string) string {
	num := c.number(usd, decimals)
	suffix := unit != ""
	if pos != nil {
		suffix = *pos == "suffix"
	}
	switch {
	case unit != "" && suffix:
		return num + unit
	case unit != "":
		return unit + num
	case !suffix:
		return c.symbol + num
	case strings.HasSuffix(c.symbol, " "):
		return num + " " + strings.TrimRight(c.symbol, " ")
	}
	return num + c.symbol
}

func (c currency) balanceUSD(amount float64, ccy string) float64 {
	if strings.EqualFold(strings.TrimSpace(ccy), "CNY") {
		return amount / c.cnyUS
	}
	return amount
}

//go:embed tray_locales.json
var trayLocales []byte

// trayText returns the lookup of the app language (default en-US).
func trayText(d *db.DB) func(string) string {
	var s struct {
		Locale string `json:"locale"`
	}
	_ = Decode(setting(d, "app", "locale"), &s)
	l := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s.Locale)), "_", "-")
	key := "en-US"
	for k, names := range map[string][]string{"zh-Hans": {"zh-cn", "zh-hans", "zh"}, "ja-JP": {"ja-jp", "ja"}, "fr-FR": {"fr-fr", "fr"},
		"de-DE": {"de-de", "de"}, "ru-RU": {"ru-ru", "ru"}, "ar-SA": {"ar-sa", "ar"}, "es-ES": {"es-es", "es"}} {
		if slices.Contains(names, l) {
			key = k
		}
	}
	var all map[string]map[string]string
	_ = json.Unmarshal(trayLocales, &all)
	return func(k string) string { return all[key][k] }
}

const dash = "—"

var tierCycles = map[string]int64{"five_hour": 5 * 3_600_000, "weekly_limit": 7 * 86_400_000, "seven_day": 7 * 86_400_000, "monthly": 30 * 86_400_000, "mcp_monthly": 30 * 86_400_000}

func deref(s *string, or string) string {
	if s == nil {
		return or
	}
	return *s
}

func countdown(reset, now int64, format string, tr func(string) string) string {
	left := (reset - now + 59_999) / 60_000
	if left <= 0 {
		return ""
	}
	days, hours, minutes := left/1440, left%1440/60, left%60
	n := func(key string, v int64) string {
		return strings.ReplaceAll(tr(key), "{{n}}", strconv.FormatInt(v, 10))
	}
	switch format {
	case "clock":
		s := fmt.Sprintf("%d:%02d", hours, minutes)
		if days > 0 {
			s = n("tray.render.clockDays", days) + s
		}
		return s
	case "compact":
		var b strings.Builder
		for _, p := range []struct {
			v int64
			u string
		}{{days, "d"}, {hours, "h"}, {minutes, "m"}} {
			if p.v > 0 {
				fmt.Fprintf(&b, "%d%s", p.v, p.u)
			}
		}
		return b.String()
	}
	out := ""
	for i, v := range []int64{days, hours, minutes} {
		if v > 0 {
			out += n([]string{"tray.render.countdownDay", "tray.render.countdownHour", "tray.render.countdownMinute"}[i], v)
		}
	}
	return strings.TrimRight(out, " \t\r\n")
}

// platformValue is the text of a platform column.
func platformValue(p *Platform, it TrayItem, todays *PlatformToday, cur currency, ccy string, now int64, tr func(string) string) string {
	plan := currentPlan(p, nowMs())
	left := func(t estTier) string { return fmt.Sprintf("%.0f%%", max(100-t.EstUtilization, 0)) }
	if it.Metrics == nil || len(*it.Metrics) == 0 {
		switch {
		case it.Display == "coding" || len(plan.Tiers) > 0:
			var t estTier
			if len(plan.Tiers) > 0 {
				t = plan.Tiers[0]
			}
			return left(t)
		case p.QuotaSource == "manual":
			var tight *ManualBudget
			for i, b := range p.ManualBudgets {
				if b.Enabled && b.Amount > 0 && (tight == nil || (b.Amount-b.Consumed)/b.Amount < (tight.Amount-tight.Consumed)/tight.Amount) {
					tight = &p.ManualBudgets[i]
				}
			}
			if tight == nil {
				return dash
			}
			rem := max(tight.Amount-tight.Consumed, 0)
			if prefix := map[string]string{"token": "T ", "count": "x "}[tight.Unit]; prefix != "" {
				return prefix + strconv.FormatFloat(rem, 'f', 0, 64)
			}
			return cur.money(rem, 2)
		}
		return cur.money(cur.balanceUSD(p.EstBalanceRemaining, ccy), 2)
	}
	unit := deref(it.Unit, "")
	money := func(usd float64, def int) string {
		if it.Decimals != nil {
			def = int(*it.Decimals)
		}
		return cur.moneyUnit(usd, def, unit, it.UnitPosition)
	}
	tier := func(name string) (estTier, bool) {
		i := slices.IndexFunc(plan.Tiers, func(t estTier) bool { return t.Name == name })
		if i < 0 {
			return estTier{}, false
		}
		return plan.Tiers[i], true
	}
	var parts []string
	for _, m := range *it.Metrics {
		kind, name, named := strings.Cut(m, ":")
		switch {
		case m == "balance":
			parts = append(parts, money(cur.balanceUSD(p.EstBalanceRemaining, ccy), 2))
		case m == "coding" && len(plan.Tiers) > 0:
			parts = append(parts, left(plan.Tiers[0]))
		case named && kind == "coding":
			if t, ok := tier(name); ok {
				parts = append(parts, left(t))
			}
		case m == "today_cost":
			cost := 0.0
			if todays != nil {
				cost = todays.Cost
			}
			parts = append(parts, money(cost, 5))
		case m == "today_tokens":
			var n int64
			if todays != nil {
				n = todays.Tokens
			}
			parts = append(parts, strconv.FormatInt(n, 10)+cmp.Or(unit, " tok"))
		case named && (kind == "reset_time" || kind == "reset_at" || kind == "reset_in"):
			t, ok := tier(name)
			if !ok || t.WindowStart <= 0 {
				continue
			}
			reset := t.WindowEnd
			if reset <= 0 {
				cycle, ok := tierCycles[t.Name]
				if !ok {
					continue
				}
				reset = t.WindowStart + cycle
			}
			if kind == "reset_at" {
				at, n := time.UnixMilli(reset), time.UnixMilli(now)
				layout := "01-02 15:04"
				if at.Format("2006-01-02") == n.Format("2006-01-02") {
					layout = "15:04"
				}
				parts = append(parts, at.Format(layout))
			} else if s := countdown(reset, now, deref(it.ResetFormat, "cn"), tr); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return cmp.Or(strings.Join(parts, " · "), dash)
}

type Entry struct {
	Name  string    `json:"name"`
	Value string    `json:"value"`
	Color TrayColor `json:"color"`
}

type Popover struct {
	Config        PopoverConfig   `json:"config"`
	Entries       []Entry         `json:"entries"`
	TodayStats    TodayStats      `json:"today_stats"`
	PlatformToday []PlatformToday `json:"platform_today"`
	ProxyRunning  bool            `json:"proxy_running"`
	ProxyPort     uint16          `json:"proxy_port"`
}

// lastRouted is the platform of the newest logged request, nil without one.
func lastRouted(d *db.DB) *Platform {
	row, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0), func(s *sql.Selector) {
		// The unary plus keeps SQLite on the created_at index.
		s.Where(sql.ExprP("+" + s.C(proxylog.FieldPlatformID) + " > 0"))
	}).Order(proxylog.ByCreatedAt(sql.OrderDesc())).Select(proxylog.FieldPlatformID).First(db.Bg)
	if err != nil {
		return nil
	}
	ps, err := queryPlatforms(d, live(d, pt.ID(row.PlatformID)))
	if err != nil || len(ps) == 0 {
		return nil
	}
	return &ps[0]
}

func trayEntries(d *db.DB, stats TodayStats) ([]Entry, error) {
	out := []Entry{}
	config, err := TrayConfigGet(d)
	if err != nil {
		return out, nil
	}
	cur, tr, now := displayCurrency(d), trayText(d), nowMs()
	byPlatform, err := TodayByPlatform(d)
	if err != nil {
		byPlatform = nil
	}
	routed := lastRouted(d)
	items := slices.DeleteFunc(slices.Clone(config.Items), func(i TrayItem) bool { return !i.Enabled })
	slices.SortStableFunc(items, func(a, b TrayItem) int { return cmp.Compare(a.Order, b.Order) })
	for _, it := range items {
		var name, value string
		switch it.ItemType {
		case "platform":
			if it.PlatformID == nil {
				continue
			}
			ps, err := queryPlatforms(d, live(d, pt.ID(int64(*it.PlatformID))))
			if err != nil || len(ps) == 0 {
				continue
			}
			var todays *PlatformToday
			if i := slices.IndexFunc(byPlatform, func(s PlatformToday) bool { return s.PlatformID == ps[0].ID }); i >= 0 {
				todays = &byPlatform[i]
			}
			ccy, _ := setting(d, "balance_currency", strconv.FormatUint(ps[0].ID, 10)).(string)
			name, value = ps[0].Name, platformValue(&ps[0], it, todays, cur, ccy, now, tr)
		case "routed_platform":
			name, value = tr("tray.render.routedName"), dash
			if routed != nil {
				value = routed.Name
			}
		case "peak":
			name, value = tr("tray.render.peakName"), tr("tray.render.peakOff")
			if routed != nil && router.InWindow(router.PeakFor(d, routed.PlatformType, routed.Extra), now, "") {
				value = tr("tray.render.peakOn")
			}
		case "today_usage":
			switch deref(it.Metric, "tokens") {
			case "cache_rate":
				name, value = tr("tray.render.cacheName"), fmt.Sprintf("%.0f%%", stats.CacheRate)
			case "cost":
				decimals := 5
				if it.Decimals != nil {
					decimals = int(*it.Decimals)
				}
				name, value = tr("tray.metric.cost"), cur.moneyUnit(stats.Cost, decimals, deref(it.Unit, ""), it.UnitPosition)
			case "requests":
				name, value = tr("tray.metric.requests"), strconv.FormatInt(stats.TotalRequests, 10)
			default:
				name, value = tr("tray.metric.today"), strconv.FormatInt(stats.Tokens, 10)+" tok"
			}
		default:
			continue
		}
		if name == "" && value == "" {
			continue
		}
		out = append(out, Entry{deref(it.Label, name), value, it.Color})
	}
	return out, nil
}

// PopoverData is what the menu bar popover shows.
func PopoverData(d *db.DB) (Popover, error) {
	p := Popover{ProxyRunning: true, ProxyPort: 9890}
	var err error
	if p.TodayStats, err = todayStats(d); err != nil {
		return p, err
	}
	if p.Config, err = PopoverConfigGet(d); err != nil {
		return p, err
	}
	if p.Entries, err = trayEntries(d, p.TodayStats); err != nil {
		return p, err
	}
	if p.PlatformToday, err = TodayByPlatform(d); err != nil {
		return p, err
	}
	var proxy struct {
		Port *uint16 `json:"port"`
	}
	if Decode(setting(d, "proxy", "settings"), &proxy) == nil && proxy.Port != nil {
		p.ProxyPort = *proxy.Port
	}
	return p, nil
}
