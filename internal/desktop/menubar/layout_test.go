package menubar

import (
	"reflect"
	"testing"

	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest4"
)

// Cases from Rust test_tray_render.rs (geometry) and the run sequence of set_tray_attributed_title.

func fakeMeasure(text string, size float64) float64 { return float64(len([]rune(text))) * size }

func s(v string) *string { return &v }

func col(name, value string, two bool) rest4.TrayColumn {
	return rest4.TrayColumn{Name: name, Value: value, TwoLine: two, FontSize: 9, Align: "left", Color: platform.TrayColor{Mode: "follow"}}
}

func text(t Title) (out string) {
	for _, r := range t.Runs {
		out += r.Text
	}
	return out
}

func TestTabStopsIncludeGapWidths(t *testing.T) {
	if got := tabStopLocs([]float64{20, 30, 10}, []float64{4, 0, 6}); !reflect.DeepEqual(got, []float64{24, 54, 70}) {
		t.Fatal(got)
	}
}

func TestAlignPad(t *testing.T) {
	for _, c := range []struct {
		empty      bool
		textW      float64
		align      string
		lead, tail int
	}{{false, 10, "left", 0, 0}, {false, 10, "right", 3, 0}, {false, 10, "center", 2, 0}, {true, 0, "right", 0, 0}} {
		if l, r := alignPad(c.empty, c.textW, 3, 20, c.align); l != c.lead || r != c.tail {
			t.Fatal(c, l, r)
		}
	}
}

func TestSingleLine(t *testing.T) {
	got := Plan(rest4.TrayLayout{Columns: []rest4.TrayColumn{col("A", "1", false), col("B", "2", false)}, Gaps: []*string{s("|")}, LeadGap: s("-"), TrailGap: s("·")}, fakeMeasure)
	if text(got) != "- A 1 | B 2 ·" || got.TwoLine || got.Baseline != -5 || len(got.Tabs) != 0 {
		t.Fatalf("%q %+v", text(got), got)
	}
	for _, r := range got.Runs {
		if r.Size != 13 {
			t.Fatal(r)
		}
	}
	if d := Plan(rest4.TrayLayout{Columns: []rest4.TrayColumn{col("A", "1", false), col("B", "2", false)}, Gaps: []*string{nil}}, fakeMeasure); text(d) != "A 1 B 2" {
		t.Fatalf("%q", text(d))
	}
}

func TestTwoLine(t *testing.T) {
	got := Plan(rest4.TrayLayout{Columns: []rest4.TrayColumn{col("AAAA", "1", true), col("B", "2", false)}, Gaps: []*string{s("|")}}, fakeMeasure)
	if text(got) != "AAAA\t | B 2\n1\t" || !got.TwoLine || got.LineHeight != 14 || got.Baseline != -7 {
		t.Fatalf("%q %+v", text(got), got)
	}
	// column 0: max(4*9, 1*12)+3 = 39; column 1: gap " | " 27, content 3*9+3 = 30.
	if !reflect.DeepEqual(got.Tabs, []float64{39, 96}) {
		t.Fatal(got.Tabs)
	}
}

func TestRenderColor(t *testing.T) {
	c := col("a", "b", false)
	c.Color = platform.TrayColor{Mode: "auto"}
	for level, want := range map[string]string{"yellow": "orange", "red": "red", "green": "green"} {
		c.Level = s(level)
		if got := renderColor(c); got.Mode != "preset" || got.Value != want {
			t.Fatal(level, got)
		}
	}
	c.Level = s("bogus")
	if got := renderColor(c); got.Mode != "follow" {
		t.Fatal(got)
	}
	if l, d, ok := presetHex("orange"); !ok || l != "B34800" || d != "F0883E" {
		t.Fatal(l, d, ok)
	}
}

func TestFallbackTitle(t *testing.T) {
	l := rest4.TrayLayout{Columns: []rest4.TrayColumn{col("今日", "1 tok", false), col("Cache", "50%", false)}}
	if got := fallbackTitle(l, " | "); got != "今日 1 tok | Cache 50%" {
		t.Fatal(got)
	}
}
