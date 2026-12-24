package clientusage

// The queries behind the client_usage_* commands.

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
)

// ClientImport is the last finished import of one client.
type ClientImport struct {
	FinishedAtMs  int64 `json:"finishedAtMs"`
	CallsImported int64 `json:"callsImported"`
}

type Status struct {
	Consent              Consent                 `json:"consent"`
	Import               ImportState             `json:"import"`
	PersistedParseErrors int64                   `json:"persistedParseErrors"`
	PerClient            map[string]ClientImport `json:"perClient"`
}

func GetStatus(d *db.DB) Status {
	s := Status{Consent: LoadConsent(d), Import: snapshot(), PerClient: map[string]ClientImport{}}
	for _, code := range codes {
		rows, _ := listProgress(d, code)
		for _, r := range rows {
			s.PersistedParseErrors += r.parseErrors
		}
	}
	type row struct {
		code string
		ClientImport
	}
	rows, _ := query(d, func(r *sql.Rows) (x row, err error) {
		err = r.Scan(&x.code, &x.FinishedAtMs, &x.CallsImported)
		return x, err
	}, "SELECT client_code, finished_at_ms, calls_imported FROM client_import_state")
	for _, r := range rows {
		s.PerClient[r.code] = r.ClientImport
	}
	return s
}

// window builds the time range condition with the optional client filter.
func window(from, to int64, client *string) (string, []any) {
	cond, args := " FROM client_call WHERE call_time_ms BETWEEN ?1 AND ?2", []any{from, to}
	if client != nil {
		cond, args = cond+" AND client_code = ?3", append(args, *client)
	}
	return cond, args
}

func wrapErr(name string, err error) error { return fmt.Errorf("%s: %w", name, err) }

type Summary struct {
	Calls            int64   `json:"calls"`
	UnpricedCalls    int64   `json:"unpricedCalls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ReasoningTokens  int64   `json:"reasoningTokens"`
	Cost             float64 `json:"cost"`
}

func wrap[T any](name string, v T, err error) (T, error) {
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
	}
	return v, err
}

func GetSummary(d *db.DB, from, to int64, client *string) (s Summary, err error) {
	cond, args := window(from, to, client)
	err = d.ClientUsage.Read.QueryRow("SELECT COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), "+
		"COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0), COALESCE(SUM(reasoning_tokens),0), "+
		"COALESCE(SUM(cost),0), COUNT(CASE WHEN cost IS NULL THEN 1 END)"+cond, args...).Scan(&s.Calls, &s.InputTokens,
		&s.OutputTokens, &s.CacheReadTokens, &s.CacheWriteTokens, &s.ReasoningTokens, &s.Cost, &s.UnpricedCalls)
	return wrap("client_usage_summary", s, err)
}

// TrendRow is one UTC day.
type TrendRow struct {
	DayMs         int64   `json:"dayMs"`
	Calls         int64   `json:"calls"`
	InputTokens   int64   `json:"inputTokens"`
	OutputTokens  int64   `json:"outputTokens"`
	Cost          float64 `json:"cost"`
	UnpricedCalls int64   `json:"unpricedCalls"`
}

func Trend(d *db.DB, from, to int64, client *string) ([]TrendRow, error) {
	cond, args := window(from, to, client)
	rows, err := query(d, func(r *sql.Rows) (t TrendRow, err error) {
		err = r.Scan(&t.DayMs, &t.Calls, &t.InputTokens, &t.OutputTokens, &t.Cost, &t.UnpricedCalls)
		return t, err
	}, "SELECT (call_time_ms / 86400000) * 86400000, COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), "+
		"COALESCE(SUM(cost),0), COUNT(CASE WHEN cost IS NULL THEN 1 END)"+cond+" GROUP BY 1 ORDER BY 1", args...)
	return wrap("client_usage_trend", rows, err)
}

type ModelRow struct {
	Model            string  `json:"model"`
	Calls            int64   `json:"calls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	Cost             float64 `json:"cost"`
	UnpricedCalls    int64   `json:"unpricedCalls"`
}

