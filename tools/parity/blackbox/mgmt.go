package main

// -mgmt: the management interface (gate, commands, login, /ui, events) of both kernels.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

type mreq struct {
	name, method, path, body string
	header                   []string // name, value, ...
}

func rpcReq(name, cmd, body string, header ...string) mreq {
	return mreq{name, "POST", "/api/rpc/" + cmd, body, append([]string{"content-type", "application/json"}, header...)}
}

func get(path string, header ...string) mreq { return mreq{"GET " + path, "GET", path, "", header} }

func mgmtRequests() (out []mreq) {
	add := func(r ...mreq) { out = append(out, r...) }
	// open access
	add(rpcReq("get", "kernel_settings_get", "{}"), rpcReq("get empty body", "kernel_settings_get", ""),
		rpcReq("get bad json", "kernel_settings_get", "{\"a\":}"), rpcReq("get bad nested", "kernel_settings_get", "{\"a\":{\"b\":[1,x]}}"),
		rpcReq("get bad list", "kernel_settings_get", "{\"a\":[1 2]}"), rpcReq("get bad colon", "kernel_settings_get", "{\"a\" 1}"), rpcReq("get trailing", "kernel_settings_get", "{} x"),
		rpcReq("get null", "kernel_settings_get", "null"), rpcReq("get array", "kernel_settings_get", "[1]"),
		mreq{"get no content type", "POST", "/api/rpc/kernel_settings_get", "{}", nil},
		mreq{"get text", "POST", "/api/rpc/kernel_settings_get", "{}", []string{"content-type", "text/plain"}},
		mreq{"get suffix json", "POST", "/api/rpc/kernel_settings_get", "{}", []string{"content-type", "application/vnd+json; charset=utf-8"}},
		rpcReq("too big", "kernel_settings_get", "\""+strings.Repeat("a", 3<<20)+"\""))
	for _, b := range []string{"{}", "null", `{"settings":null}`, `{"settings":5}`, `{"settings":1.5}`, `{"settings":"x"}`, `{"settings":true}`,
		`{"settings":{"api_enabled":1}}`, `{"settings":{"api_enabled":null}}`, `{"settings":{"auth_token":[]}}`,
		`{"settings":[true,"",3]}`, `{"settings":{}}`, `{"settings":[]}`,
		`{"settings":{"api_enabled":true,"auth_token":"***","port":1}}`} {
		add(rpcReq("set "+b, "kernel_settings_set", b))
	}
	for _, b := range []string{`{"limit":"5"}`, `{"limit":1.5}`, `{"limit":true}`, `{"limit":18446744073709551615}`, `{"limit":[]}`, `{"limit":{}}`,
		`{"limit":0}`, `{"limit":-4}`, `{"limit":2}`, `{"limit":null}`} {
		add(rpcReq("list "+b, "api_call_log_list", b))
	}
	add(rpcReq("unknown", "nope", "{}"), rpcReq("unknown nested", "a/b", "{}"), rpcReq("trailing slash", "kernel_settings_get/", "{}"),
		rpcReq("long name", strings.Repeat("n", 80), "{}"),
		rpcReq("share export", "platform_share_export", "{}"), rpcReq("mcp export", "mcp_share_export", "{}"),
		mreq{"backup export no body", "POST", "/api/rpc/export_to_file", "", nil},
		get("/api/rpc/kernel_settings_get"), mreq{"HEAD rpc", "HEAD", "/api/rpc/kernel_settings_get", "", nil},
		mreq{"PUT rpc", "PUT", "/api/rpc/x", "", nil}, mreq{"POST events", "POST", "/api/events", "", nil},
		mreq{"DELETE ws", "DELETE", "/api/ws", "", nil}, mreq{"POST ui", "POST", "/ui", "", nil}, mreq{"PUT login", "PUT", "/ui/login", "", nil},
		get("/api/ws"), get("/api/ws", "connection", "upgrade"), get("/api/ws", "connection", "Upgrade", "upgrade", "websocket"),
		get("/api/ws", "connection", "upgrade", "upgrade", "websocket", "sec-websocket-version", "8"),
		get("/api/ws", "connection", "upgrade", "upgrade", "websocket", "sec-websocket-version", "13"),
		mreq{"HEAD ws", "HEAD", "/api/ws", "", nil})
	ui := []mreq{get("/ui"), get("/ui?x=1&y=%20"), get("/ui/"), get("/ui/index.html"), get("/ui/assets/a.js"), get("/ui/assets/a.css"),
		get("/ui/logo.svg"), get("/ui/blob"), get("/ui/missing/page"), get("/ui/assets"), get("/ui/assets/"), get("/ui/assets?q=1"),
		get("/ui/%2e%2e/secret"), get("/ui/assets/a.js", "range", "bytes=0-1"), mreq{"HEAD /ui/", "HEAD", "/ui/", "", nil},
		get("/ui/login"), mreq{"POST login open", "POST", "/ui/login", "token=x", []string{"content-type", "application/x-www-form-urlencoded"}},
		mreq{"POST ui asset", "POST", "/ui/assets/a.js", "", nil}}
	add(ui...)
	add(rpcReq("redaction", "middleware_redaction_list_x", "{}"))
	// with a credential
	add(rpcReq("set token", "kernel_settings_set", `{"settings":{"api_enabled":true,"auth_token":"s3cr t+%"}}`))
	bearer := []string{"authorization", "Bearer s3cr t+%"}
	add(rpcReq("auth none", "kernel_settings_get", "{}"), rpcReq("auth bad", "kernel_settings_get", "{}", "authorization", "Bearer no"),
		rpcReq("auth lower", "kernel_settings_get", "{}", "authorization", "bearer s3cr t+%"),
		rpcReq("auth ok", "kernel_settings_get", "{}", bearer...),
		rpcReq("auth keep", "kernel_settings_set", `{"settings":{"api_enabled":true,"auth_token":"***"}}`, bearer...),
		rpcReq("auth still", "kernel_settings_get", "{}", bearer...),
		rpcReq("auth unknown", "nope", "{}"), rpcReq("auth export", "export_to_file", "{}"),
		get("/api/events"), get("/api/ws"), get("/ui"), get("/ui/"), get("/ui/assets/a.js"), get("/ui/login"), mreq{"HEAD login", "HEAD", "/ui/login", "", nil},
		get("/ui/", bearer...), get("/ui", bearer...), get("/ui/login", bearer...))
	form := []string{"content-type", "application/x-www-form-urlencoded"}
	for _, b := range []string{"token=nope", "", "token=s3cr+t%2B%25", "x=1&token=s3cr%20t%2b%&token=no", "token=" + strings.Repeat("a", 5000)} {
		add(mreq{"login " + clip(b), "POST", "/ui/login", b, form})
	}
	cookie := "aidog_ui_session=" + session("s3cr t+%")
	add(rpcReq("cookie ok", "kernel_settings_get", "{}", "cookie", "a=1; "+cookie), rpcReq("cookie bad", "kernel_settings_get", "{}", "cookie", cookie+"0"),
		get("/ui/", "cookie", cookie), get("/ui/login", "cookie", cookie))
	add(rpcReq("call log", "api_call_log_list", `{"limit":1000}`, append([]string{"user-agent", strings.Repeat("u", 250), "x-aidog-source", "settings-test"}, bearer...)...))
	add(rpcReq("call log after", "api_call_log_list", `{"limit":2}`, append([]string{"user-agent", "bbox"}, bearer...)...))
	// switched off: nothing gets through any more
	add(rpcReq("disable", "kernel_settings_set", `{"settings":{"api_enabled":false,"auth_token":""}}`, bearer...),
		rpcReq("off rpc", "kernel_settings_get", "{}"), rpcReq("off unknown", "nope", "{}"), get("/api/events"), get("/api/ws"), get("/ui"), get("/ui/"),
		mreq{"off login", "POST", "/ui/login", "token=x", form}, mreq{"off GET rpc", "GET", "/api/rpc/x", "", nil})
	return out
}

