package platform

import (
	"fmt"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// Each rewritten query is held against the SQL it replaced.

func sqlRows(t *testing.T, h db.Handle, q string, a ...any) []string {
	t.Helper()
	rows, err := h.Read.Query(q, a...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(v...))
	}
	return out
}

func exec(t *testing.T, h db.Handle, q string, a ...any) {
	t.Helper()
	if _, err := h.Write.Exec(q, a...); err != nil {
		t.Fatal(err)
	}
}

func TestStatsMatchSQL(t *testing.T) {
	d := testDB(t)
	a := newPlatform(t, d, "a", "")
	eq(t, "empty today", ok0(Today(d))(t), TodayStats{})
	eq(t, "empty by platform", ok0(TodayByPlatform(d))(t), []PlatformToday{})
	now := time.Now()
	for i, r := range []struct {
		hour              string
		platform, deleted int64
		in, out           int64
		cost              float64
	}{
		{today(), 1, 0, 10, 1, 0.5}, {now.Format(hourKey), 1, 0, 5, 5, 0.25}, {today(), 2, 0, 100, 0, 0.75},
		{today(), 3, 0, 7, 0, 0.75}, {today(), 4, 1, 999, 0, 9}, {now.AddDate(0, 0, -2).Format(hourKey), 1, 0, 50, 0, 2},
		{now.AddDate(0, 0, -30).Format(hourKey), 1, 0, 50, 0, 100}, {today(), -1, 0, 1, 0, 0},
	} {
		exec(t, d.Main.Handle, "INSERT INTO stats_agg_hourly (time_hour, model, platform_id, deleted_at, sum_input_tokens, sum_output_tokens, sum_cache_tokens, request_count, sum_est_cost) VALUES (?,?,?,?,?,?,3,2,?)",
			r.hour, fmt.Sprint(i), r.platform, r.deleted, r.in, r.out, r.cost)
	}
	got := ok0(Today(d))(t)
	eq(t, "today", []string{fmt.Sprint(got.InputTokens, got.OutputTokens, got.CacheTokens, got.TotalRequests, got.Cost)},
		[]string{fmt.Sprint(anys(t, d, "SELECT COALESCE(SUM(sum_input_tokens),0), COALESCE(SUM(sum_output_tokens),0), COALESCE(SUM(sum_cache_tokens),0), COALESCE(SUM(request_count),0), COALESCE(SUM(sum_est_cost),0.0) FROM stats_agg_hourly WHERE time_hour >= ? AND deleted_at = 0", today())...)})
	by := []string{}
	for _, p := range ok0(TodayByPlatform(d))(t) {
		by = append(by, fmt.Sprint(max(int64(p.PlatformID), 0), p.Tokens, p.Cost, p.Requests))
	}
	eq(t, "by platform", by, sqlRows(t, d.Main.Handle, "SELECT MAX(platform_id,0), COALESCE(SUM(sum_input_tokens + sum_output_tokens),0) AS tokens, COALESCE(SUM(sum_est_cost),0.0) AS cost, COALESCE(SUM(request_count),0) FROM stats_agg_hourly WHERE time_hour >= ? AND deleted_at = 0 GROUP BY platform_id ORDER BY cost DESC, tokens DESC", today()))
	since := now.AddDate(0, 0, -3).UnixMilli()
	eq(t, "cost since", []string{fmt.Sprint(costSince(d, a.ID, since))}, sqlRows(t, d.Main.Handle, "SELECT COALESCE(SUM(sum_est_cost),0.0) FROM stats_agg_hourly WHERE time_hour >= ? AND deleted_at = 0 AND platform_id = 1", time.UnixMilli(since).Format(hourKey)))
	rate, found := hourlyRate(d, a.ID)
	first, err := time.ParseInLocation(hourKey, now.AddDate(0, 0, -2).Format(hourKey), time.Local)
	if err != nil {
		t.Fatal(err)
	}
	want := 2.75 / (float64(now.UnixMilli()-first.UnixMilli()) / 3_600_000)
	if !found || rate < want*0.999 || rate > want*1.001 {
		t.Error("hourly rate", rate, found, want)
	}
	_, found = hourlyRate(d, 99)
	eq(t, "no rate", found, false)
}

