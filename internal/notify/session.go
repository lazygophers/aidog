package notify

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/sessionnamecache"
	"github.com/lazygophers/aidog/internal/logquery"
)

// sessionName is the client's name of the session a notification is about;
// the result is cached in session_name_cache.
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
	if c, err := d.Main.Reader.SessionNameCache.Query().Where(sessionnamecache.Client("claude_code"), sessionnamecache.SessionID(sid)).
		Select(sessionnamecache.FieldValue).First(db.Bg); err == nil {
		raw = c.Value
	}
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
	// An unchanged value writes nothing, which ent reports as a row not inserted.
	err := d.Main.Writer.SessionNameCache.Create().SetClient(client).SetSessionID(sid).SetValue(string(value)).SetUpdatedAt(time.Now().Unix()).
		OnConflict(sql.ConflictColumns(sessionnamecache.FieldClient, sessionnamecache.FieldSessionID),
			// Written as text: Ident would qualify both names with the table.
			sql.UpdateWhere(sql.P(func(b *sql.Builder) {
				b.WriteString("`" + sessionnamecache.FieldValue + "` <> `excluded`.`" + sessionnamecache.FieldValue + "`")
			})),
			sql.ResolveWith(func(u *sql.UpdateSet) {
				u.SetExcluded(sessionnamecache.FieldValue).SetExcluded(sessionnamecache.FieldUpdatedAt)
			})).Exec(db.Bg)
	_, err = db.Inserted(err)
	warn("session_name: write cache", err)
}