func ByModel(d *db.DB, from, to int64, client *string) ([]ModelRow, error) {
	cond, args := window(from, to, client)
	rows, err := query(d, func(r *sql.Rows) (m ModelRow, err error) {
		err = r.Scan(&m.Model, &m.Calls, &m.InputTokens, &m.OutputTokens, &m.Cost, &m.UnpricedCalls, &m.CacheReadTokens, &m.CacheWriteTokens)
		return m, err
	}, "SELECT model, COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cost),0), "+
		"COUNT(CASE WHEN cost IS NULL THEN 1 END), COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0)"+
		cond+" GROUP BY model ORDER BY 5 DESC, 2 DESC", args...)
	return wrap("client_usage_by_model", rows, err)
}

type SessionRow struct {
	ClientCode       string  `json:"clientCode"`
	SessionID        string  `json:"sessionId"`
	Title            string  `json:"title"`
	Workdir          string  `json:"workdir"`
	FirstCallMs      int64   `json:"firstCallMs"`
	LastCallMs       int64   `json:"lastCallMs"`
	Calls            int64   `json:"calls"`
	Cost             float64 `json:"cost"`
	UnpricedCalls    int64   `json:"unpricedCalls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ReasoningTokens  int64   `json:"reasoningTokens"`
	SidechainCalls   int64   `json:"sidechainCalls"`
}

// HiddenRow is a session in the recycle bin.
type HiddenRow struct {
	SessionRow
	HiddenAt int64 `json:"hiddenAt"`
}

// sessions cuts the sorted sessions first and aggregates only their calls.
func sessions(d *db.DB, from, to int64, client *string, limit int64, hidden bool) ([]HiddenRow, error) {
	col, outer, join, filter, order := "", ", 0", "", " AND NOT EXISTS (SELECT 1 FROM client_session_hidden h WHERE h.client_code = s.client_code AND h.session_id = s.session_id)", "last_call_ms"
	if hidden {
		col, outer, filter, order = ", h.hidden_at AS hidden_at", ", s.hidden_at", "", "hidden_at"
		join = " JOIN client_session_hidden h ON h.client_code = s.client_code AND h.session_id = s.session_id"
	}
	args := []any{from, to}
	if client != nil {
		filter, args = filter+" AND s.client_code = ?3", append(args, *client)
	}
	q := fmt.Sprintf("SELECT s.client_code, s.session_id, s.title, s.workdir, s.first_call_ms, s.last_call_ms, "+
		"COUNT(c.id), COALESCE(SUM(c.cost),0), COUNT(CASE WHEN c.id IS NOT NULL AND c.cost IS NULL THEN 1 END), "+
		"COALESCE(SUM(c.input_tokens),0), COALESCE(SUM(c.output_tokens),0), COALESCE(SUM(c.cache_read_tokens),0), "+
		"COALESCE(SUM(c.cache_write_tokens),0), COALESCE(SUM(c.reasoning_tokens),0), COALESCE(SUM(c.is_sidechain),0)%s "+
		"FROM (SELECT s.*%s FROM client_session s%s WHERE 1=1%s ORDER BY %s DESC LIMIT %d) s "+
		"LEFT JOIN client_call c ON c.client_code = s.client_code AND c.session_id = s.session_id AND c.call_time_ms BETWEEN ?1 AND ?2 "+
		"GROUP BY s.id ORDER BY s.%s DESC", outer, col, join, filter, order, limit, order)
	return query(d, func(r *sql.Rows) (h HiddenRow, err error) {
		s := &h.SessionRow
		err = r.Scan(&s.ClientCode, &s.SessionID, &s.Title, &s.Workdir, &s.FirstCallMs, &s.LastCallMs, &s.Calls, &s.Cost,
			&s.UnpricedCalls, &s.InputTokens, &s.OutputTokens, &s.CacheReadTokens, &s.CacheWriteTokens, &s.ReasoningTokens,
			&s.SidechainCalls, &h.HiddenAt)
		return h, err
	}, q, args...)
}

func Sessions(d *db.DB, from, to int64, client *string, limit int64) ([]SessionRow, error) {
	rows, err := sessions(d, from, to, client, limit, false)
	out := make([]SessionRow, len(rows))
	for i, r := range rows {
		out[i] = r.SessionRow
	}
	return wrap("client_usage_sessions", out, err)
}

func HiddenSessions(d *db.DB, from, to int64) ([]HiddenRow, error) {
	rows, err := sessions(d, from, to, nil, 1<<63-1, true)
	return wrap("client_usage_hidden_sessions", rows, err)
}

// Hide only marks the session; files and usage rows stay.
func Hide(d *db.DB, client, id string) error {
	return write(d, "hide client_session", "INSERT INTO client_session_hidden (client_code, session_id, hidden_at) VALUES (?1,?2,?3) ON CONFLICT(client_code, session_id) DO NOTHING", client, id, nowMs())
}

func Unhide(d *db.DB, client, id string) error {
	return write(d, "unhide client_session", "DELETE FROM client_session_hidden WHERE client_code = ? AND session_id = ?", client, id)
}

func HiddenCount(d *db.DB) (n int64, err error) {
	err = d.ClientUsage.Read.QueryRow("SELECT COUNT(*) FROM client_session_hidden h JOIN client_session s ON s.client_code = h.client_code AND s.session_id = h.session_id").Scan(&n)
	return wrap("client_usage_hidden_count", n, err)
}

// ModelSegment merges neighbouring calls of one model.
type ModelSegment struct {
	Model            string `json:"model"`
	Calls            int64  `json:"calls"`
	FirstCallMs      int64  `json:"firstCallMs"`
	LastCallMs       int64  `json:"lastCallMs"`
	InputTokens      int64  `json:"inputTokens"`
	OutputTokens     int64  `json:"outputTokens"`
	CacheReadTokens  int64  `json:"cacheReadTokens"`
	CacheWriteTokens int64  `json:"cacheWriteTokens"`
}

type TokenPoint struct {
	CallTimeMs       int64 `json:"callTimeMs"`
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
}

// AgentGroup is the main line or one subagent of a session.
type AgentGroup struct {
	Kind             string  `json:"kind"`
	AgentID          *string `json:"agentId"`
	AgentType        *string `json:"agentType"`
	Calls            int64   `json:"calls"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	Cost             float64 `json:"cost"`
	UnpricedCalls    int64   `json:"unpricedCalls"`
}

