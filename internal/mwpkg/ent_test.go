package mwpkg

import (
	"fmt"
	"testing"
	"time"
)

// Rule list, month figures and record paging are held against the SQL they replaced.
func TestListStatsAndPagesMatchSQL(t *testing.T) {
	d := testDB(t)
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := d.Main.Write.Exec(q, args...)
		must(t, err)
	}
	var off int64
	must(t, d.Main.Read.QueryRow("SELECT package_id != '', middleware_rule_id FROM plugin_middleware_rule ORDER BY middleware_rule_id LIMIT 1").Scan(new(bool), &off))
	exec("UPDATE plugin_package SET enabled = 0 WHERE id = (SELECT package_id FROM plugin_middleware_rule WHERE middleware_rule_id = ?)", off)
	exec("INSERT INTO middleware_rule (name, conditions, priority, created_at, updated_at) VALUES ('own', 'x', -1, 0, 0)")
	rules, err := List(d)
	must(t, err)
	var got []string
	for _, r := range rules {
		got = append(got, fmt.Sprint(r.ID, r.IsPlugin, r.Failed))
	}
	rows, err := d.Main.Read.Query(`SELECT id, EXISTS (SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id), name = 'own'
		FROM middleware_rule WHERE NOT EXISTS (SELECT 1 FROM plugin_middleware_rule pm JOIN plugin_package p ON p.id = pm.package_id
			WHERE pm.middleware_rule_id = middleware_rule.id AND p.enabled = 0) ORDER BY priority ASC, id ASC`)
	must(t, err)
	var want []string
	for rows.Next() {
		var id int64
		var plugin, own bool
		must(t, rows.Scan(&id, &plugin, &own))
		want = append(want, fmt.Sprint(id, plugin, own))
	}
	must(t, rows.Close())
	if len(want) == 0 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("list: got %v, want %v", got, want)
	}

	now := time.Now()
	for i, r := range [][4]any{{"mw", "", now.UnixMilli(), 0}, {"", "", now.UnixMilli(), 0}, {"router", "", now.UnixMilli(), 0},
		{"mw", "observe", now.UnixMilli(), 0}, {"mw", "", 1, 0}, {"mw", "", now.UnixMilli(), 5}} {
		_, err := d.Log.Write.Exec("INSERT INTO proxy_log (id, blocked_by, blocked_reason, created_at, deleted_at) VALUES (?,?,?,?,?)", fmt.Sprint(i), r[0], r[1], r[2], r[3])
		must(t, err)
	}
	for i, m := range [][2]int64{{5, 100}, {9, 100}, {9, 100}, {1, -100}} {
		_, err := d.Redaction.Exec("INSERT INTO redaction_mapping (id, digest, original, placeholder, last_used_at, expires_at) VALUES (?,?,?,?,?,?)",
			i+1, []byte{byte(i)}, "o", fmt.Sprint("p", i), m[0], now.Unix()+m[1])
		must(t, err)
	}
	for i, h := range []int{2, 7, 7} {
		_, err := d.Redaction.Exec("INSERT INTO middleware_hit_stat (rule_id, month, rule_name, hits) VALUES (?,?,'n',?)", 3-i, now.Format("2006-01"), h)
		must(t, err)
	}
	stats, err := MonthStats(d)
	must(t, err)
	if stats.MonthHits != 16 || stats.MonthBlocked != 1 || stats.ActivePlaceholders != 3 {
		t.Errorf("stats %+v", stats)
	}
	hits, err := RuleHits(d)
	must(t, err)
	if fmt.Sprint(hits[0].RuleID, hits[1].RuleID, hits[2].RuleID) != "1 2 3" {
		t.Error("hits", hits)
	}
	page, err := mappings(d, 1, 5)
	must(t, err)
	var ids []int64
	for _, m := range page {
		ids = append(ids, m.ID)
	}
	if fmt.Sprint(ids) != "[2 1]" {
		t.Error("page", ids)
	}
}
