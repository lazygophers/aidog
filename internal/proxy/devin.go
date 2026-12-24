package proxy

// Devin is a stateful session API (create, poll, read messages), so a devin candidate is answered
// here instead of being forwarded. Port of Rust gateway/proxy/devin.rs.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lazygophers/aidog/internal/convert"
	"github.com/lazygophers/aidog/internal/router"
)

const (
	devinSessionTTL     = 30 * 60 // seconds
	devinSessionLimit   = 128
	devinDefaultTimeout = 300 // seconds
)

// devinPollInterval is a variable so tests do not wait ten seconds.
var devinPollInterval = 10 * time.Second

// The X-Devin-Session-Id mapping lives in memory only: a lost entry just creates a new session.
type devinSession struct {
	id string
	at time.Time
}

var (
	devinMu       sync.Mutex
	devinSessions = map[string]devinSession{}
)

func devinExpired(s devinSession, now time.Time) bool {
	return int64(now.Sub(s.at)/time.Second) > devinSessionTTL
}

// lookupDevin finds a live mapping and slides its TTL.
func lookupDevin(client string, now time.Time) (string, bool) {
	devinMu.Lock()
	defer devinMu.Unlock()
	s, ok := devinSessions[client]
	if !ok || devinExpired(s, now) {
		return "", false
	}
	devinSessions[client] = devinSession{s.id, now}
	return s.id, true
}

func storeDevin(client, id string, now time.Time) {
	devinMu.Lock()
	defer devinMu.Unlock()
	if len(devinSessions) >= devinSessionLimit {
		for k, s := range devinSessions {
			if devinExpired(s, now) {
				delete(devinSessions, k)
			}
		}
		for len(devinSessions) >= devinSessionLimit {
			oldest, at := "", time.Time{}
			for k, s := range devinSessions {
				if at.IsZero() || s.at.Before(at) {
					oldest, at = k, s.at
				}
			}
			delete(devinSessions, oldest)
		}
	}
	devinSessions[client] = devinSession{id, now}
}

func devinTerminal(status string) bool {
	return status == "exit" || status == "error" || status == "suspended"
}

func devinMode(model string) string {
	for _, m := range []string{"fast", "lite", "ultra", "fusion"} {
		if strings.Contains(model, m) {
			return m
		}
	}
	return "normal"
}

func devinSuspended(detail string) string {
	switch l := strings.ToLower(detail); {
	case strings.Contains(l, "out_of_credits"), strings.Contains(l, "usage_limit_exceeded"), strings.Contains(l, "out_of_quota"):
		return "Devin session suspended: out of credits / quota exceeded"
	case strings.Contains(l, "inactivity"):
		return "Devin session suspended due to inactivity"
	}
	return "Devin session suspended: " + detail
}

// devinExtra reads org_id (devin.org_id, else the top level org_id) and devin.dev_timeout. As the
// Rust typed parse, a devin block of the wrong shape voids the whole extra.
func devinExtra(extra string) (org string, timeout uint64) {
	timeout = devinDefaultTimeout
	v, ok := parseValue([]byte(extra))
	top := object(v)
	if !ok || top == nil {
		return "", timeout
	}
	var nested string
	if raw := top["devin"]; raw != nil {
		d, ok := raw.(map[string]any)
		if !ok {
			return "", timeout
		}
		if o := d["org_id"]; o != nil {
			if nested, ok = o.(string); !ok {
				return "", timeout
			}
		}
		if t := d["dev_timeout"]; t != nil {
			n, ok := t.(json.Number)
			if !ok {
				return "", timeout
			}
			secs, err := strconv.ParseUint(n.String(), 10, 64)
			if err != nil {
				return "", timeout
			}
			if secs > 0 {
				timeout = secs
			}
		}
	}
	if org = strings.TrimSpace(nested); org == "" {
		org = strings.TrimSpace(str(top["org_id"]))
	}
	return org, timeout
}

