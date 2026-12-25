package proxy

// Local endpoints behind loopback + group key: /api/group-info, /api/notify and POST /mcp.
// Port of Rust gateway/proxy/{group_info,notify,mcp_http}.rs and mcp_server.rs.

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"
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
	raw, _ := io.ReadAll(http.MaxBytesReader(unwrap(w), r.Body, maxRequestBody))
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
	raw, _ := io.ReadAll(http.MaxBytesReader(unwrap(w), r.Body, maxRequestBody))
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
		result := `{"content":[{"type":"text","text":`
		text, err := s.generateImage(g, r, object(params["arguments"]))
		if err != nil {
			result += jsonString(err.Error()) + `}],"isError":true}`
		} else {
			result += jsonString(text) + `}]}`
		}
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
