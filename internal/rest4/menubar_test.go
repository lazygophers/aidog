package rest4

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
)

// OpenDB opens the three separate database files below a temporary HOME.
func OpenDB(t *testing.T) (*db.DB, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err == nil {
		err = d.Migrate()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, home
}

// Decode reads a JSON literal the way the command arguments are read.
func Decode[V any](t *testing.T, text string) (out V) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	if err := platform.Decode(v, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestItemLevelGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/tray_level_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Display  *string
		Metrics  *[]string
		Days     *float64
		Manual   bool
		Expected string
		Tiers    []struct {
			Name    string
			Util    float64
			Elapsed *int64 `json:"elapsed_ms"`
		}
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) != 16 {
		t.Fatal(len(cases), err)
	}
	const now = int64(1_800_000_000_000)
	words := map[string]string{"red": "danger", "yellow": "warning", "green": "success", "": "neutral"}
	for _, c := range cases {
		var tiers []map[string]any
		for _, x := range c.Tiers {
			start := int64(0)
			if x.Elapsed != nil {
				start = now - *x.Elapsed
			}
			tiers = append(tiers, map[string]any{"name": x.Name, "est_utilization": x.Util, "window_start": start})
		}
		p := &platform.Platform{}
		if tiers != nil {
			p.EstCodingPlan = encode(map[string]any{"tiers": tiers})
		}
		if c.Manual {
			p.QuotaSource = "manual"
		}
		it := platform.TrayItem{ItemType: "platform", Display: "balance", Metrics: c.Metrics}
		if c.Display != nil {
			it.Display = *c.Display
		}
		got := ""
		if l := itemLevel(p, it, c.Days, now); l != nil {
			got = *l
		}
		if words[got] != c.Expected {
			t.Errorf("%s: %q want %s", c.Name, got, c.Expected)
		}
	}
}

func TestMenuBarGapsAndQuotaText(t *testing.T) {
	d, _ := OpenDB(t)
	cfg := Decode[platform.TrayConfig](t, `{"separator":" | ","items":[
		{"item_type":"separator","display":"-","order":0},
		{"item_type":"today_usage","metric":"requests","label":"A","order":1},
		{"item_type":"separator","display":"zzz","order":2},
		{"item_type":"platform","platform_id":999,"order":3},
		{"item_type":"routed_platform","label":"B","line_mode":"two","color":{"mode":"auto","value":""},"order":4},
		{"item_type":"separator","display":"·","order":5},
		{"item_type":"today_usage","label":"off","enabled":false,"order":6}]}`)
	if err := platform.TrayConfigSet(d, cfg); err != nil {
		t.Fatal(err)
	}
	s := MenuBar(d, true)
	stored, _ := platform.TrayConfigGet(d)
	if s.StatusText != "● Proxy Running :9890" || !s.ProxyRunning || s.Separator != stored.Separator {
		t.Fatalf("%+v", s)
	}
	want := `{"columns":[{"name":"A","value":"0","color":{"mode":"follow","value":""},"level":null,"font_size":9,"two_line":true,"align":"left","align_row2":null},` +
		`{"name":"B","value":"—","color":{"mode":"auto","value":""},"level":null,"font_size":9,"two_line":true,"align":"left","align_row2":null}],` +
		`"gaps":["·"],"lead_gap":"-","trail_gap":"·"}`
	if got := encode(s.Layout); got != want {
		t.Errorf("layout %s", got)
	}
	if s.QuotaText == nil || *s.QuotaText != "A 0 | "+" "+" | B —" {
		t.Errorf("quota %v", encode(s.QuotaText))
	}
	if off := MenuBar(d, false); off.StatusText != "○ Proxy Stopped" {
		t.Errorf("status %q", off.StatusText)
	}
}

func TestMenuBarPlatformColumnLevel(t *testing.T) {
	d, _ := OpenDB(t)
	p, err := platform.Create(d, Decode[platform.CreatePlatform](t, `{"name":"demo","platform_type":"openai","base_url":"http://127.0.0.1:1","api_key":"k","auto_group":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Platform.Write.Exec("UPDATE platform SET est_coding_plan = ? WHERE id = ?", `{"tiers":[{"name":"five_hour","est_utilization":100,"window_start":1}]}`, p.ID); err != nil {
		t.Fatal(err)
	}
	cfg := platform.TrayConfig{Separator: "  ", Items: []platform.TrayItem{{ItemType: "platform", PlatformID: &p.ID, Display: "balance", Color: platform.TrayColor{Mode: "auto"}, Enabled: true}}}
	if err := platform.TrayConfigSet(d, cfg); err != nil {
		t.Fatal(err)
	}
	s := MenuBar(d, false)
	if len(s.Layout.Columns) != 1 || encode(s.Layout.Columns[0]) != `{"name":"demo","value":"0%","color":{"mode":"auto","value":""},"level":"red","font_size":0,"two_line":false,"align":"","align_row2":null}` {
		t.Errorf("%s", encode(s.Layout))
	}
}
