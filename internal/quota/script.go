package quota

// Quota scripts on goja (Rust script.rs on boa): globals ctx and http, the body runs as a
// function and returns the fixed result shape.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/google/uuid"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/jsonerr"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/router"
)

type scriptContext struct{ baseURL, apiKey, extra, protocol string }

func eval(d *db.DB, c scriptContext, script string, platformID uint64) Result {
	vm := goja.New()
	hc := client(d, &c.extra)
	ua := UserAgent(platform.ClientTypeFor(d, c.protocol))
	fail := func(msg string) {
		e, err := vm.New(vm.Get("Error"), vm.ToValue(msg))
		if err != nil {
			panic(vm.ToValue(msg))
		}
		panic(e)
	}
	send := func(method, url, body string, headers goja.Value) goja.Value {
		var list []header
		if headers != nil && !goja.IsUndefined(headers) && !goja.IsNull(headers) {
			o, ok := headers.(*goja.Object)
			if !ok {
				panic(vm.NewTypeError("headers must be an object"))
			}
			for _, k := range o.Keys() {
				list = append(list, header{k, o.Get(k).String()})
			}
		}
		if ua != "" && !slices.ContainsFunc(list, func(h header) bool { return strings.EqualFold(h.name, "user-agent") }) {
			list = append([]header{{"User-Agent", ua}}, list...)
		}
		text, err := request(d, hc, method, url, body, list, platformID)
		if err != nil {
			fail(err.Error())
		}
		parse, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
		v, err := parse(goja.Undefined(), vm.ToValue(text))
		if err != nil {
			fail("JSON parse: " + err.Error())
		}
		return v
	}
	err := errors.Join(
		vm.Set("ctx", map[string]any{"baseUrl": c.baseURL, "apiKey": c.apiKey, "extra": c.extra}),
		vm.Set("http", map[string]any{
			"get": func(call goja.FunctionCall) goja.Value {
				return send("GET", call.Argument(0).String(), "", call.Argument(1))
			},
			"post": func(call goja.FunctionCall) goja.Value {
				return send("POST", call.Argument(0).String(), call.Argument(1).String(), call.Argument(2))
			},
		}))
	if err != nil {
		return failed(err.Error())
	}
	value, err := vm.RunString("(function() {\n" + script + "\n})()")
	if err != nil {
		var thrown *goja.Exception
		if errors.As(err, &thrown) {
			text := thrown.Value().String()
			if s, ok := thrown.Value().Export().(string); ok {
				text = strconv.Quote(s) // boa shows a thrown string quoted
			}
			// shortcut: boa also appends its stack trace ("(unknown at :l:c)" lines); not reproduced.
			return failed("script error: " + text)
		}
		return failed("script error: " + err.Error())
	}
	stringify, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	text, err := stringify(goja.Undefined(), value)
	if err != nil {
		return failed("script result not JSON-serializable: " + err.Error())
	}
	if goja.IsUndefined(text) {
		return parseResult("null")
	}
	return parseResult(text.String())
}

// parseResult reads what a script returned; a balance or plan of the wrong shape is dropped.
func parseResult(text string) Result {
	var o map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &o) != nil || o == nil {
		return failed("script must return an object, got: " + text)
	}
	if string(o["success"]) != "true" {
		msg := "script returned success=false"
		if s, ok := str(o["error"]); ok {
			msg = s
		}
		return failed(msg)
	}
	r := Result{Success: true, QueriedAt: time.Now().UnixMilli()}
	r.Balance, _ = decodeBalance(o["balance"])
	r.CodingPlan, _ = decodePlan(o["coding_plan"])
	if s, ok := str(o["newapi_user_id"]); ok {
		r.NewAPIUserID = &s
	}
	return r
}

func str(raw json.RawMessage) (s string, ok bool) {
	ok = len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &s) == nil
	return s, ok
}

// required reports that every key is present and not null, as serde requires non-Option fields.
func required(raw json.RawMessage, keys ...string) bool {
	var o map[string]json.RawMessage
	if json.Unmarshal(raw, &o) != nil || o == nil {
		return false
	}
	for _, k := range keys {
		if v, ok := o[k]; !ok || string(v) == "null" {
			return false
		}
	}
	return true
}

func decodeBalance(raw json.RawMessage) (*Balance, bool) {
	var b Balance
	if !required(raw, "remaining", "currency", "is_valid") || json.Unmarshal(raw, &b) != nil {
		return nil, false
	}
	return &b, true
}

func decodePlan(raw json.RawMessage) (*CodingPlan, bool) {
	var p struct {
		Tiers []json.RawMessage `json:"tiers"`
		Level *string           `json:"level"`
	}
	if !required(raw, "tiers") || json.Unmarshal(raw, &p) != nil {
		return nil, false
	}
	out := &CodingPlan{Tiers: []Tier{}, Level: p.Level}
	for _, t := range p.Tiers {
		var tier Tier
		if !required(t, "name", "utilization") || json.Unmarshal(t, &tier) != nil {
			return nil, false
		}
		out.Tiers = append(out.Tiers, tier)
	}
	return out, true
}

// client is the outbound client of a quota call: the platform's proxy choice (nil: a call of no
// platform), ten seconds, redirects followed.
func client(d *db.DB, platformExtra *string) *http.Client {
	c := &http.Client{Timeout: 10 * time.Second}
	if d != nil && plugin.HTTPClient != nil {
		c.Transport = plugin.HTTPClient(d, platformExtra).Transport
	}
	return c
}

type header struct{ name, value string }

var sensitiveHeaders = []string{"authorization", "api-key", "x-api-key", "x-goog-api-key", "cookie", "set-cookie"}

