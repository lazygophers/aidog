package proxy

// Web tools run by the gateway (ADR 0012) and by HTTP MCP: tool execution, tool_log, and the
// answer in Anthropic's server tool result shape. Searching is internal/search, page fetching internal/webfetch.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb"
	st "github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	"github.com/lazygophers/aidog/internal/jsonerr"
	"github.com/lazygophers/aidog/internal/router"
	"github.com/lazygophers/aidog/internal/search"
	"github.com/lazygophers/aidog/internal/webfetch"
)

const workbenchDisabled = "The built-in workbench plugin is disabled"

// workbenchEnabled reads global/workbench_enabled_<feature>, else global/workbench_enabled; absent = on.
func (s *Server) workbenchEnabled(feature string) bool {
	for _, key := range []string{"workbench_enabled_" + feature, "workbench_enabled"} {
		raw, ok := s.setting("global", key)
		if !ok {
			continue
		}
		var v any
		if json.Unmarshal([]byte(raw), &v) != nil {
			return false
		}
		b, ok := v.(bool)
		if !ok {
			slog.Warn("cannot read built-in workbench plugin setting", "error", "Invalid built-in workbench plugin setting")
		}
		return ok && b
	}
	return true
}

// setting reads the stored value past the settings cache.
func (s *Server) setting(scope, key string) (string, bool) {
	raws, err := s.d.Main.Reader.Setting.Query().Where(st.Scope(scope), st.Key(key), st.DeletedAt(0)).Select(st.FieldValue).Strings(db.Bg)
	if err != nil || len(raws) == 0 {
		return "", false
	}
	return raws[0], true
}

// toolSettings reads mcp_tools/settings (load_mcp_tools_settings): an old search shape is migrated
// and written back; absent or unreadable gives the defaults.
func (s *Server) toolSettings() search.Settings {
	raw, _ := s.setting("mcp_tools", "settings")
	set, rewritten := search.ParseSettings(raw)
	if rewritten != nil {
		ts := time.Now().UnixMilli()
		if err := s.d.Main.Writer.Setting.Create().SetScope("mcp_tools").SetKey("settings").SetValue(string(rewritten)).SetCreatedAt(ts).
			SetUpdatedAt(ts).SetDeletedAt(0).OnConflictColumns(st.FieldScope, st.FieldKey).Update(func(u *maindb.SettingUpsert) {
			u.UpdateValue().UpdateUpdatedAt().UpdateDeletedAt()
		}).Exec(db.Bg); err != nil {
			slog.Warn("write back migrated mcp_tools settings failed", "error", err)
		}
		router.InvalidateSettings(s.d)
	}
	return set
}

// fetchFormat maps the stored format to webfetch's.
func fetchFormat(f string) webfetch.Format {
	switch f {
	case "html":
		return webfetch.HTML
	case "text":
		return webfetch.Text
	}
	return webfetch.Markdown
}

// countArg is serde's as_u64: a non-negative JSON integer, else none (-1).
func countArg(v any) int {
	n, ok := v.(json.Number)
	if !ok {
		return -1
	}
	if i, err := n.Int64(); err == nil {
		if i < 0 {
			return -1
		}
		return int(i)
	}
	if u, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
		return int(min(u, math.MaxInt))
	}
	return -1
}

// toolCtx: trigger mcp / gateway, group name, and the platform a gateway run went around.
type toolCtx struct{ trigger, group, platform string }

const resultLogMax = 20000

func (s *Server) writeToolLog(ctx toolCtx, name, subject string, count int, engines string, started time.Time, out string, err error) {
	var logging struct {
		LogUserRequest bool `json:"log_user_request"`
	}
	router.Setting(s.d, "proxy", "logging", &logging)
	query, result, msg := "", "", ""
	if logging.LogUserRequest {
		query = subject
		if err == nil {
			result = truncateChars(out, resultLogMax)
		}
	}
	if err != nil {
		msg = err.Error()
	}
	if engines == "" {
		engines = "[]"
	}
	e := s.d.Log.Writer.ToolLog.Create().SetCreatedAt(time.Now().UnixMilli()).SetTool(name).SetTrigger(ctx.trigger).
		SetGroupName(ctx.group).SetPlatform(ctx.platform).SetQuery(query).SetResultCount(int64(count)).SetEngines(engines).
		SetDurationMs(time.Since(started).Milliseconds()).SetSuccess(err == nil).SetError(msg).SetResult(result).Exec(db.Bg)
	if e != nil {
		slog.Warn("write tool_log failed", "tool", name, "error", e)
	}
}

func truncateChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// runTool executes one tool and logs it.
func (s *Server) runTool(ctx toolCtx, name string, args map[string]any) (string, error) {
	if !s.workbenchEnabled("tools") {
		return "", errors.New(workbenchDisabled)
	}
	set := s.toolSettings()
	started := time.Now()
	key := "prompt"
	switch name {
	case "web_fetch":
		key = "url"
	case "web_search":
		key = "query"
	}
	subject := str(args[key])
	count, engines := 0, ""
	var out string
	var err error
	switch {
	case name == "web_search":
		o := search.Search(set.Search, subject, countArg(args["count"]), search.DefaultEnv())
		engines, count = search.EnginesJSON(o.Engines), len(o.Hits)
		if o.Error != "" {
			err = errors.New(o.Error)
		} else {
			out = search.FormatHits(o.Hits)
		}
	case name == "web_fetch" && !set.FetchEnabled:
		err = errors.New("web_fetch 已停用（「启用抓网页」已关闭）")
	case name == "web_fetch":
		out, err = webfetch.FetchURLText(subject, fetchFormat(set.FetchFormat))
	default:
		err = fmt.Errorf("未知工具：`%s`", name)
	}
	if name != "web_search" && err == nil {
		count = 1
	}
	s.writeToolLog(ctx, name, subject, count, engines, started, out, err)
	return out, err
}

// webTool is the server web tool a request declares.
type webTool struct {
	search           bool
	allowed, blocked []string
}

func webKind(tool any) (search, ok bool) {
	t := str(object(tool)["type"])
	switch {
	case strings.HasPrefix(t, "web_search_"):
		return true, true
	case strings.HasPrefix(t, "web_fetch_"):
		return false, true
	}
	return false, false
}

// hasWebServerTool: tools is non-empty and every tool is a server web tool.
func hasWebServerTool(body map[string]any) bool {
	tools := list(body["tools"])
	if len(tools) == 0 {
		return false
	}
	for _, t := range tools {
		if _, ok := webKind(t); !ok {
			return false
		}
	}
	return true
}

func (c *call) deferLog() bool { return hasWebServerTool(c.body) }

