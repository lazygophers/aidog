package logquery

// Session grouping of proxy_log. Port of Rust aidog_stats/src/session_stats.rs and the cached
// client session names of aidog_notification/src/session_name.rs.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
)

const (
	sessionLimit = 200
	titleRunes   = 60
	nameRunes    = 24
)

// 会话统计聚合行（magpie 票 08）：`get_session_stats` 按 `proxy_log.session_key`
// 聚合近 N 天的请求级数据。空 session_key 不产生行。
//
//tsgen:export
type SessionStats struct {
	// 会话归组键（派生规则见 `ProxyLog.session_key`）
	SessionKey string `json:"session_key"`
	// 标题 = 该会话首条有 request_body 的请求前 60 字符；log_user_request 关着取不到 → 空串
	// （UI 显示「未命名会话」）
	Title string `json:"title"`
	// 窗口内请求数
	Requests     int64 `json:"requests"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CacheTokens  int64 `json:"cache_tokens"`
	// 窗口内预估花费合计（$）
	EstCost float64 `json:"est_cost"`
	// 窗口内首条请求 created_at（毫秒 epoch）
	FirstCreatedAt int64 `json:"first_created_at"`
	// 窗口内末条请求 created_at（毫秒 epoch）
	LastCreatedAt int64 `json:"last_created_at"`
	// 会话末条请求所属分组（同会话跨分组取最新一条的值）；空串 = 无
	GroupKey string `json:"group_key"`
	// 会话末条请求的客户端标识（`client` 列）；空串 = 无
	Client string `json:"client"`
	// 会话末条请求的 `x-claude-code-session-id` 原值（`claude --resume` 用）；空串 = 无
	SessionID string `json:"session_id"`
}

func GetSessionStats(d *db.DB, days *uint32, clients *[]string) ([]SessionStats, error) {
	n := uint32(7)
	if days != nil {
		n = min(max(*days, 1), 90)
	}
	q := query{}
	q.add("deleted_at = 0 AND session_key != ''")
	q.add("created_at >= ?", nowMs()-int64(n)*dayMs)
	if clients != nil && len(*clients) > 0 {
		q.in("client", "IN", *clients)
	}
	wrap := func(err error) error { return fmt.Errorf("session stats agg: %w", err) }
	out, err := collect(d.Log.Read, func(rows *sql.Rows) (s SessionStats, err error) {
		var in, outTokens, cache sql.NullInt64
		var cost sql.NullFloat64
		err = rows.Scan(&s.SessionKey, &s.Requests, &in, &outTokens, &cache, &cost, &s.FirstCreatedAt, &s.LastCreatedAt)
		s.InputTokens, s.OutputTokens, s.CacheTokens, s.EstCost = in.Int64, outTokens.Int64, cache.Int64, cost.Float64
		return s, err
	}, "SELECT session_key, COUNT(*), SUM(input_tokens), SUM(output_tokens), SUM(cache_tokens), SUM(est_cost), MIN(created_at), MAX(created_at) FROM proxy_log WHERE "+
		q.and()+" GROUP BY session_key ORDER BY MAX(created_at) DESC LIMIT "+strconv.Itoa(sessionLimit), q.args...)
	if err != nil {
		return nil, wrap(err)
	}
	if len(out) == 0 {
		return out, nil
	}
	keys := make([]string, len(out))
	for i, s := range out {
		keys[i] = s.SessionKey
	}
	q.in("session_key", "IN", keys)

	// Per session: requests and latest session id of each client, and the last group.
	type use struct {
		count, seq int
		sid        string
	}
	byClient := map[string]map[string]*use{}
	group, anySid := map[string]string{}, map[string]string{}
	seq := 0
	_, err = collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var key, gk, client, sid string
		if err := rows.Scan(&key, &gk, &client, &sid); err != nil {
			return struct{}{}, err
		}
		seq++
		group[key] = gk
		if byClient[key] == nil {
			byClient[key] = map[string]*use{}
		}
		u := byClient[key][client]
		if u == nil {
			u = &use{}
			byClient[key][client] = u
		}
		u.count++
		u.seq = seq
		if sid != "" {
			u.sid, anySid[key] = sid, sid
		}
		return struct{}{}, nil
	}, "SELECT session_key, group_key, client, session_id FROM proxy_log WHERE "+q.and()+" ORDER BY created_at ASC", q.args...)
	if err != nil {
		return nil, wrap(err)
	}

	// The title is the start of the first request body kept.
	titles := map[string]string{}
	_, err = collect(d.Log.Read, func(rows *sql.Rows) (struct{}, error) {
		var key, body string
		var raw any
		if err := rows.Scan(&key, &raw); err != nil {
			return struct{}{}, err
		}
		if _, done := titles[key]; done {
			return struct{}{}, nil
		}
		err := large{&body}.Scan(raw)
		titles[key] = firstRunes(body, titleRunes)
		return struct{}{}, err
	}, "SELECT session_key, request_body FROM proxy_log WHERE "+q.and()+" AND request_body != '' ORDER BY created_at ASC", q.args...)
	if err != nil {
		return nil, wrap(err)
	}

	for i := range out {
		s := &out[i]
		var top *use
		// The dominant client has the most requests; ties go to the one seen last.
		for client, u := range byClient[s.SessionKey] {
			if top == nil || u.count > top.count || u.count == top.count && u.seq > top.seq {
				top, s.Client = u, client
			}
		}
		if top != nil {
			if s.SessionID = top.sid; s.SessionID == "" {
				s.SessionID = anySid[s.SessionKey]
			}
		}
		s.GroupKey, s.Title = group[s.SessionKey], titles[s.SessionKey]
		if s.Title == "" && s.Client != "" && s.SessionID != "" {
			s.Title = sessionName(d, s.Client, s.SessionID)
		}
	}
	return out, nil
}

// shortName is the first line, trimmed and cut to 24 characters with an ellipsis.
func shortName(raw string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(raw), "\n")
	line = strings.TrimSpace(line)
	if cut := firstRunes(line, nameRunes); cut != line {
		return cut + "…"
	}
	return line
}

// ShortName and CodexName are the name rules the notification module shares.
func ShortName(raw string) string                 { return shortName(raw) }
func CodexName(home, tid string) (string, string) { return codexName(home, tid) }

// sessionName is the client's own name of a session: the cache, else the client's files.
func sessionName(d *db.DB, client, sid string) string {
	if sid = strings.TrimSpace(sid); sid == "" {
		return ""
	}
	cache := func() (raw string) {
		_ = d.Main.Read.QueryRow("SELECT value FROM session_name_cache WHERE client = ? AND session_id = ?", client, sid).Scan(&raw)
		return raw
	}
	put := func(v map[string]any) {
		b, _ := json.Marshal(v)
		if string(b) == cache() {
			return
		}
		_, err := d.Main.Write.Exec(`INSERT INTO session_name_cache (client, session_id, value, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(client, session_id) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, client, sid, string(b), nowMs()/1000)
		warn("session_name: write cache failed", err)
	}
	var cached struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(cache()), &cached) == nil && cached.Name != "" {
		return cached.Name
	}
	home, _ := os.UserHomeDir()
	switch client {
	case "claude_code":
		name := claudeName(filepath.Join(home, ".claude", "projects"), sid)
		if name != "" {
			put(map[string]any{"name": name, "source": "", "offset": 0})
		}
		return name
	case "codex":
		codex := os.Getenv("CODEX_HOME")
		if codex == "" {
			codex = filepath.Join(home, ".codex")
		}
		name, source := codexName(codex, sid)
		if name != "" {
			put(map[string]any{"name": name, "source": source})
		}
		return name
	}
	return ""
}