// headerJSON keeps the order of the list; a repeated name takes its last value.
func headerJSON(list []header) string {
	var names []string
	values := map[string]string{}
	for _, h := range list {
		if _, ok := values[h.name]; !ok {
			names = append(names, h.name)
		}
		v := h.value
		if slices.Contains(sensitiveHeaders, strings.ToLower(h.name)) {
			v = "[REDACTED]"
		}
		values[h.name] = v
	}
	var b bytes.Buffer
	b.WriteByte('{')
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	put := func(s string) {
		_ = enc.Encode(s)
		b.Truncate(b.Len() - 1)
	}
	for i, n := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		put(n)
		b.WriteByte(':')
		put(values[n])
	}
	b.WriteByte('}')
	return b.String()
}

func sensitiveQuery(name string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc([]string{"key", "token", "secret", "password", "signature"}, func(s string) bool { return strings.Contains(name, s) })
}

var formEscape = strings.NewReplacer("%2A", "*", "~", "%7E")

func form(s string) string { return formEscape.Replace(url.QueryEscape(s)) }

type pair struct{ name, value string }

func queryPairs(raw string) (out []pair) {
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		if s, err := url.QueryUnescape(name); err == nil {
			name = s
		}
		if s, err := url.QueryUnescape(value); err == nil {
			value = s
		}
		out = append(out, pair{name, value})
	}
	return out
}

// parseURL is a URL an HTTP request can be sent to.
func parseURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, false
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u, true
}

// redactURL blanks the values of secret query parameters.
func redactURL(raw string) string {
	u, ok := parseURL(raw)
	if !ok {
		if base, _, found := strings.Cut(raw, "?"); found {
			return base + "?[REDACTED]"
		}
		return raw
	}
	if u.RawQuery == "" && !u.ForceQuery {
		return u.String()
	}
	var parts []string
	for _, p := range queryPairs(u.RawQuery) {
		if sensitiveQuery(p.name) {
			p.value = "[REDACTED]"
		}
		parts = append(parts, form(p.name)+"="+form(p.value))
	}
	u.RawQuery = strings.Join(parts, "&")
	return u.String()
}

// redactSecrets removes secret query values an upstream echoes back.
func redactSecrets(text, raw string) string {
	u, ok := parseURL(raw)
	if !ok {
		return text
	}
	for _, p := range queryPairs(u.RawQuery) {
		if !sensitiveQuery(p.name) || len(p.value) < 8 {
			continue
		}
		text = strings.ReplaceAll(text, p.value, "[REDACTED]")
		if e := form(p.value); e != p.value {
			text = strings.ReplaceAll(text, e, "[REDACTED]")
		}
	}
	return text
}

// request is the only outbound call of quota scripts; it writes a request_log row and returns the
// JSON text of the answer.
func request(d *db.DB, c *http.Client, method, raw, body string, headers []header, platformID uint64) (string, error) {
	slog.Info("quota script outbound request", "method", method, "url", redactURL(raw))
	log := func(status int, respHeaders, respBody string) {
		if d == nil {
			return
		}
		var settings proxylog.Settings
		router.Setting(d, "proxy", "logging", &settings)
		now := time.Now().UnixMilli()
		proxylog.WriteRequestLog(d, proxylog.Log{
			ID: strings.ReplaceAll(uuid.NewString(), "-", ""), GroupKey: "[quota:script]", SourceProtocol: "quota",
			PlatformID: int64(platformID), RequestHeaders: `{"source":"quota"}`, UpstreamRequestHeaders: headerJSON(headers),
			UpstreamRequestBody: body, ResponseBody: respBody, RequestURL: redactURL(raw), UpstreamRequestURL: redactURL(raw),
			UpstreamResponseHeaders: respHeaders, UpstreamStatusCode: int64(status), UserResponseBody: respBody,
			UserResponseHeaders: `{"content-type":"application/json"}`, StatusCode: int64(status), CreatedAt: now,
		}, settings)
	}
	u, ok := parseURL(raw)
	if !ok {
		log(0, "", "builder error")
		return "", errors.New("builder error")
	}
	req, err := http.NewRequest(method, u.String(), strings.NewReader(body))
	if err != nil {
		log(0, "", "builder error")
		return "", errors.New("builder error")
	}
	req.Header["User-Agent"] = []string{""} // send none unless the list names one
	req.Header.Set("Accept", "*/*")
	seen := map[string]bool{}
	for _, h := range headers {
		key := http.CanonicalHeaderKey(h.name)
		if !seen[key] {
			req.Header.Del(key)
			seen[key] = true
		}
		req.Header.Add(key, h.value)
	}
	resp, err := c.Do(req)
	if err != nil {
		msg := redactSecrets(fmt.Sprintf("error sending request for url (%s)", u), raw)
		log(0, "", msg)
		return "", errors.New(msg)
	}
	defer resp.Body.Close()
	var list []header
	for name, values := range resp.Header {
		for _, v := range values {
			list = append(list, header{strings.ToLower(name), v})
		}
	}
	slices.SortStableFunc(list, func(a, b header) int { return strings.Compare(a.name, b.name) })
	respHeaders := headerJSON(list)
	status := resp.StatusCode
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		msg := "error decoding response body"
		log(status, respHeaders, msg)
		return "", errors.New(msg)
	}
	text := redactSecrets(strings.ToValidUTF8(string(data), "\uFFFD"), raw)
	if status < 200 || status >= 300 {
		cut := []rune(text)
		cut = cut[:min(len(cut), 500)]
		msg := fmt.Sprintf("HTTP %d: %s", status, string(cut))
		log(status, respHeaders, msg)
		return "", errors.New(msg)
	}
	log(status, respHeaders, text)
	if !json.Valid([]byte(text)) {
		return "", errors.New("JSON parse: " + jsonerr.Serde([]byte(text)))
	}
	return text, nil
}
