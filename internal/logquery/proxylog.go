package logquery

// proxy_log queries. Port of Rust aidog_logs/src/proxy_log.rs.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// ProxyLogFilter narrows the proxy_log queries.
type ProxyLogFilter struct {
	PlatformID     *uint64   `json:"platform_id"`
	GroupKey       *string   `json:"group_key"`
	Status         *int32    `json:"status"`
	TimeStart      *int64    `json:"time_start"`
	TimeEnd        *int64    `json:"time_end"`
	Model          *string   `json:"model"`
	ActualModel    *string   `json:"actual_model"`
	Path           *string   `json:"path"`
	Sources        *[]string `json:"sources"`
	ExcludeSources *[]string `json:"exclude_sources"`
	Observed       *bool     `json:"observed"`
	SessionKey     *string   `json:"session_key"`
	PromptID       *string   `json:"prompt_id"`
	SessionID      *string   `json:"session_id"`
	Clients        *[]string `json:"clients"`
}

func (f ProxyLogFilter) where() query {
	q := query{}
	q.add("deleted_at = 0")
	if f.PlatformID != nil {
		q.add("platform_id = ?", int64(*f.PlatformID))
	}
	if f.GroupKey != nil {
		q.add("group_key = ?", *f.GroupKey)
	}
	if f.Status != nil {
		statusFilter(&q, *f.Status)
	}
	if f.TimeStart != nil {
		q.add("created_at >= ?", *f.TimeStart)
	}
	if f.TimeEnd != nil {
		q.add("created_at <= ?", *f.TimeEnd)
	}
	if f.Model != nil {
		q.add("model = ?", *f.Model)
	}
	if f.ActualModel != nil {
		q.add("actual_model = ?", *f.ActualModel)
	}
	if f.Path != nil {
		if p := strings.TrimSpace(*f.Path); p != "" {
			q.add("request_url LIKE ?", "%"+p+"%")
		}
	}
	if f.Sources != nil && len(*f.Sources) > 0 {
		q.in("source_protocol", "IN", *f.Sources)
	}
	if f.ExcludeSources != nil && len(*f.ExcludeSources) > 0 {
		q.in("source_protocol", "NOT IN", *f.ExcludeSources)
	}
	if f.Observed != nil && *f.Observed {
		q.add("blocked_reason = ?", "observe")
	}
	for _, c := range []struct {
		col string
		v   *string
	}{{"session_key", f.SessionKey}, {"prompt_id", f.PromptID}, {"session_id", f.SessionID}} {
		if c.v != nil {
			if t := strings.TrimSpace(*c.v); t != "" {
				q.add(c.col+" = ?", t)
			}
		}
	}
	if f.Clients != nil && len(*f.Clients) > 0 {
		q.in("client", "IN", *f.Clients)
	}
	return q
}

// statusFilter: 200 means any 2xx, -1 any other status.
func statusFilter(q *query, s int32) {
	switch s {
	case 200:
		q.add("status_code >= 200 AND status_code < 300")
	case -1:
		q.add("(status_code < 200 OR status_code >= 300)")
	default:
		q.add("status_code = ?", s)
	}
}

// Summary row for list view (excludes large body fields)
//
//tsgen:export
type ProxyLogSummary struct {
	ID             string `json:"id"`
	GroupKey       string `json:"group_key"`
	Model          string `json:"model"`
	ActualModel    string `json:"actual_model"`
	SourceProtocol string `json:"source_protocol"`
	TargetProtocol string `json:"target_protocol"`
	PlatformID     uint64 `json:"platform_id"`
	StatusCode     int32  `json:"status_code"`
	DurationMs     int32  `json:"duration_ms"`
	InputTokens    int32  `json:"input_tokens"`
	OutputTokens   int32  `json:"output_tokens"`
	CacheTokens    int32  `json:"cache_tokens"`
	// 是否为流式（SSE）请求；列表展示流式标记
	IsStream bool `json:"is_stream"`
	// 重试次数（retry_count>0 时列表显示重试徽标）
	RetryCount int32 `json:"retry_count"`
	// 被拦截的环节（rate-limit-aware 票 04：'router' 等；空串 = 未被拦截）
	BlockedBy string `json:"blocked_by"`
	// 拦截原因（'rate_limit' / 'peak' / 'observe' / …；空串 = 未被拦截）
	BlockedReason string `json:"blocked_reason"`
	// 客户端代码（见 `ProxyLog.client`）；空串 = 未知
	Client string `json:"client"`
	// 入站原始 User-Agent（见 `ProxyLog.user_agent`）；空串 = 无
	UserAgent string `json:"user_agent"`
	// 请求 URL；CONNECT 隧道行 = 目标 `host:port`（列表直接展示，免逐行取详情）
	RequestURL string `json:"request_url"`
	// 隧道上行字节数（migration 20261109-02，仅 http-connect 行有值，其余 0）
	UpBytes int64 `json:"up_bytes"`
	// 隧道下行字节数（同上）
	DownBytes int64 `json:"down_bytes"`
	CreatedAt int64 `json:"created_at"`
	// Claude Code 请求类型提示头（见 `ProxyLog.request_class`）；空串 = 无
	RequestClass string `json:"request_class"`
	// Claude Code 子代理类型提示头（见 `ProxyLog.agent_type`）；空串 = 无
	AgentType string `json:"agent_type"`
	// 预估花费（proxy_log.est_cost，$）；无 = 0
	EstCost float64 `json:"est_cost"`
	// 首字延迟（ms）：proxy_log.attempts 末项 ttfb_ms；无记录（旧日志 / 连接失败）= 0
	TtfbMs             int64 `json:"ttfb_ms"`
	CacheWriteTokens   int32 `json:"cache_write_tokens"`
	CacheWrite1hTokens int32 `json:"cache_write_1h_tokens"`
}