// claudeName reads the title lines of <sid>.jsonl under the projects directory; custom-title wins.
func claudeName(root, sid string) string {
	if sid != filepath.Base(sid) {
		return ""
	}
	content, err := os.ReadFile(filepath.Join(root, sid+".jsonl"))
	if err != nil {
		dirs, _ := os.ReadDir(root)
		for _, e := range dirs {
			if content, err = os.ReadFile(filepath.Join(root, e.Name(), sid+".jsonl")); err == nil {
				break
			}
		}
	}
	name, custom := "", false
	for _, line := range bytes.Split(content, []byte("\n")) {
		var v map[string]any
		if json.Unmarshal(line, &v) != nil {
			continue
		}
		var key string
		switch v["type"] {
		case "custom-title":
			key = "customTitle"
		case "ai-title":
			key = "aiTitle"
		default:
			continue
		}
		raw, _ := v[key].(string)
		if t := shortName(raw); t != "" && !(key == "aiTitle" && custom) {
			name, custom = t, key == "customTitle"
		}
	}
	return name
}

// codexName is the latest rename of the thread, else its title in the newest state database.
func codexName(home, tid string) (string, string) {
	if content, err := os.ReadFile(filepath.Join(home, "session_index.jsonl")); err == nil {
		lines := bytes.Split(content, []byte("\n"))
		for i := len(lines) - 1; i >= 0; i-- {
			var v map[string]any
			if json.Unmarshal(lines[i], &v) != nil || v["id"] != tid {
				continue
			}
			raw, _ := v["thread_name"].(string)
			if t := shortName(raw); t != "" {
				return t, "codex_rename"
			}
		}
	}
	entries, _ := os.ReadDir(home)
	newest, path := -1, ""
	for _, e := range entries {
		if s, ok := strings.CutPrefix(e.Name(), "state_"); ok {
			if s, ok = strings.CutSuffix(s, ".sqlite"); ok {
				if v, err := strconv.Atoi(s); err == nil && v > newest {
					newest, path = v, filepath.Join(home, e.Name())
				}
			}
		}
	}
	if path == "" {
		return "", ""
	}
	title, _ := db.ForeignText(path, "SELECT title FROM threads WHERE id = ?", tid)
	return shortName(title), "codex_title"
}
