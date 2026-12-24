package notify

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
)

// sessionName is the client's name of the session a notification is about, as Rust
// aidog_notification/src/session_name.rs; the result is cached in session_name_cache.
func sessionName(d *db.DB, vars map[string]string) string {
	get := func(k string) string { return strings.TrimSpace(vars[k]) }
	home, _ := os.UserHomeDir()
	sid := get("session_id")
	if sid == "" {
		sid = get("session")
	}
	path := get("transcript_path")
	if sid == "" || path == "" {
		tid := get("thread_id")
		if tid == "" {
			return vars["session_name"]
		}
		codex := os.Getenv("CODEX_HOME")
		if codex == "" {
			codex = filepath.Join(home, ".codex")
		}
		name, source := logquery.CodexName(codex, tid)
		if name != "" {
			cacheName(d, "codex", tid, marshal(map[string]any{"name": name, "source": source}))
		}
		return name
	}
	// Any local caller sets these vars: only files under the projects directory are read.
	root := filepath.Join(home, ".claude", "projects") + string(filepath.Separator)
	if !strings.HasPrefix(path, root) || slices.Contains(strings.Split(path, string(filepath.Separator)), "..") {
		return ""
	}
	var cached struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Offset int    `json:"offset"`
	}
	var raw string
	_ = d.Main.Read.QueryRow("SELECT value FROM session_name_cache WHERE client = 'claude_code' AND session_id = ?", sid).Scan(&raw)
	_ = json.Unmarshal([]byte(raw), &cached)
	// shortcut: rereads the whole transcript instead of resuming at the offset; resume when
	// long transcripts make notifications slow.
	content, err := os.ReadFile(path)
	if err != nil {
		return cached.Name
	}
	end := len(content)
	if tail := content[bytes.LastIndexByte(content, '\n')+1:]; len(tail) > 0 && !json.Valid(tail) {
		end -= len(tail)
	}
	name, source := "", ""
	for _, line := range bytes.Split(content[:end], []byte("\n")) {
		var v map[string]any
		if json.Unmarshal(line, &v) != nil {
			continue
		}
		key, src := "", ""
		switch v["type"] {
		case "custom-title":
			key, src = "customTitle", "custom_title"
		case "ai-title":
			key, src = "aiTitle", "ai_title"
		default:
			continue
		}
		text, _ := v[key].(string)
		if t := logquery.ShortName(text); t != "" && !(src == "ai_title" && source == "custom_title") {
			name, source = t, src
		}
	}
	cached.Name, cached.Source, cached.Offset = name, source, end
	cacheName(d, "claude_code", sid, marshal(cached))
	return name
}

func cacheName(d *db.DB, client, sid string, value []byte) {
	_, err := d.Main.Write.Exec(`INSERT INTO session_name_cache (client, session_id, value, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(client, session_id) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
		WHERE value <> excluded.value`, client, sid, string(value), time.Now().Unix())
	warn("session_name: write cache", err)
}