// devinPrompt folds the conversation into the one prompt string a session takes.
func devinPrompt(r *convert.Request) (string, bool) {
	var parts []string
	trimEnd := func(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }
	var system string
	switch s := r.System.(type) {
	case string:
		system = s
	case []any:
		var b strings.Builder
		for _, block := range s {
			if t, ok := object(block)["text"].(string); ok {
				b.WriteString(t + "\n")
			}
		}
		system = trimEnd(b.String())
	}
	if strings.TrimSpace(system) != "" {
		parts = append(parts, "[system] "+system)
	}
	for _, m := range r.Messages {
		var content string
		if m.Text != nil {
			content = *m.Text
		} else {
			var b strings.Builder
			for _, block := range m.Blocks {
				if block.Kind == "text" {
					b.WriteString(block.Text + "\n")
				}
			}
			content = trimEnd(b.String())
		}
		if strings.TrimSpace(content) != "" {
			parts = append(parts, "["+m.Role+"] "+content)
		}
	}
	return strings.Join(parts, "\n\n"), len(parts) > 0
}

type devinState struct {
	status, detail string
	acus           float64
}

// devinAPI is the session client of one request.
type devinAPI struct {
	c         *call
	client    *http.Client
	base, key string
	connect   time.Duration
	timeout   time.Duration // of one HTTP call
}