func ok0[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T { t.Helper(); return ok(t, v, err) }
}

func anys(t *testing.T, d *db.DB, q string, a ...any) []any {
	t.Helper()
	var in, out, cache, n int64
	var cost float64
	if err := d.Main.Read.QueryRow(q, a...).Scan(&in, &out, &cache, &n, &cost); err != nil {
		t.Fatal(err)
	}
	return []any{in, out, cache, n, cost}
}

func TestLogQueriesMatchSQL(t *testing.T) {
	d := testDB(t)
	eq(t, "nothing routed", lastRouted(d) == nil, true)
	a, b := newPlatform(t, d, "a", ""), newPlatform(t, d, "b", "")
	now := nowMs()
	for i, r := range []struct{ platform, status, at, deleted int64 }{
		{1, 500, now - 3000, 0}, {1, 429, now - 2000, 0}, {1, 200, now - 1000, 0}, {2, 400, now - 4000, 0},
		{2, 503, now - 100, 1}, {2, 402, now - 48*3600*1000, 0}, {0, 401, now - 10, 0},
	} {
		exec(t, d.Log.Handle, "INSERT INTO proxy_log (id, platform_id, upstream_status_code, created_at, deleted_at) VALUES (?,?,?,?,?)",
			fmt.Sprint(i), r.platform, r.status, r.at, r.deleted)
	}
	got := []string{}
	for _, e := range ok0(Errors(d))(t) {
		if e.Source == "log" {
			got = append(got, fmt.Sprint(e.PlatformID, e.Code))
		}
	}
	want := sqlRows(t, d.Log.Handle, "SELECT platform_id, upstream_status_code FROM (SELECT platform_id, upstream_status_code, MAX(created_at) FROM proxy_log WHERE deleted_at = 0 AND created_at >= ? AND upstream_status_code >= 400 GROUP BY platform_id)", now-24*60*60*1000)
	eq(t, "errors", got, want)
	eq(t, "last routed", lastRouted(d).ID, a.ID)
	_ = b
}

