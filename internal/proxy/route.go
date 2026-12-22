package proxy

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

type group struct {
	id              int64
	key             string
	request, dialer int64 // timeouts in seconds, 0 = system setting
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
		err := s.d.Platform.Read.QueryRow(`SELECT id, group_key, request_timeout_secs, connect_timeout_secs FROM "group"
			WHERE group_key = ? AND deleted_at = 0`, k).Scan(&g.id, &g.key, &g.request, &g.dialer)
		if err == nil {
			return g, token, true
		}
	}
	return group{}, token, false
}

type endpoint struct {
	Protocol   string `json:"protocol"`
	BaseURL    string `json:"base_url"`
	ClientType string `json:"client_type"`
}

type platform struct {
	id                                  int64
	name, kind, baseURL, apiKey, stored string
	endpoints                           []endpoint
}

// platform picks the group's platform. Candidate filtering and ordering are not ported:
// with several platforms the first enabled one by priority wins.
func (s *Server) platform(groupID int64) (platform, error) {
	var p platform
	var endpoints string
	err := s.d.Platform.Read.QueryRow(`SELECT p.id, p.name, p.platform_type, p.base_url, p.api_key, p.endpoints
		FROM group_platform gp JOIN platform p ON p.id = gp.platform_id
		WHERE gp.group_id = ? AND gp.deleted_at = 0 AND p.deleted_at = 0
		ORDER BY p.status = 'enabled' DESC, gp.priority, gp.id LIMIT 1`, groupID).
		Scan(&p.id, &p.name, &p.kind, &p.baseURL, &p.stored, &endpoints)
	if err != nil {
		return p, errors.New("no platform in group")
	}
	p.kind = strings.Trim(p.kind, `"`)
	if err := json.Unmarshal([]byte(endpoints), &p.endpoints); err != nil && endpoints != "" {
		slog.Warn("platform endpoints", "platform_id", p.id, "error", err)
	}
	if p.apiKey, err = s.d.DecryptField(p.stored); err != nil {
		return p, errors.New("platform api key cannot be decrypted")
	}
	return p, nil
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
