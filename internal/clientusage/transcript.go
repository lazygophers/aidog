package clientusage

// On demand conversation text, read straight from the client files and never stored.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/db"
)

type TranscriptEntry struct {
	Timestamp string `json:"timestamp"`
	Role      string `json:"role"`
	Content   string `json:"content"`
}

// entry renders the value at path of the record; non-text content keeps the key order of the file.
func entry(line []byte, v any, role string, path ...string) TranscriptEntry {
	content := get(v, path...)
	e := TranscriptEntry{Role: role}
	ts, ok := get(v, "timestamp"), has(v, "timestamp")
	if !ok {
		ok = has(get(v, "time"), "created")
		ts = get(v, "time", "created")
	}
	if ok {
		if s, is := ts.(string); is {
			e.Timestamp = s
		} else {
			e.Timestamp = compact(ts)
		}
	}
	if s, is := content.(string); is {
		e.Content = s
	} else {
		e.Content = ordered(line, path...)
	}
	return e
}

// present is the first key v has, else "".
func present(v any, keys ...string) string {
	for _, k := range keys {
		if has(v, k) {
			return k
		}
	}
	return ""
}

// contentPath is parts or content, else the whole record.
func contentPath(v any) []string {
	if k := present(v, "parts", "content"); k != "" {
		return []string{k}
	}
	return nil
}

// ordered writes the value at path of line compactly, with strings unescaped and keys in file order.
func ordered(line []byte, path ...string) string {
	raw := json.RawMessage(line)
	for _, k := range path {
		var o map[string]json.RawMessage
		if json.Unmarshal(raw, &o) != nil {
			return "null"
		}
		raw = o[k]
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var b strings.Builder
	var value func() bool
	value = func() bool {
		t, err := dec.Token()
		if err != nil {
			return false
		}
		open, ok := t.(json.Delim)
		if !ok {
			b.WriteString(compact(t))
			return true
		}
		b.WriteRune(rune(open))
		for i := 0; dec.More(); i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			if open == '{' {
				if !value() {
					return false
				}
				b.WriteByte(':')
			}
			if !value() {
				return false
			}
		}
		end, err := dec.Token()
		if d, ok := end.(json.Delim); ok && err == nil {
			b.WriteRune(rune(d))
			return true
		}
		return false
	}
	value()
	return b.String()
}

func jsonlEntry(client, session string, line []byte, v any) (TranscriptEntry, bool) {
	none := TranscriptEntry{}
	switch client {
	case "claude_code":
		role := str(v, "type")
		if get(v, "sessionId") != any(session) || role != "user" && role != "assistant" {
			return none, false
		}
		if has(get(v, "message"), "content") {
			return entry(line, v, role, "message", "content"), true
		}
		if has(v, "message") {
			return entry(line, v, role, "message"), true
		}
	case "codex":
		if str(v, "type") == "response_item" {
			item := get(v, "payload", "item")
			kind, ok := get(item, "type").(string)
			if !ok || kind == "reasoning" {
				return none, false
			}
			role, ok := get(item, "role").(string)
			if !ok {
				switch kind {
				case "function_call", "custom_tool_call":
					role = "tool call"
				case "function_call_output", "custom_tool_call_output":
					role = "tool result"
				default:
					role = "assistant"
				}
			}
			if has(item, "content") {
				return entry(line, v, role, "payload", "item", "content"), true
			}
			return entry(line, v, role, "payload", "item"), true
		}
		if str(v, "payload", "type") == "user_message" && has(get(v, "payload"), "message") {
			return entry(line, v, "user", "payload", "message"), true
		}
	case "gemini_cli":
		role := map[string]string{"user": "user", "gemini": "assistant"}[str(v, "type")]
		key := present(v, "content", "message")
		if str(v, "id") != "" && role != "" && key != "" {
			return entry(line, v, role, key), true
		}
	}
	return none, false
}

