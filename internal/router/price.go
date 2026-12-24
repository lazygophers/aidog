package router

import (
	"encoding/json"
	"slices"

	"github.com/lazygophers/aidog/internal/db"
)

// PeakFor is the platform's peak windows: its own, else the preset's, with the holiday
// calendar filled in (peak.rs::peak_for).
func PeakFor(d *db.DB, platformType, extra string) []Window {
	var x struct {
		Peak     []Window `json:"peak"`
		Calendar any      `json:"holiday_calendar"`
	}
	if json.Unmarshal([]byte(extra), &x) != nil {
		x.Peak, x.Calendar = nil, nil
	}
	p := readPreset(d, platformType)
	ws := slices.Clone(x.Peak)
	if len(ws) == 0 {
		ws = slices.Clone(p.Peak)
	}
	code, _ := x.Calendar.(string)
	if code == "" {
		code = p.Calendar
	}
	injectCalendar(ws, code)
	return ws
}

// InWindow reports whether a window is in force for model ("" matches every model).
func InWindow(ws []Window, ms int64, model string) bool { return inWindow(ws, ms, model) }

// Multiplier is the factor of the first window in force, 1 outside of all.
func Multiplier(ws []Window, ms int64, model string) float64 { return multiplier(ws, ms, model) }

// HasQuotaWindows reports whether extra configures an enabled quota window.
func HasQuotaWindows(extra string) bool { return len(parseQuota(extra)) > 0 }
