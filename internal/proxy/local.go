package proxy

// Local endpoints behind loopback + group key: /api/group-info, /api/notify and POST /mcp.
// Port of Rust gateway/proxy/{group_info,notify,mcp_http}.rs and mcp_server.rs.

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/lazygophers/aidog/internal/router"
)

// mcpVersion is the version Rust reports (CARGO_PKG_VERSION of the frozen release).
const mcpVersion = "0.1.22"

// keyedGroup checks loopback and the Bearer group key; it answers 403 / 401 itself.
func (s *Server) keyedGroup(w http.ResponseWriter, r *http.Request, who string) (group, string, bool) {
	if !loopback(r) {
		slog.Warn(who+": non-loopback request rejected", "peer", r.RemoteAddr)
		w.WriteHeader(http.StatusForbidden)
		return group{}, "", false
	}
	key := bearer(r)
	if key == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return group{}, "", false
	}
	g, _ := s.loadGroup(key)
	return g, key, true
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// groupInfoResp is the statusline's local estimate of a group.
type groupInfoResp struct {
	Applicable           bool        `json:"applicable"`
	Balance              json.Number `json:"balance"`
	Spent                json.Number `json:"spent"`
	CodingWindowCost     json.Number `json:"coding_window_cost"`
	CodingPlan           []struct{}  `json:"coding_plan"`
	Requests             int64       `json:"requests"`
	SuccessRate          json.Number `json:"success_rate"`
	CacheRate            json.Number `json:"cache_rate"`
	TotalTokens          int64       `json:"total_tokens"`
	Currency             string      `json:"currency"`
	BalanceDaysRemaining *float64    `json:"balance_days_remaining"`
	BalanceLevel         string      `json:"balance_level"`
	GroupName            *string     `json:"group_name"`
	LastPlatformName     *string     `json:"last_platform_name"`
}

func (s *Server) groupInfo(w http.ResponseWriter, r *http.Request) {
	g, key, ok := s.keyedGroup(w, r, "group-info")
	if !ok {
		return
	}
	zero := float(0)
	resp := groupInfoResp{CodingPlan: []struct{}{}, BalanceLevel: "neutral", Balance: zero, Spent: zero, CodingWindowCost: zero,
		SuccessRate: zero, CacheRate: zero}
	answer := func() {
		b, _ := json.Marshal(resp)
		writeJSON(w, http.StatusOK, string(b))
	}
	if g.ID == 0 {
		answer()
		return
	}
	ps, err := router.GroupPlatforms(s.d, g.ID)
	if err != nil {
		answer()
		return
	}
	var selected *router.Platform
	if len(ps) == 1 {
		selected = &ps[0]
	} else {
		var pid int64
		if s.d.Log.Read.QueryRow(`SELECT platform_id FROM proxy_log WHERE group_key = ? AND status_code >= 200 AND status_code < 300
			AND deleted_at = 0 ORDER BY created_at DESC LIMIT 1`, key).Scan(&pid) == nil {
			if i := slices.IndexFunc(ps, func(p router.Platform) bool { return p.ID == pid }); i >= 0 {
				selected = &ps[i]
			}
		}
	}
	resp.GroupName = &g.Name
	if selected == nil {
		answer()
		return
	}
	// shortcut: the per-platform estimate (usage stats, coding plan tiers, manual budgets, balance
	// in USD, days left) needs the statistics and estimate modules (tickets 27 / 29); until they are
	// ported the selected platform is reported as not applicable.
	slog.Warn("group-info: platform estimate not ported yet", "group", g.Key, "platform", selected.ID)
	resp.LastPlatformName = &selected.Name
	answer()
}