// ttfbExpr is the first-byte time of the last attempt.
const ttfbExpr = "CASE WHEN json_valid(attempts) THEN COALESCE(json_extract(attempts, '$[#-1].ttfb_ms'), 0) ELSE 0 END"

const summaryCols = "id, group_key, model, actual_model, source_protocol, target_protocol, platform_id, status_code, duration_ms, input_tokens, output_tokens, cache_tokens, is_stream, retry_count, blocked_by, blocked_reason, created_at, client, user_agent, request_url, up_bytes, down_bytes, request_class, agent_type, COALESCE(est_cost, 0.0), " + ttfbExpr + ", cache_write_tokens, cache_write_1h_tokens"

func scanSummary(rows *sql.Rows) (s ProxyLogSummary, err error) {
	var stream int64
	var by, reason sql.NullString
	err = rows.Scan(&s.ID, &s.GroupKey, &s.Model, &s.ActualModel, &s.SourceProtocol, &s.TargetProtocol, &s.PlatformID, &s.StatusCode,
		&s.DurationMs, &s.InputTokens, &s.OutputTokens, &s.CacheTokens, &stream, &s.RetryCount, &by, &reason, &s.CreatedAt, &s.Client,
		&s.UserAgent, &s.RequestURL, &s.UpBytes, &s.DownBytes, &s.RequestClass, &s.AgentType, &s.EstCost, &s.TtfbMs,
		&s.CacheWriteTokens, &s.CacheWrite1hTokens)
	s.IsStream, s.BlockedBy, s.BlockedReason = stream == 1, by.String, reason.String
	return s, err
}

// ListProxyLogs is the newest page.
func ListProxyLogs(d *db.DB, limit, offset uint32) ([]ProxyLogSummary, error) {
	return collect(d.Log.Read, scanSummary, "SELECT "+summaryCols+" FROM proxy_log WHERE deleted_at = 0 ORDER BY created_at DESC LIMIT ? OFFSET ?", limit, offset)
}

// ProxyLogPage is a filtered page; HasMore says whether another row follows it.
type ProxyLogPage struct {
	Items   []ProxyLogSummary `json:"items"`
	HasMore bool              `json:"has_more"`
}

func ListProxyLogsFiltered(d *db.DB, f ProxyLogFilter, limit, offset uint32) (ProxyLogPage, error) {
	q := f.where()
	items, err := collect(d.Log.Read, scanSummary, "SELECT "+summaryCols+" FROM proxy_log WHERE "+q.and()+" ORDER BY created_at DESC LIMIT ? OFFSET ?",
		append(q.args, int64(limit)+1, offset)...)
	if err != nil {
		return ProxyLogPage{}, err
	}
	more := len(items) > int(limit)
	if more {
		items = items[:limit]
	}
	return ProxyLogPage{items, more}, nil
}

func CountProxyLogsFiltered(d *db.DB, f ProxyLogFilter) (n uint32, err error) {
	q := f.where()
	err = d.Log.Read.QueryRow("SELECT COUNT(*) FROM proxy_log WHERE "+q.and(), q.args...).Scan(&n)
	return n, err
}

func CountProxyLogs(d *db.DB) (uint32, error) { return CountProxyLogsFiltered(d, ProxyLogFilter{}) }

