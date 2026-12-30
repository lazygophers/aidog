package rest4_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	_ "github.com/lazygophers/aidog/internal/proxy" // registers the testers
	"github.com/lazygophers/aidog/internal/rest4"
)

type row struct {
	kind, group, protocol, url, upstreamURL, reqHeaders, upHeaders, reqBody, upBody, body string
	status, upstream                                                                      int
}

func lastRow(t *testing.T, d *db.DB) (r row) {
	t.Helper()
	err := d.Log.Read.QueryRow("SELECT kind, group_key, target_protocol, request_url, upstream_request_url, request_headers, upstream_request_headers, request_body, upstream_request_body, response_body, status_code, upstream_status_code FROM request_log ORDER BY rowid DESC LIMIT 1").
		Scan(&r.kind, &r.group, &r.protocol, &r.url, &r.upstreamURL, &r.reqHeaders, &r.upHeaders, &r.reqBody, &r.upBody, &r.body, &r.status, &r.upstream)
	if err != nil {
		t.Fatal(err)
	}
	// request_log bodies may be stored compressed.
	for _, s := range []*string{&r.reqBody, &r.upBody, &r.body} {
		if v, err := db.DecodeLarge([]byte(*s)); err == nil {
			*s = v
		}
	}
	return r
}

func newPlatform(t *testing.T, d *db.DB, text string) uint64 {
	t.Helper()
	p, err := platform.Create(d, rest4.Decode[platform.CreatePlatform](t, text))
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestModelTest(t *testing.T) {
	d, _ := rest4.OpenDB(t)
	if err := db.SetSetting(d, "proxy", "logging", `{"log_user_request":true,"log_upstream_request":true}`); err != nil {
		t.Fatal(err)
	}
	var auth string
	status, answer := 200, `{"choices":[{"message":{"content":"pong","tool_calls":[{"function":{"name":"get_weather"}}]}}],"usage":{"prompt_tokens":3,"completion_tokens":5}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	id := newPlatform(t, d, `{"name":"o","platform_type":"openai","base_url":"`+srv.URL+`/v1","api_key":"sk-test","models":{"default":"m1"},"auto_group":false}`)
	str := func(s string) *string { return &s }
	r, err := rest4.ModelTest(d, rest4.ModelTestRequest{PlatformID: id, Prompt: str("hi")})
	if err != nil || !r.Success || r.ResponsePreview != "pong" || r.Model != "m1" || r.InputTokens != 3 || r.OutputTokens != 5 || auth != "Bearer sk-test" {
		t.Fatalf("%+v %v %q", r, err, auth)
	}
	l := lastRow(t, d)
	if l.kind != "test" || l.group != "[test]" || l.protocol != "openai" || l.url != "/model-test/1" || l.upstreamURL != srv.URL+"/v1/chat/completions" || l.status != 200 || l.upstream != 200 ||
		l.reqHeaders != `{"source":"model-test"}` || !strings.Contains(l.upHeaders, "[REDACTED]") || strings.Contains(l.upHeaders, "sk-test") || !strings.Contains(l.upBody, `"max_tokens":1024`) || l.body != answer {
		t.Errorf("%+v", l)
	}
	// The generated question is checked against the answer: "pong" is wrong.
	if r, _ = rest4.ModelTest(d, rest4.ModelTestRequest{PlatformID: id}); r.Success || r.Error != "响应内容校验失败" || lastRow(t, d).status != 422 {
		t.Errorf("%+v", r)
	}
	yes := true
	if r, _ = rest4.ModelTest(d, rest4.ModelTestRequest{PlatformID: id, ToolTest: &yes}); !r.Success || r.ResponsePreview != "[tool_call] get_weather" || !strings.Contains(lastRow(t, d).upBody, "get_weather") {
		t.Errorf("%+v", r)
	}
	status, answer = 404, "nope"
	if r, _ = rest4.ModelTest(d, rest4.ModelTestRequest{PlatformID: id}); r.Success || r.Error != "HTTP 404 Not Found" || r.ResponsePreview != "nope" || lastRow(t, d).status != 404 {
		t.Errorf("%+v", r)
	}
	srv.Close()
	if r, err = rest4.ModelTest(d, rest4.ModelTestRequest{PlatformID: id}); err != nil || r.Success || !strings.HasPrefix(r.Error, "request failed: ") || r.ResponsePreview != "" || lastRow(t, d).status != 502 {
		t.Errorf("%+v %v", r, err)
	}
	for want, req := range map[string]rest4.ModelTestRequest{
		"platform not found": {PlatformID: 999},
		"no model specified": {PlatformID: newPlatform(t, d, `{"name":"e","platform_type":"openai","base_url":"http://127.0.0.1:1","api_key":"k","auto_group":false}`)},
		"base_url 缺失":        {PlatformID: newPlatform(t, d, `{"name":"b","platform_type":"openai","base_url":" ","api_key":"k","models":{"default":"m"},"auto_group":false}`)},
	} {
		if _, err := rest4.ModelTest(d, req); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	mock := newPlatform(t, d, `{"name":"m","platform_type":"mock","base_url":"mock://x","api_key":"","models":{"default":"mm"},"auto_group":false}`)
	if r, err = rest4.ModelTest(d, rest4.ModelTestRequest{PlatformID: mock}); err != nil || !r.Success || r.ResponsePreview != "Hello from mock" || r.InputTokens != 100 || r.OutputTokens != 50 || lastRow(t, d).protocol != "mock" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestImageTest(t *testing.T) {
	d, _ := rest4.OpenDB(t)
	if err := db.SetSetting(d, "proxy", "logging", `{"log_user_request":true,"log_upstream_request":true}`); err != nil {
		t.Fatal(err)
	}
	answer := `{"data":[{"url":"https://x/a.png"},{"b64_json":"QQ=="}],"usage":{"input_tokens":2,"output_tokens":9}}`
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	id := newPlatform(t, d, `{"name":"i","platform_type":"openai","base_url":"`+srv.URL+`/v1","api_key":"sk","models":{"image":"img"},"auto_group":false}`)
	r, err := rest4.ImageTest(d, rest4.ModelTestRequest{PlatformID: id})
	if err != nil || !r.Success || r.ResponsePreview != "2 image(s) generated" || r.InputTokens != 2 || r.OutputTokens != 9 || path != "/v1/images/generations" {
		t.Fatalf("%+v %v %s", r, err, path)
	}
	if l := lastRow(t, d); l.url != "/image-test/1" || l.reqHeaders != `{"source":"image-test"}` || l.reqBody != `{"model":"img","prompt":"a simple red circle on a white background","n":1}` || l.status != 200 {
		t.Errorf("%+v", l)
	}
	answer = `{"data":[]}`
	if r, _ = rest4.ImageTest(d, rest4.ModelTestRequest{PlatformID: id}); r.Success || !strings.Contains(r.Error, "b64_json") || lastRow(t, d).status != 422 {
		t.Errorf("%+v", r)
	}
	gemini := newPlatform(t, d, `{"name":"g","platform_type":"gemini","base_url":"`+srv.URL+`","api_key":"k","extra":"{\"image_dialect\":\"gemini\"}","models":{"image":"gi"},"auto_group":false}`)
	answer = `{"steps":[{"content":[{"type":"image","data":"QQ=="}]}]}`
	if r, err = rest4.ImageTest(d, rest4.ModelTestRequest{PlatformID: gemini}); err != nil || !r.Success || path != "/interactions" {
		t.Errorf("%+v %v %s", r, err, path)
	}
	srv.Close()
	if r, _ = rest4.ImageTest(d, rest4.ModelTestRequest{PlatformID: id}); r.Success || !strings.HasPrefix(r.Error, "request failed: ") || !strings.HasPrefix(r.ResponsePreview, "upstream error: ") {
		t.Errorf("%+v", r)
	}
	empty := newPlatform(t, d, `{"name":"n","platform_type":"openai","base_url":"http://127.0.0.1:1","api_key":"k","auto_group":false}`)
	if _, err = rest4.ImageTest(d, rest4.ModelTestRequest{PlatformID: empty}); err == nil || !strings.Contains(err.Error(), "生图模型") {
		t.Error(err)
	}
}
