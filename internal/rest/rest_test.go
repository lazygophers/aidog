package rest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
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

func js(v any) string { s, _ := compact(v); return s }

func exec(t *testing.T, h db.Handle, q string, args ...any) {
	t.Helper()
	if _, err := h.Write.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsKeepOrderDeleteAndGate(t *testing.T) {
	d := testDB(t)
	if err := SettingsSet(d, SetSettingInput{Scope: "ui", Key: "k", Value: true}, `{"b":1,"a":2}`); err != nil {
		t.Fatal(err)
	}
	v, _ := SettingsGet(d, "ui", "k")
	if got := extconf.Compact(v); got != `{"b":1,"a":2}` {
		t.Errorf("key order: %s", got)
	}
	if err := SettingsDelete(d, "ui", "k"); err != nil {
		t.Fatal(err)
	}
	if v, _ := SettingsGet(d, "ui", "k"); v != nil {
		t.Errorf("deleted setting still read: %v", v)
	}
	off := "tools"
	if err := SetWorkbench(d, false, &off); err != nil {
		t.Fatal(err)
	}
	if _, err := SettingsGet(d, "mcp_tools", "settings"); err == nil {
		t.Error("switched off feature still readable")
	}
}

func TestPartialSettingsAndCurrency(t *testing.T) {
	d := testDB(t)
	exec(t, d.Main, "INSERT INTO setting (scope, key, value, created_at, updated_at) VALUES ('pricing','sync','{\"registry_last_updated\":5}',0,0), ('proxy','timeout','{\"request_timeout_secs\":9}',0,0)")
	if got := js(PriceSync(d)); got != `{"registry_last_updated":5,"fallback_input_price":3.0,"fallback_output_price":3.0}` {
		t.Errorf("price sync: %s", got)
	}
	if got := js(ProxyTimeout(d)); got != `{"request_timeout_secs":9,"connect_timeout_secs":0}` {
		t.Errorf("proxy timeout: %s", got)
	}
	if _, err := SetCurrency(d, "CNY", map[string]float64{"CNY": 7}); err != nil {
		t.Fatal(err)
	}
	if c := Currency(d); c.Code != "CNY" || c.Rate != 7 || len(c.Table) != 8 {
		t.Errorf("currency: %s", js(c))
	}
}

func TestCustomSlotPurgeUsesPlatformDB(t *testing.T) {
	d := testDB(t)
	exec(t, d.Platform, `INSERT INTO "platform" (name, platform_type, base_url, api_key, extra, created_at, updated_at) VALUES ('p','openai','','','{"z":1,"custom_slots":{"x":"m","y":"n"}}',0,0)`)
	if n, err := CustomSlotPurge(d, "x"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var extra string
	if err := d.Platform.Read.QueryRow(`SELECT extra FROM "platform"`).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if extra != `{"z":1,"custom_slots":{"y":"n"}}` {
		t.Error(extra)
	}
}

func TestSnapshotPricesAndDefaults(t *testing.T) {
	d := testDB(t)
	exec(t, d.Main, `INSERT INTO model_entry (platform_code, model_id, canonical_model, official, price_data, updated_at) VALUES
		('relay','m1','M1',0,'{}',1), ('openai','m1','m1',1,'{"price":{"input":0.000001,"output":0.000002}}',2), ('relay','old','old',0,'{"input_cost_per_token":1}',3)`)
	exec(t, d.Main, `INSERT INTO platform_preset (code, preset_data, updated_at) VALUES ('openai','{"b":1,"a":2}',4000000000000)`)
	s, err := Snapshot(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Groups) != 2 || s.Groups[0].PrimaryPlatform != "openai" || !slices.Equal(s.PricingOnly, []string{"relay"}) {
		t.Errorf("snapshot: %s", js(s))
	}
	prices, err := ModelPrices(d, "relay", []string{"m1", "none"})
	if err != nil || len(prices) != 2 || prices[0] == nil || prices[0].PlatformCode != "openai" || prices[1] != nil {
		t.Errorf("prices: %s %v", js(prices), err)
	}
	old, _ := ModelEntryOf(d, "relay", "old")
	if old == nil || !strings.Contains(old.PriceData, `"price":{"input":1}`) {
		t.Errorf("legacy price: %s", js(old))
	}
	doc, err := DefaultsJSON(d)
	if err != nil || doc != `{"last_updated":4000000000,"protocols":{"openai":{"b":1,"a":2}}}` {
		t.Errorf("defaults: %s %v", doc, err)
	}
}

func TestCopiesMatchRustSources(t *testing.T) {
	root := "../../src-tauri/"
	files, _ := filepath.Glob(root + "defaults/holidays/*.json")
	if len(files) != len(Holidays()) {
		t.Errorf("holiday calendars: %d files, %d embedded", len(files), len(Holidays()))
	}
	for _, f := range files {
		want, _ := os.ReadFile(f)
		got, _ := holidayFiles.ReadFile("holidays/" + filepath.Base(f))
		if !bytes.Equal(want, got) {
			t.Errorf("%s differs", filepath.Base(f))
		}
	}
	shipped, _ := os.ReadFile("../proxy/client_types.json")
	if string(shipped) != ClientTypes() || !json.Valid(shipped) {
		t.Error("client_types.json differs from internal/proxy")
	}
	src, err := os.ReadFile(root + "crates/aidog_core/src/client_vocab.rs")
	if err != nil {
		t.Fatal(err)
	}
	table := string(src)[strings.Index(string(src), "CLIENTS: &[ClientEntry]"):]
	table = table[:strings.Index(table, "\n];")]
	var want, got []string
	for _, m := range regexp.MustCompile(`(?m)^\s*(?:var|cat)\("([a-z0-9_]+)"(?:,\s*"([a-z0-9_]+)")?,\s*&\[`).FindAllStringSubmatch(table, -1) {
		want = append(want, m[1]+"/"+m[2])
	}
	for _, c := range vocabTable {
		got = append(got, c.code+"/"+c.parent)
	}
	if !slices.Equal(want, got) {
		t.Errorf("vocabulary: want %v got %v", want, got)
	}
}

func TestCompactAndCalendarMerge(t *testing.T) {
	d := testDB(t)
	r, err := Compact(d)
	if err != nil || r.BeforeBytes <= 0 || r.AfterBytes <= 0 {
		t.Error(r, err)
	}
	child, err := Holiday("CH-ZH")
	if err != nil {
		t.Fatal(err)
	}
	parent, _ := Holiday("CH")
	for year, p := range parent.Years {
		for _, day := range p.Holidays {
			if !slices.Contains(child.Years[year].Holidays, day) {
				t.Errorf("CH-ZH misses %s of CH", day)
			}
		}
	}
}
