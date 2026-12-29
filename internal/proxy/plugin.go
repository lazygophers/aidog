package proxy

// Plugin platforms on the request path (their own protocol conversion, finishing and the
// plugin parts of the stream relay).

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/db"
	pt "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/pluginproto"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

// pluginChat is the conversion of one attempt; converted is what the module made of the request.
type pluginChat struct {
	adapter          *plugin.Adapter
	endpoint, format string
	converted        any
}

// pluginHook admits plugin platforms; the entry's files stay until the request ends.
func (c *call) pluginHook() func(*router.Platform) any {
	source, stream := c.source, c.stream_
	return func(p *router.Platform) any {
		pe, err := plugin.New(c.s.d).Pin(p.Code)
		if err != nil || pe == nil {
			return nil
		}
		if !pluginproto.Admits(pe, p.Endpoints, source, stream) {
			pe.Release()
			return nil
		}
		context.AfterFunc(c.r.Context(), pe.Release)
		return pe
	}
}

// extraKeys lists the unmodelled request fields in the client's order.
func extraKeys(raw []byte, extra convert.M) []string {
	var keys []string
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if _, err := d.Token(); err == nil {
		for d.More() {
			k, err := d.Token()
			var skip json.RawMessage
			if err != nil || d.Decode(&skip) != nil {
				break
			}
			if s, _ := k.(string); !slices.Contains(keys, s) {
				if _, ok := extra[s]; ok {
					keys = append(keys, s)
				}
			}
		}
	}
	var rest []string
	for k := range extra {
		if !slices.Contains(keys, k) {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	return append(keys, rest...)
}

// pluginRequest runs convert_request when the plugin platform speaks another protocol than the
// client; true means the request has been answered.
func (c *call) pluginRequest(route *router.Route, att router.Attempt, started time.Time, t target, raw []byte) bool {
	wire := t.protocol
	if t.raw != "" {
		wire = t.raw
	}
	format := plugin.ClientFormat(c.source)
	c.req.Model = route.Model
	a, endpoint, err := c.plug.ForChat(wire, format, pluginproto.ResponseOperation(c.req.Stream != nil && *c.req.Stream))
	if err != nil {
		c.pluginFail(att, started, "插件适配器加载失败: "+err.Error())
		return true
	}
	if a == nil {
		return false
	}
	policy, extras := a.ExtraFieldsPolicy(endpoint, format), extraKeys(raw, c.req.Extra)
	if policy == "reject" && len(extras) > 0 {
		body := jsonString(errorBody(c.source, "invalid_request_error", "unmodeled request fields not accepted by plugin adapter: ["+
			strings.Join(extras, ", ")+"]; package="+a.PackageID+" endpoint="+endpoint+" client_format="+format+" extra_fields=reject"))
		// The row of a refused request lists no attempts.
		c.log.Attempts, c.log.RetryCount = "[]", 0
		c.log.ResponseBody, c.log.UserResponseBody = body, ""
		if c.settings.LogUserRequest {
			c.log.UserResponseBody = body
		}
		c.log.UserResponseHeaders = `{"content-type":"application/json"}`
		c.finish(http.StatusBadRequest)
		c.reply(http.StatusBadRequest, "text/plain; charset=utf-8", body)
		return true
	}
	out, err := a.Adapt(endpoint, "convert_request", format, pluginproto.Request(c.req))
	if err != nil {
		c.pluginFail(att, started, "插件 convert_request 失败: "+err.Error())
		return true
	}
	if o := object(out); o != nil && policy == "omit" {
		for _, k := range extras {
			delete(o, k)
		}
	}
	c.chat = &pluginChat{a, endpoint, format, out}
	return false
}

// pluginFail answers 502: a plugin that cannot convert is not skipped over.
func (c *call) pluginFail(att router.Attempt, started time.Time, reason string) {
	message := "plugin adapter: " + reason
	att.StatusCode, att.Error, att.DurationMs = 502, message, time.Since(started).Milliseconds()
	c.loop.Attempts = append(c.loop.Attempts, att)
	c.syncLog()
	c.log.ResponseBody, c.log.UserResponseBody = message, message
	c.log.UserResponseHeaders = `{"content-type":"text/plain"}`
	c.finish(502)
	c.reply(502, "text/plain; charset=utf-8", message)
}

// pluginAnswer converts a non-stream answer; false means the client got the 502.
func (c *call) pluginAnswer(b []byte) (any, bool) {
	value, ok := parseValue(b)
	var out any
	var err error
	if !ok {
		_ = json.Unmarshal(b, &out)
		err = json.Unmarshal(b, &value)
	}
	if err == nil {
		out, err = c.chat.adapter.Adapt(c.chat.endpoint, "convert_response", c.chat.format, value)
	}
	if err == nil {
		return out, true
	}
	body := jsonString(errorBody(c.source, "api_error", "plugin convert_response failed: "+err.Error()))
	c.log.UserResponseBody = ""
	if c.settings.LogUserRequest {
		c.log.UserResponseBody = body
	}
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.account(c.log)
	c.finish(502)
	c.reply(502, "application/json", body)
	return nil, false
}

// pluginFeeState says how completely the upstream reported usage.
func pluginFeeState(obj map[string]any, u usage) string {
	m := object(obj["usage"])
	if m == nil {
		m = object(obj["usageMetadata"])
	}
	has := func(keys ...string) bool {
		return slices.ContainsFunc(keys, func(k string) bool { _, ok := num(m[k]); return ok })
	}
	in, out := has("input_tokens", "prompt_tokens", "promptTokenCount"), has("output_tokens", "completion_tokens", "candidatesTokenCount")
	switch {
	case in && out:
		return "known"
	case in || out || u.cache+u.cacheWrite+u.cacheWrite1h > 0:
		return "incomplete"
	}
	return "unknown"
}

// pluginModel is the routed model of a plugin platform's row, which a non-stream answer is billed
// by; "" for any other row.
func pluginModel(d *db.DB, l *proxylog.Log) string {
	raws, err := d.Platform.Reader.Platform.Query().Where(pt.ID(l.PlatformID), pt.DeletedAt(0)).Select(pt.FieldPlatformType).Strings(db.Bg)
	if err != nil || len(raws) == 0 {
		return ""
	}
	raw := raws[0]
	var name string
	if json.Unmarshal([]byte(raw), &name) != nil {
		name = raw
	}
	var attempts []router.Attempt
	if router.IsProtocol(name) || json.Unmarshal([]byte(l.Attempts), &attempts) != nil || len(attempts) == 0 {
		return ""
	}
	return attempts[len(attempts)-1].Model
}

// parsePluginEvent is one parse_sse call; the module's input keeps the upstream key order.
func (s *sse) parsePluginEvent(input map[string]any) (any, error) {
	data, _ := input["data"].(string)
	if v, ok := parseValue([]byte(data)); ok {
		if o := object(v); o != nil {
			s.observe(o)
		}
	}
	in := json.RawMessage(`{"event":` + jsonString(input["event"]) + `,"data":` + jsonString(data) + `}`)
	return s.chat.adapter.Adapt(s.chat.endpoint, "parse_sse", s.chat.format, in)
}

// convertPlugin turns one upstream chunk into the client's frames; a failure sets s.failed.
func (s *sse) convertPlugin(chunk []byte) string {
	events, err := s.framer.Convert(chunk, s.parsePluginEvent)
	if err != nil {
		s.failed = true
		return ""
	}
	var out strings.Builder
	for _, e := range events {
		s.render(&out, e)
	}
	// The synthesized stream does not wait for the upstream to end.
	if s.stopSeen {
		out.WriteString(s.conv.Flush())
		s.conv.MarkDone()
	}
	return out.String()
}