// detectWebTool takes the tool named by tool_choice, else the first.
func detectWebTool(body map[string]any) *webTool {
	if !hasWebServerTool(body) {
		return nil
	}
	tools := list(body["tools"])
	tool := tools[0]
	if forced, ok := object(body["tool_choice"])["name"].(string); ok {
		for _, t := range tools {
			if str(object(t)["name"]) == forced {
				tool = t
				break
			}
		}
	}
	names := func(k string) []string {
		var out []string
		for _, v := range list(object(tool)[k]) {
			if s, ok := v.(string); ok {
				if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	search, _ := webKind(tool)
	return &webTool{search: search, allowed: names("allowed_domains"), blocked: names("blocked_domains")}
}

func entryMatches(u *url.URL, entry string, withPath bool) bool {
	dom, path, hasPath := strings.Cut(entry, "/")
	host := strings.ToLower(u.Hostname())
	if host != dom && !strings.HasSuffix(host, "."+dom) {
		return false
	}
	if !hasPath {
		return true
	}
	if !withPath {
		return false
	}
	prefix, _, _ := strings.Cut(path, "*")
	return strings.HasPrefix(u.EscapedPath(), "/"+prefix)
}

// allows: the allow list wins; both empty keeps everything; an unparsable URL is dropped.
func (t *webTool) allows(raw string) bool {
	u, err := url.Parse(webfetch.EscapeStrayPercent(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	if len(t.allowed) > 0 {
		for _, e := range t.allowed {
			if entryMatches(u, e, t.search) {
				return true
			}
		}
		return false
	}
	for _, e := range t.blocked {
		if entryMatches(u, e, t.search) {
			return false
		}
	}
	return true
}

func lastUserText(body map[string]any) string {
	msgs := list(body["messages"])
	for i := len(msgs) - 1; i >= 0; i-- {
		m := object(msgs[i])
		if m["role"] != "user" {
			continue
		}
		switch content := m["content"].(type) {
		case string:
			return content
		case []any:
			var parts []string
			for _, b := range content {
				if bo := object(b); bo["type"] == "text" {
					if s, ok := bo["text"].(string); ok {
						parts = append(parts, s)
					}
				}
			}
			return strings.Join(parts, "\n")
		}
		return ""
	}
	return ""
}

func extractQuery(text string) string {
	const prefix = "Perform a web search for the query:"
	if _, q, ok := strings.Cut(text, prefix); ok {
		text = q
	}
	return strings.TrimSpace(text)
}

func extractURL(text string) string {
	start := -1
	for _, p := range []string{"https://", "http://"} {
		if i := strings.Index(text, p); i >= 0 && (start < 0 || i < start) {
			start = i
		}
	}
	if start < 0 {
		return ""
	}
	tail := text[start:]
	if end := strings.IndexFunc(tail, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'<>`", r) }); end >= 0 {
		tail = tail[:end]
	}
	return strings.TrimRight(tail, ".,;)]")
}

// webTakeover answers a request whose web tool the gateway runs itself; nothing goes upstream
// and no proxy_log row is written.
func (c *call) webTakeover(p *router.Platform) {
	id := "srvtoolu_" + uuid4()
	text := lastUserText(c.body)
	ctx := toolCtx{trigger: "gateway", group: c.groupName, platform: p.Name}
	errContent := func(code string) string {
		t := "web_fetch_tool_result_error"
		if c.webTool.search {
			t = "web_search_tool_result_error"
		}
		return `{"type":"` + t + `","error_code":"` + code + `"}`
	}
	var name, input, resultType, content, summary string
	if c.webTool.search {
		query := extractQuery(text)
		name, input, resultType = "web_search", `{"query":`+jsonString(query)+`}`, "web_search_tool_result"
		switch hits, err := c.searchHits(ctx, query); {
		case query == "":
			content, summary = errContent("invalid_tool_input"), "Web search failed: no query found in the last user message."
		case err != nil:
			slog.Warn("gateway web_search: all engines failed", "error", err)
			content, summary = errContent("unavailable"), "Web search is unavailable: all search engines failed."
		case len(hits) == 0:
			why := ""
			if len(c.webTool.allowed)+len(c.webTool.blocked) > 0 {
				why = " after applying allowed_domains / blocked_domains"
			}
			content, summary = "[]", fmt.Sprintf("No web search results for \"%s\"%s.", query, why)
		default:
			var items []string
			for _, h := range hits {
				items = append(items, `{"type":"web_search_result","title":`+jsonString(h.Title)+`,"url":`+jsonString(h.URL)+`,"page_age":`+nullable(h.PageAge)+`}`)
			}
			content = "[" + strings.Join(items, ",") + "]"
			summary = fmt.Sprintf("Web search results for \"%s\":\n\n%s", query, search.FormatHits(hits))
		}
	} else {
		u := extractURL(text)
		name, input, resultType = "web_fetch", `{"url":`+jsonString(u)+`}`, "web_fetch_tool_result"
		switch {
		case u == "":
			content, summary = errContent("invalid_tool_input"), "Web fetch failed: no URL found in the last user message."
		case !c.webTool.allows(u):
			content, summary = errContent("url_not_allowed"), "Web fetch blocked by domain filters: "+u
		default:
			page, err := c.s.runTool(ctx, "web_fetch", map[string]any{"url": u})
			if err != nil {
				slog.Warn("gateway web_fetch failed", "error", err)
				content, summary = errContent("url_not_accessible"), "Web fetch failed: "+u
				break
			}
			media := map[string]string{"html": "text/html", "text": "text/plain"}[c.s.toolSettings().FetchFormat]
			if media == "" {
				media = "text/markdown"
			}
			content = `{"type":"web_fetch_result","url":` + jsonString(u) + `,"content":{"type":"document","source":{"type":"text","media_type":"` +
				media + `","data":` + jsonString(page) + `},"title":` + jsonString(u) + `},"retrieved_at":"` + time.Now().UTC().Format("2006-01-02T15:04:05Z") + `"}`
			summary = "Fetched " + u + "."
		}
	}
	useBlock := `{"type":"server_tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}`
	resultBlock := `{"type":"` + resultType + `","tool_use_id":"` + id + `","content":` + content + `}`
	usageKey := "web_fetch_requests"
	if c.webTool.search {
		usageKey = "web_search_requests"
	}
	msgID := "msg_" + uuid4()
	model := jsonString(c.log.Model)
	if c.stream_ {
		ev := func(event, data string) string { return "event: " + event + "\ndata: " + data + "\n\n" }
		emptyUse := `{"type":"server_tool_use","id":"` + id + `","name":"` + name + `","input":{}}`
		body := ev("message_start", `{"type":"message_start","message":{"id":"`+msgID+`","type":"message","role":"assistant","model":`+model+
			`,"content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":0,"output_tokens":0}}}`) +
			ev("content_block_start", `{"type":"content_block_start","index":0,"content_block":`+emptyUse+`}`) +
			ev("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":`+jsonString(input)+`}}`) +
			ev("content_block_stop", `{"type":"content_block_stop","index":0}`) +
			ev("content_block_start", `{"type":"content_block_start","index":1,"content_block":`+resultBlock+`}`) +
			ev("content_block_stop", `{"type":"content_block_stop","index":1}`) +
			ev("content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`) +
			ev("content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":`+jsonString(summary)+`}}`) +
			ev("content_block_stop", `{"type":"content_block_stop","index":2}`) +
			ev("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":0,"server_tool_use":{"`+usageKey+`":1}}}`) +
			ev("message_stop", `{"type":"message_stop"}`)
		c.w.Header().Set("content-type", "text/event-stream")
		chunked(c.w)
		_, _ = c.w.Write([]byte(body))
		return
	}
	c.w.Header().Set("content-type", "application/json")
	chunked(c.w)
	_, _ = c.w.Write([]byte(`{"id":"` + msgID + `","type":"message","role":"assistant","model":` + model + `,"content":[` + useBlock + `,` + resultBlock +
		`,{"type":"text","text":` + jsonString(summary) + `}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":0,"output_tokens":0,"server_tool_use":{"` +
		usageKey + `":1}}}`))
}

func nullable(s *string) string {
	if s == nil {
		return "null"
	}
	return jsonString(*s)
}

// searchHits runs the engines for a gateway search, keeps the hits the domain filters allow and
// logs the call. An empty query runs nothing.
func (c *call) searchHits(ctx toolCtx, query string) ([]search.Hit, error) {
	if query == "" {
		return nil, nil
	}
	if !c.s.workbenchEnabled("tools") {
		return nil, errors.New(workbenchDisabled)
	}
	started := time.Now()
	o := search.Search(c.s.toolSettings().Search, query, -1, search.DefaultEnv())
	var kept []search.Hit
	var out string
	var err error
	if o.Error != "" {
		err = errors.New(o.Error)
	} else {
		for _, h := range o.Hits {
			if c.webTool.allows(h.URL) {
				kept = append(kept, h)
			}
		}
		out = search.FormatHits(kept)
	}
	c.s.writeToolLog(ctx, "web_search", query, len(kept), search.EnginesJSON(o.Engines), started, out, err)
	return kept, err
}

// serdeError words the first syntax error of raw as serde_json does.
func serdeError(raw []byte) string { return jsonerr.Serde(raw) }
