package router

import "encoding/json"

// Hooks the non-chat endpoints of the gateway need (Rust aux_model.rs, responses.rs).

// ClientAllowed applies a platform's client whitelist (extra.allowed_clients / client_ua_rules).
func ClientAllowed(rawExtra string, c *Client) bool {
	var x extra
	if json.Unmarshal([]byte(rawExtra), &x) != nil {
		x = extra{}
	}
	return (&selection{q: &Query{Client: c}}).clientAllowed(&member{x: x})
}

// Unsupported records an answer the platform cannot be used for. penalize also marks it unhealthy.
func (l *Loop) Unsupported(a Attempt, penalize bool) {
	if l.HasNextModel(l.used >= l.max) {
		a.ChainStop = "service"
	}
	if penalize {
		l.s.penalty(l.cur.Platform.ID, true, l.s.Now())
	}
	l.Attempts = append(l.Attempts, a)
}
