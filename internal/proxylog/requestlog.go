package proxylog

import (
	"log/slog"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/body"
	"github.com/lazygophers/aidog/internal/db/ent/logdb"
	"github.com/lazygophers/aidog/internal/db/ent/logdb/requestlog"
	"github.com/lazygophers/aidog/internal/logquery"
	"github.com/lazygophers/aidog/internal/platform"
)

// WriteRequestLog inserts one request_log row (probe, test, quota, model list), the raw sides
// cleared by their switches as in proxy_log.
// A failed write only warns.
func WriteRequestLog(d *db.DB, l Log, s Settings) {
	for _, c := range catalog {
		if c.side == sideUser && !s.LogUserRequest || c.side == sideUpstream && !s.LogUpstreamRequest {
			*c.ptr(&l).(*string) = ""
		}
	}
	err := d.Log.Writer.RequestLog.Create().SetID(l.ID).SetKind(l.SourceProtocol).SetGroupKey(l.GroupKey).SetPlatformID(l.PlatformID).
		SetTargetProtocol(l.TargetProtocol).SetStatusCode(l.StatusCode).SetUpstreamStatusCode(l.UpstreamStatusCode).SetDurationMs(l.DurationMs).
		SetUserAgent(l.UserAgent).SetRequestURL(l.RequestURL).SetRequestHeaders(body.Text(l.RequestHeaders)).
		SetRequestBody(body.Text(l.RequestBody)).SetUserResponseHeaders(body.Text(l.UserResponseHeaders)).
		SetUserResponseBody(body.Text(l.UserResponseBody)).SetUpstreamRequestURL(l.UpstreamRequestURL).
		SetUpstreamRequestHeaders(body.Text(l.UpstreamRequestHeaders)).SetUpstreamRequestBody(body.Text(l.UpstreamRequestBody)).
		SetUpstreamResponseHeaders(body.Text(l.UpstreamResponseHeaders)).SetResponseBody(body.Text(l.ResponseBody)).SetCreatedAt(l.CreatedAt).
		OnConflictColumns(requestlog.FieldID).Update(func(u *logdb.RequestLogUpsert) {
		u.UpdateKind().UpdateGroupKey().UpdatePlatformID().UpdateTargetProtocol().UpdateStatusCode().UpdateUpstreamStatusCode().
			UpdateDurationMs().UpdateUserAgent().UpdateRequestURL().UpdateRequestHeaders().UpdateRequestBody().
			UpdateUserResponseHeaders().UpdateUserResponseBody().UpdateUpstreamRequestURL().UpdateUpstreamRequestHeaders().
			UpdateUpstreamRequestBody().UpdateUpstreamResponseHeaders().UpdateResponseBody().UpdateCreatedAt()
	}).Exec(db.Bg)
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