type Detail struct {
	ModelChain   []ModelSegment    `json:"modelChain"`
	Points       []TokenPoint      `json:"points"`
	Agents       []AgentGroup      `json:"agents"`
	Interactions []TranscriptEntry `json:"interactions"`
}

// SessionDetail reads statistics from the database; "interactions" reads the client files instead.
// part nil means all of points, chain and agents.
func SessionDetail(d *db.DB, client, id string, part *string) (Detail, error) {
	out := Detail{ModelChain: []ModelSegment{}, Points: []TokenPoint{}, Agents: []AgentGroup{}, Interactions: []TranscriptEntry{}}
	points, chain, agents := true, true, true
	if part != nil {
		if *part == "interactions" {
			rows, err := transcript(d, client, id)
			if err == nil {
				out.Interactions = rows
			}
			return out, err
		}
		points, chain, agents = *part == "points", *part == "chain", *part == "agents"
		if !points && !chain && !agents {
			return out, fmt.Errorf("client_usage_session_detail: unknown part %s", *part)
		}
	}
	var err error
	if points || chain {
		err = readCalls(d, client, id, points, chain, &out)
	}
	if err == nil && agents {
		out.Agents, err = agentGroups(d, client, id)
	}
	return wrap("client_usage_session_detail", out, err)
}

