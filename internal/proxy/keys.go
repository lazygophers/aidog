package proxy

// Group keys (ADR 0009): the places a client may carry its group key, and custom header channels
// declared by passthrough platforms. Port of Rust gateway/proxy/endpoint.rs::{key_candidates,
// custom_key_channels, resolve_group}.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/lazygophers/aidog/internal/router"
)

// keyCandidate is one group key found in a request. The original value is prefix + key + suffix;
// passthrough replaces only the key part. Exactly one of headerName and query is set.
type keyCandidate struct {
	key, headerName, query, prefix, suffix string
}

var defaultKeyHeaders = []string{"x-api-key", "api-key", "x-goog-api-key"}

var keyQueryParams = []string{"api_key", "key"}

func isDefaultKeyHeader(name string) bool {
	return strings.EqualFold(name, "authorization") || slices.ContainsFunc(defaultKeyHeaders, func(h string) bool { return strings.EqualFold(h, name) })
}

type keyChannel struct{ header, template string }

// customKeyChannels reads the auth_header / auth_template of passthrough platforms.
func customKeyChannels(extras []string) []keyChannel {
	var out []keyChannel
	for _, extra := range extras {
		var cfg map[string]any
		if json.Unmarshal([]byte(extra), &cfg) != nil {
			continue
		}
		field := func(k string) string { s, _ := cfg[k].(string); return strings.TrimSpace(s) }
		h, t := field("auth_header"), field("auth_template")
		if h == "" && t == "" {
			continue
		}
		if t == "" {
			t = "Bearer {key}"
		}
		if !strings.Contains(t, "{key}") {
			continue
		}
		if h == "" {
			h = "authorization"
		}
		out = append(out, keyChannel{strings.ToLower(h), t})
	}
	return out
}

// customKeyHeaders are the custom channel headers outside the default ones, stripped before forwarding.
func customKeyHeaders(chs []keyChannel) []string {
	var names []string
	for _, c := range chs {
		if !isDefaultKeyHeader(c.header) {
			names = append(names, c.header)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (s *Server) keyChannels() []keyChannel {
	return router.Cached(s.d, router.CachePassthrough, struct{}{}, func() ([]keyChannel, bool) {
		rows, err := s.d.Platform.Read.Query(`SELECT extra FROM platform WHERE deleted_at = 0 AND platform_type IN ('"passthrough"', 'passthrough')`)
		if err != nil {
			slog.Warn("load_custom_key_channels: list_passthrough_extras failed", "error", err)
			return nil, false
		}
		defer rows.Close()
		var extras []string
		for rows.Next() {
			var e string
			if rows.Scan(&e) == nil {
				extras = append(extras, e)
			}
		}
		return customKeyChannels(extras), rows.Err() == nil
	})
}

// matchTemplate takes the key out of value by template pre{key}post (prefix and suffix ignore case).
func matchTemplate(value, template string) (keyCandidate, bool) {
	pre, post, _ := strings.Cut(template, "{key}")
	if len(value) < len(pre)+len(post) {
		return keyCandidate{}, false
	}
	head, tail := value[:len(pre)], value[len(value)-len(post):]
	if !strings.EqualFold(head, pre) || !strings.EqualFold(tail, post) {
		return keyCandidate{}, false
	}
	return keyCandidate{key: strings.TrimSpace(value[len(pre) : len(value)-len(post)]), prefix: head, suffix: tail}, true
}

// queryParam is the first value of name, percent-decoded; "" when absent or blank.
func queryParam(rawQuery, name string) string {
	for _, pair := range strings.Split(rawQuery, "&") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k != name {
			continue
		}
		if d := percentDecode(v, true); strings.TrimSpace(d) != "" {
			return d
		}
		return ""
	}
	return ""
}

// keyCandidates lists every key in the request in ADR 0009 order: custom channels, Authorization
// (whole, then after the first space), x-api-key, api-key, x-goog-api-key, ?api_key=, ?key=.
func keyCandidates(h http.Header, rawQuery string, custom []keyChannel) []keyCandidate {
	get := func(name string) string { return strings.TrimSpace(header(h, name)) }
	var out []keyCandidate
	for _, c := range custom {
		if v := get(c.header); v != "" {
			if k, ok := matchTemplate(v, c.template); ok {
				k.headerName = c.header
				out = append(out, k)
			}
		}
	}
	if v := get("authorization"); v != "" {
		out = append(out, keyCandidate{key: v, headerName: "authorization"})
		if i := strings.IndexFunc(v, unicode.IsSpace); i >= 0 {
			if rest := strings.TrimSpace(v[i+1:]); rest != "" {
				out = append(out, keyCandidate{key: rest, headerName: "authorization", prefix: v[:i] + " "})
			}
		}
	}
	for _, n := range defaultKeyHeaders {
		if v := get(n); v != "" {
			out = append(out, keyCandidate{key: v, headerName: n})
		}
	}
	for _, n := range keyQueryParams {
		if v := queryParam(rawQuery, n); v != "" {
			out = append(out, keyCandidate{key: v, query: n})
		}
	}
	return slices.DeleteFunc(out, func(c keyCandidate) bool { return c.key == "" })
}

// loadGroup finds the group with this key among all groups, cached as Rust list_groups is (the
// key comes from the client, so it is no cache key). Shared: read only.
func (s *Server) loadGroup(key string) (group, bool) {
	g, ok := router.Cached(s.d, router.CacheGroups, struct{}{}, func() (map[string]group, bool) { return s.readGroups() })[key]
	return g, ok
}

func (s *Server) readGroups() (map[string]group, bool) {
	rows, err := s.d.Platform.Read.Query(`SELECT id, group_key, name, routing_mode, model_mappings, max_retries,
		request_timeout_secs, connect_timeout_secs FROM "group" WHERE deleted_at = 0`)
	if err != nil {
		slog.Warn("resolve_group: list_groups failed", "error", err)
		return nil, false
	}
	defer rows.Close()
	out := map[string]group{}
	for rows.Next() {
		var g group
		var mode, mappings string
		if err := rows.Scan(&g.ID, &g.Key, &g.Name, &mode, &mappings, &g.MaxRetries, &g.RequestTimeout, &g.ConnectTimeout); err != nil {
			slog.Warn("resolve_group: list_groups failed", "error", err)
			return nil, false
		}
		g.Mode = strings.Trim(mode, `"`)
		if err := json.Unmarshal([]byte(mappings), &g.Mappings); err != nil && mappings != "" {
			slog.Warn("group model_mappings", "group_id", g.ID, "error", err)
		}
		out[g.Key] = g
	}
	return out, rows.Err() == nil
}

// resolveGroup: X-Aidog-Group alone when set, else the first candidate that is a group key.
// matched is the candidate the group was found by (nil for a hint with no equal candidate).
func (s *Server) resolveGroup(cands []keyCandidate, hint string) (g group, matched *keyCandidate, ok bool) {
	if hint != "" {
		if g, ok = s.loadGroup(hint); ok {
			for i := range cands {
				if cands[i].key == g.Key {
					return g, &cands[i], true
				}
			}
		}
		return g, nil, ok
	}
	for i := range cands {
		if g, ok = s.loadGroup(cands[i].key); ok {
			return g, &cands[i], true
		}
	}
	return group{}, nil, false
}
