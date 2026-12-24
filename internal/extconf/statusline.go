package extconf

// Status line scripts (statusline.rs). The engine sources are copies of scripts/statusline-golden.

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
)

var (
	//go:embed assets/engine.py
	enginePy string
	//go:embed assets/fallback.py
	fallbackPy string
	//go:embed assets/statusline-default-options.json
	defaultOptionsJSON []byte
	//go:embed assets/statusline-default-segments.json
	defaultSegmentsJSON []byte
	//go:embed assets/statusline-default-subagent-segments.json
	defaultSubagentJSON []byte
)

const pep723 = "#!/usr/bin/env python3\n# /// script\n# requires-python = \">=3.8\"\n# dependencies = []\n# ///\n"

// prefixes are the locale texts statusline.prefix.{balance,windowCost,cache}.
var prefixes = map[string][3]string{
	"zh-Hans": {"余额 ", "折算$", "缓存 "},
	"en-US":   {"Balance ", "≈$", "Cache "},
	"ja-JP":   {"残高 ", "換算$", "キャッシュ "},
	"fr-FR":   {"Solde ", "≈$", "Cache "},
	"de-DE":   {"Guthaben ", "≈$", "Cache "},
	"ru-RU":   {"Баланс ", "≈$", "Кэш "},
	"ar-SA":   {"الرصيد ", "≈$", "مخبأ "},
	"es-ES":   {"Saldo ", "≈$", "Caché "},
}

// appLang is Lang::from_locale of setting app/locale.
func appLang(d *db.DB) string {
	v, _ := setting(d, "app", "locale")
	switch l := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(str(get(v, "locale")))), "_", "-"); l {
	case "zh-cn", "zh-hans", "zh":
		return "zh-Hans"
	default:
		for code := range prefixes {
			if strings.ToLower(code) == l || code != "zh-Hans" && strings.ToLower(code[:2]) == l {
				return code
			}
		}
		return "en-US"
	}
}

var valueColorable = []string{"context-pct", "context-bar", "cost", "rate-limits", "cost-usd", "context-remaining",
	"rate-limit-5h", "rate-limit-7d", "session-duration", "api-duration", "spend-limit"}

var groupSegments = []string{"group-balance", "group-spent", "group-window-cost", "group-coding", "group-requests",
	"group-cache", "group-tokens", "group-route"}

type segment struct {
	ty                          string
	enabled, newline, autoColor bool
	color, align                *string
	options                     *Object
}

// decodeSegments is serde's Vec<Seg>: one bad element rejects the whole list.
func decodeSegments(v any) ([]segment, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := []segment{}
	for _, e := range list {
		o := obj(e)
		if o == nil {
			return nil, false
		}
		s := segment{options: NewObject()}
		if s.ty, ok = o.Get("type").(string); !ok {
			return nil, false
		}
		for k, dst := range map[string]*bool{"enabled": &s.enabled, "newline": &s.newline, "autoColor": &s.autoColor} {
			if o.Has(k) {
				if *dst, ok = o.Get(k).(bool); !ok {
					return nil, false
				}
			}
		}
		for k, dst := range map[string]**string{"color": &s.color, "align": &s.align} {
			if x := o.Get(k); x != nil {
				t, ok := x.(string)
				if !ok {
					return nil, false
				}
				*dst = &t
			}
		}
		if o.Has("options") {
			if s.options = obj(o.Get("options")); s.options == nil {
				return nil, false
			}
		}
		out = append(out, s)
	}
	return out, true
}

func parseSegments(stored any, main bool) []segment {
	if s, ok := decodeSegments(get(stored, "segments")); ok {
		return s
	}
	raw := defaultSubagentJSON
	if main {
		raw = defaultSegmentsJSON
	}
	v, _ := Parse(raw)
	s, _ := decodeSegments(v)
	return s
}

func segmentOptions(ty, lang string) *Object {
	table, _ := Parse(defaultOptionsJSON)
	opts := obj(get(table, ty))
	if opts == nil {
		opts = NewObject()
	}
	switch p := prefixes[lang]; ty {
	case "group-balance":
		opts.Set("prefix", p[0])
	case "group-window-cost":
		opts.Set("prefix", p[1])
	case "group-cache", "context-cache", "prompt-cache":
		opts.Set("prefix", p[2])
	}
	return opts
}

