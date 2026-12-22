package proxy

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/lazygophers/aidog/internal/router"
)

type group struct {
	router.Group
}

// keyCandidates lists the values that may be a group key, in the order Rust tries them.
func keyCandidates(h http.Header, q url.Values) []string {
	var out []string
	if v := strings.TrimSpace(header(h, "authorization")); v != "" {
		out = append(out, v)
		if i := strings.IndexFunc(v, unicode.IsSpace); i >= 0 {
			out = append(out, strings.TrimSpace(v[i:]))
		}
	}
	for _, n := range []string{"x-api-key", "api-key", "x-goog-api-key"} {
		out = append(out, strings.TrimSpace(header(h, n)))
	}
	out = append(out, q.Get("api_key"), q.Get("key"))
	keys := out[:0]
	for _, k := range out {
		if k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// resolveGroup matches X-Aidog-Group, else the first credential that is a group key.
// token is the first credential, "" when the request carried none.
func (s *Server) resolveGroup(r *http.Request) (g group, token string, ok bool) {
	keys := keyCandidates(r.Header, r.URL.Query())
	if len(keys) > 0 {
		token = keys[0]
	}
	if hint := strings.TrimSpace(r.Header.Get("x-aidog-group")); hint != "" {
		keys = []string{hint}
	}
	for _, k := range keys {
		var mode, mappings string
		err := s.d.Platform.Read.QueryRow(`SELECT id, group_key, routing_mode, model_mappings, max_retries,
			request_timeout_secs, connect_timeout_secs FROM "group" WHERE group_key = ? AND deleted_at = 0`, k).
			Scan(&g.ID, &g.Key, &mode, &mappings, &g.MaxRetries, &g.RequestTimeout, &g.ConnectTimeout)
		if err == nil {
			g.Mode = strings.Trim(mode, `"`)
			if err := json.Unmarshal([]byte(mappings), &g.Mappings); err != nil && mappings != "" {
				slog.Warn("group model_mappings", "group_id", g.ID, "error", err)
			}
			return g, token, true
		}
	}
	return group{}, token, false
}

// joinUpstream appends apiPath to base, keeping a version segment they share only once.
func joinUpstream(base, apiPath string) string {
	base = strings.TrimRight(base, "/")
	first, _, _ := strings.Cut(strings.TrimLeft(apiPath, "/"), "/")
	if first != "" && base[strings.LastIndex(base, "/")+1:] == first {
		if rest, ok := strings.CutPrefix(apiPath, "/"+first); ok {
			return base + rest
		}
	}
	return base + apiPath
}