// send makes one call; errors are worded as the Rust client words them.
func (a *devinAPI) send(method, path, body string) ([]byte, error) {
	target := a.base + path
	ctx, cancel := context.WithTimeout(context.WithValue(a.c.r.Context(), connectTimeout{}, a.connect), a.timeout)
	defer cancel()
	var in io.Reader
	if body != "" {
		in = strings.NewReader(body)
	}
	failed := errors.New("http: error sending request for url (" + target + ")")
	req, err := http.NewRequestWithContext(ctx, method, target, in)
	if err != nil {
		return nil, failed
	}
	req.Header.Set("authorization", "Bearer "+a.key)
	req.Header.Set("accept", "*/*")
	req.Header.Set("accept-encoding", "zstd,gzip,deflate,br") // as reqwest
	req.Header.Set("user-agent", "")                          // Rust sends none
	if body != "" {
		req.Header.Set("content-type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, failed
	}
	defer resp.Body.Close()
	err = decompress(resp)
	var b []byte
	if err == nil {
		b, err = io.ReadAll(resp.Body)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, errors.New("status " + strconv.Itoa(resp.StatusCode) + ": " + strings.ToValidUTF8(string(b), "\uFFFD"))
	}
	if err != nil {
		return nil, a.undecodable(path)
	}
	return b, nil
}

func (a *devinAPI) undecodable(path string) error {
	return errors.New("decode: error decoding response body for url (" + a.base + path + ")")
}

func (a *devinAPI) getJSON(path string) (any, error) {
	b, err := a.send(http.MethodGet, path, "")
	if err != nil {
		return nil, err
	}
	v, ok := parseValue(b)
	if !ok {
		return nil, a.undecodable(path)
	}
	return v, nil
}

func (a *devinAPI) state(id string) (devinState, error) {
	v, err := a.getJSON("/sessions/" + id)
	if err != nil {
		return devinState{}, err
	}
	o := object(v)
	s := devinState{status: "running", detail: str(o["status_detail"])}
	if status, ok := o["status"].(string); ok {
		s.status = status
	}
	if n, ok := o["acus_consumed"].(json.Number); ok {
		s.acus, _ = n.Float64()
	}
	return s, nil
}

func (a *devinAPI) create(prompt, model string) (string, error) {
	b, err := a.send(http.MethodPost, "/sessions", `{"prompt":`+jsonString(prompt)+`,"devin_mode":`+jsonString(devinMode(model))+`}`)
	if err != nil {
		return "", err
	}
	v, ok := parseValue(b)
	if !ok {
		return "", a.undecodable("/sessions")
	}
	if id, ok := object(v)["session_id"].(string); ok {
		return id, nil
	}
	var compact bytes.Buffer
	_ = json.Compact(&compact, b) // keeps the upstream's key order
	return "", errors.New("missing session_id in response: " + compact.String())
}

// lastReply is the newest message written by Devin.
func (a *devinAPI) lastReply(id string) (string, error) {
	v, err := a.getJSON("/sessions/" + id + "/messages")
	if err != nil {
		return "", err
	}
	messages := list(v)
	for i := len(messages) - 1; i >= 0; i-- {
		m := object(messages[i])
		if text, ok := m["message"].(string); ok && str(m["source"]) == "devin" {
			return text, nil
		}
	}
	return "", nil
}

// poll reads the session until it ends; timedOut carries the last state seen.
func (a *devinAPI) poll(id string, limit uint64) (s devinState, timedOut bool, err error) {
	start := time.Now()
	for {
		if s, err = a.state(id); err != nil || devinTerminal(s.status) {
			return s, false, err
		}
		if uint64(time.Since(start)/time.Second) >= limit {
			return s, true, nil
		}
		select {
		case <-time.After(devinPollInterval):
		case <-a.c.r.Context().Done():
			return s, false, a.c.r.Context().Err()
		}
	}
}

func devinError(source, id, message string) string {
	if source == convert.Anthropic {
		return `{"type":"error","error":{"type":"api_error","message":` + jsonString(message) + `,"session_id":` + jsonString(id) + `}}`
	}
	return `{"error":{"message":` + jsonString(message) + `,"type":"devin_session_error","session_id":` + jsonString(id) + `}}`
}

func devinErrorFrame(source, message string) string {
	if source == convert.Anthropic {
		return "event: error\ndata: " + `{"type":"error","error":{"type":"api_error","message":` + jsonString(message) + `}}` + "\n\n"
	}
	return "data: " + `{"error":{"message":` + jsonString(message) + `,"type":"devin_session_error"}}` + "\n\n"
}

func devinAnswer(source, id, model, content string) string {
	if source == convert.Anthropic {
		return `{"id":` + jsonString("msg_"+id) + `,"type":"message","role":"assistant","content":[{"type":"text","text":` + jsonString(content) +
			`}],"model":` + jsonString(model) + `,"stop_reason":"end_turn","usage":{"input_tokens":0,"output_tokens":0}}`
	}
	return `{"id":` + jsonString("chatcmpl-"+id) + `,"object":"chat.completion","model":` + jsonString(model) +
		`,"choices":[{"index":0,"message":{"role":"assistant","content":` + jsonString(content) +
		`},"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`
}

// devinAnswered records and sends a JSON answer; est_cost is the ACUs as they are, no multiplier.
func (c *call) devinAnswered(status int, body string, acus float64) {
	c.log.ResponseBody, c.log.UserResponseBody = body, body
	c.log.UserResponseHeaders = `{"content-type":"application/json"}`
	c.log.EstCost = acus
	c.finish(status)
	c.reply(status, "application/json", body)
}

// devinFail is the plain text error of everything that is not a session outcome.
func (c *call) devinFail(status int, message string) {
	c.log.UserResponseBody, c.log.UserResponseHeaders = message, `{"content-type":"text/plain"}`
	c.fail(status, message, message)
}

// devinStream replays a finished session as a stream; timedOut sends the give-up frame with 504.
func (c *call) devinStream(id, content string, timedOut bool, acus float64) {
	status, logged := 200, content
	conv := convert.NewStream(c.source, c.log.Model, false)
	chunks := []string{conv.Push(convert.Event{Type: "start", ID: "chatcmpl-" + id, Model: c.log.Model})}
	if timedOut {
		status, logged = 504, "[devin stream timeout]"
		chunks = append(chunks, devinErrorFrame(c.source, "Devin task still running, check url"))
	} else {
		if content != "" {
			chunks = append(chunks, conv.Push(convert.Event{Type: "delta", Text: content}))
		}
		finish := "stop"
		chunks = append(chunks, conv.Push(convert.Event{Type: "stop", Finish: &finish}), conv.Flush())
	}
	c.log.ResponseBody, c.log.UserResponseBody = logged, logged
	c.log.UserResponseHeaders = `{"content-type":"text/event-stream","cache-control":"no-cache","connection":"keep-alive"}`
	c.log.EstCost = acus
	c.finish(status)
	h := c.w.Header()
	h.Set("content-type", "text/event-stream")
	h.Set("cache-control", "no-cache")
	h.Set("connection", "keep-alive")
	c.w.WriteHeader(status)
	flusher := http.NewResponseController(c.w)
	_ = flusher.Flush()
	for _, chunk := range chunks {
		if chunk == "" {
			continue
		}
		if _, err := io.WriteString(c.w, chunk); err != nil || flusher.Flush() != nil {
			return
		}
	}
}

// devinHeaderID is the client's session id; Rust ignores a value that is not visible ASCII.
func devinHeaderID(h http.Header) string {
	v := h.Get("x-devin-session-id")
	for i := 0; i < len(v); i++ {
		if v[i] != '\t' && (v[i] < 32 || v[i] >= 127) {
			return ""
		}
	}
	return v
}

func (c *call) attachDevinID(id string) {
	for i := 0; i < len(id); i++ {
		if id[i] != '\t' && (id[i] < 32 || id[i] == 127) {
			return
		}
	}
	if id != "" {
		c.w.Header().Set("x-devin-session-id", id)
	}
}

// devin answers from a Devin session: one candidate, no retry.
func (c *call) devin(route *router.Route) {
	c.free()
	p := &route.Platform
	model := c.log.Model
	c.log.ActualModel, c.log.PlatformID, c.log.TargetProtocol = model, p.ID, "devin"
	org, limit := devinExtra(p.Extra)
	if org == "" {
		c.devinFail(400, `devin platform missing extra.devin.org_id (expected {"devin":{"org_id":"..."}})`)
		return
	}
	key := strings.TrimSpace(apiKey(p))
	if key == "" {
		c.devinFail(400, "devin platform missing api_key")
		return
	}
	base := "https://api.devin.ai/v3/organizations/" + org
	if b := strings.TrimSpace(p.BaseURL); b != "" {
		base = strings.TrimRight(b, "/")
	}
	prompt, ok := devinPrompt(c.req)
	if !ok {
		c.devinFail(400, "devin messages→prompt: empty messages (no text content)")
		return
	}
	system := struct {
		Request int64 `json:"request_timeout_secs"`
		Connect int64 `json:"connect_timeout_secs"`
	}{}
	router.Setting(c.s.d, "proxy", "timeout", &system)
	if system.Request <= 0 {
		system.Request = 300
	}
	if system.Connect <= 0 {
		system.Connect = 10
	}
	api := &devinAPI{c: c, client: c.s.clientFor(&p.Extra), base: base, key: key,
		connect: time.Duration(system.Connect) * time.Second, timeout: time.Duration(system.Request) * time.Second}
	// gone reports a client that hung up: the row is closed and nothing is written.
	gone := func() bool {
		if c.r.Context().Err() == nil {
			return false
		}
		c.finish(499)
		return true
	}

	// Reuse the mapped session while it has not ended, else create one.
	client := devinHeaderID(c.r.Header)
	id, reuse := "", false
	if client != "" {
		if mapped, ok := lookupDevin(client, time.Now()); ok {
			if s, err := api.state(mapped); err == nil && !devinTerminal(s.status) {
				id, reuse = mapped, true
			}
		}
	}
	if reuse {
		if _, err := api.send(http.MethodPost, "/sessions/"+id+"/messages", `{"message":`+jsonString(prompt)+`}`); err != nil {
			if !gone() {
				c.attachDevinID(client)
				c.devinFail(502, "devin send_message error: "+err.Error())
			}
			return
		}
	} else {
		var err error
		if id, err = api.create(prompt, model); err != nil {
			if !gone() {
				c.attachDevinID(client)
				c.devinFail(502, "devin create_session error: "+err.Error())
			}
			return
		}
		if client == "" {
			client = id
		}
		storeDevin(client, id, time.Now())
	}
	c.attachDevinID(client)

	s, timedOut, err := api.poll(id, limit)
	if gone() {
		return
	}
	if err != nil {
		c.devinFail(502, "devin poll_session error: "+err.Error())
		return
	}
	if timedOut {
		c.log.BlockedReason = "devin_timeout"
		if c.stream_ {
			c.devinStream(id, "", true, s.acus)
			return
		}
		c.devinAnswered(504, `{"error":{"type":"devin_timeout","session_id":`+jsonString(id)+`,"url":`+jsonString("https://app.devin.ai/sessions/"+id)+
			`,"message":"Devin task still running, check url"}}`, s.acus)
		return
	}
	content := ""
	switch s.status {
	case "exit":
		if content, err = api.lastReply(id); err != nil {
			if !gone() {
				c.devinFail(502, "devin get_messages error: "+err.Error())
			}
			return
		}
	case "error": // a JSON body even when the client asked for a stream, as Rust
		c.devinAnswered(502, devinError(c.source, id, "Devin session error"), s.acus)
		return
	case "suspended":
		detail := s.detail
		if detail == "" {
			detail = "unknown"
		}
		c.devinAnswered(402, devinError(c.source, id, devinSuspended(detail)), s.acus)
		return
	}
	if c.stream_ {
		c.devinStream(id, content, false, s.acus)
		return
	}
	c.devinAnswered(200, devinAnswer(c.source, id, model, content), s.acus)
}