func jsonlTranscript(path, client, session string) ([]TranscriptEntry, error) {
	text, err := os.ReadFile(path)
	if err == nil && !utf8.Valid(text) {
		err = errors.New("stream did not contain valid UTF-8")
	}
	if err != nil {
		return nil, errors.New("read client transcript: " + ioError(err))
	}
	var rows []any
	var lines [][]byte
	for _, line := range bytes.Split(text, []byte("\n")) {
		if v, ok := parseJSON(line); ok {
			rows, lines = append(rows, v), append(lines, line)
		}
	}
	belongs := func(v any) bool { return get(v, "payload", "id") == any(session) }
	if client == "gemini_cli" {
		belongs = func(v any) bool {
			if k := present(v, "sessionId", "session_id"); k != "" {
				return get(v, k) == any(session)
			}
			return get(v, "$set", "sessionId") == any(session)
		}
	}
	if (client == "codex" || client == "gemini_cli") && !slices.ContainsFunc(rows, belongs) {
		return nil, nil
	}
	var out []TranscriptEntry
	if client == "opencode" {
		if !slices.Contains(strings.Split(filepath.ToSlash(path), "/"), session) {
			return nil, nil
		}
		for i, v := range rows {
			if r := str(v, present(v, "role", "type")); r == "user" || r == "assistant" {
				out = append(out, entry(lines[i], v, r, contentPath(v)...))
			}
		}
		return out, nil
	}
	for i, v := range rows {
		if e, ok := jsonlEntry(client, session, lines[i], v); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func column(c *sql.DB, q string, args ...any) (out [][2]sql.NullString, err error) {
	rows, err := c.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r [2]sql.NullString
		if err := rows.Scan(&r[0], &r[1]); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// opencodeTranscript reads the session and its child sessions from the database.
func opencodeTranscript(path, session string) (out []TranscriptEntry, err error) {
	c, err := openReadOnly(path)
	if err != nil {
		return nil, errors.New("open OpenCode transcript: " + err.Error())
	}
	defer c.Close()
	sessions, messages := "session", "message"
	ok, err := tableExists(c, "session_v2")
	if err != nil {
		return nil, err
	}
	if ok {
		sessions, messages = "session_v2", "session_message"
	}
	for _, table := range []string{sessions, messages} {
		if ok, err := tableExists(c, table); err != nil || !ok {
			return nil, err
		}
	}
	ids := []string{session}
	var parented bool
	if err := c.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name='parent_id')", sessions).Scan(&parented); err != nil {
		return nil, err
	}
	if parented {
		all, err := column(c, "SELECT id, parent_id FROM "+sessions)
		if err != nil {
			return nil, err
		}
		for added := true; added; {
			added = false
			for _, r := range all {
				if r[1].Valid && slices.Contains(ids, r[1].String) && !slices.Contains(ids, r[0].String) {
					ids, added = append(ids, r[0].String), true
				}
			}
		}
	}
	for _, id := range ids {
		data, err := column(c, "SELECT data, NULL FROM "+messages+" WHERE session_id = ? ORDER BY rowid", id)
		if err != nil {
			return nil, err
		}
		for _, r := range data {
			v, ok := parseJSON([]byte(r[0].String))
			if !ok {
				continue
			}
			if s := str(v, present(v, "role", "type")); s == "user" || s == "assistant" {
				out = append(out, entry([]byte(r[0].String), v, s, contentPath(v)...))
			}
		}
	}
	return out, nil
}

// transcriptFiles lists *.json and *.jsonl under root, never following a link out of it.
func transcriptFiles(root string) []string {
	if isFile(root) {
		return []string{root}
	}
	var out []string
	seen := map[string]bool{}
	var walk func(string)
	walk = func(dir string) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			p, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name()))
			if err != nil || p != root && !strings.HasPrefix(p, root+string(filepath.Separator)) {
				continue
			}
			if isDir(p) {
				// shortcut: Rust has no cycle guard and would not return on one.
				if !seen[p] {
					seen[p] = true
					walk(p)
				}
			} else if ext := filepath.Ext(p); ext == ".json" || ext == ".jsonl" {
				out = append(out, p)
			}
		}
	}
	walk(root)
	sortPaths(out)
	return out
}

// transcript needs both switches: client usage for this client and transcript reading.
func transcript(d *db.DB, client, session string) ([]TranscriptEntry, error) {
	a, ok := adapters[client]
	if !ok {
		return nil, errors.New("unsupported client")
	}
	consent := LoadConsent(d)
	if !TranscriptConsent(d) || !consent.Enabled[client] {
		return nil, errors.New("Transcript reading requires both client usage and transcript consent")
	}
	root, ok := a.root()
	if !ok {
		return nil, errors.New("client data root unavailable")
	}
	root, err := filepath.EvalSymlinks(root)
	if err == nil {
		root, err = filepath.Abs(root)
	}
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, errors.New("client data root: " + ioError(err))
	}
	out := []TranscriptEntry{}
	for _, p := range transcriptFiles(root) {
		var rows []TranscriptEntry
		var err error
		switch ext := filepath.Ext(p); {
		case ext == ".db" && client == "opencode":
			rows, err = opencodeTranscript(p, session)
		case ext == ".jsonl" || ext == ".json" && client == "opencode":
			rows, err = jsonlTranscript(p, client, session)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	slices.SortStableFunc(out, func(a, b TranscriptEntry) int { return strings.Compare(a.Timestamp, b.Timestamp) })
	return out, nil
}
