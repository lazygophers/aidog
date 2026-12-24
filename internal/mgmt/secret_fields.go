package mgmt

// Secrets are write-only over HTTP (Rust aidog_rpc/src/secret_fields.rs): reads mask them,
// writes that send the mask back keep the stored value.

import (
	"maps"
	"slices"
	"strings"
)

const mask = "***"

// secretPaths are JSON path suffixes; segments ignore case and underscores, array indexes are no segment.
var secretPaths = [][]string{
	{"api_key"}, {"keys"}, {"auth_token"}, {"bot_token"}, {"password"}, {"passphrase"}, {"private_key"},
	{"webhook", "url"}, {"bark", "url"}, {"discord", "url"}, {"slack", "url"}, {"feishu", "url"},
}

// secretExtraKeys are the secrets inside the platform's extra JSON string.
var secretExtraKeys = []string{"auth_header", "auth_template", "balance_api_key"}

func norm(k string) string { return strings.ToLower(strings.ReplaceAll(k, "_", "")) }

func isSecretPath(path []string) bool {
	return slices.ContainsFunc(secretPaths, func(sp []string) bool {
		return len(path) >= len(sp) && slices.EqualFunc(path[len(path)-len(sp):], sp, func(a, b string) bool { return a == norm(b) })
	})
}

type visit func(path []string, value string) string

// walk replaces every secret string under v with f of it.
func walk(v any, path []string, f visit) any {
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			nk := norm(k)
			p := append(path, nk)
			s, isString := v[k].(string)
			switch {
			case isString && nk == "extra":
				v[k] = walkExtra(s, p, f)
			case isString && isSecretPath(p):
				v[k] = f(p, s)
			default:
				v[k] = walk(v[k], p, f)
			}
		}
	case []any:
		for i, c := range v {
			if s, ok := c.(string); ok && isSecretPath(path) {
				v[i] = f(path, s)
			} else {
				v[i] = walk(c, path, f)
			}
		}
	}
	return v
}

func walkExtra(s string, path []string, f visit) string {
	v, _ := decodeJSON([]byte(s))
	o, ok := v.(map[string]any)
	if !ok || !walkExtraObject(o, path, f) {
		return s
	}
	b, err := encode(o)
	if err != nil {
		return s
	}
	return string(b)
}

// walkExtraObject reports whether it changed something; sub objects carry their name in the path.
func walkExtraObject(o map[string]any, path []string, f visit) (changed bool) {
	for _, k := range slices.Sorted(maps.Keys(o)) {
		p := append(path, norm(k))
		switch c := o[k].(type) {
		case string:
			if slices.ContainsFunc(secretExtraKeys, func(s string) bool { return norm(s) == norm(k) }) {
				if after := f(p, c); after != c {
					o[k], changed = after, true
				}
			}
		case map[string]any:
			changed = walkExtraObject(c, p, f) || changed
		}
	}
	return changed
}

// maskValue hides every non-empty secret in place.
func maskValue(v any) {
	walk(v, nil, func(_ []string, s string) string {
		if s == "" {
			return s
		}
		return mask
	})
}

// restoreValue fills masked secrets of v with the old value at the same path, in order of appearance.
func restoreValue(v, old any) any {
	olds := map[string][]string{}
	// walk rewrites in place; returning the same string keeps old unchanged.
	walk(old, nil, func(p []string, s string) string {
		k := strings.Join(p, "\x00")
		olds[k] = append(olds[k], s)
		return s
	})
	return walk(v, nil, func(p []string, s string) string {
		k := strings.Join(p, "\x00")
		if s != mask || len(olds[k]) == 0 {
			return s
		}
		next := olds[k][0]
		olds[k] = olds[k][1:]
		return next
	})
}
