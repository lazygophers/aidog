// Package proxylog writes proxy_log rows: column catalog, raw-side switches and the async queue.
// Port of Rust aidog_db/src/proxy_log_catalog.rs, aidog_logs/src/proxy_log.rs and
// aidog_core/src/gateway/proxy/log.rs. TestCatalogMatchesRust checks the column list for drift.
package proxylog

import "github.com/lazygophers/aidog/internal/billing"

// Log is one proxy_log row, one field per column.
type Log struct {
	ID                      string
	GroupKey                string
	Model                   string
	ActualModel             string
	SourceProtocol          string
	TargetProtocol          string
	PlatformID              int64
	RequestHeaders          string
	RequestBody             string
	UpstreamRequestHeaders  string
	UpstreamRequestBody     string
	ResponseBody            string
	RequestURL              string
	UpstreamRequestURL      string
	UpstreamResponseHeaders string
	UpstreamStatusCode      int64
	UserResponseHeaders     string
	UserResponseBody        string
	StatusCode              int64
	DurationMs              int64
	InputTokens             int64
	OutputTokens            int64
	CacheTokens             int64
	CacheWriteTokens        int64
	CacheWrite1hTokens      int64
	EstCost                 float64
	IsStream                bool
	Attempts                string
	RetryCount              int64
	BlockedBy               string
	BlockedReason           string
	CreatedAt               int64
	UpdatedAt               int64
	DeletedAt               int64
	Done                    bool
	FieldTrace              string
	BodyOmitted             bool
	Routing                 string
	Client                  string
	UserAgent               string
	SessionKey              string
	UpBytes                 int64
	DownBytes               int64
	RequestClass            string
	AgentType               string
	PromptID                string
	SessionID               string
	AgentID                 string
	ParentAgentID           string
	Compaction              string
	ContextCompacted        string
	PrevToolDurations       string
	FeeState                string
	// ToolCounts is not a column: it only feeds the price of the row.
	ToolCounts []billing.ToolCount
}

type side int

const (
	sideMeta side = iota
	sideUser
	sideUpstream
)

type column struct {
	name string
	side side
	// large >= 0 marks a large column: written once, or again at the terminal write when response.
	large    int
	response bool
	ptr      func(*Log) any
}

