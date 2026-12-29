package middleware

import (
	"fmt"
	"log/slog"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/predicate"
	sh "github.com/lazygophers/aidog/internal/db/ent/maindb/statsagghourly"
)

// monthSpend sums this month's cost in scope from the hourly aggregates.
func (e *Engine) monthSpend(at appliesTo) (spent float64, err error) {
	where := []predicate.StatsAggHourly{sh.DeletedAt(0), sh.TimeHourGTE(time.Now().Format("2006-01") + "-01 00:00:00")}
	if len(at.Platforms) > 0 {
		where = append(where, sh.PlatformIDIn(at.Platforms...))
	}
	if len(at.Groups) > 0 {
		where = append(where, sh.GroupKeyIn(at.Groups...))
	}
	if len(at.Models) > 0 {
		where = append(where, sh.ModelIn(at.Models...))
	}
	var rows []struct {
		Spent float64 `sql:"spent"`
	}
	err = e.db.Main.Reader.StatsAggHourly.Query().Where(where...).Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Sum(s, sh.FieldSumEstCost, "spent"))
	}).Scan(db.Bg, &rows)
	if err == nil {
		spent = rows[0].Spent
	}
	return spent, err
}

// Gates reports every budget gate with this month's spend.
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
