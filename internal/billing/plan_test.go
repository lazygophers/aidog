package billing

import (
	"testing"
	"time"
)

func ts(t *testing.T, s string) int64 {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at.UnixMilli()
}

// Cases of Rust estimate/test_algo.rs and calendar.rs.
func TestCodingPlanRulesMatchRust(t *testing.T) {
	peak := ts(t, "2026-11-23T14:00:00+08:00")
	u := Usage{Input: 10_000, Output: 1_000, CacheRead: 20_000}
	for _, c := range []struct {
		model string
		u     Usage
		at    int64
		want  float64
	}{
		{"glm-5.3", u, peak, 12.7},
		{"glm-5.3", u, ts(t, "2026-11-23T13:59:00+08:00"), 6.35},
		{"glm-5.3", u, ts(t, "2026-11-28T15:00:00+08:00"), 6.35},
		{"glm-5.3-flash", u, peak, 4.22},
		{"glm-5.4", u, peak, 8.4},
		{"glm-4.7", u, peak, 0},
		{"glm-5.3", Usage{Input: 10_000, CacheWrite: 10_000}, peak, 13.8},
	} {
		got, ok := glmPoints("glm_coding", c.model, c.u, c.at)
		check(t, c.model, got, c.want)
		check(t, "glm", ok, true)
	}
	_, ok := glmPoints("deepseek", "glm-5.3", u, peak)
	check(t, "not glm", ok, false)

	bounds := func(name, sub, now, start, end string) {
		s, e, ok := calendarBounds(name, sub, ts(t, now))
		check(t, name+" ok", ok, true)
		check(t, name+" start", s, ts(t, start))
		check(t, name+" end", e, ts(t, end))
	}
	bounds("weekly_limit", "", "2026-11-30T00:00:00+08:00", "2026-11-30T00:00:00+08:00", "2026-12-07T00:00:00+08:00")
	bounds("monthly", "2026-01-31", "2026-02-28T00:00:00+08:00", "2026-02-28T00:00:00+08:00", "2026-03-31T00:00:00+08:00")
	bounds("monthly", "2026-01-31", "2026-03-01T00:00:00+08:00", "2026-02-28T00:00:00+08:00", "2026-03-31T00:00:00+08:00")
	_, _, ok = calendarBounds("monthly", "", peak)
	check(t, "no date", ok, false)

	legacy := tier{Name: "weekly_limit", Util: 42, WindowStart: ts(t, "2026-02-24T12:00:00+08:00")}
	check(t, "kept", refreshCalendar(&legacy, "", ts(t, "2026-02-28T12:00:00+08:00")), true)
	check(t, "usage kept", legacy.Util, 42.0)
	old := tier{Name: "weekly_limit", Util: 75, WindowStart: 1}
	refreshCalendar(&old, "", peak)
	check(t, "reset", old.Util, 0.0)

	mcp := tier{Name: "mcp_monthly", Util: 5, HasBase: true, Limit: 1000}
	mcp.add(2_000_000)
	check(t, "mcp not by tokens", mcp.Util, 5.0)
	fitted := tier{Name: "five_hour", Util: 30, UtilAtReal: 30, PerRequest: 0.5, RequestsSince: 3, Unit: "prompt_count"}
	fitted.add(999_999)
	check(t, "per request fit", fitted.Util, 32.0)
}
