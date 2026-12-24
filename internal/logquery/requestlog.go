package logquery

// request_log queries and tool_log. Port of Rust aidog_logs/src/request_log.rs and
// aidog_db/src/tool_log.rs.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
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

func (f RequestLogFilter) where() (string, []any) {
	q := query{}
	if f.Kind != nil {
		q.add("kind = ?", *f.Kind)
	}
	if f.PlatformID != nil {
		q.add("platform_id = ?", int64(*f.PlatformID))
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
	if len(q.parts) == 0 {
		return "", nil
	}
	return " WHERE " + q.and(), q.args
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
	w, args := f.where()
	return collect(d.Log.Read, func(rows *sql.Rows) (s RequestLogSummary, err error) {
		var body string
		err = rows.Scan(&s.ID, &s.Kind, &s.GroupKey, &s.PlatformID, &s.StatusCode, &s.DurationMs, &s.UserAgent, &s.CreatedAt, &s.RequestURL, &body)
		s.RequestLogResultSummary = resultSummary(s.StatusCode, body)
		return s, err
	}, "SELECT id, kind, group_key, platform_id, status_code, duration_ms, user_agent, created_at, request_url, substr(response_body, 1, 2000) FROM request_log"+
		w+" ORDER BY created_at DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
}

func CountRequestLogs(d *db.DB, f RequestLogFilter) (n uint32, err error) {
	w, args := f.where()
	err = d.Log.Read.QueryRow("SELECT COUNT(*) FROM request_log"+w, args...).Scan(&n)
	return n, err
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
	w, args := f.where()
	return collect(d.Log.Read, func(rows *sql.Rows) (c RequestLogKindCount, err error) {
		return c, rows.Scan(&c.Kind, &c.Count)
	}, "SELECT kind, COUNT(*) FROM request_log"+w+" GROUP BY kind ORDER BY COUNT(*) DESC, kind ASC", args...)
}

// GetRequestLog returns a request record in the shape of a proxy log.
func GetRequestLog(d *db.DB, id string) (*ProxyLog, error) {
	p := ProxyLog{ToolCallCounts: []any{}, Attempts: []router.Attempt{}, Done: true}
	err := d.Log.Read.QueryRow(`SELECT id, kind, group_key, platform_id, target_protocol, status_code, upstream_status_code, duration_ms,
		user_agent, request_url, request_headers, request_body, user_response_headers, user_response_body, upstream_request_url,
		upstream_request_headers, upstream_request_body, upstream_response_headers, response_body, created_at
		FROM request_log WHERE id = ?`, id).Scan(&p.ID, &p.SourceProtocol, &p.GroupKey, &p.PlatformID, &p.TargetProtocol, &p.StatusCode,
		&p.UpstreamStatusCode, &p.DurationMs, &p.UserAgent, &p.RequestURL, &p.RequestHeaders, &p.RequestBody, &p.UserResponseHeaders,
		&p.UserResponseBody, &p.UpstreamRequestURL, &p.UpstreamRequestHeaders, &p.UpstreamRequestBody, &p.UpstreamResponseHeaders,
		&p.ResponseBody, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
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
	q.add("1")
	for _, c := range []struct {
		col string
		v   *string
	}{{"tool", f.Tool}, {"trigger", f.Trigger}, {"group_name", f.GroupName}} {
		if c.v != nil && *c.v != "" {
			q.add(c.col+" = ?", *c.v)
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

const toolCols = "id, created_at, tool, trigger, group_name, platform, query, result_count, engines, duration_ms, success, error"

func (l *ToolLog) dest(success *int64) []any {
	return []any{&l.ID, &l.CreatedAt, &l.Tool, &l.Trigger, &l.GroupName, &l.Platform, &l.Query, &l.ResultCount, &l.Engines, &l.DurationMs, success, &l.Error}
}

// ToolLogPage is one page with the total of the filter.
type ToolLogPage struct {
	Total int64     `json:"total"`
	Rows  []ToolLog `json:"rows"`
}

func ListToolLogs(d *db.DB, f ToolLogFilter, limit, offset int64) (p ToolLogPage, err error) {
	q := f.names()
	if f.TimeStart != nil {
		q.add("created_at >= ?", *f.TimeStart)
	}
	if f.TimeEnd != nil {
		q.add("created_at <= ?", *f.TimeEnd)
	}
	if f.Success != nil {
		q.add("success = ?", *f.Success)
	}
	if err = d.Log.Read.QueryRow("SELECT COUNT(*) FROM tool_log WHERE "+q.and(), q.args...).Scan(&p.Total); err != nil {
		return p, err
	}
	p.Rows, err = collect(d.Log.Read, func(rows *sql.Rows) (l ToolLog, err error) {
		var ok int64
		err = rows.Scan(l.dest(&ok)...)
		l.Success = ok != 0
		return l, err
	}, "SELECT "+toolCols+" FROM tool_log WHERE "+q.and()+" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?", append(q.args, limit, offset)...)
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
	err = d.Log.Read.QueryRow("SELECT COALESCE(SUM(created_at >= ?), 0), COALESCE(SUM(created_at >= ? AND success = 0), 0), COUNT(*) FROM tool_log WHERE "+q.and(),
		append([]any{today, today}, q.args...)...).Scan(&s.TodayCalls, &s.TodayFailed, &s.Total)
	return s, err
}

func GetToolLog(d *db.DB, id int64) (*ToolLog, error) {
	var l ToolLog
	var ok int64
	err := d.Log.Read.QueryRow("SELECT "+toolCols+", result FROM tool_log WHERE id = ?", id).Scan(append(l.dest(&ok), &l.Result)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l.Success = ok != 0
	return &l, nil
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
	_, err := d.Log.Write.Exec("DELETE FROM tool_log WHERE created_at < ?", nowMs()-int64(n)*dayMs)
	if err != nil {
		return fmt.Errorf("cleanup tool_log: %w", err)
	}
	return nil
}
