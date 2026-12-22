package proxy

import (
	"strconv"
	"testing"
)

// priced is a cluster whose two platforms have their own price for model "m".
func priced(t *testing.T, mode string, platforms ...plat) *cluster {
	t.Helper()
	c := newCluster(t, mode, 3, platforms...)
	for i := range platforms {
		if _, err := c.d.Platform.Write.Exec("UPDATE platform SET platform_type = ?, est_balance_remaining = 1, last_real_query_at = ? WHERE id = ?",
			platforms[i].name, c.srv.routes.Now(), i+1); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func (c *cluster) price(t *testing.T, platform, data string) {
	t.Helper()
	if _, err := c.d.Main.Write.Exec("INSERT OR REPLACE INTO model_entry (platform_code, model_id, price_data) VALUES (?, 'm', ?)", platform, data); err != nil {
		t.Fatal(err)
	}
}

func (c *cluster) float(t *testing.T, q string) float64 {
	t.Helper()
	var v float64
	db := c.d.Platform.Read
	if q[:6] == "est_co" {
		db, q = c.d.Log.Read, "SELECT "+q+" FROM proxy_log"
	}
	if err := db.QueryRow(q).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEstCostIsLoggedAndDeducted(t *testing.T) {
	c := priced(t, "failover", plat{name: "openai"})
	// The fake upstream reports no model, so the log is priced by the requested name.
	c.price(t, "openai", `{"price":{"input":0.001,"output":0.002}}`)
	c.send(t)
	in, out := 0.001, 0.002
	want := float64(5*in) + float64(5*out)
	c.srv.Close()
	if got := c.float(t, "est_cost"); got != want {
		t.Errorf("est_cost = %v, want %v", got, want)
	}
	if got := c.float(t, "SELECT est_balance_remaining FROM platform"); got != 1-want {
		t.Errorf("balance = %v, want %v", got, 1-want)
	}
}

func TestHealthAwareOrdersByRealPrice(t *testing.T) {
	c := priced(t, "health_aware", plat{name: "openai"}, plat{name: "cubence"})
	c.price(t, "openai", `{"price":{"input":0.00002}}`)
	c.price(t, "cubence", `{"price":{"input":0.00001}}`)
	for i := range 3 {
		c.send(t)
		eq(t, "calls "+strconv.Itoa(i), c.got(), "cubence:m")
	}
}

func TestMoneyQuotaWindowFills(t *testing.T) {
	c := priced(t, "failover", plat{name: "openai", extra: `{"quota_windows":[{"window":600,"budget_usd":0.01}]}`})
	c.price(t, "openai", `{"price":{"input":0.001,"output":0.002}}`)
	status, _, _ := c.send(t)
	eq(t, "first", itoa(status), "200")
	status, _, row := c.send(t)
	eq(t, "second", itoa(status), "429")
	eq(t, "blocked", row["blocked_reason"], "quota_window_exhausted")
}