var catalog = []column{
	{"id", sideMeta, -1, false, func(l *Log) any { return &l.ID }},
	{"group_key", sideMeta, -1, false, func(l *Log) any { return &l.GroupKey }},
	{"model", sideMeta, -1, false, func(l *Log) any { return &l.Model }},
	{"actual_model", sideMeta, -1, false, func(l *Log) any { return &l.ActualModel }},
	{"source_protocol", sideMeta, -1, false, func(l *Log) any { return &l.SourceProtocol }},
	{"target_protocol", sideMeta, -1, false, func(l *Log) any { return &l.TargetProtocol }},
	{"platform_id", sideMeta, -1, false, func(l *Log) any { return &l.PlatformID }},
	{"request_headers", sideUser, 0, false, func(l *Log) any { return &l.RequestHeaders }},
	{"request_body", sideUser, 1, false, func(l *Log) any { return &l.RequestBody }},
	{"upstream_request_headers", sideUpstream, 2, false, func(l *Log) any { return &l.UpstreamRequestHeaders }},
	{"upstream_request_body", sideUpstream, 3, false, func(l *Log) any { return &l.UpstreamRequestBody }},
	{"response_body", sideUpstream, 4, true, func(l *Log) any { return &l.ResponseBody }},
	{"request_url", sideUser, -1, false, func(l *Log) any { return &l.RequestURL }},
	{"upstream_request_url", sideUpstream, -1, false, func(l *Log) any { return &l.UpstreamRequestURL }},
	{"upstream_response_headers", sideUpstream, 5, true, func(l *Log) any { return &l.UpstreamResponseHeaders }},
	{"upstream_status_code", sideMeta, -1, false, func(l *Log) any { return &l.UpstreamStatusCode }},
	{"user_response_headers", sideUser, 6, true, func(l *Log) any { return &l.UserResponseHeaders }},
	{"user_response_body", sideUser, 7, true, func(l *Log) any { return &l.UserResponseBody }},
	{"status_code", sideMeta, -1, false, func(l *Log) any { return &l.StatusCode }},
	{"duration_ms", sideMeta, -1, false, func(l *Log) any { return &l.DurationMs }},
	{"input_tokens", sideMeta, -1, false, func(l *Log) any { return &l.InputTokens }},
	{"output_tokens", sideMeta, -1, false, func(l *Log) any { return &l.OutputTokens }},
	{"cache_tokens", sideMeta, -1, false, func(l *Log) any { return &l.CacheTokens }},
	{"cache_write_tokens", sideMeta, -1, false, func(l *Log) any { return &l.CacheWriteTokens }},
	{"cache_write_1h_tokens", sideMeta, -1, false, func(l *Log) any { return &l.CacheWrite1hTokens }},
	{"est_cost", sideMeta, -1, false, func(l *Log) any { return &l.EstCost }},
	{"is_stream", sideMeta, -1, false, func(l *Log) any { return &l.IsStream }},
	{"attempts", sideMeta, -1, false, func(l *Log) any { return &l.Attempts }},
	{"retry_count", sideMeta, -1, false, func(l *Log) any { return &l.RetryCount }},
	{"blocked_by", sideMeta, -1, false, func(l *Log) any { return &l.BlockedBy }},
	{"blocked_reason", sideMeta, -1, false, func(l *Log) any { return &l.BlockedReason }},
	{"created_at", sideMeta, -1, false, func(l *Log) any { return &l.CreatedAt }},
	{"updated_at", sideMeta, -1, false, func(l *Log) any { return &l.UpdatedAt }},
	{"deleted_at", sideMeta, -1, false, func(l *Log) any { return &l.DeletedAt }},
	{"done", sideMeta, -1, false, func(l *Log) any { return &l.Done }},
	{"field_trace", sideUpstream, -1, false, func(l *Log) any { return &l.FieldTrace }},
	{"body_omitted", sideMeta, -1, false, func(l *Log) any { return &l.BodyOmitted }},
	{"routing", sideMeta, -1, false, func(l *Log) any { return &l.Routing }},
	{"client", sideMeta, -1, false, func(l *Log) any { return &l.Client }},
	{"user_agent", sideMeta, -1, false, func(l *Log) any { return &l.UserAgent }},
	{"session_key", sideMeta, -1, false, func(l *Log) any { return &l.SessionKey }},
	{"up_bytes", sideMeta, -1, false, func(l *Log) any { return &l.UpBytes }},
	{"down_bytes", sideMeta, -1, false, func(l *Log) any { return &l.DownBytes }},
	{"request_class", sideMeta, -1, false, func(l *Log) any { return &l.RequestClass }},
	{"agent_type", sideMeta, -1, false, func(l *Log) any { return &l.AgentType }},
	{"prompt_id", sideMeta, -1, false, func(l *Log) any { return &l.PromptID }},
	{"session_id", sideMeta, -1, false, func(l *Log) any { return &l.SessionID }},
	{"agent_id", sideMeta, -1, false, func(l *Log) any { return &l.AgentID }},
	{"parent_agent_id", sideMeta, -1, false, func(l *Log) any { return &l.ParentAgentID }},
	{"compaction", sideMeta, -1, false, func(l *Log) any { return &l.Compaction }},
	{"context_compacted", sideMeta, -1, false, func(l *Log) any { return &l.ContextCompacted }},
	{"prev_tool_durations", sideMeta, -1, false, func(l *Log) any { return &l.PrevToolDurations }},
	{"fee_state", sideMeta, -1, false, func(l *Log) any { return &l.FeeState }},
}
