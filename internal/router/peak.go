package router

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // zone names must resolve on every platform, as chrono-tz does
)

// Generated from src-tauri/defaults/holidays/*.json (code -> {extends, years}).
//
//go:embed holidays.json
var holidaysJSON []byte

type holidayYear struct{ Holidays, Workdays []string }

type calendar struct {
	Extends string
	Years   map[string]holidayYear
}

var calendars = sync.OnceValue(func() map[string]calendar {
	m := map[string]calendar{}
	_ = json.Unmarshal(holidaysJSON, &m)
	return m
})

// isWorkday answers from the calendar and its parents; known is false for a missing code or date.
func isWorkday(code, date string) (workday, known bool) {
	if len(date) < 4 {
		return false, false
	}
	holiday, seen := false, map[string]bool{}
	for code != "" && !seen[code] {
		seen[code] = true
		c, ok := calendars()[code]
		if !ok {
			break
		}
		y := c.Years[date[:4]]
		if slices.Contains(y.Workdays, date) {
			return true, true
		}
		holiday = holiday || slices.Contains(y.Holidays, date)
		code = c.Extends
	}
	return false, holiday
}

// Window is a time window of peak / time_windows / rate-limit rules.
type Window struct {
	StartHour   int      `json:"start_hour"`
	EndHour     int      `json:"end_hour"`
	Multiplier  float64  `json:"multiplier"`
	Days        []int    `json:"days_of_week"`
	StartMinute int      `json:"start_minute"`
	EndMinute   int      `json:"end_minute"`
	DaysOfMonth []int    `json:"days_of_month"`
	DayType     string   `json:"day_type"`
	Calendar    string   `json:"holiday_calendar"`
	Timezone    string   `json:"timezone"`
	Models      []string `json:"models"`
	StartAt     *int64   `json:"start_at"`
	EndAt       *int64   `json:"end_at"`
}

var zones sync.Map

func wall(ms int64, tz string) time.Time {
	t := time.UnixMilli(ms).UTC()
	if tz == "" {
		return t
	}
	if z, ok := zones.Load(tz); ok {
		return t.In(z.(*time.Location))
	}
	z, err := time.LoadLocation(tz)
	if err != nil {
		return t // a bad zone name falls back to UTC
	}
	zones.Store(tz, z)
	return t.In(z)
}

func modelMatch(pattern, model string) bool {
	if p, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(model, p)
	}
	return pattern == model
}

// hit tests the clock part of a window.
func (w *Window) hit(ms int64) bool {
	t := wall(ms, w.Timezone)
	weekday := int(t.Weekday())
	if w.DayType != "" {
		workday := weekday >= 1 && weekday <= 5
		if w.Calendar != "" {
			if v, ok := isWorkday(w.Calendar, t.Format("2006-01-02")); ok {
				workday = v
			}
		}
		if (w.DayType == "workday") != workday {
			return false
		}
	} else if w.Days != nil && !slices.Contains(w.Days, weekday) {
		return false
	}
	if w.DaysOfMonth != nil && !slices.Contains(w.DaysOfMonth, t.Day()) {
		return false
	}
	now := t.Hour()*60 + t.Minute()
	start := w.StartHour*60 + min(max(w.StartMinute, 0), 59)
	end := w.EndHour*60 + min(max(w.EndMinute, 0), 59)
	if end > start {
		return now >= start && now < end
	}
	return now >= start || now < end
}

// match returns the first window in force for model ("" matches every scope).
func match(ws []Window, ms int64, model string) *Window {
	sec := ms / 1000
	for i := range ws {
		w := &ws[i]
		if w.StartAt != nil && sec < *w.StartAt || w.EndAt != nil && sec >= *w.EndAt || !w.hit(ms) {
			continue
		}
		if model != "" && w.Models != nil && !slices.ContainsFunc(w.Models, func(p string) bool { return modelMatch(p, model) }) {
			continue
		}
		return w
	}
	return nil
}

func inWindow(ws []Window, ms int64, model string) bool { return match(ws, ms, model) != nil }

func multiplier(ws []Window, ms int64, model string) float64 {
	if w := match(ws, ms, model); w != nil {
		return w.Multiplier
	}
	return 1
}

func injectCalendar(ws []Window, code string) {
	for i := range ws {
		if ws[i].Calendar == "" {
			ws[i].Calendar = code
		}
	}
}

// timeRule is one entry of extra.time_windows.
type timeRule struct {
	windows []Window
	models  Models
	// disabled is the rule's own built-in slot switch list.
	disabled []string
}

func parseTimeRules(raw []any, calendarCode string) []timeRule {
	var out []timeRule
	for _, item := range raw {
		o, _ := item.(map[string]any)
		if o == nil || o["windows"] == nil || o["models"] == nil || o["enabled"] == false {
			continue
		}
		var r timeRule
		b, _ := json.Marshal(o["models"])
		if json.Unmarshal(b, &r.models) != nil {
			continue
		}
		ws, _ := o["windows"].([]any)
		for _, w := range ws {
			var win Window
			b, _ := json.Marshal(w)
			m, _ := w.(map[string]any)
			if m == nil || m["start_hour"] == nil || m["end_hour"] == nil || json.Unmarshal(b, &win) != nil {
				continue
			}
			// Time rules take no model scope or validity period.
			win.Models, win.StartAt, win.EndAt = nil, nil, nil
			r.windows = append(r.windows, win)
		}
		injectCalendar(r.windows, calendarCode)
		d, _ := o["disabled_slots"].([]any)
		r.disabled = strs(d)
		out = append(out, r)
	}
	return out
}

func matchedRule(rules []timeRule, ms int64) *timeRule {
	for i := range rules {
		for j := range rules[i].windows {
			if rules[i].windows[j].hit(ms) {
				return &rules[i]
			}
		}
	}
	return nil
}

func resolveTime(rules []timeRule, def Models, ms int64) Models {
	if r := matchedRule(rules, ms); r != nil {
		return r.models
	}
	return def
}
