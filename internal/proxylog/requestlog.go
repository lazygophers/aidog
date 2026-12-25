package proxylog

import (
	"log/slog"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/platform"
)

// WriteRequestLog inserts one request_log row (probe, test, quota, model list), the raw sides
// cleared by their switches as in proxy_log. Port of Rust aidog_logs::upsert_request_log.
// A failed write only warns.
func WriteRequestLog(d *db.DB, l Log, s Settings) {
	for _, c := range catalog {
		if c.side == sideUser && !s.LogUserRequest || c.side == sideUpstream && !s.LogUpstreamRequest {
			*c.ptr(&l).(*string) = ""
		}
	}
	_, err := d.Log.Write.Exec(`INSERT OR REPLACE INTO request_log (id, kind, group_key, platform_id, target_protocol, status_code,
		upstream_status_code, duration_ms, user_agent, request_url, request_headers, request_body, user_response_headers,
		user_response_body, upstream_request_url, upstream_request_headers, upstream_request_body, upstream_response_headers,
		response_body, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.ID, l.SourceProtocol, l.GroupKey, l.PlatformID, l.TargetProtocol, l.StatusCode, l.UpstreamStatusCode, l.DurationMs,
		l.UserAgent, l.RequestURL, l.RequestHeaders, l.RequestBody, l.UserResponseHeaders, l.UserResponseBody,
		l.UpstreamRequestURL, l.UpstreamRequestHeaders, l.UpstreamRequestBody, l.UpstreamResponseHeaders, l.ResponseBody, l.CreatedAt)
	if err != nil {
		slog.Warn("hello probe: request_log write failed", "error", err)
		return
	}
	// The platform keeps the newest test result, which log cleanup does not remove.
	if l.SourceProtocol == "test" && l.PlatformID > 0 {
		last := logquery.NewLastTest(int32(l.StatusCode), int32(l.DurationMs), l.CreatedAt, l.ResponseBody)
		if err := platform.SetUIExtra(d, "platform", uint64(l.PlatformID), "last_test", last); err != nil {
			slog.Warn("persist last_test to platform extra failed", "platform_id", l.PlatformID, "error", err)
		}
	}
}