var mgmtHeaders = []string{"content-type", "cache-control", "location", "set-cookie", "allow", "accept-ranges", "content-range"}

// volatile are the values that differ between two runs.
var volatile = regexp.MustCompile(`"(id|created_at|duration_ms)":\d+`)

func session(token string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("aidog-ui-session"))
	return hex.EncodeToString(m.Sum(nil))
}

func canonical(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) == nil {
		b, _ = json.Marshal(v)
	}
	return volatile.ReplaceAllString(string(b), `"$1":0`)
}

func mgmtAnswer(base string, r mreq) (string, error) {
	req, err := http.NewRequest(r.method, base+r.path, strings.NewReader(r.body))
	if err != nil {
		return "", err
	}
	for i := 0; i < len(r.header); i += 2 {
		req.Header.Set(r.header[i], r.header[i+1])
	}
	// A stream never ends: read only its headers.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := harness.Client().Do(req.WithContext(ctx))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	s := fmt.Sprintf("status %d\n", resp.StatusCode)
	for _, h := range mgmtHeaders {
		if v := resp.Header.Get(h); v != "" {
			s += h + ": " + v + "\n"
		}
	}
	if strings.HasPrefix(resp.Header.Get("content-type"), "text/event-stream") {
		return s, nil
	}
	b, err := io.ReadAll(resp.Body)
	return s + canonical(b), err
}

