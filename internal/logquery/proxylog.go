package logquery

// proxy_log queries.

import (
	"encoding/json"
	"fmt"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/body"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/proxylog"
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
	q.add(proxylog.DeletedAt(0))
	if f.PlatformID != nil {
		q.add(proxylog.PlatformID(int64(*f.PlatformID)))
	}
	if f.GroupKey != nil {
		q.add(proxylog.GroupKey(*f.GroupKey))
	}
	if f.Status != nil {
		statusFilter(&q, proxylog.FieldStatusCode, *f.Status)
	}
	if f.TimeStart != nil {
		q.add(proxylog.CreatedAtGTE(*f.TimeStart))
	}
	if f.TimeEnd != nil {
		q.add(proxylog.CreatedAtLTE(*f.TimeEnd))
	}
	if f.Model != nil {
		q.add(proxylog.Model(*f.Model))
	}
	if f.ActualModel != nil {
		q.add(proxylog.ActualModel(*f.ActualModel))
	}
	if f.Path != nil {
		if p := strings.TrimSpace(*f.Path); p != "" {
			// Not RequestURLContains: the wildcards of the input stay wildcards.
			q.add(func(s *sql.Selector) { s.Where(sql.Like(s.C(proxylog.FieldRequestURL), "%"+p+"%")) })
		}
	}
	if f.Sources != nil && len(*f.Sources) > 0 {
		q.add(proxylog.SourceProtocolIn(*f.Sources...))
	}
	if f.ExcludeSources != nil && len(*f.ExcludeSources) > 0 {
		q.add(proxylog.SourceProtocolNotIn(*f.ExcludeSources...))
	}
	if f.Observed != nil && *f.Observed {
		q.add(proxylog.BlockedReason("observe"))
	}
	for _, c := range []struct {
		col string
		v   *string
	}{{proxylog.FieldSessionKey, f.SessionKey}, {proxylog.FieldPromptID, f.PromptID}, {proxylog.FieldSessionID, f.SessionID}} {
		if c.v != nil {
			if t := strings.TrimSpace(*c.v); t != "" {
				q.add(sql.FieldEQ(c.col, t))
			}
		}
	}
	if f.Clients != nil && len(*f.Clients) > 0 {
		q.add(proxylog.ClientIn(*f.Clients...))
	}
	return q
}

