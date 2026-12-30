package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

type devinFake struct {
	mu       sync.Mutex
	calls    []string
	states   []string // successive GET session answers, the last one repeats
	messages string
	fail     string // "METHOD path" answered 500
}

func devinFixture(t *testing.T, extra string, f *devinFake) (*db.DB, *Server) {
	t.Helper()
	old := devinPollInterval
	devinPollInterval = 50 * time.Millisecond
	t.Cleanup(func() { devinPollInterval = old })
	devinSessions = map[string]devinSession{}
	if f.messages == "" {
		f.messages = `[{"source":"user","message":"hi"},{"source":"devin","message":"hello from devin"}]`
	}
	created := 0
	d, srv, _ := fixture(t, "devin", logAll, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		f.calls = append(f.calls, key+" "+string(body)+" "+r.Header.Get("authorization"))
		if key == f.fail {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "boom")
			return
		}
		switch {
		case key == "POST /sessions":
			created++
			_, _ = io.WriteString(w, `{"session_id":"devin-t`+strconv.Itoa(created)+`"}`)
		case r.Method == "POST":
			_, _ = io.WriteString(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = io.WriteString(w, f.messages)
		default:
			_, _ = io.WriteString(w, f.states[0])
			if len(f.states) > 1 {
				f.states = f.states[1:]
			}
		}
	})
	dbExec(t, d, false, `UPDATE platform SET extra = ? WHERE id = 1`, extra)
	return d, srv
}

const devinOrg = `{"devin":{"org_id":"org_1"}}`