// mgmtEvents reads one event of each stream after a hello probe.
func mgmtEvents(base string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := strings.TrimPrefix(base, "http://")
	// raw socket: the exact bytes of the SSE framing
	conn, err := net.Dial("tcp", u)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(conn, "GET /api/events HTTP/1.1\r\nHost: %s\r\n\r\n", u)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return "", err
	}
	ws, _, err := websocket.Dial(ctx, base+"/api/ws", &websocket.DialOptions{HTTPClient: &http.Client{Transport: &http.Transport{Proxy: nil}}})
	if err != nil {
		return "", err
	}
	defer ws.CloseNow()
	for _, m := range []string{"junk", `{"subscribe":42}`, `{"subscribe":"proxy-log-updated"}`} {
		if err := ws.Write(ctx, websocket.MessageText, []byte(m)); err != nil {
			return "", err
		}
	}
	time.Sleep(300 * time.Millisecond)
	hello, err := harness.Client().Get(base + "/proxy/api/hello")
	if err != nil {
		return "", err
	}
	hello.Body.Close()
	_, msg, err := ws.Read(ctx)
	if err != nil {
		return "", err
	}
	// Startup events (Rust seeds its registry) may come first: take the whole frame of ours.
	body := bufio.NewReader(resp.Body)
	var frame string
	for {
		line, err := body.ReadString('\n')
		if err != nil {
			return "", err
		}
		frame += line
		if line != "\n" {
			continue
		}
		if strings.HasPrefix(frame, "event: proxy-log-updated") {
			break
		}
		frame = ""
	}
	return fmt.Sprintf("sse %d %q\nws %s", resp.StatusCode, frame, canonical(msg)), nil
}

func uiFixture(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		return err
	}
	for name, body := range map[string]string{"index.html": "<!doctype html><title>bbox</title>", "assets/a.js": "console.log(1)",
		"assets/a.css": "a{}", "logo.svg": "<svg/>", "blob": "raw"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func runMgmt(binA, binB string, portA, portB int, dump string) (int, error) {
	stamp := time.Now().UnixNano()
	uiDir := fmt.Sprintf("/tmp/aidog-bbox-ui-%d", stamp)
	defer os.RemoveAll(uiDir)
	if err := uiFixture(uiDir); err != nil {
		return 0, err
	}
	if err := os.Setenv("AIDOG_UI_DIR", uiDir); err != nil {
		return 0, err
	}
	requests := mgmtRequests()
	var answers [2][]string
	for i, s := range []struct {
		bin, name string
		port      int
	}{{binA, "a", portA}, {binB, "b", portB}} {
		home := fmt.Sprintf("/tmp/aidog-bbox-%s-%d", s.name, stamp)
		defer os.RemoveAll(home)
		k, err := harness.StartKernel(s.bin, home, s.port)
		if err != nil {
			return 0, err
		}
		defer k.Stop()
		ev, err := mgmtEvents(k.Base())
		if err != nil {
			return 0, fmt.Errorf("%s events: %w", s.name, err)
		}
		answers[i] = append(answers[i], ev)
		for _, r := range requests {
			a, err := mgmtAnswer(k.Base(), r)
			if err != nil {
				return 0, fmt.Errorf("%s %s: %w", s.name, r.name, err)
			}
			answers[i] = append(answers[i], a)
		}
	}
	names := []string{"events"}
	for _, r := range requests {
		names = append(names, clip(r.name))
	}
	diffs := 0
	var all bytes.Buffer
	for i, name := range names {
		a, b := answers[0][i], answers[1][i]
		fmt.Fprintf(&all, "== %s\n%s\n", name, clip(a))
		if a != b {
			diffs++
			fmt.Printf("DIFF %s\n      A: %s\n      B: %s\n", name, clip(strings.ReplaceAll(a, "\n", " | ")), clip(strings.ReplaceAll(b, "\n", " | ")))
		}
	}
	if dump != "" {
		if err := os.WriteFile(dump, all.Bytes(), 0o644); err != nil {
			return 0, err
		}
	}
	// Guard against comparing two identical refusals everywhere.
	if !slices.ContainsFunc(answers[0], func(s string) bool { return strings.HasPrefix(s, "status 200") }) {
		return 0, fmt.Errorf("no request succeeded")
	}
	fmt.Printf("compared: %d management requests\n", len(names))
	return diffs, nil
}