func TestMembershipQueriesMatchSQL(t *testing.T) {
	d := testDB(t)
	a, b, c := newPlatform(t, d, "a", ""), newPlatform(t, d, "b", ""), newPlatform(t, d, "c", "")
	g := ok0(CreateGroupChecked(d, args[CreateGroup](t, `{"name":"g","routing_mode":"failover"}`)))(t)
	for _, p := range []Platform{a, b} {
		ok0(BatchMoveGroup(d, []uint64{p.ID}, g.ID, "add"))(t)
	}
	exec(t, d.Platform.Handle, "UPDATE platform SET status='auto_disabled', last_error='http 403 x' WHERE id=?", a.ID)
	exec(t, d.Platform.Handle, "UPDATE platform SET expires_at=5 WHERE id=?", b.ID)
	exec(t, d.Platform.Handle, "UPDATE platform SET status='auto_disabled', last_error='HTTP 500' WHERE id=?", c.ID)
	const members = "(SELECT COUNT(*) FROM group_platform g WHERE g.platform_id = platform.id AND g.deleted_at = 0)"
	const q = "SELECT id, name, " + members + " FROM platform WHERE deleted_at = 0 AND ((status = 'auto_disabled' AND (last_error LIKE 'HTTP 401%' OR last_error LIKE 'HTTP 403%')) OR (expires_at > 0 AND expires_at < ?))"
	for _, group := range []*uint64{nil, &g.ID} {
		got := []string{}
		for _, x := range ok0(PurgeCandidates(d, group))(t) {
			got = append(got, fmt.Sprint(x.ID, x.Name, x.Action, x.Reason))
		}
		// lower-case "http 403" matches LIKE but not the reason's prefix test.
		action := "delete"
		if group != nil {
			action = "unassign"
		}
		eq(t, "candidates", got, []string{fmt.Sprint(a.ID, "a", action, "expired"), fmt.Sprint(b.ID, "b", action, "expired")})
		eq(t, "same rows as SQL", len(sqlRows(t, d.Platform.Handle, q, nowMs())), len(got))
	}
	eq(t, "member counts", sqlRows(t, d.Platform.Handle, q, nowMs()), []string{fmt.Sprint(a.ID, "a", 2), fmt.Sprint(b.ID, "b", 2)})

	got := []string{}
	for _, m := range ok0(Members(d, g.ID))(t) {
		got = append(got, fmt.Sprint(m.Platform.ID, m.Priority, m.Weight, m.LevelPriority))
	}
	eq(t, "members", got, sqlRows(t, d.Platform.Handle, "SELECT platform_id, priority, weight, level_priority FROM group_platform WHERE group_id = ? AND deleted_at = 0 ORDER BY priority", g.ID))

	// Hand-made groups follow the target, auto groups stay.
	h := ok0(CreateGroupChecked(d, args[CreateGroup](t, `{"name":"h","routing_mode":"failover"}`)))(t)
	if err := syncManualGroups(d, a.ID, []uint64{h.ID, h.ID}); err != nil {
		t.Fatal(err)
	}
	eq(t, "manual groups", sqlRows(t, d.Platform.Handle, `SELECT g.name FROM group_platform gp JOIN "group" g ON g.id = gp.group_id WHERE gp.platform_id = ? AND gp.deleted_at = 0 ORDER BY g.id`, a.ID), []string{"a-auto", "h"})

	// Moving keeps priorities after the target's last one.
	exec(t, d.Platform.Handle, "UPDATE group_platform SET priority = 7 WHERE group_id = ? AND platform_id = ?", h.ID, a.ID)
	if err := MoveMember(d, b.ID, g.ID, h.ID); err != nil {
		t.Fatal(err)
	}
	eq(t, "moved priority", sqlRows(t, d.Platform.Handle, "SELECT priority, weight, level_priority FROM group_platform WHERE group_id = ? AND platform_id = ?", h.ID, b.ID), []string{"8 1 5"})
}

func TestDefaultGroupAndErrorText(t *testing.T) {
	d := testDB(t)
	mk := func(key string) Group {
		return ok0(CreateGroupChecked(d, args[CreateGroup](t, `{"name":"`+key+`","group_key":"`+key+`","routing_mode":"failover"}`)))(t)
	}
	a, b, c := mk("a"), mk("b"), mk("c")
	exec(t, d.Platform.Handle, `UPDATE "group" SET updated_at = 1`)
	exec(t, d.Platform.Handle, `UPDATE "group" SET is_default = 1 WHERE id = ?`, a.ID)
	state := func() []string {
		return sqlRows(t, d.Platform.Handle, `SELECT name || ' ' || is_default || ' ' || (updated_at > 1) FROM "group" ORDER BY id`)
	}
	if err := SetDefaultGroup(d, &b.ID); err != nil {
		t.Fatal(err)
	}
	eq(t, "moved default", state(), []string{"a 0 1", "b 1 1", "c 0 0"})
	exec(t, d.Platform.Handle, `UPDATE "group" SET updated_at = 1`)
	if err := SetDefaultGroup(d, nil); err != nil {
		t.Fatal(err)
	}
	eq(t, "cleared default", state(), []string{"a 0 0", "b 0 1", "c 0 0"})
	_ = c

	// The stored message is SQLite's own, as before.
	_, err := d.Platform.Write.Exec(`INSERT INTO "group" (name, group_key, created_at) VALUES ('a','z',1)`)
	_, got := CreateGroupChecked(d, args[CreateGroup](t, `{"name":"a","routing_mode":"failover"}`))
	eq(t, "duplicate name", fmt.Sprint(got), fmt.Sprintf("create group: Error(%q)", fmt.Sprint(err)))
	eq(t, "extra of nothing", fmt.Sprint(SetUIExtra(d, "group", 99, "k", 1)), `update_extra_key: Error("Query returned no rows")`)
}
