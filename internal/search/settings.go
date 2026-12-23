package search

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Settings is mcp_tools/settings (Rust McpToolsSettings): the search config and the web_fetch switch and format.
type Settings struct {
	Search       Config
	FetchEnabled bool
	FetchFormat  string // markdown / html / text
}

// DefaultSettings is the value when the setting is absent or does not parse.
func DefaultSettings() Settings {
	return Settings{Search: DefaultConfig(), FetchEnabled: true, FetchFormat: "markdown"}
}

// ParseSettings reads the stored mcp_tools/settings value ("" = absent) as load_mcp_tools_settings does:
// the old search shape is migrated first and returned as rewritten (nil when nothing changed) for the
// caller to write back; a value that does not decode gives the defaults.
func ParseSettings(raw string) (Settings, []byte) {
	if raw == "" || !json.Valid([]byte(raw)) {
		return DefaultSettings(), nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v any
	_ = dec.Decode(&v)
	var rewritten []byte
	if m, ok := v.(map[string]any); ok {
		if srch, ok := m["search"]; ok && MigrateSearch(&srch) {
			m["search"] = srch
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(m)
			rewritten = bytes.TrimSuffix(b.Bytes(), []byte("\n"))
		}
	}
	s, ok := decodeSettings(v)
	if !ok {
		return DefaultSettings(), rewritten
	}
	return s, rewritten
}

// decodeSettings applies serde's rules: absent fields take defaults, null or a wrong type fails.
func decodeSettings(v any) (Settings, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return Settings{}, false
	}
	s := DefaultSettings()
	if raw, ok := m["search"]; ok {
		if s.Search, ok = parseSearch(raw); !ok {
			return Settings{}, false
		}
	}
	if raw, ok := m["fetch"]; ok {
		f, ok := raw.(map[string]any)
		if !ok {
			return Settings{}, false
		}
		if e, ok := f["enabled"]; ok {
			if s.FetchEnabled, ok = e.(bool); !ok {
				return Settings{}, false
			}
		}
		if e, ok := f["format"]; ok {
			if s.FetchFormat, _ = e.(string); s.FetchFormat != "markdown" && s.FetchFormat != "html" && s.FetchFormat != "text" {
				return Settings{}, false
			}
		}
	}
	return s, true
}

func strList(v any) ([]string, bool) {
	a, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(a))
	for _, x := range a {
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// parseSearch decodes a present search value (SearchProviderConfig field defaults: enabled true,
// sources empty, mode sequential, services empty, no SearXNG instances).
func parseSearch(v any) (Config, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return Config{}, false
	}
	c := Config{Enabled: true, Services: map[string][]string{}}
	if x, ok := m["enabled"]; ok {
		if c.Enabled, ok = x.(bool); !ok {
			return Config{}, false
		}
	}
	if x, ok := m["sources"]; ok {
		if c.Sources, ok = strList(x); !ok {
			return Config{}, false
		}
	}
	if x, ok := m["mode"]; ok {
		switch x {
		case "parallel":
			c.Parallel = true
		case "sequential":
		default:
			return Config{}, false
		}
	}
	if x, ok := m["services"]; ok {
		svc, ok := x.(map[string]any)
		if !ok {
			return Config{}, false
		}
		for id, sv := range svc {
			one, ok := sv.(map[string]any)
			if !ok {
				return Config{}, false
			}
			var keys []string
			if k, ok := one["keys"]; ok {
				if keys, ok = strList(k); !ok {
					return Config{}, false
				}
			}
			c.Services[id] = keys
		}
	}
	if x, ok := m["searxng_base_urls"]; ok {
		if c.SearxngURLs, ok = strList(x); !ok {
			return Config{}, false
		}
	}
	return c, true
}
