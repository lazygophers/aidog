package billing

import (
	"math"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func pd(t *testing.T, s string) map[string]any {
	t.Helper()
	m, ok := ParsePriceData(s).(map[string]any)
	if !ok {
		t.Fatalf("bad price data %s", s)
	}
	return m
}

func check[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-15 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// Price resolution fixtures.
const turbo = `{"price":{"input":6.944444444444444e-07,"output":3.055555555555555e-06,"cache_read":1.6666666666666665e-07,"time_tiers":[{"start_at":1790784000,"input":1.3888888888888888e-06,"output":6.111111111111111e-06,"cache_read":3.333333333333333e-07,"context_tiers":[{"min_tokens":32768,"input":1.9444444444444444e-06,"output":7.222222222222222e-06,"cache_read":5.0e-07}]}]}}`

func TestResolvePriceMatchesFrozenTiers(t *testing.T) {
	long := pd(t, `{"price":{"input":5e-6,"output":3e-5,"cache_read":5e-7,"context_tiers":[{"min_tokens":272000,"input":1e-5,"output":4.5e-5,"cache_read":1e-6}]}}`)
	for _, c := range []struct {
		tokens        int64
		input, output float64
		source        string
	}{{100_000, 5e-6, 3e-5, "model_entry"}, {300_000, 1e-5, 4.5e-5, "model_entry+tier"}, {272_000, 1e-5, 4.5e-5, "model_entry+tier"}} {
		r := ResolveFrom(long, false, 3, 3, c.tokens, 0)
		check(t, "input", r.Input, c.input)
		check(t, "output", r.Output, c.output)
		check(t, "source", r.Source, c.source)
	}
	dual := pd(t, `{"price":{"input":1e-6,"cache_write":2.5e-6,"context_tiers":[{"min_tokens":272000,"cache_write":1.25e-5,"cache_write_1h":1.5625e-4}]}}`)
	r := ResolveFrom(dual, false, 3, 3, 100, 0)
	check(t, "1h falls back to 5m", r.CacheWrite1h, 2.5e-6)
	r = ResolveFrom(dual, false, 3, 3, 300_000, 0)
	check(t, "tier cache write", r.CacheWrite, 1.25e-5)
	check(t, "tier cache write 1h", r.CacheWrite1h, 1.5625e-4)

	at := int64(1790784000) * 1000
	r = ResolveFrom(pd(t, turbo), false, 3, 3, 100, at+1)
	check(t, "time input", r.Input, 1.3888888888888888e-06)
	check(t, "time cache", r.CacheRead, 3.333333333333333e-07)
	check(t, "time source", r.Source, "model_entry+time")
	check(t, "before", ResolveFrom(pd(t, turbo), false, 3, 3, 100, at-1).Source, "model_entry")
	check(t, "no clock", ResolveFrom(pd(t, turbo), false, 3, 3, 100, 0).Source, "model_entry")
	r = ResolveFrom(pd(t, turbo), false, 3, 3, 40_000, at+1)
	check(t, "time+tier input", r.Input, 1.9444444444444444e-06)
	check(t, "time+tier source", r.Source, "model_entry+time+tier")
}

func TestResolvePriceMatchesFrozenPaths(t *testing.T) {
	peak := pd(t, `{"price":{"input":1.1e-6,"output":4.2e-6,"cache_read":1.1e-7,"peak":{"input":3.3e-6,"output":1.26e-5}}}`)
	r := ResolveFrom(peak, true, 3, 3, 0, 0)
	check(t, "applied", r.PeakApplied, true)
	check(t, "input", r.Input, 3.3e-6)
	check(t, "cache", r.CacheRead, 1.1e-7)
	check(t, "source", r.Source, "model_entry+peak")
	check(t, "multiplier", r.Multiplier(3), 1.0)
	r = ResolveFrom(peak, false, 3, 3, 0, 0)
	check(t, "miss", r.Source, "model_entry")
	check(t, "miss multiplier", r.Multiplier(3), 3.0)

	r = ResolveFrom(nil, true, 3, 6, 0, 0)
	check(t, "missing", r.Source, "fallback")
	near(t, "missing input", r.Input, 3.0/1e6)
	near(t, "missing output", r.Output, 6.0/1e6)
	check(t, "zero priced", ResolveFrom(pd(t, `{"price":{"input":0,"output":0}}`), false, 3, 6, 0, 0).Source, "fallback")
	r = ResolveFrom(pd(t, `{"price":{"free":true,"input":0,"output":0}}`), true, 3, 6, 1000, 0)
	check(t, "free", r.Source, "model_entry+free")
	check(t, "free input", r.Input, 0.0)
	check(t, "free:false", ResolveFrom(pd(t, `{"price":{"free":false}}`), false, 3, 6, 0, 0).Source, "fallback")

	cny := pd(t, `{"price":{"currency":"CNY","input":6.6675e-6,"output":1.3335e-5,"cache_read":6.6675e-7,"peak":{"input":1.3335e-5,"output":2.667e-5},"context_tiers":[{"min_tokens":1000,"input":3.33375e-5,"output":6.6675e-5}],"time_tiers":[{"start_at":1000,"input":2.0e-5,"output":4.0e-5}]}}`)
	r = ResolveFrom(cny, false, 3, 3, 0, 0)
	near(t, "cny input", r.Input, 1e-6)
	near(t, "cny output", r.Output, 2e-6)
	near(t, "cny cache", r.CacheRead, 1e-7)
	check(t, "cny flag", r.SourceCNY, true)
	near(t, "cny peak", ResolveFrom(cny, true, 3, 3, 0, 0).Input, 2e-6)
	near(t, "cny context", ResolveFrom(cny, false, 3, 3, 2000, 0).Input, 5e-6)
	twenty := 2.0e-5
	near(t, "cny time", ResolveFrom(cny, false, 3, 3, 0, 2_000_000).Input, twenty/CNYPerUSD)
	r = ResolveFrom(pd(t, `{"price":{"currency":"CNY"}}`), false, 3, 6, 0, 0)
	check(t, "cny fallback", r.Source, "fallback")
	near(t, "cny fallback input", r.Input, 3.0/1e6)
}

func TestResolvePriceMatchesFrozenUnits(t *testing.T) {
	unit := func(s string, now int64) Resolution { return ResolveFrom(pd(t, s), false, 3, 15, 1000, now) }
	up := func(r Resolution) float64 {
		if r.UnitPrice == nil {
			return -1
		}
		return *r.UnitPrice
	}
	for _, c := range []struct {
		data, source   string
		price, divisor float64
	}{
		{`{"price":{"unit":"image","unit_price":0.0025}}`, "model_entry+image", 0.0025, 0},
		{`{"price":{"unit":"mp","unit_price":0.03}}`, "model_entry+mp", 0.03, 0},
		{`{"price":{"unit":"char","unit_price":0.015}}`, "model_entry+char", 0.015, 1000},
		{`{"price":{"unit":"second","unit_price":0.0025}}`, "model_entry+second", 0.0025, 1},
		{`{"price":{"unit":"image","unit_price":0.05,"unit_tiers":[{"tier":"720p","unit_price":0.1395},{"tier":"1080p","unit_price":0.2479}]}}`, "model_entry+image", 0.1395, 0},
	} {
		r := unit(c.data, 0)
		check(t, c.source+" price", up(r), c.price)
		check(t, c.source+" divisor", r.Divisor, c.divisor)
		check(t, c.source+" source", r.Source, c.source)
		check(t, c.source+" token price", r.Input+r.Output, 0.0)
	}
	ch := unit(`{"price":{"unit":"char","unit_price":0.015}}`, 0)
	sec := unit(`{"price":{"unit":"second","unit_price":0.0025}}`, 0)
	req := unit(`{"price":{"unit":"request","unit_price":0.1}}`, 0)
	check(t, "request default", req.RequestFee(0), 0.1)
	check(t, "request negative", req.RequestFee(-5), 0.1)
	near(t, "request 3", req.RequestFee(3), 0.3)
	near(t, "char", ch.RequestFee(10000), 0.15)
	near(t, "second", sec.RequestFee(30), 0.075)
	check(t, "char no count", ch.RequestFee(0), 0.0)
	check(t, "second no count", sec.RequestFee(0), 0.0)
	check(t, "unestimable", ch.Unestimable(0), true)
	check(t, "estimable request", req.Unestimable(0), false)
	check(t, "token entry", unit(`{"price":{"input":3.0,"output":15.0}}`, 0).RequestFee(100), 0.0)

	at := int64(1794844800) * 1000
	asr := `{"price":{"currency":"CNY","unit":"second","unit_price":0.000778,"time_tiers":[{"start_at":1794844800,"unit_price":0.00208333}]}}`
	before, after := 0.000778, 0.00208333
	check(t, "asr before", up(unit(asr, at-1)), before/CNYPerUSD)
	check(t, "asr after", up(unit(asr, at+1)), after/CNYPerUSD)
	check(t, "asr source", unit(asr, at+1).Source, "model_entry+second+time")
	check(t, "asr no clock", up(unit(asr, 0)), before/CNYPerUSD)
	both := `{"price":{"unit":"second","unit_price":0.1,"unit_tiers":[{"unit_price":0.2}],"time_tiers":[{"start_at":1794844800,"unit_price":0.3}]}}`
	check(t, "time over tiers", up(unit(both, at+1)), 0.3)
	check(t, "tiers over top", up(unit(both, at-1)), 0.2)
}

func TestLegacyFlatPriceIsNormalised(t *testing.T) {
	doc := pd(t, `{"model_id":"m","input_cost_per_token":1e-6,"output_cost_per_token":2e-6,"default_price":{"input_cost_per_token":9,"cache_read_input_token_cost":0.0},"peak":{"input_cost_per_token":3e-6},"context_tiers":[{"min_tokens":8192,"input_cost_per_token":5e-6}],"time_tiers":[{"start_at":100,"input_cost_per_token":7e-6,"context_tiers":[{"min_tokens":4096,"input_cost_per_token":9e-6}]}]}`)
	price, _ := doc["price"].(map[string]any)
	check(t, "input", number(price["input"]), 1e-6)
	check(t, "cache_read", price["cache_read"] != nil, true)
	check(t, "peak", number(object(price["peak"])["input"]), 3e-6)
	r := ResolveFrom(doc, false, 3, 3, 5000, 200_000)
	check(t, "nested", r.Input, 9e-6)
	for _, k := range []string{"input_cost_per_token", "default_price", "peak", "context_tiers", "time_tiers"} {
		if _, ok := doc[k]; ok {
			t.Errorf("%s still present", k)
		}
	}
}

// serde_json parses a decimal whose digits exceed 2^53 in two roundings.
func TestPriceNumbersParseAsSerdeJSON(t *testing.T) {
	// 19444444444444444 is odd and above 2^53: it becomes ...444 before the division by 1e22.
	digits, scale := uint64(19444444444444444), 1e22
	check(t, "long literal", number(pd(t, `{"v":1.9444444444444444e-06}`)["v"]), float64(digits)/scale)
	check(t, "short literal", number(pd(t, `{"v":5e-07}`)["v"]), 5e-07)
	check(t, "negative", number(pd(t, `{"v":-2.5}`)["v"]), -2.5)
	check(t, "integer", number(pd(t, `{"v":272000}`)["v"]), 272000.0)
}

func testDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func entry(t *testing.T, d *db.DB, platform, model, data string) {
	t.Helper()
	if _, err := d.Main.Write.Exec(`INSERT OR REPLACE INTO model_entry (platform_code, model_id, price_data, official) VALUES (?, ?, ?, 1)`, platform, model, data); err != nil {
		t.Fatal(err)
	}
	router.InvalidateModelEntries(d)
}

func TestPriceLookupPrefersPlatformThenOfficial(t *testing.T) {
	d := testDB(t)
	at := func(code, model string) Resolution { return Resolve(d, code, model, 3, 3, 0, 0, false) }
	entry(t, d, "official-test", "price-test-model", `{"price":{"input":0.000002}}`)
	entry(t, d, "magpie", "provider/price-test-model", `{"price":{"input":0,"output":0}}`)
	r := at("magpie", "provider/price-test-model")
	check(t, "suffix borrow", r.Source, "official_entry")
	check(t, "suffix price", r.Input, 0.000002)
	entry(t, d, "magpie", "provider/price-test-model", `{"price":{"free":true}}`)
	check(t, "own free", at("magpie", "provider/price-test-model").Source, "model_entry+free")
	check(t, "group is not stripped", at("magpie", "group/price-test-model").Source, "fallback")
	entry(t, d, "openai-x", "shared", `{"input_cost_per_token":1e-6,"output_cost_per_token":2e-6}`)
	entry(t, d, "anthropic-x", "shared", `{"input_cost_per_token":9e-6,"output_cost_per_token":9e-6}`)
	check(t, "scoped", at("openai-x", "shared").Input, 1e-6)
	r = at("glm-x", "shared")
	check(t, "borrowed", r.Source, "official_entry")
	check(t, "borrowed order", r.Input, 9e-6)
	check(t, "nowhere", at("glm-x", "no-such").Source, "fallback")
}

func platform(t *testing.T, d *db.DB, typ, extra string) int64 {
	t.Helper()
	res, err := d.Platform.Write.Exec(`INSERT INTO platform (name, platform_type, extra) VALUES (?, ?, ?)`, typ+extra, typ, extra)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestEstCost(t *testing.T) {
	d := testDB(t)
	entry(t, d, "openai", "pk", `{"price":{"input":0.000001,"output":0.000002,"peak":{"input":0.000005,"output":0.000007}}}`)
	entry(t, d, "openai", "mul", `{"price":{"input":0.000001,"output":0.000002,"cache_read":0.0000001,"cache_write":0.000003}}`)
	entry(t, d, "openai", "tts", `{"price":{"unit":"char","unit_price":0.015}}`)
	peak := `{"peak":[{"start_hour":0,"end_hour":24,"multiplier":1.7}]}`
	id := platform(t, d, "openai", peak)
	call := Call{PlatformType: "openai", Extra: peak, Usage: Usage{Input: 1000, Output: 500, CacheRead: 100, CacheWrite: 10, CacheWrite1h: 1}, PlatformID: id, CreatedAt: 1_700_000_000_000}
	cost := func(model string) Detail { call.Model = model; return EstCost(d, call) }

	in, out, cr, cw := 0.000001, 0.000002, 0.0000001, 0.000003
	sum := float64(1000*in) + float64(500*out) + float64(100*cr) + float64(10*cw) + float64(1*cw)
	got := cost("mul")
	check(t, "multiplied", got.Cost, sum*1.7)
	check(t, "multiplier", got.Multiplier, 1.7)
	got = cost("pk")
	in, out = 0.000005, 0.000007
	check(t, "peak absolute", got.Cost, float64(1000*in)+float64(500*out))
	check(t, "peak multiplier", got.Multiplier, 1.0)
	got = cost("tts")
	check(t, "char without count", got.Cost, 0.0)
	check(t, "char source", got.Source, "model_entry+char+unestimable")
	got = cost("nothing")
	fb := 3.0 / 1e6
	check(t, "fallback", got.Cost, (float64(1000*fb)+float64(500*fb))*1.7)
	call.PlatformType = "passthrough"
	check(t, "passthrough", cost("mul").Cost, 0.0)

	if _, err := d.Main.Write.Exec(`INSERT OR REPLACE INTO setting (scope, key, value) VALUES ('pricing', 'sync', '{"fallback_input_price":8,"fallback_output_price":9}')`); err != nil {
		t.Fatal(err)
	}
	router.InvalidateSettings(d)
	call.PlatformType, call.PlatformID = "openai", 0
	eight, nine := 8.0/1e6, 9.0/1e6
	check(t, "settings fallback, no platform so no peak", cost("nothing").Cost, float64(1000*eight)+float64(500*nine))
}

func column(t *testing.T, d *db.DB, id int64, name string) string {
	t.Helper()
	var v string
	if err := d.Platform.Read.QueryRow("SELECT "+name+" FROM platform WHERE id = ?", id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSettleDeductsBalancePlanAndBudgets(t *testing.T) {
	d := testDB(t)
	entry(t, d, "openai", "m", `{"price":{"currency":"CNY","input":0.000066675,"output":0.000066675}}`)
	id := platform(t, d, "openai", "{}")
	if _, err := d.Platform.Write.Exec(`UPDATE platform SET est_balance_remaining = 100, manual_budgets = ? WHERE id = ?`,
		`[{"id":"a","kind":"total","unit":"usd","amount":5},{"id":"b","kind":"daily","unit":"token","amount":5},{"id":"c","kind":"rolling","unit":"count","amount":5,"window_hours":1},{"id":"d","kind":"total","unit":"usd","amount":5,"enabled":false}]`, id); err != nil {
		t.Fatal(err)
	}
	s := Settlement{Call: Call{Model: "m", PlatformType: "openai", Extra: "{}", Usage: Usage{Input: 1000, Output: 1000}, PlatformID: id}}
	tokens, usd, ok := Settle(d, s)
	check(t, "processed", ok, true)
	check(t, "tokens", tokens, 2000.0)
	near(t, "usd", usd, 0.02)
	// CNY priced entry with no recorded balance currency: the balance is taken to be CNY.
	near(t, "balance", number(pd(t, `{"v":`+column(t, d, id, "est_balance_remaining")+`}`)["v"]), 100-0.02*CNYPerUSD)
	check(t, "count", column(t, d, id, "estimate_count"), "1")
	budgets := parseBudgets(column(t, d, id, "manual_budgets"))
	if len(budgets) != 4 {
		t.Fatalf("budgets %v", budgets)
	}
	near(t, "usd budget", budgets[0].Consumed, 0.02)
	check(t, "token budget", budgets[1].Consumed, 2000.0)
	check(t, "count budget", budgets[2].Consumed, 1.0)
	check(t, "disabled budget", budgets[3].Consumed, 0.0)
	check(t, "window start", budgets[2].Start != nil, true)

	// Nothing to deduct: no usage and a token priced entry.
	s.Usage = Usage{}
	_, _, ok = Settle(d, s)
	check(t, "skipped", ok, false)

	plan := platform(t, d, "openai", " ")
	if _, err := d.Platform.Write.Exec(`UPDATE platform SET est_coding_plan = ? WHERE id = ?`,
		`{"tiers":[{"name":"five_hour","est_utilization":10,"has_base":true,"limit":200,"unit":"prompt_count"},{"name":"weekly_limit","est_utilization":1,"coef_per_token":0.001,"util_at_last_real":1}],"level":null}`, plan); err != nil {
		t.Fatal(err)
	}
	s = Settlement{Call: Call{Model: "m", PlatformType: "openai", Extra: "{}", Usage: Usage{Input: 1000, Output: 1000}, PlatformID: plan}, CodingPlan: true}
	_, _, ok = Settle(d, s)
	check(t, "plan processed", ok, true)
	tiers := parsePlan(column(t, d, plan, "est_coding_plan")).Tiers
	if len(tiers) != 2 {
		t.Fatalf("tiers %v", tiers)
	}
	check(t, "per request", tiers[0].Util, 10.5)
	check(t, "per token", tiers[1].Util, 3.0)
}
