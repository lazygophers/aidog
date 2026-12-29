package clientusage

// The queries behind the client_usage_* commands.

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientcall"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientsession"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/clientsessionhidden"
	"github.com/lazygophers/aidog/internal/db/ent/usagedb/predicate"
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
	rows, _ := d.ClientUsage.Reader.ClientImportState.Query().All(db.Bg)
	for _, r := range rows {
		s.PerClient[r.ID] = ClientImport{r.FinishedAtMs, r.CallsImported}
	}
	return s
}

// calls selects a time range with the optional client filter.
func calls(d *db.DB, from, to int64, client *string) *usagedb.ClientCallQuery {
	q := d.ClientUsage.Reader.ClientCall.Query().Where(clientcall.CallTimeMsGTE(from), clientcall.CallTimeMsLTE(to))
	if client != nil {
		q.Where(clientcall.ClientCode(*client))
	}
	return q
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
	var rows []Summary
	err = calls(d, from, to, client).Modify(func(q *sql.Selector) {
		q.SelectExpr(db.CountAll("calls"), db.Sum(q, clientcall.FieldInputTokens, "inputTokens"), db.Sum(q, clientcall.FieldOutputTokens, "outputTokens"),
			db.Sum(q, clientcall.FieldCacheReadTokens, "cacheReadTokens"), db.Sum(q, clientcall.FieldCacheWriteTokens, "cacheWriteTokens"),
			db.Sum(q, clientcall.FieldReasoningTokens, "reasoningTokens"), db.Sum(q, clientcall.FieldCost, "cost"), db.CountNull(q, clientcall.FieldCost, "unpricedCalls"))
	}).Scan(db.Bg, &rows)
	if err == nil {
		s = rows[0]
	}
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
	rows := []TrendRow{}
	err := calls(d, from, to, client).Modify(func(q *sql.Selector) {
		at := q.C(clientcall.FieldCallTimeMs)
		q.SelectExpr(sql.Raw("("+at+" / 86400000) * 86400000 AS `dayMs`"), db.CountAll("calls"), db.Sum(q, clientcall.FieldInputTokens, "inputTokens"),
			db.Sum(q, clientcall.FieldOutputTokens, "outputTokens"), db.Sum(q, clientcall.FieldCost, "cost"), db.CountNull(q, clientcall.FieldCost, "unpricedCalls")).
			GroupBy("dayMs").OrderBy("dayMs")
	}).Scan(db.Bg, &rows)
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
	rows := []ModelRow{}
	err := calls(d, from, to, client).Modify(func(q *sql.Selector) {
		q.SelectExpr(db.Col(q, clientcall.FieldModel, "model"), db.CountAll("calls"), db.Sum(q, clientcall.FieldInputTokens, "inputTokens"),
			db.Sum(q, clientcall.FieldOutputTokens, "outputTokens"), db.Sum(q, clientcall.FieldCost, "cost"), db.CountNull(q, clientcall.FieldCost, "unpricedCalls"),
			db.Sum(q, clientcall.FieldCacheReadTokens, "cacheReadTokens"), db.Sum(q, clientcall.FieldCacheWriteTokens, "cacheWriteTokens")).
			GroupBy(q.C(clientcall.FieldModel)).OrderBy(sql.Desc("cost"), sql.Desc("calls"))
	}).Scan(db.Bg, &rows)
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

// sameSession joins two tables on client and session id.
func sameSession(a, b *sql.SelectTable) *sql.Predicate {
	return sql.And(sql.ColumnsEQ(a.C(clientsession.FieldClientCode), b.C(clientsession.FieldClientCode)),
		sql.ColumnsEQ(a.C(clientsession.FieldSessionID), b.C(clientsession.FieldSessionID)))
}

// sessions cuts the sorted sessions first and aggregates only their calls.
func sessions(d *db.DB, from, to int64, client *string, limit int, hidden bool) ([]HiddenRow, error) {
	const hiddenAt = clientsessionhidden.FieldHiddenAt
	s, h := sql.Table(clientsession.Table), sql.Table(clientsessionhidden.Table)
	page := sql.Select(s.Columns(clientsession.Columns...)...).From(s)
	order := clientsession.FieldLastCallMs
	if hidden {
		page.Join(h).OnP(sameSession(h, s))
		page.AppendSelect(h.C(hiddenAt)).OrderBy(sql.Desc(h.C(hiddenAt))).Limit(limit)
		order = hiddenAt
	} else {
		page.Where(sql.NotExists(sql.Select(h.C(hiddenAt)).From(h).Where(sameSession(h, s)))).
			OrderBy(sql.Desc(s.C(order))).Limit(limit)
	}
	if client != nil {
		page.Where(sql.EQ(s.C(clientsession.FieldClientCode), *client))
	}
	page.As("s")
	rows := []HiddenRow{}
	err := d.ClientUsage.Reader.ClientSession.Query().Modify(func(q *sql.Selector) {
		c := sql.Table(clientcall.Table).As("c")
		sum := func(col, as string) sql.Querier { return db.SumOf(c.C(col), as) }
		at := sql.Raw("0 AS `hiddenAt`")
		if hidden {
			at = sql.Raw(page.C(hiddenAt) + " AS `hiddenAt`")
		}
		q.From(page).LeftJoin(c).OnP(sql.And(
			sql.ColumnsEQ(c.C(clientcall.FieldClientCode), page.C(clientsession.FieldClientCode)),
			sql.ColumnsEQ(c.C(clientcall.FieldSessionID), page.C(clientsession.FieldSessionID)),
			sql.GTE(c.C(clientcall.FieldCallTimeMs), from), sql.LTE(c.C(clientcall.FieldCallTimeMs), to)))
		q.Select().AppendSelectExprAs(sql.Raw(page.C(clientsession.FieldClientCode)), "clientCode")
		q.AppendSelectExprAs(sql.Raw(page.C(clientsession.FieldSessionID)), "sessionId").
			AppendSelectExprAs(sql.Raw(page.C(clientsession.FieldTitle)), "title").
			AppendSelectExprAs(sql.Raw(page.C(clientsession.FieldWorkdir)), "workdir").
			AppendSelectExprAs(sql.Raw(page.C(clientsession.FieldFirstCallMs)), "firstCallMs").
			AppendSelectExprAs(sql.Raw(page.C(clientsession.FieldLastCallMs)), "lastCallMs").
			AppendSelectExprAs(sql.Raw("COUNT("+c.C(clientcall.FieldID)+")"), "calls").
			AppendSelectExprAs(sql.Raw("COUNT(CASE WHEN "+c.C(clientcall.FieldID)+" IS NOT NULL AND "+c.C(clientcall.FieldCost)+" IS NULL THEN 1 END)"), "unpricedCalls")
		q.AppendSelectExpr(sum(clientcall.FieldCost, "cost"), sum(clientcall.FieldInputTokens, "inputTokens"), sum(clientcall.FieldOutputTokens, "outputTokens"),
			sum(clientcall.FieldCacheReadTokens, "cacheReadTokens"), sum(clientcall.FieldCacheWriteTokens, "cacheWriteTokens"),
			sum(clientcall.FieldReasoningTokens, "reasoningTokens"), sum(clientcall.FieldIsSidechain, "sidechainCalls"), at)
		q.GroupBy(page.C(clientsession.FieldID)).OrderBy(sql.Desc(page.C(order)))
	}).Scan(db.Bg, &rows)
	return rows, err
}

func Sessions(d *db.DB, from, to int64, client *string, limit int) ([]SessionRow, error) {
	rows, err := sessions(d, from, to, client, limit, false)
	out := make([]SessionRow, len(rows))
	for i, r := range rows {
		out[i] = r.SessionRow
	}
	return wrap("client_usage_sessions", out, err)
}

func HiddenSessions(d *db.DB, from, to int64) ([]HiddenRow, error) {
	rows, err := sessions(d, from, to, nil, math.MaxInt64, true)
	return wrap("client_usage_hidden_sessions", rows, err)
}

// Hide only marks the session; files and usage rows stay.
func Hide(d *db.DB, client, id string) error {
	err := d.ClientUsage.Writer.ClientSessionHidden.Create().SetClientCode(client).SetSessionID(id).SetHiddenAt(nowMs()).
		OnConflictColumns(clientsessionhidden.FieldClientCode, clientsessionhidden.FieldSessionID).DoNothing().Exec(db.Bg)
	if _, err := db.Inserted(err); err != nil {
		return wrapErr("hide client_session", err)
	}
	return nil
}

func Unhide(d *db.DB, client, id string) error {
	_, err := d.ClientUsage.Writer.ClientSessionHidden.Delete().
		Where(clientsessionhidden.ClientCode(client), clientsessionhidden.SessionID(id)).Exec(db.Bg)
	if err != nil {
		return wrapErr("unhide client_session", err)
	}
	return nil
}

func HiddenCount(d *db.DB) (n int64, err error) {
	c, err := d.ClientUsage.Reader.ClientSessionHidden.Query().Where(func(q *sql.Selector) {
		s := sql.Table(clientsession.Table)
		q.Where(sql.Exists(sql.Select(s.C(clientsession.FieldID)).From(s).Where(sql.And(
			sql.ColumnsEQ(s.C(clientsession.FieldClientCode), q.C(clientsessionhidden.FieldClientCode)),
			sql.ColumnsEQ(s.C(clientsession.FieldSessionID), q.C(clientsessionhidden.FieldSessionID))))))
	}).Count(db.Bg)
	n = int64(c)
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

func ofSession(client, id string) predicate.ClientCall {
	return clientcall.And(clientcall.ClientCode(client), clientcall.SessionID(id))
}

func readCalls(d *db.DB, client, id string, points, chain bool, out *Detail) error {
	calls, err := d.ClientUsage.Reader.ClientCall.Query().Where(ofSession(client, id)).
		Order(clientcall.ByCallTimeMs(), clientcall.ByFilePos()).
		Select(clientcall.FieldCallTimeMs, clientcall.FieldModel, clientcall.FieldInputTokens, clientcall.FieldOutputTokens,
			clientcall.FieldCacheReadTokens, clientcall.FieldCacheWriteTokens).All(db.Bg)
	for _, c := range calls {
		if points {
			out.Points = append(out.Points, TokenPoint{c.CallTimeMs, c.InputTokens, c.OutputTokens, c.CacheReadTokens, c.CacheWriteTokens})
		}
		if !chain {
			continue
		}
		if n := len(out.ModelChain); n == 0 || out.ModelChain[n-1].Model != c.Model {
			out.ModelChain = append(out.ModelChain, ModelSegment{Model: c.Model, FirstCallMs: c.CallTimeMs})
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
		Path      string `json:"path"`
		Sidechain bool   `json:"sidechain"`
		AgentGroup
	}
	groups, subs := []AgentGroup{}, []AgentGroup{}
	var rows []file
	err := d.ClientUsage.Reader.ClientCall.Query().Where(ofSession(client, id)).Modify(func(q *sql.Selector) {
		path := q.C(clientcall.FieldSourceFileID)
		q.SelectExpr(db.Col(q, clientcall.FieldSourceFileID, "path"), db.Col(q, clientcall.FieldIsSidechain, "sidechain"), db.CountAll("calls"),
			db.Sum(q, clientcall.FieldInputTokens, "inputTokens"), db.Sum(q, clientcall.FieldOutputTokens, "outputTokens"),
			db.Sum(q, clientcall.FieldCacheReadTokens, "cacheReadTokens"), db.Sum(q, clientcall.FieldCacheWriteTokens, "cacheWriteTokens"),
			db.Sum(q, clientcall.FieldCost, "cost"), db.CountNull(q, clientcall.FieldCost, "unpricedCalls")).
			GroupBy(path, q.C(clientcall.FieldIsSidechain)).OrderExpr(sql.Raw("MIN("+q.C(clientcall.FieldCallTimeMs)+")"), sql.Raw(path))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return groups, err
	}
	for _, f := range rows {
		agent := ""
		if client == "claude_code" {
			agent = claudeAgentID(f.Path)
		}
		list, kind := &groups, "main"
		if f.Sidechain || agent != "" {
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
				meta, ok := readJSON(filepath.Join(filepath.Dir(f.Path), "agent-"+agent+".meta.json"))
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
