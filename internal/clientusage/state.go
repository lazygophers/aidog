package clientusage

// Running state of sessions.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientfileprogress"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientsession"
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
	q := d.ClientUsage.Reader.ClientSession.Query().Where(clientsession.SessionIDIn(ids...))
	if client != nil {
		q.Where(clientsession.ClientCode(*client))
	}
	rows := []SessionState{}
	// A file shared by several sessions (opencode.db) does not count as activity.
	err := q.Modify(func(s *sql.Selector) {
		p := sql.Table(clientfileprogress.Table)
		written := sql.Select(sql.Max(p.C(clientfileprogress.FieldMtimeMs))).From(p).Where(sql.And(
			sql.ColumnsEQ(p.C(clientfileprogress.FieldClientCode), s.C(clientsession.FieldClientCode)),
			sql.ColumnsEQ(p.C(clientfileprogress.FieldSessionID), s.C(clientsession.FieldSessionID))))
		s.SelectExpr(db.Col(s, clientsession.FieldClientCode, "clientCode"), db.Col(s, clientsession.FieldSessionID, "sessionId"),
			sql.ExprFunc(func(b *sql.Builder) {
				b.WriteString("MAX(").Ident(s.C(clientsession.FieldLastCallMs)).WriteString(", COALESCE((").Join(written).
					WriteString("), 0)) AS `lastActivityMs`")
			}))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, wrapErr("client_session_activity", err)
	}
	var claude []string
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
		found, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.DeletedAt(0), proxylog.Done(false),
			proxylog.CreatedAtGTE(now-inflightWindow), proxylog.SessionIDIn(claude...)).
			Unique(true).Select(proxylog.FieldSessionID).Strings(db.Bg)
		if err != nil {
			return nil, err
		}
		for _, id := range found {
			inflight[id] = true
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