// 日志按状态计数（`proxy_log_count_by_status`）：忽略 filter.status，同一其余筛选下分别计数。
//
//tsgen:export
type ProxyLogStatusCounts struct {
	Total   uint32 `json:"total"`
	Success uint32 `json:"success"`
	Failed  uint32 `json:"failed"`
}

func CountByStatus(d *db.DB, f ProxyLogFilter) (c ProxyLogStatusCounts, err error) {
	f.Status = nil
	q := f.where()
	err = d.Log.Read.QueryRow("SELECT COUNT(*), COALESCE(SUM(CASE WHEN status_code >= 200 AND status_code < 300 THEN 1 ELSE 0 END), 0) FROM proxy_log WHERE "+q.and(), q.args...).Scan(&c.Total, &c.Success)
	c.Failed = c.Total - c.Success
	return c, err
}

// DistinctClients looks at the newest 5000 matching rows only.
func DistinctClients(d *db.DB, f ProxyLogFilter) ([]string, error) {
	q := f.where()
	return collect(d.Log.Read, oneString, "SELECT DISTINCT client FROM (SELECT client FROM proxy_log WHERE "+q.and()+
		" ORDER BY created_at DESC LIMIT 5000) WHERE client != '' ORDER BY client", q.args...)
}

func DistinctModels(d *db.DB, f ProxyLogFilter, actual bool, limit uint32) ([]string, error) {
	col := "model"
	if actual {
		col = "actual_model"
	}
	q := f.where()
	return collect(d.Log.Read, oneString, "SELECT DISTINCT "+col+" FROM (SELECT "+col+" FROM proxy_log WHERE "+q.and()+
		" ORDER BY created_at DESC LIMIT ?) WHERE "+col+" != '' ORDER BY "+col, append(q.args, limit)...)
}

// ProxyLog is a whole row as the detail view reads it.
type ProxyLog struct {
	ID                      string           `json:"id"`
	GroupKey                string           `json:"group_key"`
	Model                   string           `json:"model"`
	ActualModel             string           `json:"actual_model"`
	SourceProtocol          string           `json:"source_protocol"`
	TargetProtocol          string           `json:"target_protocol"`
	PlatformID              uint64           `json:"platform_id"`
	RequestHeaders          string           `json:"request_headers"`
	RequestBody             string           `json:"request_body"`
	UpstreamRequestHeaders  string           `json:"upstream_request_headers"`
	UpstreamRequestBody     string           `json:"upstream_request_body"`
	ResponseBody            string           `json:"response_body"`
	RequestURL              string           `json:"request_url"`
	UpstreamRequestURL      string           `json:"upstream_request_url"`
	UpstreamResponseHeaders string           `json:"upstream_response_headers"`
	UpstreamStatusCode      int32            `json:"upstream_status_code"`
	UserResponseHeaders     string           `json:"user_response_headers"`
	UserResponseBody        string           `json:"user_response_body"`
	StatusCode              int32            `json:"status_code"`
	DurationMs              int32            `json:"duration_ms"`
	InputTokens             int32            `json:"input_tokens"`
	OutputTokens            int32            `json:"output_tokens"`
	CacheTokens             int32            `json:"cache_tokens"`
	CacheWriteTokens        int32            `json:"cache_write_tokens"`
	CacheWrite1hTokens      int32            `json:"cache_write_1h_tokens"`
	EstCost                 float64          `json:"est_cost"`
	ToolCallCounts          []any            `json:"tool_call_counts"`
	FeeState                *string          `json:"fee_state"`
	IsStream                bool             `json:"is_stream"`
	Attempts                []router.Attempt `json:"attempts"`
	RetryCount              int32            `json:"retry_count"`
	BlockedBy               string           `json:"blocked_by"`
	BlockedReason           string           `json:"blocked_reason"`
	CreatedAt               int64            `json:"created_at"`
	UpdatedAt               int64            `json:"updated_at"`
	DeletedAt               int64            `json:"deleted_at"`
	Done                    bool             `json:"done"`
	FieldTrace              string           `json:"field_trace"`
	BodyOmitted             bool             `json:"body_omitted"`
	Routing                 *router.Snapshot `json:"routing"`
	Client                  string           `json:"client"`
	UserAgent               string           `json:"user_agent"`
	SessionKey              string           `json:"session_key"`
	RequestClass            string           `json:"request_class"`
	AgentType               string           `json:"agent_type"`
	PromptID                string           `json:"prompt_id"`
	SessionID               string           `json:"session_id"`
	AgentID                 string           `json:"agent_id"`
	ParentAgentID           string           `json:"parent_agent_id"`
	Compaction              string           `json:"compaction"`
	ContextCompacted        string           `json:"context_compacted"`
	PrevToolDurations       string           `json:"prev_tool_durations"`
	UpBytes                 int64            `json:"up_bytes"`
	DownBytes               int64            `json:"down_bytes"`
}

