package quota

import (
	"log/slog"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	qts "github.com/lazygophers/aidog/internal/db/ent/maindb/quotatiersnapshot"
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
		if _, err := db.Inserted(d.Main.Writer.QuotaTierSnapshot.Create().SetPlatformID(platformID).SetTierName(t.Name).SetUnit(unit).
			SetUtilization(t.Utilization).SetNillableLimitValue(t.Limit).SetNillableRemaining(t.Remaining).SetResetsAt(resets).
			SetQueriedAt(r.QueriedAt).OnConflict(sql.DoNothing()).Exec(db.Bg)); err != nil {
			slog.Warn("insert tier snapshots", "platform_id", platformID, "error", err)
			return
		}
	}
}

// TierSnapshots is a platform's history, oldest first.
func TierSnapshots(d *db.DB, platformID uint64) ([]TierSnapshot, error) {
	rows, err := d.Main.Reader.QuotaTierSnapshot.Query().Where(qts.PlatformID(int64(platformID))).
		Order(qts.ByQueriedAt(), qts.ByID()).All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := []TierSnapshot{}
	for _, r := range rows {
		out = append(out, TierSnapshot{TierName: r.TierName, Unit: r.Unit, Utilization: r.Utilization, LimitValue: r.LimitValue,
			Remaining: r.Remaining, ResetsAt: r.ResetsAt, QueriedAt: r.QueriedAt})
	}
	return out, nil
}
