package middleware

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
)

// monthSpend sums this month's cost in scope from the hourly aggregates.
func (e *Engine) monthSpend(at appliesTo) (spent float64, err error) {
	q := "SELECT COALESCE(SUM(sum_est_cost), 0.0) FROM stats_agg_hourly WHERE deleted_at = 0 AND time_hour >= ?"
	args := []any{time.Now().Format("2006-01") + "-01 00:00:00"}
	in := func(column string, values []any) {
		if len(values) > 0 {
			q += " AND " + column + " IN (?" + strings.Repeat(", ?", len(values)-1) + ")"
			args = append(args, values...)
		}
	}
	in("platform_id", anys(at.Platforms))
	in("group_key", anys(at.Groups))
	in("model", anys(at.Models))
	err = e.db.Main.Read.QueryRow(q, args...).Scan(&spent)
	return spent, err
}

func anys[T any](l []T) []any {
	out := make([]any, len(l))
	for i, v := range l {
		out[i] = v
	}
	return out
}

// Gates reports every budget gate with this month's spend (Rust budget_states).
func Gates(d *db.DB, f func(id int64, name string, budget, spent float64)) {
	rules, _ := readRules(d)
	for _, r := range rules {
		for _, a := range r.actions {
			if a.Kind == "budget_gate" && a.Params.BudgetUSD > 0 {
				spent, _ := (&Engine{db: d}).monthSpend(r.applies)
				f(r.id, r.name, a.Params.BudgetUSD, spent)
			}
		}
	}
}

// Budget refuses the request when a monthly budget gate is used up. s.Platform 0 is the group stage.
func (e *Engine) Budget(req *convert.Request, s Scope, headers string) *Block {
	m := mountGroup
	if s.Platform != 0 {
		m = mountPlatform
	}
	var v *view
	for _, r := range e.phase(false, m, s) {
		for _, a := range r.actions {
			if a.Kind != "budget_gate" || a.Params.BudgetUSD <= 0 {
				continue
			}
			if v == nil {
				v = &view{reqText: requestText(req), reqHeaders: headers, model: s.Model}
			}
			if !r.conditions.eval(v) {
				continue
			}
			spent, err := e.monthSpend(r.applies)
			if err != nil {
				slog.Warn("middleware budget: spend query failed, fail-open", "rule", r.id, "error", err)
				continue
			}
			if spent >= a.Params.BudgetUSD {
				return &Block{r.label(), fmt.Sprintf("budget_exceeded: spent $%.4f of $%.2f monthly budget", spent, a.Params.BudgetUSD)}
			}
		}
	}
	return nil
}
