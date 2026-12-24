package plugin

// The gateway's entry points to the hooks: each is a no-op unless a hook is loaded and the
// middleware switch is on, so the call sites stay one line.

import (
	"net/http"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/middleware"
)

const hookBlocker = "plugin middleware"

// Blocked is what a request stopped by a hook is answered with.
var Blocked = &middleware.Block{By: hookBlocker, Reason: "block"}

func active(d *db.DB, phase string) bool { return HasPhase(phase) && middleware.Load(d).Enabled }

// GroupRequest runs the inbound_group hooks over the parsed request before routing.
func GroupRequest(d *db.DB, model string, value any, raw *[]byte) (blocked, changed bool) {
	if !active(d, InboundGroup) {
		return false, false
	}
	blocked, changed = ApplyRequest(InboundGroup, model, value, *raw)
	if changed && !blocked {
		*raw = encodeJSON(value)
	}
	return blocked, changed && !blocked
}

// PlatformRequest runs the inbound_platform hooks over the body of one attempt.
func PlatformRequest(d *db.DB, model string, body *[]byte) (blocked bool) {
	if active(d, InboundPlatform) {
		*body, blocked = ApplyRequestBytes(InboundPlatform, model, *body)
	}
	return blocked
}

// Response is the answer after the outbound hooks.
func Response(d *db.DB, model string, body []byte) []byte {
	if active(d, Outbound) {
		if out, ok := RewriteResponse(model, body); ok {
			return []byte(out)
		}
	}
	return body
}

// PassthroughResponse is Response for a relayed 2xx answer; a rewritten one loses its ETag.
func PassthroughResponse(d *db.DB, status int, model string, body []byte, header http.Header) []byte {
	if status/100 != 2 || !active(d, Outbound) {
		return body
	}
	out, ok := RewriteResponse(model, body)
	if !ok {
		return body
	}
	header.Del("Etag")
	return []byte(out)
}

// Classify lets the hooks judge an upstream error that no rule matched.
func Classify(d *db.DB, class *middleware.Class, model string, status int, body string) *middleware.Class {
	if class == nil && active(d, PhaseClassify) {
		if retryable, ok := ClassifyError(model, status, body); ok {
			return &middleware.Class{By: hookBlocker, Retryable: retryable}
		}
	}
	return class
}