func devinPost(t *testing.T, srv *Server, path, session, body string) (int, http.Header, string) {
	t.Helper()
	front := httptest.NewServer(srv)
	defer front.Close()
	req, _ := http.NewRequest("POST", front.URL+path, strings.NewReader(body))
	req.Header.Set("authorization", "Bearer g")
	if session != "" {
		req.Header.Set("x-devin-session-id", session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

const devinChat = `{"model":"devin-fast","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`

func TestDevinExit(t *testing.T) {
	f := &devinFake{states: []string{`{"status":"running"}`, `{"status":"exit","acus_consumed":0.5}`}}
	d, srv := devinFixture(t, devinOrg, f)
	code, h, body := devinPost(t, srv, "/v1/chat/completions", "", devinChat)
	eq(t, "status", strconv.Itoa(code), "200")
	eq(t, "session header", h.Get("x-devin-session-id"), "devin-t1")
	eq(t, "body", body, `{"id":"chatcmpl-devin-t1","object":"chat.completion","model":"devin-fast","choices":[{"index":0,"message":{"role":"assistant","content":"hello from devin"},"finish_reason":"stop"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`)
	row := one(t, d, "status_code, est_cost, target_protocol, actual_model")
	eq(t, "row", strings.Join(row, "|"), "200|0.5|devin|devin-fast")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "") // no panic when nothing was called
	eq(t, "create", f.calls[0], `POST /sessions {"prompt":"[system] be brief\n\n[user] hi","devin_mode":"fast"} Bearer sk-real-key`)
	eq(t, "calls", strconv.Itoa(len(f.calls)), "5")
}

func TestDevinStreams(t *testing.T) {
	f := &devinFake{states: []string{`{"status":"exit","acus_consumed":2}`}}
	d, srv := devinFixture(t, devinOrg, f)
	code, h, body := devinPost(t, srv, "/v1/messages", "", `{"model":"devin","stream":true,"max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`)
	eq(t, "status", strconv.Itoa(code), "200")
	eq(t, "type", h.Get("content-type"), "text/event-stream")
	for _, want := range []string{"event: message_start", "hello from devin", "event: message_stop", `"id":"chatcmpl-devin-t1"`} {
		if !strings.Contains(body, want) {
			t.Errorf("stream lacks %s: %s", want, body)
		}
	}
	eq(t, "row", strings.Join(one(t, d, "status_code, est_cost, response_body"), "|"), "200|2|hello from devin")
}

func TestDevinTerminalFailures(t *testing.T) {
	for name, c := range map[string]struct{ state, path, want string }{
		"error": {`{"status":"error"}`, "/v1/chat/completions",
			`502 {"error":{"message":"Devin session error","type":"devin_session_error","session_id":"devin-t1"}}`},
		"suspended": {`{"status":"suspended","status_detail":"out_of_credits"}`, "/v1/messages",
			`402 {"type":"error","error":{"type":"api_error","message":"Devin session suspended: out of credits / quota exceeded","session_id":"devin-t1"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			_, srv := devinFixture(t, devinOrg, &devinFake{states: []string{c.state}})
			code, _, body := devinPost(t, srv, c.path, "", `{"model":"devin","stream":true,"max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`)
			eq(t, "answer", strconv.Itoa(code)+" "+body, c.want)
		})
	}
}

func TestDevinPlainErrors(t *testing.T) {
	for name, c := range map[string]struct{ extra, fail, body, want string }{
		"no org":    {`{}`, "", devinChat, `400 devin platform missing extra.devin.org_id (expected {"devin":{"org_id":"..."}})`},
		"bad block": {`{"org_id":"o","devin":{"dev_timeout":-1}}`, "", devinChat, "400 devin platform missing extra.devin.org_id"},
		"empty":     {devinOrg, "", `{"model":"devin","messages":[]}`, "400 devin messages→prompt: empty messages"},
		"create":    {`{"org_id":"o"}`, "POST /sessions", devinChat, "502 devin create_session error: status 500: boom"},
		"poll":      {devinOrg, "GET /sessions/devin-t1", devinChat, "502 devin poll_session error: status 500: boom"},
		"messages":  {devinOrg, "GET /sessions/devin-t1/messages", devinChat, "502 devin get_messages error: status 500: boom"},
	} {
		t.Run(name, func(t *testing.T) {
			_, srv := devinFixture(t, c.extra, &devinFake{states: []string{`{"status":"exit"}`}, fail: c.fail})
			code, _, body := devinPost(t, srv, "/v1/chat/completions", "", c.body)
			if got := strconv.Itoa(code) + " " + body; !strings.HasPrefix(got, c.want) {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestDevinTimeout(t *testing.T) {
	d, srv := devinFixture(t, `{"devin":{"org_id":"o","dev_timeout":1}}`, &devinFake{states: []string{`{"status":"running","acus_consumed":0.4}`}})
	code, h, body := devinPost(t, srv, "/v1/chat/completions", "", devinChat)
	eq(t, "status", strconv.Itoa(code), "504")
	eq(t, "session", h.Get("x-devin-session-id"), "devin-t1")
	eq(t, "body", body, `{"error":{"type":"devin_timeout","session_id":"devin-t1","url":"https://app.devin.ai/sessions/devin-t1","message":"Devin task still running, check url"}}`)
	eq(t, "row", strings.Join(one(t, d, "est_cost, blocked_reason"), "|"), "0.4|devin_timeout")
	code, _, body = devinPost(t, srv, "/v1/chat/completions", "", `{"model":"devin","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	eq(t, "stream status", strconv.Itoa(code), "504")
	if !strings.Contains(body, "devin_session_error") {
		t.Error(body)
	}
}

func TestDevinSessionReuse(t *testing.T) {
	f := &devinFake{states: []string{`{"status":"exit"}`, `{"status":"running"}`, `{"status":"exit"}`}}
	_, srv := devinFixture(t, devinOrg, f)
	// First call creates and remembers the client's id; the second finds it running and sends a message.
	_, h, _ := devinPost(t, srv, "/v1/chat/completions", "mine", devinChat)
	eq(t, "first header", h.Get("x-devin-session-id"), "mine")
	f.mu.Lock()
	f.calls, f.states = nil, []string{`{"status":"running"}`, `{"status":"exit"}`}
	f.mu.Unlock()
	code, h, _ := devinPost(t, srv, "/v1/chat/completions", "mine", devinChat)
	eq(t, "status", strconv.Itoa(code), "200")
	eq(t, "second header", h.Get("x-devin-session-id"), "mine")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) < 2 || !strings.HasPrefix(f.calls[1], `POST /sessions/devin-t1/messages {"message":`) {
		t.Errorf("no follow-up message: %q", f.calls)
	}
}

func TestDevinSessionMap(t *testing.T) {
	devinSessions = map[string]devinSession{}
	now := time.Now()
	storeDevin("old", "a", now.Add(-31*time.Minute))
	if _, ok := lookupDevin("old", now); ok {
		t.Error("expired entry returned")
	}
	storeDevin("slide", "b", now)
	lookupDevin("slide", now.Add(29*time.Minute))
	if _, ok := lookupDevin("slide", now.Add(49*time.Minute)); !ok {
		t.Error("hit did not slide the TTL")
	}
	for i := range 200 {
		storeDevin(strconv.Itoa(i), "x", now)
	}
	if len(devinSessions) > devinSessionLimit {
		t.Errorf("map grew to %d", len(devinSessions))
	}
}
