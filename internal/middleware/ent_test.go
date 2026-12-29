package middleware

import (
	"fmt"
	"testing"
	"time"
)

// The budget sum and the rule list are held against the SQL they replaced.
func TestSpendAndRuleOrderMatchSQL(t *testing.T) {
	d := cacheDB(t)
	month := time.Now().Format("2006-01") + "-01 00:00:00"
	sqlExec(t, d.Main.Write, "DELETE FROM stats_agg_hourly")
	sqlExec(t, d.Main.Write, `INSERT INTO stats_agg_hourly (time_hour, platform_id, group_key, model, sum_est_cost, deleted_at) VALUES
		(?1, 1, 'g', 'm', 1, 0), (?1, 2, 'g', 'm', 2, 0), (?1, 1, 'h', 'm', 4, 0), (?1, 1, 'g', 'n', 8, 0), (?1, 1, 'g', 'o', 16, 7),
		('2000-01-01 00:00:00', 1, 'g', 'm', 32, 0)`, month)
	e := &Engine{db: d}
	for _, c := range []struct {
		at   appliesTo
		want float64
	}{
		{appliesTo{}, 15}, {appliesTo{Platforms: []int64{1}}, 13}, {appliesTo{Groups: []string{"g"}}, 11},
		{appliesTo{Platforms: []int64{1}, Groups: []string{"g"}, Models: []string{"m", "n"}}, 9}, {appliesTo{Models: []string{"x"}}, 0},
	} {
		got, err := e.monthSpend(c.at)
		if err != nil || got != c.want {
			t.Errorf("%+v: got %v %v, want %v", c.at, got, err, c.want)
		}
	}

	sqlExec(t, d.Main.Write, "DELETE FROM middleware_rule")
	leaf := `{"kind":"leaf","target":"model","match_type":"exact","pattern":"m"}`
	for i, r := range []struct{ priority, enabled, failed int }{{2, 1, 0}, {1, 1, 0}, {1, 1, 0}, {0, 0, 0}, {0, 1, 1}, {0, 1, 0}, {0, 1, 0}} {
		sqlExec(t, d.Main.Write, "INSERT INTO middleware_rule (id, name, conditions, priority, enabled, failed, created_at, updated_at) VALUES (?,?,?,?,?,?,0,0)",
			i+1, fmt.Sprint(i+1), leaf, r.priority, r.enabled, r.failed)
	}
	sqlExec(t, d.Main.Write, "INSERT INTO plugin_package (id, enabled) VALUES ('off', 0), ('on', 1)")
	sqlExec(t, d.Main.Write, "INSERT INTO plugin_middleware_rule (package_id, entry_id, rule_key, middleware_rule_id) VALUES ('off','e','a',6), ('on','e','b',7)")
	rules, ok := readRules(d)
	var got []int64
	for _, r := range rules {
		got = append(got, r.id)
	}
	if !ok || fmt.Sprint(got) != "[7 2 3 1]" {
		t.Error("rules", ok, got)
	}
}
