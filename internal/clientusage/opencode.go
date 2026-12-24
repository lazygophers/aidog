package clientusage

// OpenCode: an SQLite database, or the older JSON store when there is no database (Rust reader_opencode.rs).

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
)

type ocScan struct {
	scan
	sessions []session
}

func isFile(p string) bool { i, err := os.Stat(p); return err == nil && i.Mode().IsRegular() }
func isDir(p string) bool  { i, err := os.Stat(p); return err == nil && i.IsDir() }

// OpencodeRoot is the database file or data directory of OpenCode.
func OpencodeRoot() (string, bool) { return opencodeRoot() }

func opencodeRoot() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	data, ok := os.LookupEnv("XDG_DATA_HOME")
	if !ok {
		data = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(data, "opencode")
	if db := filepath.Join(dir, "opencode.db"); isFile(db) {
		return db, true
	}
	return dir, true
}

// ocTime reads an RFC3339 string or a millisecond number.
func ocTime(v any) int64 {
	if s, ok := v.(string); ok {
		return rfc3339(s)
	}
	return i64(v)
}

func rootSession(id string, parents map[string]string) string {
	seen := map[string]bool{}
	for !seen[id] && parents[id] != "" {
		seen[id] = true
		id = parents[id]
	}
	return id
}

// message counts one assistant message with usage.
func (s *ocScan) message(v any, session string, sidechain bool, pos int64) {
	tokens, ok := get(v, "tokens").(map[string]any)
	if str(v, "type") != "assistant" || !ok {
		return
	}
	in, out, reasoning := i64(tokens, "input"), i64(tokens, "output"), i64(tokens, "reasoning")
	cr, cw := i64(tokens, "cache", "read"), i64(tokens, "cache", "write")
	if in+out+reasoning+cr+cw == 0 {
		return
	}
	model := get(v, "model", "id")
	if !has(get(v, "model"), "id") {
		model = get(v, "modelID")
	}
	name, _ := model.(string)
	s.add(usage{session: session, sidechain: sidechain, at: ocTime(get(v, "time", "created")), model: name, pos: pos,
		input: in, output: out, cacheRead: cr, cacheWrite: cw, reasoning: reasoning})
}

// jsonFiles lists every *.json under dir.
func jsonFiles(dir string, out *[]string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if isDir(p) {
			jsonFiles(p, out)
		} else if filepath.Ext(p) == ".json" {
			*out = append(*out, p)
		}
	}
}

// storeFiles lists the global layout storage/<kind> and the per-project storage/session/<perProject>.
func storeFiles(root, kind, perProject string) (out []string) {
	jsonFiles(filepath.Join(root, "storage", kind), &out)
	entries, _ := os.ReadDir(filepath.Join(root, "project"))
	for _, e := range entries {
		jsonFiles(filepath.Join(root, "project", e.Name(), "storage", "session", perProject), &out)
	}
	sortPaths(out)
	return out
}

func readJSON(path string) (any, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return parseJSON(b)
}

func sessionMap(root string) (parents map[string]string, meta map[string]session) {
	parents, meta = map[string]string{}, map[string]session{}
	for _, p := range storeFiles(root, "session", "info") {
		v, ok := readJSON(p)
		if id := str(v, "id"); ok && id != "" {
			parent := str(v, "parentID")
			if parent == "" {
				parent = str(v, "parent_id")
			}
			parents[id], meta[id] = parent, session{title: str(v, "title"), workdir: str(v, "directory")}
		}
	}
	return parents, meta
}

func (s *ocScan) stat(path string) error {
	info, err := os.Stat(path)
	if err == nil {
		s.size, s.mtime = info.Size(), info.ModTime().UnixMilli()
	}
	return err
}

// scanStore reads one message file of the JSON store.
func scanStore(path, root string) (s ocScan, err error) {
	if err := s.stat(path); err != nil {
		return s, errors.New(ioError(err))
	}
	sid := filepath.Base(filepath.Dir(path))
	if sid == "." || sid == "/" {
		return s, errors.New("message file has no session dir")
	}
	parents, meta := sessionMap(root)
	top := rootSession(sid, parents)
	b, err := os.ReadFile(path)
	if err != nil {
		return s, errors.New(ioError(err))
	}
	v, ok := parseJSON(b)
	if !ok {
		s.parseErrors++
		return s, nil
	}
	s.message(v, top, parents[sid] != "", 0)
	if m, ok := meta[top]; ok {
		m.id, m.first, m.last = top, s.first, s.last
		s.sessions = append(s.sessions, m)
	}
	return s, nil
}

// openReadOnly never writes to the client's database.
func openReadOnly(path string) (*sql.DB, error) {
	return sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: path}).String()+"?mode=ro&_mutex=no")
}

func tableExists(c *sql.DB, name string) (ok bool, err error) {
	err = c.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name=?)", name).Scan(&ok)
	return ok, err
}

// scanDB reads the whole database; session_v2 marks the newer generation.
func scanDB(path string) (s ocScan, err error) {
	if err := s.stat(path); err != nil {
		return s, errors.New(ioError(err))
	}
	c, err := openReadOnly(path)
	if err != nil {
		return s, err
	}
	defer c.Close()
	sessions, messages := "session", "message"
	if ok, _ := tableExists(c, "session_v2"); ok {
		sessions, messages = "session_v2", "session_message"
	}
	parents, meta := map[string]string{}, map[string]session{}
	rows, err := c.Query("SELECT id, parent_id, title, directory FROM " + sessions + " ORDER BY id")
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var parent, title, dir sql.NullString
		if err := rows.Scan(&id, &parent, &title, &dir); err != nil {
			return s, err
		}
		parents[id], meta[id] = parent.String, session{title: title.String, workdir: dir.String}
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	span := map[string]session{}
	msgs, err := c.Query("SELECT rowid, session_id, data FROM " + messages + " ORDER BY rowid")
	if err != nil {
		return s, err
	}
	defer msgs.Close()
	for msgs.Next() {
		var rowid int64
		var sid, data string
		if err := msgs.Scan(&rowid, &sid, &data); err != nil {
			return s, err
		}
		v, ok := parseJSON([]byte(data))
		if !ok {
			s.parseErrors++
			continue
		}
		top := rootSession(sid, parents)
		s.message(v, top, parents[sid] != "", rowid)
		if t := ocTime(get(v, "time", "created")); t > 0 {
			e, ok := span[top]
			if !ok {
				e.first, e.last = t, t
			}
			e.first, e.last = min(e.first, t), max(e.last, t)
			span[top] = e
		}
	}
	if err := msgs.Err(); err != nil {
		return s, err
	}
	// Only root sessions with messages get a row.
	ids := make([]string, 0, len(span))
	for id := range span {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		m := meta[id]
		m.id, m.first, m.last = id, span[id].first, span[id].last
		s.sessions = append(s.sessions, m)
	}
	return s, nil
}

func opencodeFiles(root string) []string {
	if isFile(root) {
		return []string{root}
	}
	if db := filepath.Join(root, "opencode.db"); isFile(db) {
		return []string{db}
	}
	return storeFiles(root, "message", "message")
}
