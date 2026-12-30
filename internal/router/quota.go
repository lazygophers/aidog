package router

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb"
	qw "github.com/lazygophers/aidog/internal/db/ent/platformdb/quotawindowusage"
)

type quotaWindow struct {
	Enabled *bool    `json:"enabled"`
	Mode    string   `json:"reset_mode"`
	Window  float64  `json:"window"`
	Tokens  *float64 `json:"budget_tokens"`
	USD     *float64 `json:"budget_usd"`
	Count   *float64 `json:"budget_count"`
}

func (w quotaWindow) budget() (kind string, limit float64) {
	switch {
	case w.Tokens != nil:
		return "tokens", *w.Tokens
	case w.USD != nil:
		return "usd", *w.USD
	case w.Count != nil:
		return "count", *w.Count
	}
	return "", 0
}

func (w quotaWindow) key() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	kind, limit := w.budget()
	return f(w.Window) + "|" + kind + "|" + f(limit)
}

// parseQuota returns the enabled, well-formed windows of a platform's extra.
func parseQuota(extra string) []quotaWindow {
	var root struct {
		Windows []json.RawMessage `json:"quota_windows"`
	}
	if json.Unmarshal([]byte(extra), &root) != nil {
		return nil
	}
	var out []quotaWindow
	for _, raw := range root.Windows {
		var w quotaWindow
		if json.Unmarshal(raw, &w) != nil || w.Enabled != nil && !*w.Enabled || w.Window <= 0 {
			continue
		}
		if _, limit := w.budget(); limit > 0 {
			out = append(out, w)
		}
	}
	return out
}

type usageRow struct {
	start    int64
	consumed float64
}

// current applies the reset rule to a stored row, giving the live window start and usage.
func (w quotaWindow) current(row usageRow, now int64) (int64, float64) {
	switch w.Mode {
	case "calendar_day":
		if day := dayStart(now); row.start != day {
			return day, 0
		}
	case "calendar_hour":
		if hour := now - now%3_600_000; row.start != hour {
			return hour, 0
		}
	default:
		if ms := int64(w.Window * 1000); row.start <= 0 || ms > 0 && now-row.start >= ms {
			return now, 0
		}
	}
	return row.start, row.consumed
}

func dayStart(now int64) int64 {
	t := time.UnixMilli(now)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
}

func (w quotaWindow) end(start, now int64) int64 {
	var end int64
	switch w.Mode {
	case "calendar_day":
		end = dayStart(now) + 86_400_000
	case "calendar_hour":
		end = now - now%3_600_000 + 3_600_000
	default:
		end = start + int64(w.Window*1000)
	}
	return max(end, now+1000)
}

// exhaustedUntil is the earliest reset among used-up windows, 0 when none is.
func exhaustedUntil(ws []quotaWindow, rows map[string]usageRow, now int64) int64 {
	var at int64
	for _, w := range ws {
		start, used := w.current(rows[w.key()], now)
		if _, limit := w.budget(); used >= limit {
			if end := w.end(start, now); at == 0 || end < at {
				at = end
			}
		}
	}
	return at
}

func usageRows(c *platformdb.QuotaWindowUsageClient, platform int64) (map[string]usageRow, error) {
	rows, err := c.Query().Where(qw.PlatformID(platform)).All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := map[string]usageRow{}
	for _, r := range rows {
		out[r.WindowKey] = usageRow{start: r.WindowStartAt, consumed: r.Consumed}
	}
	return out, nil
}

// settleQuota updates the windows of one platform under the single platform.db writer.
func settleQuota(d *db.DB, platform int64, ws []quotaWindow, now int64,
	f func(w quotaWindow, start int64, used float64) (next float64, write, stop bool)) error {
	tx, err := d.Platform.Writer.Tx(db.Bg)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := usageRows(tx.QuotaWindowUsage, platform)
	if err != nil {
		return err
	}
	for _, w := range ws {
		start, used := w.current(rows[w.key()], now)
		next, write, stop := f(w, start, used)
		if stop {
			return nil // nothing of a refused attempt is written
		}
		if !write {
			continue
		}
		if err := tx.QuotaWindowUsage.Create().SetPlatformID(platform).SetWindowKey(w.key()).SetWindowStartAt(start).SetConsumed(next).
			OnConflictColumns(qw.FieldPlatformID, qw.FieldWindowKey).Update(func(u *platformdb.QuotaWindowUsageUpsert) {
			u.UpdateWindowStartAt().UpdateConsumed()
		}).Exec(db.Bg); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// reserve takes one call from the count windows; a non-zero result is when a full window resets.
func reserve(d *db.DB, platform int64, extra string, now int64) int64 {
	ws := parseQuota(extra)
	if len(ws) == 0 {
		return 0
	}
	var blocked int64
	err := settleQuota(d, platform, ws, now, func(w quotaWindow, start int64, used float64) (float64, bool, bool) {
		kind, limit := w.budget()
		if used >= limit {
			blocked = w.end(start, now)
			return 0, false, true
		}
		if kind == "count" {
			used++
		}
		return used, true, false
	})
	if err != nil {
		slog.Warn("quota gate, letting the call through", "error", err)
		return 0
	}
	return blocked
}

// RecordUsage adds a successful response to the token and money windows.
func (s *State) RecordUsage(platform int64, extra string, tokens, usd float64) {
	ws := parseQuota(extra)
	delta := func(w quotaWindow) float64 {
		switch kind, _ := w.budget(); kind {
		case "tokens":
			return tokens
		case "usd":
			return usd
		}
		return 0
	}
	if !slices.ContainsFunc(ws, func(w quotaWindow) bool { return delta(w) > 0 }) {
		return
	}
	err := settleQuota(s.d, platform, ws, s.Now(), func(w quotaWindow, _ int64, used float64) (float64, bool, bool) {
		return used + delta(w), delta(w) > 0, false
	})
	if err != nil {
		slog.Warn("record quota usage", "error", err)
	}
}

func WindowLevels(d *db.DB, platform int64, extra string, now int64, f func(key, kind, mode string, used, limit float64, resets int64)) error { // live state per window
	rows, err := usageRows(d.Platform.Reader.QuotaWindowUsage, platform)
	for _, w := range parseQuota(extra) {
		kind, limit := w.budget()
		start, used := w.current(rows[w.key()], now)
		f(w.key(), kind, w.Mode, used, limit, w.end(start, now))
	}
	return err
}
