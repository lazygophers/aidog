// Package pluginproto puts the protocol conversion of platform plugins on the request path: which
// plugin platforms may serve a request, which endpoint they use, and the JSON exchanged with their
// modules. Port of Rust router/candidates.rs::verify_plugin_wire, proxy/forward.rs
// (select_plugin_cross_endpoint, self_plugin_conversion) and proxy/stream.rs::SseEventFramer.
package pluginproto

import (
	"slices"
	"strconv"

	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/router"
)

var operations = []string{"convert_request", "convert_response", "parse_sse", "extract_usage", "classify_upstream_error"}

// ResponseOperation is the operation that converts the answer of a request.
func ResponseOperation(stream bool) string {
	if stream {
		return "parse_sse"
	}
	return "convert_response"
}

// declared lists the protocols of the entry's default preset endpoints, by index.
func declared(p *plugin.PinnedEntry) []string {
	branches, _ := p.Entry.Preset["endpoints"].(map[string]any)
	list, _ := branches["default"].([]any)
	out := make([]string, len(list))
	for i, ep := range list {
		m, _ := ep.(map[string]any)
		out[i], _ = m["protocol"].(string)
	}
	return out
}

func endpoint(index int) string { return "default/" + strconv.Itoa(index) }

// Admits reports whether the plugin platform can serve a chat request of the client's wire protocol.
func Admits(p *plugin.PinnedEntry, endpoints []router.Endpoint, wire string, stream bool) bool {
	format := plugin.ClientFormat(wire)
	for i, proto := range declared(p) {
		if proto == "" || proto == "unknown" || !slices.ContainsFunc(endpoints, func(e router.Endpoint) bool { return e.Protocol == proto }) {
			continue
		}
		known := router.IsProtocol(proto)
		if known && proto == wire {
			return true
		}
		if p.Entry.Wasm == nil {
			continue
		}
		name := endpoint(i)
		switch {
		case known:
			if p.Supports(name, "convert_request", format) && p.Supports(name, ResponseOperation(stream), format) {
				return true
			}
		case !stream:
			// A protocol outside the host's vocabulary needs the whole contract.
			if !slices.ContainsFunc(operations, func(op string) bool { return !p.Supports(name, op, format) }) {
				return true
			}
		}
	}
	return false
}

// CrossEndpoint is the first platform endpoint whose protocol the plugin converts both ways for
// this client, -1 when there is none.
func CrossEndpoint(p *plugin.PinnedEntry, endpoints []router.Endpoint, wire string, stream bool) int {
	if p == nil || p.Entry.Wasm == nil {
		return -1
	}
	format, protocols := plugin.ClientFormat(wire), declared(p)
	for j, e := range endpoints {
		if e.Protocol == "" || e.Protocol == "unknown" {
			continue
		}
		for i, proto := range protocols {
			if proto == e.Protocol && p.Supports(endpoint(i), "convert_request", format) && p.Supports(endpoint(i), ResponseOperation(stream), format) {
				return j
			}
		}
	}
	return -1
}