// parseAttempts: an unreadable column is an empty list.
func parseAttempts(s string) []router.Attempt {
	out := []router.Attempt{}
	if json.Unmarshal([]byte(s), &out) != nil || out == nil {
		return []router.Attempt{}
	}
	for i := range out {
		if e := out[i].Exclusion; e != "" && e != router.ExcludePair {
			out[i].Exclusion = router.ExcludePlatform
		}
	}
	return out
}

func parseRouting(s string) *router.Snapshot {
	var v router.Snapshot
	if s == "" || json.Unmarshal([]byte(s), &v) != nil {
		return nil
	}
	if v.Entries == nil {
		v.Entries = []router.Candidate{}
	}
	return &v
}

// large scans a column that may hold a zstd BLOB.
type large struct{ dst *string }

func (l large) Scan(v any) error {
	if b, ok := v.([]byte); ok {
		v = append([]byte(nil), b...)
	}
	s, err := db.DecodeLarge(v)
	*l.dst = s
	return err
}

// GetProxyLog is the row of id, nil when there is none.
func GetProxyLog(d *db.DB, id string) (*ProxyLog, error) {
	p := ProxyLog{ToolCallCounts: []any{}}
	var stream, done, omitted int64
	var attempts, routing string
	var fee sql.NullString
	err := d.Log.Read.QueryRow(`SELECT id, group_key, model, actual_model, source_protocol, target_protocol, platform_id,
		request_headers, request_body, upstream_request_headers, upstream_request_body, response_body, request_url,
		upstream_request_url, upstream_response_headers, upstream_status_code, user_response_headers, user_response_body,
		status_code, duration_ms, input_tokens, output_tokens, cache_tokens, cache_write_tokens, cache_write_1h_tokens,
		est_cost, is_stream, attempts, retry_count, blocked_by, blocked_reason, created_at, updated_at, deleted_at, done,
		field_trace, body_omitted, routing, client, user_agent, session_key, request_class, agent_type, prompt_id, session_id,
		agent_id, parent_agent_id, compaction, context_compacted, prev_tool_durations, fee_state
		FROM proxy_log WHERE id = ? AND deleted_at = 0`, id).Scan(&p.ID, &p.GroupKey, &p.Model, &p.ActualModel, &p.SourceProtocol,
		&p.TargetProtocol, &p.PlatformID, large{&p.RequestHeaders}, large{&p.RequestBody}, large{&p.UpstreamRequestHeaders},
		large{&p.UpstreamRequestBody}, large{&p.ResponseBody}, &p.RequestURL, &p.UpstreamRequestURL, large{&p.UpstreamResponseHeaders},
		&p.UpstreamStatusCode, large{&p.UserResponseHeaders}, large{&p.UserResponseBody}, &p.StatusCode, &p.DurationMs, &p.InputTokens,
		&p.OutputTokens, &p.CacheTokens, &p.CacheWriteTokens, &p.CacheWrite1hTokens, &p.EstCost, &stream, &attempts, &p.RetryCount,
		&p.BlockedBy, &p.BlockedReason, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt, &done, &p.FieldTrace, &omitted, &routing, &p.Client,
		&p.UserAgent, &p.SessionKey, &p.RequestClass, &p.AgentType, &p.PromptID, &p.SessionID, &p.AgentID, &p.ParentAgentID,
		&p.Compaction, &p.ContextCompacted, &p.PrevToolDurations, &fee)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get proxy log: %w", err)
	}
	p.IsStream, p.Done, p.BodyOmitted = stream == 1, done == 1, omitted == 1
	p.Attempts, p.Routing = parseAttempts(attempts), parseRouting(routing)
	if fee.String != "" {
		p.FeeState = &fee.String
	}
	return &p, nil
}

// ClearProxyLogs soft-deletes every row.
func ClearProxyLogs(d *db.DB) error {
	_, err := d.Log.Write.Exec("UPDATE proxy_log SET deleted_at = ? WHERE deleted_at = 0", nowMs())
	if err != nil {
		return fmt.Errorf("clear proxy logs: %w", err)
	}
	return nil
}
