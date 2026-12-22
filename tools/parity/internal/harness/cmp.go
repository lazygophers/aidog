package harness

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// Clone deep-copies a JSON value (also normalises number types).
func Clone(v any) any { b, _ := json.Marshal(v); var o any; _ = json.Unmarshal(b, &o); return o }

var segRe = regexp.MustCompile(`\[\*\]|[^.\[]+`)

// ParsePath splits "$.a[*].b" into segments.
func ParsePath(p string) []string {
	p = strings.TrimPrefix(p, "$")
	return segRe.FindAllString(p, -1)
}

const placeholder = "<masked>"

// MaskPath replaces the value at path segs with a placeholder.
func MaskPath(v any, segs []string) any {
	if len(segs) == 0 {
		return placeholder
	}
	switch x := v.(type) {
	case map[string]any:
		if c, ok := x[segs[0]]; ok && segs[0] != "[*]" {
			x[segs[0]] = MaskPath(c, segs[1:])
		}
	case []any:
		if segs[0] == "[*]" {
			for i := range x {
				x[i] = MaskPath(x[i], segs[1:])
			}
		}
	}
	return v
}

// Diff appends up to 10 differences between want and got.
func Diff(p string, want, got any, out *[]string) {
	if len(*out) >= 10 || reflect.DeepEqual(want, got) {
		return
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if ok {
			keys := map[string]bool{}
			for k := range w {
				keys[k] = true
			}
			for k := range g {
				keys[k] = true
			}
			var ks []string
			for k := range keys {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			for _, k := range ks {
				Diff(p+"."+k, w[k], g[k], out)
			}
			return
		}
	case []any:
		g, ok := got.([]any)
		if ok && len(g) == len(w) {
			for i := range w {
				Diff(fmt.Sprintf("%s[%d]", p, i), w[i], g[i], out)
			}
			return
		}
	}
	*out = append(*out, fmt.Sprintf("%s: want %s got %s", p, short(want), short(got)))
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if len(b) > 120 {
		return string(b[:120]) + "..."
	}
	return string(b)
}

// MaskKeys replaces every value whose object key matches re (at any depth) with the placeholder.
func MaskKeys(v any, re *regexp.Regexp) any {
	switch x := v.(type) {
	case map[string]any:
		for k, c := range x {
			if re.MatchString(k) {
				x[k] = placeholder
			} else {
				x[k] = MaskKeys(c, re)
			}
		}
	case []any:
		for i := range x {
			x[i] = MaskKeys(x[i], re)
		}
	}
	return v
}