// notify accepts a hook notification for the group. Delivery belongs to the notification module.
func (s *Server) notify(w http.ResponseWriter, r *http.Request) {
	g, _, ok := s.keyedGroup(w, r, "notify")
	if !ok {
		return
	}
	if g.ID == 0 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	var req struct {
		Event   *string           `json:"event"`
		Type    string            `json:"type"`
		Content *string           `json:"content"`
		Vars    map[string]string `json:"vars"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		w.Header().Set("content-type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "invalid body: "+serdeError(raw))
		return
	}
	if req.Vars == nil {
		req.Vars = map[string]string{}
	}
	if _, ok := req.Vars["group"]; !ok {
		req.Vars["group"] = g.Name
	}
	if _, ok := req.Vars["time"]; !ok {
		req.Vars["time"] = time.Now().Format("15:04:05")
	}
	if Notify != nil {
		if err := Notify(req.Event, req.Type, req.Content, req.Vars); err != nil {
			w.Header().Set("content-type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, `{"dispatched":true,"title":"","body":"","tts":false,"popup":false,"sound":false,"inbox":false,"inbox_id":null}`)
}

// Notify queues a notification (event, type, content, vars); set by the notification module.
// nil accepts and drops it.
var Notify func(event *string, typ string, content *string, vars map[string]string) error

// mcpTools are the tool definitions of the HTTP MCP server.
const mcpTools = `[{"name":"web_search","description":"联网搜索：按查询词返回网页结果列表（标题、链接、摘要）。","inputSchema":{"type":"object","properties":{"query":{"type":"string","description":"搜索查询词"},"count":{"type":"integer","description":"返回结果条数（缺省由 provider 决定）"}},"required":["query"]}},{"name":"web_fetch","description":"抓取一个网页 / URL 的正文内容并转为文本返回。","inputSchema":{"type":"object","properties":{"url":{"type":"string","description":"要抓取的完整 URL"}},"required":["url"]}},{"name":"generate_image","description":"文生图：按提示词生成图片，返回图片（URL/base64）。","inputSchema":{"type":"object","properties":{"prompt":{"type":"string","description":"图片提示词"},"size":{"type":"string","description":"图片尺寸，如 1024x1024（缺省由 provider 决定）"}},"required":["prompt"]}}]`

func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	g, _, ok := s.keyedGroup(w, r, "mcp")
	if !ok {
		return
	}
	if g.ID == 0 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !s.workbenchEnabled("mcp") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	var msg map[string]any
	if !json.Valid(raw) {
		writeJSON(w, 200, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error","data":`+jsonString(serdeError(raw))+`}}`)
		return
	}
	v, _ := parseValue(raw)
	msg = object(v)
	params := object(msg["params"])
	id, hasID := msg["id"]
	if msg["method"] == "tools/call" && params["name"] == "generate_image" {
		// shortcut: image generation through the group's image chain is not ported yet (image ticket).
		result := `{"content":[{"type":"text","text":"generate_image is not available yet"}],"isError":true}`
		writeJSON(w, 200, `{"jsonrpc":"2.0","id":`+jsonString(id)+`,"result":`+result+`}`)
		return
	}
	method, isStr := msg["method"].(string)
	if !hasID || !isStr {
		w.WriteHeader(http.StatusAccepted) // notification or response: no body (Streamable HTTP)
		return
	}
	reply := func(field, value string) {
		writeJSON(w, 200, `{"jsonrpc":"2.0","id":`+jsonString(id)+`,"`+field+`":`+value+`}`)
	}
	switch method {
	case "initialize":
		version := "2025-06-18"
		if v, _ := object(params)["protocolVersion"].(string); v == "2025-06-18" || v == "2025-03-26" {
			version = v
		}
		reply("result", `{"protocolVersion":`+jsonString(version)+`,"capabilities":{"tools":{}},"serverInfo":{"name":"aidog","version":"`+mcpVersion+`"}}`)
	case "ping":
		reply("result", `{}`)
	case "tools/list":
		reply("result", `{"tools":`+mcpTools+`}`)
	case "tools/call":
		name, _ := params["name"].(string)
		if name != "web_search" && name != "web_fetch" && name != "generate_image" {
			reply("error", `{"code":-32602,"message":"Unknown tool","data":`+jsonString(name)+`}`)
			return
		}
		text, err := s.runTool(toolCtx{trigger: "mcp", group: g.Name}, name, object(params["arguments"]))
		if err != nil {
			reply("result", `{"content":[{"type":"text","text":`+jsonString(err.Error())+`}],"isError":true}`)
			return
		}
		reply("result", `{"content":[{"type":"text","text":`+jsonString(text)+`}]}`)
	default:
		reply("error", `{"code":-32601,"message":"Method not found","data":`+jsonString(method)+`}`)
	}
}
