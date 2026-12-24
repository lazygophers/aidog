package quota

import (
	"log/slog"

	"github.com/lazygophers/aidog/internal/db"
)

// TierSnapshot is one stored tier of one past query.
type TierSnapshot struct {
	TierName    string   `json:"tier_name"`
	Unit        string   `json:"unit"`
	Utilization float64  `json:"utilization"`
	LimitValue  *float64 `json:"limit_value"`
	Remaining   *float64 `json:"remaining"`
	ResetsAt    string   `json:"resets_at"`
	QueriedAt   int64    `json:"queried_at"`
}

func insertTiers(d *db.DB, platformID int64, r Result) {
	for _, t := range r.CodingPlan.Tiers {
		if t.Name == "" {
			continue
		}
		unit, resets := "tokens", ""
		if t.Unit != nil {
			unit = *t.Unit
		}
		if t.ResetsAt != nil {
			resets = *t.ResetsAt
		}
		if _, err := d.Main.Write.Exec(`INSERT OR IGNORE INTO quota_tier_snapshot
			(platform_id, tier_name, unit, utilization, limit_value, remaining, resets_at, queried_at) VALUES (?,?,?,?,?,?,?,?)`,
			platformID, t.Name, unit, t.Utilization, t.Limit, t.Remaining, resets, r.QueriedAt); err != nil {
			slog.Warn("insert tier snapshots", "platform_id", platformID, "error", err)
			return
		}
	}
}

// TierSnapshots is a platform's history, oldest first.
func TierSnapshots(d *db.DB, platformID uint64) ([]TierSnapshot, error) {
	rows, err := d.Main.Read.Query(`SELECT tier_name, unit, utilization, limit_value, remaining, resets_at, queried_at
		FROM quota_tier_snapshot WHERE platform_id = ? ORDER BY queried_at ASC, id ASC`, int64(platformID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TierSnapshot{}
	for rows.Next() {
		var s TierSnapshot
		if err := rows.Scan(&s.TierName, &s.Unit, &s.Utilization, &s.LimitValue, &s.Remaining, &s.ResetsAt, &s.QueriedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
