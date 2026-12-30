package logquery

// request_log queries and tool_log.

import (
	"encoding/json"
	"fmt"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/requestlog"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/toollog"
	"github.com/lazygophers/aidog/internal/router"
)

// RequestLogFilter narrows the request_log queries.
type RequestLogFilter struct {
	Kind       *string `json:"kind"`
	PlatformID *uint64 `json:"platform_id"`
	Status     *int32  `json:"status"`
	TimeStart  *int64  `json:"time_start"`
	TimeEnd    *int64  `json:"time_end"`
}

func (f RequestLogFilter) where() query {
	q := query{}
	if f.Kind != nil {
		q.add(requestlog.Kind(*f.Kind))
	}
	if f.PlatformID != nil {
		q.add(requestlog.PlatformID(int64(*f.PlatformID)))
	}
	if f.Status != nil {
		statusFilter(&q, requestlog.FieldStatusCode, *f.Status)
	}
	if f.TimeStart != nil {
		q.add(requestlog.CreatedAtGTE(*f.TimeStart))
	}
	if f.TimeEnd != nil {
		q.add(requestlog.CreatedAtLTE(*f.TimeEnd))
	}
	return q
}

// 请求记录结果摘要：成功与否 + 状态码 + 失败时的简短原因。
//
//tsgen:export
type RequestLogResultSummary struct {
	// status_code ∈ [200, 300)。
	Ok         bool  `json:"ok"`
	StatusCode int32 `json:"status_code"`
	// 失败时取响应正文里的错误文本（JSON `error.message` / `message` / `error`，否则正文前 120 字符）；
	// 成功、正文为空（原始信息开关关闭）= 空串。
	Detail string `json:"detail"`
}

func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func resultSummary(status int32, body string) RequestLogResultSummary {
	ok := status >= 200 && status < 300
	r := RequestLogResultSummary{Ok: ok, StatusCode: status}
	if ok || strings.TrimSpace(body) == "" {
		return r
	}
	msg, found := "", false
	var v any
	if json.Unmarshal([]byte(body), &v) == nil {
		o, _ := v.(map[string]any)
		e, _ := o["error"].(map[string]any)
		hit, ok := e["message"]
		if !ok {
			if hit, ok = o["message"]; !ok {
				hit, ok = o["error"]
			}
		}
		if ok {
			msg, found = hit.(string)
		}
	}
	if !found {
		msg = strings.TrimSpace(body)
	}
	r.Detail = firstRunes(msg, 120)
	return r
}

// RequestLogSummary is one row of the request record list.
type RequestLogSummary struct {
	ID                      string                  `json:"id"`
	Kind                    string                  `json:"kind"`
	GroupKey                string                  `json:"group_key"`
	PlatformID              uint64                  `json:"platform_id"`
	StatusCode              int32                   `json:"status_code"`
	DurationMs              int32                   `json:"duration_ms"`
	UserAgent               string                  `json:"user_agent"`
	RequestURL              string                  `json:"request_url"`
	RequestLogResultSummary RequestLogResultSummary `json:"result_summary"`
	CreatedAt               int64                   `json:"created_at"`
}

func ListRequestLogs(d *db.DB, f RequestLogFilter, limit, offset uint32) ([]RequestLogSummary, error) {
	var rows []struct {
		RequestLogSummary
		Body any `json:"body"`
	}
	err := d.Log.Reader.RequestLog.Query().Modify(func(s *sql.Selector) {
		s.Select(s.Columns(requestlog.FieldID, requestlog.FieldKind, requestlog.FieldGroupKey, requestlog.FieldPlatformID, requestlog.FieldStatusCode,
			requestlog.FieldDurationMs, requestlog.FieldUserAgent, requestlog.FieldCreatedAt, requestlog.FieldRequestURL)...)
		response := s.C(requestlog.FieldResponseBody)
		s.
			// A substring of a zstd BLOB cannot be read, so a compressed body comes whole.
			AppendSelectExpr(sql.Raw("CASE WHEN typeof(" + response + ") = 'blob' THEN " + response + " ELSE substr(" + response + ", 1, 2000) END AS `body`"))
		f.where().where(s)
		s.OrderBy(sql.Desc(s.C(requestlog.FieldCreatedAt))).Limit(int(limit)).Offset(int(offset))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]RequestLogSummary, len(rows))
	for i, r := range rows {
		text, err := db.DecodeLarge(r.Body)
		if err != nil {
			return nil, err
		}
		out[i] = r.RequestLogSummary
		out[i].RequestLogResultSummary = resultSummary(r.StatusCode, firstRunes(text, 2000))
	}
	return out, nil
}