// hexToRGB turns #RRGGBB or #RGB into the ANSI parameters "r;g;b", nil when it is neither.
func hexToRGB(hex string) any {
	h := strings.TrimLeft(strings.TrimSpace(hex), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	n, err := strconv.ParseUint(h, 16, 32)
	if len(h) != 6 || err != nil {
		return nil
	}
	return fmt.Sprintf("%d;%d;%d", n>>16, n>>8&255, n&255)
}

func segmentSpec(s segment, lang string) *Object {
	opts := segmentOptions(s.ty, lang)
	for _, k := range s.options.keys {
		opts.Set(k, s.options.m[k])
	}
	auto := s.autoColor && slices.Contains(valueColorable, s.ty)
	var rgb any
	if !auto && s.color != nil {
		rgb = hexToRGB(*s.color)
	}
	return NewObject("type", s.ty, "opts", opts, "rgb", rgb, "autoColor", auto)
}

func rows(segs []segment, lang string) []any {
	var out []any
	for _, s := range segs {
		if len(out) == 0 || s.newline {
			align := "left"
			if s.align != nil {
				align = *s.align
			}
			out = append(out, NewObject("align", align, "segs", []any{}))
		}
		row := obj(out[len(out)-1])
		row.Set("segs", append(arr(row.Get("segs")), segmentSpec(s, lang)))
	}
	return out
}

func generate(segments []segment, main bool, lang string) string {
	active := slices.DeleteFunc(slices.Clone(segments), func(s segment) bool { return !s.enabled })
	if len(active) == 0 {
		if main {
			return pep723 + "print('')\n"
		}
		return pep723 + "pass\n"
	}
	encode := func(v any) string { return base64.StdEncoding.EncodeToString([]byte(Compact(v))) }
	if main {
		need := "False"
		if slices.ContainsFunc(active, func(s segment) bool { return slices.Contains(groupSegments, s.ty) }) {
			need = "True"
		}
		return strings.Join([]string{pep723, "# Generated by aidog — do not edit manually", enginePy, fallbackPy, "import base64",
			`ROWS = json.loads(base64.b64decode("` + encode(rows(active, lang)) + `").decode("utf-8"))`,
			"NEED_GROUP = " + need, "", "def main():", "    payload = json.loads(sys.stdin.read() or '{}')",
			"    gi = fetch_group_info() if NEED_GROUP else None", "    for line in render(payload, ROWS, gi):",
			`        sys.stdout.write(line + '\n')`, "", "main()", ""}, "\n")
	}
	specs := []any{}
	for _, s := range active {
		specs = append(specs, segmentSpec(s, lang))
	}
	return strings.Join([]string{pep723, "# Generated by aidog — do not edit manually (SubagentStatusLine)", enginePy, "", "import base64",
		`SEGS = json.loads(base64.b64decode("` + encode(specs) + `").decode("utf-8"))`, "", "def main():",
		"    payload = json.loads(sys.stdin.read() or '{}')", "    now = _now_epoch()",
		"    for line in render_subagent(payload, SEGS, now):", `        sys.stdout.write(line + '\n')`, "", "main()", ""}, "\n")
}

// custom is the command of an enabled custom mode; ok says the stored value is in that mode.
func custom(stored any) (string, bool) {
	return strings.TrimSpace(str(get(stored, "customCommand"))), get(stored, "mode") == "custom"
}

// PreviewStatusline is the built-in script of a stored configuration, empty otherwise.
func PreviewStatusline(d *db.DB, stored any, main bool) string {
	if _, isCustom := custom(stored); isCustom || get(stored, "enabled") != true {
		return ""
	}
	return generate(parseSegments(stored, main), main, appLang(d))
}

type statusField struct {
	name  string
	value any // nil removes the field
}

// statuslineFields writes both scripts and returns the native settings fields of every group.
func statuslineFields(d *db.DB, base any) ([]statusField, error) {
	inv, lang := scriptInvoker(d), appLang(d)
	var out []statusField
	for _, t := range []struct {
		field, key, file, legacy string
		main                     bool
	}{
		{"statusLine", "_aidog_statusline", "aidog-statusline.py", "aidog-statusline.sh", true},
		{"subagentStatusLine", "_aidog_subagent_statusline", "aidog-subagent-statusline.py", "aidog-subagent-statusline.sh", false},
	} {
		stored := get(base, t.key)
		script := generate(parseSegments(stored, t.main), t.main, lang)
		dir, err := scriptsDir()
		if err != nil {
			return nil, err
		}
		data := filepath.Dir(dir)
		removeIfThere(filepath.Join(data, t.file))
		removeIfThere(filepath.Join(data, t.legacy))
		removeIfThere(filepath.Join(dir, t.legacy))
		path := filepath.Join(dir, t.file)
		if err := writeScript(path, script); err != nil {
			return nil, err
		}
		var value *Object
		if get(stored, "enabled") == true {
			if cmd, isCustom := custom(stored); !isCustom {
				value = NewObject("type", "command", "command", inv.command(path))
			} else if cmd != "" {
				value = NewObject("type", "command", "command", cmd)
			}
		}
		f := statusField{name: t.field}
		if value != nil {
			if t.main {
				statuslineOptions(value, stored)
			}
			f.value = value
		}
		out = append(out, f)
	}
	return out, nil
}

// statuslineOptions copies the official optional settings the user set.
func statuslineOptions(value *Object, stored any) {
	unsigned := func(k string, low uint64) {
		if n, ok := get(stored, k).(json.Number); ok {
			if u, err := strconv.ParseUint(n.String(), 10, 64); err == nil && u >= low {
				value.Set(k, n)
			}
		}
	}
	unsigned("padding", 0)
	unsigned("refreshInterval", 1)
	if h, ok := get(stored, "hideVimModeIndicator").(bool); ok {
		value.Set("hideVimModeIndicator", h)
	}
}
