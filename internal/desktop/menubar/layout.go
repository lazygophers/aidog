// Package menubar is the macOS status item with its multi-column title. MyGo's Tray only has a
// one-line SetTitle, so the item is our own NSStatusItem, as in Rust menubar.rs. This file ports the
// geometry and run sequence of set_tray_attributed_title (tray_render.rs); menubar_darwin.m draws it.
package menubar

import (
	"math"
	"strings"

	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/rest4"
)

const (
	fontSize       = 9.0
	row2Size       = fontSize + 3
	singleLineSize = 13.0
	colPadding     = 3.0
)

// Run is one piece of the title with its own size and color.
type Run struct {
	Text  string  `json:"text"`
	Size  float64 `json:"size"`
	Mode  string  `json:"mode"`  // "preset", "custom" or "follow" (label color)
	Light string  `json:"light"` // hex; custom uses Light only
	Dark  string  `json:"dark"`
}

// Title is the whole attributed title.
type Title struct {
	Runs       []Run     `json:"runs"`
	Tabs       []float64 `json:"tabs"`
	TwoLine    bool      `json:"two_line"`
	LineHeight float64   `json:"line_height"`
	Baseline   float64   `json:"baseline"`
}

func tabStopLocs(content, gaps []float64) []float64 {
	locs := make([]float64, len(content))
	loc := 0.0
	for i, c := range content {
		loc += gaps[i] + c
		locs[i] = loc
	}
	return locs
}

// alignPad is how many spaces go before and after a cell. The total stays below the column width,
// or the cursor passes the tab stop and the next column shifts.
func alignPad(empty bool, textW, spaceW, colW float64, align string) (int, int) {
	if align == "left" || empty || spaceW <= 0 {
		return 0, 0
	}
	extra := max(colW-textW, 0)
	switch align {
	case "right":
		return int(math.Floor(extra / spaceW)), 0
	case "center":
		return int(math.Round(extra / 2 / spaceW)), 0
	}
	return 0, 0
}

func presetHex(name string) (string, string, bool) {
	switch name {
	case "green":
		return "197A34", "3FB950", true
	case "orange":
		return "B34800", "F0883E", true
	case "red":
		return "CF222E", "FF7B72", true
	}
	return "", "", false
}

// renderColor turns "auto" into the preset of the column's usage level.
func renderColor(c rest4.TrayColumn) platform.TrayColor {
	if c.Color.Mode != "auto" {
		return c.Color
	}
	level := ""
	if c.Level != nil {
		level = *c.Level
	}
	if v := map[string]string{"red": "red", "yellow": "orange", "green": "green"}[level]; v != "" {
		return platform.TrayColor{Mode: "preset", Value: v}
	}
	return platform.TrayColor{Mode: "follow"}
}

func run(text string, size float64, c platform.TrayColor) Run {
	r := Run{Text: text, Size: size, Mode: "follow"}
	switch c.Mode {
	case "preset":
		if l, d, ok := presetHex(c.Value); ok {
			r.Mode, r.Light, r.Dark = "preset", l, d
		}
	case "custom":
		r.Mode, r.Light = "custom", c.Value
	}
	return r
}

// fallbackTitle is the plain title set before the attributed one.
func fallbackTitle(l rest4.TrayLayout, separator string) string {
	parts := make([]string, len(l.Columns))
	for i, c := range l.Columns {
		parts[i] = c.Name + " " + c.Value
	}
	return strings.Join(parts, separator)
}

func wrapped(p *string, before, after string) string {
	if p == nil {
		return ""
	}
	return before + *p + after
}

// Plan lays the columns out; measure is the width of a text in the bold system font.
func Plan(l rest4.TrayLayout, measure func(string, float64) float64) Title {
	follow := platform.TrayColor{Mode: "follow"}
	lead, trail := wrapped(l.LeadGap, "", " "), wrapped(l.TrailGap, " ", "")
	gap := func(i int) string { // the separator text before column i
		if i == 0 {
			return lead
		}
		if i-1 < len(l.Gaps) {
			return wrapped(l.Gaps[i-1], " ", " ")
		}
		return ""
	}
	two := false
	for _, c := range l.Columns {
		two = two || c.TwoLine
	}
	t := Title{Runs: []Run{}, Tabs: []float64{}, TwoLine: two}
	add := func(text string, size float64, c platform.TrayColor) { t.Runs = append(t.Runs, run(text, size, c)) }
	if !two {
		t.Baseline = -5
		if lead != "" {
			add(lead, singleLineSize, follow)
		}
		for i, c := range l.Columns {
			if i > 0 {
				g := gap(i)
				if i-1 >= len(l.Gaps) || l.Gaps[i-1] == nil {
					g = " "
				}
				add(g, singleLineSize, follow)
			}
			add(c.Name+" "+c.Value, singleLineSize, renderColor(c))
		}
		if trail != "" {
			add(trail, singleLineSize, follow)
		}
		return t
	}
	t.LineHeight, t.Baseline = fontSize+5, -7
	lines := func(c rest4.TrayColumn) (string, string) {
		if c.TwoLine {
			return c.Name, c.Value
		}
		return c.Name + " " + c.Value, ""
	}
	var widths, gaps []float64
	for i, c := range l.Columns {
		a, b := lines(c)
		widths = append(widths, max(measure(a, fontSize), measure(b, row2Size))+colPadding)
		w := 0.0
		if g := gap(i); g != "" {
			w = measure(g, fontSize)
		}
		gaps = append(gaps, w)
	}
	t.Tabs = tabStopLocs(widths, gaps)
	aligned := func(text string, colW, size float64, align string) string {
		before, after := alignPad(text == "", measure(text, size), measure(" ", size), colW, align)
		return strings.Repeat(" ", before) + text + strings.Repeat(" ", after)
	}
	for i, c := range l.Columns {
		if i > 0 {
			add("\t", fontSize, follow)
		}
		if g := gap(i); g != "" {
			add(g, fontSize, follow)
		}
		a, _ := lines(c)
		add(aligned(a, widths[i], fontSize, c.Align), fontSize, renderColor(c))
	}
	if trail != "" {
		add("\t", fontSize, follow)
		add(trail, fontSize, follow)
	}
	nl := fontSize
	if len(l.Columns) > 0 {
		nl = l.Columns[0].FontSize
	}
	add("\n", nl, follow)
	// Value row: separators are drawn once, on the label row; the tab stops keep their width.
	for i, c := range l.Columns {
		if i > 0 {
			add("\t", row2Size, follow)
		}
		if _, b := lines(c); b != "" {
			align := c.Align
			if c.AlignRow2 != nil {
				align = *c.AlignRow2
			}
			add(aligned(b, widths[i], row2Size, align), row2Size, renderColor(c))
		}
	}
	return t
}
