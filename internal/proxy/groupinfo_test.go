package proxy

import (
	"encoding/json"
	"testing"
	"time"
)

func TestGroupInfoOfOnePlatform(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	now := time.Now().UnixMilli()
	dbExec(t, d, false, `UPDATE platform SET est_balance_remaining = 100, est_coding_plan = ?, manual_budgets = ?`,
		`{"tiers":[{"name":"mcp_monthly","est_utilization":45}]}`,
		`[{"id":"t","kind":"total","unit":"usd","amount":50,"consumed":10},{"id":"r","kind":"rolling","unit":"usd","amount":10,"consumed":9,"window_hours":1.5,"window_unit":"day"}]`)
	dbExec(t, d, true, `INSERT INTO stats_agg_hourly (time_hour, model, group_key, platform_id, client, req_model, request_class, request_count, success_count,
		error_count, sum_input_tokens, sum_output_tokens, sum_cache_tokens, sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at)
		VALUES (?, 'm', 'g', 1, '', 'm', '', 4, 3, 1, 100, 50, 25, 14, 10, ?, ?, 0)`,
		time.UnixMilli(now-7*86_400_000).Format("2006-01-02 15")+":00:00", now, now)
	var got map[string]any
	if err := json.Unmarshal(local(srv, "/api/group-info", "127.0.0.1:1", "g", "").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	// balance 100 beats the 40 left of the total budget; 14 over seven days is 2 a day.
	days, _ := got["balance_days_remaining"].(float64)
	if got["applicable"] != true || got["balance"] != 100.0 || got["spent"] != 14.0 || got["requests"] != 4.0 || got["success_rate"] != 75.0 ||
		got["cache_rate"] != 20.0 || got["total_tokens"] != 175.0 || days < 49 || days > 51 || got["balance_level"] != "green" {
		t.Errorf("answer = %v", got)
	}
	plan, _ := json.Marshal(got["coding_plan"])
	want := `[{"level":"neutral","name":"mcp_monthly","pace":"normal","reset_at":null,"utilization":45},{"level":"neutral","name":"1.5d","pace":"fast","reset_at":null,"utilization":90}]`
	if string(plan) != want {
		t.Errorf("plan = %s", plan)
	}
}