func CountRequestLogs(d *db.DB, f RequestLogFilter) (uint32, error) {
	n, err := d.Log.Reader.RequestLog.Query().Where(f.where().where).Modify(db.Rows).Int(db.Bg)
	return uint32(n), err
}

// 请求记录按 kind 计数行（`request_log_count_by_kind`）。
//
//tsgen:export
type RequestLogKindCount struct {
	Kind  string `json:"kind"`
	Count uint32 `json:"count"`
}

func CountRequestLogsByKind(d *db.DB, f RequestLogFilter) ([]RequestLogKindCount, error) {
	f.Kind = nil
	out := []RequestLogKindCount{}
	err := d.Log.Reader.RequestLog.Query().Where(f.where().where).Modify(func(s *sql.Selector) {
		s.SelectExpr(db.Col(s, requestlog.FieldKind, "kind"), db.CountAll("count")).
			GroupBy(s.C(requestlog.FieldKind)).OrderBy(sql.Desc("count"), sql.Asc(s.C(requestlog.FieldKind)))
	}).Scan(db.Bg, &out)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetRequestLog returns a request record in the shape of a proxy log.
func GetRequestLog(d *db.DB, id string) (*ProxyLog, error) {
	r, err := d.Log.Reader.RequestLog.Query().Where(requestlog.ID(id)).First(db.Bg)
	if logdb.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ProxyLog{ToolCallCounts: []any{}, Attempts: []router.Attempt{}, Done: true, ID: r.ID, SourceProtocol: r.Kind, GroupKey: r.GroupKey,
		PlatformID: uint64(r.PlatformID), TargetProtocol: r.TargetProtocol, StatusCode: int32(r.StatusCode),
		UpstreamStatusCode: int32(r.UpstreamStatusCode), DurationMs: int32(r.DurationMs), UserAgent: r.UserAgent, RequestURL: r.RequestURL,
		RequestHeaders: string(r.RequestHeaders), RequestBody: string(r.RequestBody), UserResponseHeaders: string(r.UserResponseHeaders),
		UserResponseBody: string(r.UserResponseBody), UpstreamRequestURL: r.UpstreamRequestURL,
		UpstreamRequestHeaders: string(r.UpstreamRequestHeaders), UpstreamRequestBody: string(r.UpstreamRequestBody),
		UpstreamResponseHeaders: string(r.UpstreamResponseHeaders), ResponseBody: string(r.ResponseBody), CreatedAt: r.CreatedAt}, nil
}

// ToolLogFilter narrows the tool_log queries.
type ToolLogFilter struct {
	Tool      *string `json:"tool"`
	Trigger   *string `json:"trigger"`
	GroupName *string `json:"group_name"`
	TimeStart *int64  `json:"time_start"`
	TimeEnd   *int64  `json:"time_end"`
	Success   *bool   `json:"success"`
}

func (f ToolLogFilter) names() query {
	q := query{}
	for _, c := range []struct {
		col string
		v   *string
	}{{toollog.FieldTool, f.Tool}, {toollog.FieldTrigger, f.Trigger}, {toollog.FieldGroupName, f.GroupName}} {
		if c.v != nil && *c.v != "" {
			q.add(sql.FieldEQ(c.col, *c.v))
		}
	}
	return q
}

// 一次工具执行（网关代执行 / HTTP MCP）。列表接口不带 `result`（正文按需经详情取）。
//
//tsgen:export
type ToolLog struct {
	ID int64 `json:"id"`
	// 毫秒 Unix。
	CreatedAt int64 `json:"created_at"`
	// web_search | web_fetch | generate_image（历史行可能含已移除的 generate_video）。
	Tool string `json:"tool"`
	// `gateway`（网关代执行）| `mcp`（HTTP MCP）。
	Trigger   string `json:"trigger"`
	GroupName string `json:"group_name"`
	// 代执行时被绕开的平台名；MCP 触发为空。
	Platform string `json:"platform"`
	// 搜索词 / URL / 提示词。`log_user_request` 关时置空。
	Query       string `json:"query"`
	ResultCount int64  `json:"result_count"`
	// 各引擎明细 JSON：`[{engine,count,latency_ms,error}]`。
	Engines    string `json:"engines"`
	DurationMs int64  `json:"duration_ms"`
	Success    bool   `json:"success"`
	Error      string `json:"error"`
	// 结果内容。`log_user_request` 关时置空；列表接口恒为空串。
	Result string `json:"result"`
}

var toolCols = []string{toollog.FieldID, toollog.FieldCreatedAt, toollog.FieldTool, toollog.FieldTrigger, toollog.FieldGroupName,
	toollog.FieldPlatform, toollog.FieldQuery, toollog.FieldResultCount, toollog.FieldEngines, toollog.FieldDurationMs, toollog.FieldSuccess,
	toollog.FieldError}

// ToolLogPage is one page with the total of the filter.
type ToolLogPage struct {
	Total int64     `json:"total"`
	Rows  []ToolLog `json:"rows"`
}

func ListToolLogs(d *db.DB, f ToolLogFilter, limit, offset int64) (p ToolLogPage, err error) {
	q := f.names()
	if f.TimeStart != nil {
		q.add(toollog.CreatedAtGTE(*f.TimeStart))
	}
	if f.TimeEnd != nil {
		q.add(toollog.CreatedAtLTE(*f.TimeEnd))
	}
	if f.Success != nil {
		q.add(toollog.Success(*f.Success))
	}
	total, err := d.Log.Reader.ToolLog.Query().Where(q.where).Modify(db.Rows).Int(db.Bg)
	if err != nil {
		return p, err
	}
	p.Total, p.Rows = int64(total), []ToolLog{}
	err = d.Log.Reader.ToolLog.Query().Modify(func(s *sql.Selector) {
		s.Select(s.Columns(toolCols...)...)
		q.where(s)
		s.OrderBy(sql.Desc(s.C(toollog.FieldCreatedAt)), sql.Desc(s.C(toollog.FieldID))).Limit(int(limit)).Offset(int(offset))
	}).Scan(db.Bg, &p.Rows)
	return p, err
}

// 工具日志统计（`tool_log_stats`）：「今日」= 本地时区当日 0 点起；`total` 为全部时间。
// 三个计数都先过 filter 里的 tool / trigger / group_name / success 筛选（time_start / time_end 不参与，
// 因为「今日」自带时间窗）。
//
//tsgen:export
type ToolLogStats struct {
	TodayCalls  int64 `json:"today_calls"`
	TodayFailed int64 `json:"today_failed"`
	Total       int64 `json:"total"`
}

func StatToolLogs(d *db.DB, f ToolLogFilter) (s ToolLogStats, err error) {
	q := f.names()
	today := dayStart(nowMs())
	var rows []ToolLogStats
	err = d.Log.Reader.ToolLog.Query().Where(q.where).Modify(func(sel *sql.Selector) {
		created := sel.C(toollog.FieldCreatedAt)
		since := func(more, name string) sql.Querier {
			return sql.ExprFunc(func(b *sql.Builder) {
				b.WriteString("COALESCE(SUM(" + created + " >= ").Arg(today).WriteString(more + "), 0) AS `" + name + "`")
			})
		}
		sel.SelectExpr(since("", "today_calls"), since(" AND "+sel.C(toollog.FieldSuccess)+" = 0", "today_failed"), db.CountAll("total"))
	}).Scan(db.Bg, &rows)
	if err == nil {
		s = rows[0]
	}
	return s, err
}

func GetToolLog(d *db.DB, id int64) (*ToolLog, error) {
	var rows []ToolLog
	err := d.Log.Reader.ToolLog.Query().Where(toollog.ID(id)).Modify(func(s *sql.Selector) {
		s.Select(s.Columns(append(toolCols[:len(toolCols):len(toolCols)], toollog.FieldResult)...)...)
	}).Scan(db.Bg, &rows)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// ToolLogRetentionDays is setting tool_log/retention_days, 30 by default, 0 = keep.
func ToolLogRetentionDays(d *db.DB) uint32 { return days(d, "tool_log", 30) }

func days(d *db.DB, scope string, def uint32) uint32 {
	raw, ok := router.RawSetting(d, scope, "retention_days")
	var n uint64
	if !ok || raw == "null" || json.Unmarshal([]byte(raw), &n) != nil {
		return def
	}
	return uint32(n)
}

func SetToolLogRetentionDays(d *db.DB, n uint32) error {
	if err := saveSetting(d, "tool_log", "retention_days", n); err != nil {
		return err
	}
	return cleanupToolLogs(d, n)
}

func cleanupToolLogs(d *db.DB, n uint32) error {
	if n == 0 {
		return nil
	}
	_, err := d.Log.Writer.ToolLog.Delete().Where(toollog.CreatedAtLT(nowMs() - int64(n)*dayMs)).Exec(db.Bg)
	if err != nil {
		return fmt.Errorf("cleanup tool_log: %w", err)
	}
	return nil
}