// statusFilter: 200 means any 2xx, -1 any other status.
func statusFilter(q *query, col string, s int32) {
	switch s {
	case 200:
		q.add(sql.FieldGTE(col, 200), sql.FieldLT(col, 300))
	case -1:
		q.add(sql.OrPredicates(sql.FieldLT(col, 200), sql.FieldGTE(col, 300)))
	default:
		q.add(sql.FieldEQ(col, s))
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
func ttfbExpr(attempts string) string {
	return "CASE WHEN json_valid(" + attempts + ") THEN COALESCE(json_extract(" + attempts + ", '$[#-1].ttfb_ms'), 0) ELSE 0 END"
}

// The list columns that are stored under their JSON name.
var summaryCols = []string{proxylog.FieldID, proxylog.FieldGroupKey, proxylog.FieldModel, proxylog.FieldActualModel, proxylog.FieldSourceProtocol,
	proxylog.FieldTargetProtocol, proxylog.FieldPlatformID, proxylog.FieldStatusCode, proxylog.FieldDurationMs, proxylog.FieldInputTokens,
	proxylog.FieldOutputTokens, proxylog.FieldCacheTokens, proxylog.FieldIsStream, proxylog.FieldRetryCount, proxylog.FieldBlockedBy,
	proxylog.FieldBlockedReason, proxylog.FieldCreatedAt, proxylog.FieldClient, proxylog.FieldUserAgent, proxylog.FieldRequestURL,
	proxylog.FieldUpBytes, proxylog.FieldDownBytes, proxylog.FieldRequestClass, proxylog.FieldAgentType, proxylog.FieldCacheWriteTokens,
	proxylog.FieldCacheWrite1hTokens}

// summaries are the newest rows of q. LIMIT 0 stays an empty page, which the query builder's own Limit would not keep.
func summaries(d *db.DB, q query, limit int, offset uint32) ([]ProxyLogSummary, error) {
	out := []ProxyLogSummary{}
	err := d.Log.Reader.ProxyLog.Query().Modify(func(s *sql.Selector) {
		s.Select(s.Columns(summaryCols...)...).AppendSelectExpr(
			sql.Raw("COALESCE("+s.C(proxylog.FieldEstCost)+", 0.0) AS `est_cost`"), sql.Raw(ttfbExpr(s.C(proxylog.FieldAttempts))+" AS `ttfb_ms`"))
		q.where(s)
		s.OrderBy(sql.Desc(s.C(proxylog.FieldCreatedAt))).Limit(limit).Offset(int(offset))
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListProxyLogs is the newest page.
func ListProxyLogs(d *db.DB, limit, offset uint32) ([]ProxyLogSummary, error) {
	return summaries(d, ProxyLogFilter{}.where(), int(limit), offset)
}

// ProxyLogPage is a filtered page; HasMore says whether another row follows it.
type ProxyLogPage struct {
	Items   []ProxyLogSummary `json:"items"`
	HasMore bool              `json:"has_more"`
}

func ListProxyLogsFiltered(d *db.DB, f ProxyLogFilter, limit, offset uint32) (ProxyLogPage, error) {
	items, err := summaries(d, f.where(), int(limit)+1, offset)
	if err != nil {
		return ProxyLogPage{}, err
	}
	more := len(items) > int(limit)
	if more {
		items = items[:limit]
	}
	return ProxyLogPage{items, more}, nil
}

func CountProxyLogsFiltered(d *db.DB, f ProxyLogFilter) (uint32, error) {
	n, err := d.Log.Reader.ProxyLog.Query().Where(f.where().where).Modify(db.Rows).Int(db.Bg)
	return uint32(n), err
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
	var rows []ProxyLogStatusCounts
	err = d.Log.Reader.ProxyLog.Query().Where(q.where).Modify(func(s *sql.Selector) {
		status := s.C(proxylog.FieldStatusCode)
		s.SelectExpr(db.CountAll("total"), sql.Raw("COALESCE(SUM(CASE WHEN "+status+" >= 200 AND "+status+" < 300 THEN 1 ELSE 0 END), 0) AS `success`"))
	}).Scan(db.Bg, &rows)
	if err == nil {
		c = rows[0]
	}
	c.Failed = c.Total - c.Success
	return c, err
}

// distinct are the values of col among the newest limit rows of q, sorted, without the empty one.
func distinct(d *db.DB, col string, q query, limit int) ([]string, error) {
	t := sql.Table(proxylog.Table)
	newest := sql.Select(t.C(col)).From(t)
	q.where(newest)
	newest.OrderBy(sql.Desc(t.C(proxylog.FieldCreatedAt))).Limit(limit).As("r")
	out := []string{}
	err := d.Log.Reader.ProxyLog.Query().Modify(func(s *sql.Selector) {
		s.From(newest).Select(newest.C(col)).Distinct().Where(sql.NEQ(newest.C(col), "")).OrderBy(newest.C(col))
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DistinctClients looks at the newest 5000 matching rows only.
func DistinctClients(d *db.DB, f ProxyLogFilter) ([]string, error) {
	return distinct(d, proxylog.FieldClient, f.where(), 5000)
}

func DistinctModels(d *db.DB, f ProxyLogFilter, actual bool, limit uint32) ([]string, error) {
	col := proxylog.FieldModel
	if actual {
		col = proxylog.FieldActualModel
	}
	return distinct(d, col, f.where(), int(limit))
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

// GetProxyLog is the row of id, nil when there is none.
func GetProxyLog(d *db.DB, id string) (*ProxyLog, error) {
	r, err := d.Log.Reader.ProxyLog.Query().Where(proxylog.ID(id), proxylog.DeletedAt(0)).First(db.Bg)
	if logdb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get proxy log: %w", err)
	}
	str := func(t body.Text) string { return string(t) }
	p := ProxyLog{ID: r.ID, GroupKey: r.GroupKey, Model: r.Model, ActualModel: r.ActualModel, SourceProtocol: r.SourceProtocol,
		TargetProtocol: r.TargetProtocol, PlatformID: uint64(r.PlatformID), RequestHeaders: str(r.RequestHeaders), RequestBody: str(r.RequestBody),
		UpstreamRequestHeaders: str(r.UpstreamRequestHeaders), UpstreamRequestBody: str(r.UpstreamRequestBody), ResponseBody: str(r.ResponseBody),
		RequestURL: r.RequestURL, UpstreamRequestURL: r.UpstreamRequestURL, UpstreamResponseHeaders: str(r.UpstreamResponseHeaders),
		UpstreamStatusCode: int32(r.UpstreamStatusCode), UserResponseHeaders: str(r.UserResponseHeaders), UserResponseBody: str(r.UserResponseBody),
		StatusCode: int32(r.StatusCode), DurationMs: int32(r.DurationMs), InputTokens: int32(r.InputTokens), OutputTokens: int32(r.OutputTokens),
		CacheTokens: int32(r.CacheTokens), CacheWriteTokens: int32(r.CacheWriteTokens), CacheWrite1hTokens: int32(r.CacheWrite1hTokens),
		EstCost: r.EstCost, ToolCallCounts: []any{}, IsStream: r.IsStream, Attempts: parseAttempts(r.Attempts), RetryCount: int32(r.RetryCount),
		BlockedBy: r.BlockedBy, BlockedReason: r.BlockedReason, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, DeletedAt: r.DeletedAt,
		Done: r.Done, FieldTrace: r.FieldTrace, BodyOmitted: r.BodyOmitted, Routing: parseRouting(r.Routing), Client: r.Client,
		UserAgent: r.UserAgent, SessionKey: r.SessionKey, RequestClass: r.RequestClass, AgentType: r.AgentType, PromptID: r.PromptID,
		SessionID: r.SessionID, AgentID: r.AgentID, ParentAgentID: r.ParentAgentID, Compaction: r.Compaction,
		ContextCompacted: r.ContextCompacted, PrevToolDurations: r.PrevToolDurations, UpBytes: r.UpBytes, DownBytes: r.DownBytes}
	if r.FeeState != "" {
		p.FeeState = &r.FeeState
	}
	return &p, nil
}

// ClearProxyLogs soft-deletes every row.
func ClearProxyLogs(d *db.DB) error {
	err := d.Log.Writer.ProxyLog.Update().Where(proxylog.DeletedAt(0)).SetDeletedAt(nowMs()).Exec(db.Bg)
	if err != nil {
		return fmt.Errorf("clear proxy logs: %w", err)
	}
	return nil
}
