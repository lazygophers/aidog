package rest4

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest"
)

// Port of Rust menubar_state.rs and the layout half of tray_render.rs; the values themselves are
// the popover's (platform.PopoverData), which Rust also takes from the same layout.

// TrayColumn is one column of the menu bar title.
type TrayColumn struct {
	Name      string             `json:"name"`
	Value     string             `json:"value"`
	Color     platform.TrayColor `json:"color"`
	Level     *string            `json:"level"`
	FontSize  float64            `json:"font_size"`
	TwoLine   bool               `json:"two_line"`
	Align     string             `json:"align"`
	AlignRow2 *string            `json:"align_row2"`
}

// TrayLayout is the columns and the separators around them; Gaps[i] sits between column i and i+1.
type TrayLayout struct {
	Columns  []TrayColumn `json:"columns"`
	Gaps     []*string    `json:"gaps"`
	LeadGap  *string      `json:"lead_gap"`
	TrailGap *string      `json:"trail_gap"`
}

// MenuBarState is menu_bar_state: everything one render of the menu bar needs.
type MenuBarState struct {
	Layout       TrayLayout `json:"layout"`
	Separator    string     `json:"separator"`
	StatusText   string     `json:"status_text"`
	QuotaText    *string    `json:"quota_text"`
	ProxyRunning bool       `json:"proxy_running"`
}

// MenuBar collects the state; running is whether the proxy listens.
func MenuBar(d *db.DB, running bool) MenuBarState {
	port := uint16(9890)
	if s, err := rest.Proxy(d); err == nil {
		port = s.Port
	}
	s := MenuBarState{Separator: "  ", StatusText: "○ Proxy Stopped", ProxyRunning: running,
		Layout: TrayLayout{Columns: []TrayColumn{}, Gaps: []*string{}}}
	if running {
		s.StatusText = fmt.Sprintf("● Proxy Running :%d", port)
	}
	config, err := platform.TrayConfigGet(d)
	if err != nil {
		return s
	}
	s.Separator = config.Separator
	s.Layout = layout(d, config)
	if len(s.Layout.Columns) > 0 {
		var texts []string
		for i, c := range s.Layout.Columns {
			if i > 0 {
				texts = append(texts, " ")
			}
			texts = append(texts, c.Name+" "+c.Value)
		}
		text := strings.Join(texts, s.Separator)
		s.QuotaText = &text
	}
	return s
}

func layout(d *db.DB, config platform.TrayConfig) TrayLayout {
	l := TrayLayout{Columns: []TrayColumn{}, Gaps: []*string{}}
	data, err := platform.PopoverData(d)
	if err != nil {
		return l
	}
	entries := data.Entries
	items := slices.DeleteFunc(slices.Clone(config.Items), func(i platform.TrayItem) bool { return !i.Enabled })
	slices.SortStableFunc(items, func(a, b platform.TrayItem) int { return cmp.Compare(a.Order, b.Order) })
	var pending *string
	for _, it := range items {
		var p *platform.Platform
		switch it.ItemType {
		case "separator":
			sep := "·"
			if slices.Contains([]string{"|", "｜", "·", "-"}, it.Display) {
				sep = it.Display
			}
			pending = &sep
			continue
		case "platform":
			if it.PlatformID == nil {
				continue
			}
			if p, err = platform.Get(d, *it.PlatformID); err != nil || p == nil {
				continue
			}
		case "routed_platform", "peak", "today_usage":
		default:
			continue
		}
		// One entry per item that survives the checks above, in the same order.
		if len(entries) == 0 {
			break
		}
		e := entries[0]
		entries = entries[1:]
		c := TrayColumn{Name: e.Name, Value: e.Value, Color: it.Color, FontSize: it.FontSize, TwoLine: it.LineMode == "two", Align: it.Align, AlignRow2: it.AlignRow2}
		if p != nil && it.Color.Mode == "auto" {
			c.Level = itemLevel(p, it, daysRemaining(d, p), time.Now().UnixMilli())
		}
		if len(l.Columns) == 0 {
			l.LeadGap = pending
		} else {
			l.Gaps = append(l.Gaps, pending)
		}
		pending = nil
		l.Columns = append(l.Columns, c)
	}
	if len(l.Columns) > 0 {
		l.TrailGap = pending
	}
	return l
}

// daysRemaining is balance / recent hourly spend / 24, nil without either.
func daysRemaining(d *db.DB, p *platform.Platform) *float64 {
	manual := 0.0
	for _, b := range p.ManualBudgets {
		if b.Enabled && b.Kind == "total" {
			manual += b.Amount - b.Consumed
		}
	}
	balance := max(p.EstBalanceRemaining, manual)
	rate, ok := platform.HourlyRate(d, p.ID)
	if !ok || rate <= 0 || balance <= 0 {
		return nil
	}
	days := balance / rate / 24
	return &days
}

var tierCycles = map[string]int64{"five_hour": 5 * 3_600_000, "weekly_limit": 7 * 86_400_000, "seven_day": 7 * 86_400_000, "mcp_monthly": 30 * 86_400_000}

// paceLevel compares the used share of a coding window with its elapsed share.
func paceLevel(name string, used float64, start, end, now int64) string {
	cycle := end - start
	if end <= start || start <= 0 {
		cycle = tierCycles[name]
	}
	switch {
	case cycle <= 0 || start <= 0 || math.IsNaN(used) || math.IsInf(used, 0) || used < 0:
		return ""
	case used >= 100:
		return "red"
	}
	elapsed := min(max(float64(now-start)/float64(cycle)*100, 0), 100)
	switch delta := used - elapsed; {
	case delta > 3:
		return "red"
	case delta >= -3:
		return "yellow"
	}
	return "green"
}

var severity = map[string]int{"red": 3, "yellow": 2, "green": 1}

// itemLevel is the worst usage level of a platform column, nil when none can be judged.
func itemLevel(p *platform.Platform, it platform.TrayItem, days *float64, now int64) *string {
	plan := platform.CurrentPlan(p, time.Now().UnixMilli())
	coding := func(name string) string {
		for _, t := range plan.Tiers {
			if name == "" || t.Name == name {
				return paceLevel(t.Name, t.EstUtilization, t.WindowStart, t.WindowEnd, now)
			}
		}
		return ""
	}
	levelOf := func(metric string) string {
		name, named := strings.CutPrefix(metric, "coding:")
		switch {
		case metric == "balance" && p.QuotaSource != "manual" && days != nil:
			if l := platform.BalanceLevel(*days); l != "neutral" {
				return l
			}
		case metric == "coding":
			return coding("")
		case named && name != "":
			return coding(name)
		}
		return ""
	}
	var metrics []string
	switch {
	case it.Metrics != nil && len(*it.Metrics) > 0:
		metrics = *it.Metrics
	case it.Display == "coding" || len(plan.Tiers) > 0:
		metrics = []string{"coding"}
	default:
		metrics = []string{"balance"}
	}
	worst := ""
	for _, m := range metrics {
		if l := levelOf(m); severity[l] > severity[worst] {
			worst = l
		}
	}
	if worst == "" {
		return nil
	}
	return &worst
}
