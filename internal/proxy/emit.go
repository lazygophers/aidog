package proxy

import (
	"encoding/json"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

// logEvents tells the UI about a finished request (Rust proxy/log.rs emit_log_events).
func (s *Server) logEvents(l *proxylog.Log) {
	appctx.Emit("proxy-log-updated", l.PlatformID)
	appctx.Emit("tray-refresh", nil)
	if l.SessionKey == "" || !s.sessionsEnabled() {
		return
	}
	appctx.Emit("sessions", map[string]any{
		"session_key": l.SessionKey, "group_key": l.GroupKey, "client": l.Client, "session_id": l.SessionID,
		"input_tokens": l.InputTokens, "output_tokens": l.OutputTokens, "cache_tokens": l.CacheTokens,
		"est_cost": l.EstCost, "ts": l.CreatedAt, "request_id": l.ID,
	})
}

// sessionsEnabled is the workbench switch of the sessions feature, falling back to the whole
// workbench one; unset is on, a non-boolean is off.
func (s *Server) sessionsEnabled() bool {
	raw, ok := router.RawSetting(s.d, "global", "workbench_enabled_sessions")
	if !ok {
		if raw, ok = router.RawSetting(s.d, "global", "workbench_enabled"); !ok {
			return true
		}
	}
	var on bool
	return json.Unmarshal([]byte(raw), &on) == nil && on
}
