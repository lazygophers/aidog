package clientusage

// Running state of sessions (Rust state.rs).

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
)

const (
	runningWithin  = 2 * 60_000
	idleWithin     = 30 * 60_000
	inflightWindow = 5 * 60_000
)

type SessionState struct {
	ClientCode     string `json:"clientCode"`
	SessionID      string `json:"sessionId"`
	State          string `json:"state"`  // running / idle / stopped
	Source         string `json:"source"` // pid_file / gateway / activity
	LastActivityMs int64  `json:"lastActivityMs"`
}

type pidEntry struct {
	pid    int64
	status string
	start  string
}

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }

func claudeSessionsDir() (string, bool) { return underHome(".claude", "sessions") }

// pidFiles groups the complete ~/.claude/sessions/<pid>.json by session id.
func pidFiles(dir string) map[string][]pidEntry {
	out := map[string][]pidEntry{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		v, ok := readJSON(filepath.Join(dir, e.Name()))
		pid, ok1 := num(v, "pid")
		sid, ok2 := get(v, "sessionId").(string)
		status, ok3 := get(v, "status").(string)
		start, ok4 := get(v, "procStart").(string)
		if ok && ok1 && pid >= 0 && ok2 && ok3 && ok4 {
			out[sid] = append(out[sid], pidEntry{int64(uint32(pid)), status, start})
		}
	}
	return out
}

// procStart is the UTC lstart of a live process; it guards against pid reuse.
func procStart(pid int64) string {
	cmd := exec.Command("ps", "-p", itoa(int(pid)), "-o", "lstart=")
	cmd.Env = append(os.Environ(), "TZ=UTC")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return normalize(string(out))
}

func activityState(last, now int64) string {
	switch age := now - last; {
	case age <= runningWithin:
		return "running"
	case age <= idleWithin:
		return "idle"
	}
	return "stopped"
}

// SessionStates reports, per session, the pid file, the gateway request in flight or the last activity.
func SessionStates(d *db.DB, client *string, ids []string) ([]SessionState, error) {
	if len(ids) == 0 {
		return []SessionState{}, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	// A file shared by several sessions (opencode.db) does not count as activity.
	q := "SELECT s.client_code, s.session_id, MAX(s.last_call_ms, COALESCE((SELECT MAX(p.mtime_ms) FROM client_file_progress p " +
		"WHERE p.client_code = s.client_code AND p.path IN (SELECT c.source_file_id FROM client_call c " +
		"WHERE c.client_code = s.client_code AND c.session_id = s.session_id) AND NOT EXISTS (SELECT 1 FROM client_call o " +
		"WHERE o.source_file_id = p.path AND o.session_id <> s.session_id)), 0)) FROM client_session s WHERE s.session_id IN (" + marks + ")"
	activityArgs := args
	if client != nil {
		q, activityArgs = q+" AND s.client_code = ?", append(args[:len(args):len(args)], *client)
	}
	rows, err := query(d, func(r *sql.Rows) (s SessionState, err error) {
		err = r.Scan(&s.ClientCode, &s.SessionID, &s.LastActivityMs)
		return s, err
	}, q, activityArgs...)
	if err != nil {
		return nil, wrapErr("client_session_activity", err)
	}
	var claude []any
	for _, r := range rows {
		if r.ClientCode == "claude_code" {
			claude = append(claude, r.SessionID)
		}
	}
	now := nowMs()
	pids, inflight := map[string][]pidEntry{}, map[string]bool{}
	// Only Claude sessions use the two extra signals.
	if len(claude) > 0 {
		if dir, ok := claudeSessionsDir(); ok {
			pids = pidFiles(dir)
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(claude)), ",")
		found, err := d.Log.Read.Query("SELECT DISTINCT session_id FROM proxy_log WHERE deleted_at = 0 AND done = 0 AND created_at >= ? AND session_id IN ("+marks+")",
			append([]any{now - inflightWindow}, claude...)...)
		if err != nil {
			return nil, err
		}
		defer found.Close()
		for found.Next() {
			var id string
			if err := found.Scan(&id); err != nil {
				return nil, err
			}
			inflight[id] = true
		}
		if err := found.Err(); err != nil {
			return nil, err
		}
	}
	for i := range rows {
		r := &rows[i]
		live, busy := false, false
		if r.ClientCode == "claude_code" {
			// A resumed session can have several pid files: any live one counts.
			for _, e := range pids[r.SessionID] {
				if start := procStart(e.pid); start != "" && start == normalize(e.start) {
					live, busy = true, busy || e.status == "busy"
				}
			}
		}
		switch {
		case busy:
			r.State, r.Source = "running", "pid_file"
		case r.ClientCode == "claude_code" && inflight[r.SessionID]:
			r.State, r.Source = "running", "gateway"
		case live:
			r.State, r.Source = "idle", "pid_file"
		default:
			r.State, r.Source = activityState(r.LastActivityMs, now), "activity"
		}
	}
	return rows, nil
}