func readCalls(d *db.DB, client, id string, points, chain bool, out *Detail) error {
	type call struct {
		model string
		TokenPoint
	}
	calls, err := query(d, func(r *sql.Rows) (c call, err error) {
		err = r.Scan(&c.CallTimeMs, &c.model, &c.InputTokens, &c.OutputTokens, &c.CacheReadTokens, &c.CacheWriteTokens)
		return c, err
	}, "SELECT call_time_ms, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens FROM client_call WHERE client_code = ? AND session_id = ? ORDER BY call_time_ms, file_pos", client, id)
	for _, c := range calls {
		if points {
			out.Points = append(out.Points, c.TokenPoint)
		}
		if !chain {
			continue
		}
		if n := len(out.ModelChain); n == 0 || out.ModelChain[n-1].Model != c.model {
			out.ModelChain = append(out.ModelChain, ModelSegment{Model: c.model, FirstCallMs: c.CallTimeMs})
		}
		s := &out.ModelChain[len(out.ModelChain)-1]
		s.Calls++
		s.LastCallMs = c.CallTimeMs
		s.InputTokens += c.InputTokens
		s.OutputTokens += c.OutputTokens
		s.CacheReadTokens += c.CacheReadTokens
		s.CacheWriteTokens += c.CacheWriteTokens
	}
	return err
}

// claudeAgentID is <id> of a .../subagents/agent-<id>.jsonl path.
func claudeAgentID(path string) string {
	if filepath.Base(filepath.Dir(path)) != "subagents" {
		return ""
	}
	id, ok := strings.CutPrefix(filepath.Base(path), "agent-")
	id, ok2 := strings.CutSuffix(id, ".jsonl")
	if !ok || !ok2 {
		return ""
	}
	return id
}

// agentGroups sums per file and merges the files into main line and subagents, main first.
func agentGroups(d *db.DB, client, id string) ([]AgentGroup, error) {
	type file struct {
		path      string
		sidechain int64
		AgentGroup
	}
	groups, subs := []AgentGroup{}, []AgentGroup{}
	rows, err := query(d, func(r *sql.Rows) (f file, err error) {
		err = r.Scan(&f.path, &f.sidechain, &f.Calls, &f.InputTokens, &f.OutputTokens, &f.CacheReadTokens, &f.CacheWriteTokens, &f.Cost, &f.UnpricedCalls)
		return f, err
	}, "SELECT source_file_id, is_sidechain, COUNT(*), SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens), "+
		"COALESCE(SUM(cost),0), COUNT(CASE WHEN cost IS NULL THEN 1 END) FROM client_call WHERE client_code = ? AND session_id = ? "+
		"GROUP BY source_file_id, is_sidechain ORDER BY MIN(call_time_ms), source_file_id", client, id)
	if err != nil {
		return groups, err
	}
	for _, f := range rows {
		agent := ""
		if client == "claude_code" {
			agent = claudeAgentID(f.path)
		}
		list, kind := &groups, "main"
		if f.sidechain != 0 || agent != "" {
			list, kind = &subs, "subagent"
		}
		var g *AgentGroup
		for i := range *list {
			if a := (*list)[i].AgentID; a == nil && agent == "" || a != nil && *a == agent {
				g = &(*list)[i]
			}
		}
		if g == nil {
			n := AgentGroup{Kind: kind}
			if agent != "" {
				n.AgentID = &agent
				meta, ok := readJSON(filepath.Join(filepath.Dir(f.path), "agent-"+agent+".meta.json"))
				if t := strings.TrimSpace(str(meta, "agentType")); ok && t != "" {
					n.AgentType = &t
				}
			}
			*list = append(*list, n)
			g = &(*list)[len(*list)-1]
		}
		g.Calls += f.Calls
		g.InputTokens += f.InputTokens
		g.OutputTokens += f.OutputTokens
		g.CacheReadTokens += f.CacheReadTokens
		g.CacheWriteTokens += f.CacheWriteTokens
		g.Cost += f.Cost
		g.UnpricedCalls += f.UnpricedCalls
	}
	return append(groups, subs...), nil
}

// RetentionDays is how long usage is kept; 0 means forever.
func RetentionDays(d *db.DB) uint32 {
	if v, ok := setting(d, scope, "retention_days"); ok {
		if n, ok := num(v); ok && n >= 0 {
			return uint32(n)
		}
	}
	return 90
}

// SetRetentionDays stores the value and cleans up with it at once.
func SetRetentionDays(d *db.DB, days uint32) error {
	if err := saveSetting(d, "retention_days", days); err != nil {
		return err
	}
	if err := logquery.CleanupClientUsage(d, days); err != nil {
		return fmt.Errorf("cleanup client_usage: %w", err)
	}
	return nil
}
