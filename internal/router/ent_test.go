package router

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

// Each rewritten join, aggregate and upsert is held against the SQL it replaced.

func sqlLines(t *testing.T, h db.Handle, q string, args ...any) (out []string) {
	t.Helper()
	rows, err := h.Read.Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func wantSame(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestMembersAndAggregatesMatchSQL(t *testing.T) {
	d := cacheDB(t)
	sqlExec(t, d.Platform.Write, "INSERT INTO platform (id, name, platform_type, deleted_at) VALUES (1,'a','openai',0), (2,'b','\"openai\"',0), (3,'c','x',0), (4,'gone','openai',9)")
	sqlExec(t, d.Platform.Write, "INSERT INTO group_platform (group_id, platform_id, priority, weight, level_priority, deleted_at) VALUES (1,3,2,3,4,0), (1,2,1,1,5,0), (1,1,1,2,6,0), (1,4,0,1,5,0), (2,1,0,1,5,0)")
	ps, err := readPlatforms(d, 1)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range ps {
		got = append(got, fmt.Sprintf("%d %s %d %d %d", p.ID, p.Name, p.Priority, p.Weight, p.Level))
	}
	wantSame(t, "members", got, sqlLines(t, d.Platform.Handle, `SELECT p.id || ' ' || p.name || ' ' || gp.priority || ' ' || gp.weight || ' ' || gp.level_priority
		FROM group_platform gp JOIN platform p ON p.id = gp.platform_id
		WHERE gp.group_id = 1 AND gp.deleted_at = 0 AND p.deleted_at = 0 ORDER BY gp.priority, gp.id`))

	sqlExec(t, d.Main.Write, "INSERT INTO plugin_package (id, enabled) VALUES ('off', 0), ('on', 1)")
	sqlExec(t, d.Main.Write, "INSERT INTO plugin_entry (package_id, entry_id, kind, code) VALUES ('off','1','platform','a'), ('off','2','platform',''), ('off','3','middleware','m'), ('on','4','platform','b'), ('off','5','platform','a')")
	codes, err := readDisabledCodes(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 1 || !codes["a"] {
		t.Error("disabled codes", codes)
	}

	now := time.Now().UnixMilli()
	hour := time.UnixMilli(now).Format("2006-01-02 15") + ":00:00"
	old := time.UnixMilli(now-3*86_400_000).Format("2006-01-02 15") + ":00:00"
	sqlExec(t, d.Main.Write, "DELETE FROM stats_agg_hourly")
	sqlExec(t, d.Main.Write, "INSERT INTO stats_agg_hourly (time_hour, model, platform_id, success_count, deleted_at) VALUES (?1,'a',1,2,0), (?1,'b',1,3,0), (?1,'c',2,4,1), (?2,'d',2,5,0), (?1,'e',0,6,0), (?1,'f',3,0,0)", hour, old)
	counts := successCounts(d, now)
	if fmt.Sprint(counts) != "map[1:5 3:0]" {
		t.Error("success counts", counts)
	}

	sqlExec(t, d.Main.Write, "DELETE FROM model_entry")
	sqlExec(t, d.Main.Write, `INSERT INTO model_entry (platform_code, model_id, capabilities, deleted_at) VALUES ('p','yes','["Decision"]',0), ('p','no','["decisions"]',0), ('p','old','["decision"]',1)`)
	in, fail := Load(d, Group{ID: 1}, Decision)
	if fail != nil {
		t.Fatal(fail)
	}
	if fmt.Sprint(in.decisionModels) != "map[p:map[yes:true]]" {
		t.Error("decision models", in.decisionModels)
	}
}

func TestHealthAndQuotaUpserts(t *testing.T) {
	d := cacheDB(t)
	s := NewState(d)
	s.mu.Lock()
	h := s.entry(7)
	h.quotaUntil, h.breakerFails, h.breakerLastFail = s.Now()+100_000, 2, s.Now()
	s.persist(7)
	h.quotaUntil++
	s.persist(7)
	s.mu.Unlock()
	wantSame(t, "one health row", sqlLines(t, d.Platform.Handle, "SELECT platform_id || ' ' || breaker_fails || ' ' || quota_cooldown_until_ms || ' ' || breaker_state FROM platform_health_state"),
		[]string{fmt.Sprintf("7 2 %d closed", h.quotaUntil)})
	restored := NewState(d).health[7]
	if restored == nil || restored.quotaUntil != h.quotaUntil || restored.breakerFails != 2 {
		t.Error("restored", restored)
	}

	extra := `{"quota_windows":[{"reset_mode":"sliding","window":3600,"budget_count":2}]}`
	for range 3 {
		reserve(d, 7, extra, s.Now())
	}
	rows, err := usageRows(d.Platform.Reader.QuotaWindowUsage, 7)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k, r := range rows {
		got = append(got, fmt.Sprintf("%s %d %v", k, r.start, r.consumed))
	}
	if len(got) != 1 {
		t.Fatal("no usage row", got)
	}
	wantSame(t, "usage", got, sqlLines(t, d.Platform.Handle, "SELECT window_key || ' ' || window_start_at || ' ' || CAST(consumed AS INTEGER) FROM quota_window_usage WHERE platform_id = 7"))

	sqlExec(t, d.Platform.Write, "INSERT INTO platform (id, name, status, last_error) VALUES (7,'a','auto_disabled',''), (8,'b','disabled','x')")
	s.SetLastError(7, "")
	s.SetLastError(8, "boom")
	wantSame(t, "last error", sqlLines(t, d.Platform.Handle, "SELECT id || ' ' || last_error || ' ' || (last_error_at > 0) FROM platform ORDER BY id"), []string{"7  0", "8 boom 1"})
}
