package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestImageGenerationUsesTheImageSlot(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"created":1,"data":[{"url":"http://x/a.png"}]}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"image":["img-1"]}' WHERE id = 1`)
	status, _, got := post(t, srv, "/v1/images/generations", "g", `{"model":"dall-e","prompt":"cat"}`)
	if status != 200 || up.path != "/v1/images/generations" || up.body != `{"model":"img-1","prompt":"cat"}` {
		t.Fatalf("%d %s %s %s", status, up.path, up.body, got)
	}
	srv.Close()
	eq(t, "row", strings.Join(one(t, d, "source_protocol, actual_model, fee_state, status_code"), " "), "images img-1 known 200")
}

func TestImageEditRewritesTheFormModel(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"data":[]}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"image":["img-1"]}' WHERE id = 1`)
	form := func(file string) string {
		return "--B\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nm0\r\n--B\r\nContent-Disposition: form-data; name=\"image\"; filename=\"" + file + "\"\r\n\r\nxx\r\n--B--\r\n"
	}
	send := func(body string) (int, string) {
		status, _, got := do(t, srv, "POST", "/v1/images/edits", map[string]string{"authorization": "Bearer g", "content-type": "multipart/form-data; boundary=B"}, body)
		return status, got
	}
	if status, got := send(form("a.png")); status != 200 || !strings.Contains(up.body, "\r\n\r\nimg-1\r\n") {
		t.Fatalf("%d %s %q", status, got, up.body)
	}
	status, got := send(form("a.gif"))
	eq(t, "bad file", got, `image file must be png, webp, or jpg (OpenAI Images edits contract), got Some("a.gif")`)
	if status != 400 {
		t.Fatal(status)
	}
}

func TestImageVariationsAreRefused(t *testing.T) {
	_, srv, _ := fixture(t, "openai", logAll, reply(`{}`))
	status, _, got := post(t, srv, "/v1/images/variations", "g", `{}`)
	eq(t, "body", got, "image variations are not supported; use image generations or edits")
	if status != 400 {
		t.Fatal(status)
	}
}

func TestGeminiImageDialect(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"steps":[{"content":[{"type":"image","data":"QUJD"}]}],"usage":{"total_input_tokens":3,"total_output_tokens":4}}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"image":["g-img"]}', extra = '{"image_dialect":"gemini"}' WHERE id = 1`)
	status, _, got := post(t, srv, "/v1/images/generations", "g", `{"model":"m","prompt":"cat","size":"1024x1024"}`)
	if status != 200 || up.path != "/v1/interactions" || !strings.Contains(got, `"data":[{"b64_json":"QUJD"}],"usage":{"input_tokens":3,"output_tokens":4}`) {
		t.Fatalf("%d %s %s", status, up.path, got)
	}
	eq(t, "body", up.body, `{"model":"g-img","input":[{"type":"text","text":"cat"}],"response_format":{"type":"image","image_size":"1K","aspect_ratio":"1:1"}}`)
	status, _, got = post(t, srv, "/v1/images/generations", "g", `{"model":"m","prompt":"cat","quality":"hd"}`)
	if status != 400 || !strings.HasSuffix(got, "quality, quality") {
		t.Fatalf("%d %s", status, got)
	}
}

func TestAudioSpeechRelaysBytes(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "audio/mpeg")
		_, _ = io.WriteString(w, "MP3DATA")
	})
	status, h, got := post(t, srv, "/v1/audio/speech", "g", `{"model":"tts-1","input":"héllo","voice":"a"}`)
	if status != 200 || got != "MP3DATA" || h.Get("content-type") != "audio/mpeg" || up.path != "/v1/audio/speech" {
		t.Fatalf("%d %q %s", status, got, up.path)
	}
	srv.Close()
	eq(t, "row", strings.Join(one(t, d, "source_protocol, response_body, status_code"), " "), "audio_speech [binary 7 bytes] 200")
}

func TestDecisionStripsUpstreamIdentity(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"id":"x","provider":"p","answers":[1],"usage":{"input_tokens":2,"output_tokens":3,"cost":0.5}}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"jev":["jev-1"]}' WHERE id = 1`)
	status, _, got := post(t, srv, "/v1/systemone", "g", `{"model":"auto","q":1}`)
	if status != 200 || up.path != "/v1/systemone" || up.body != `{"model":"jev-1","q":1}` {
		t.Fatalf("%d %s %s", status, up.path, up.body)
	}
	eq(t, "client", got, `{"answers":[1],"usage":{"input_tokens":2,"output_tokens":3}}`)
	srv.Close()
	eq(t, "row", strings.Join(one(t, d, "source_protocol, input_tokens, output_tokens, est_cost"), " "), "typesafe 2 3 0.5")
}

func TestStandaloneSearchEndpoint(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{}`))
	var base string
	if err := d.Platform.Read.QueryRow("SELECT base_url FROM platform WHERE id = 1").Scan(&base); err != nil {
		t.Fatal(err)
	}
	dbExec(t, d, true, `INSERT INTO platform_preset (code, preset_data) VALUES ('openai', ?)`,
		`{"tools_endpoints":{"search":"`+base+`/search"},"tools_pricing":{"search":{"per_1000":1000}}}`)
	status, _, got := post(t, srv, "/proxy/v1/search", "g", `{"query":"x"}`)
	if status != 200 || got != "{}" || up.path != "/v1/search" || up.body != `{"query":"x"}` {
		t.Fatalf("%d %s %s %s", status, got, up.path, up.body)
	}
	srv.Close()
	eq(t, "row", strings.Join(one(t, d, "source_protocol, model, est_cost"), " "), "tools tools:search 0")
}

func TestResponsesSubendpointKeepsTheMethod(t *testing.T) {
	var method string
	_, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"gone":true}`)
	})
	status, _, got := do(t, srv, "DELETE", "/v1/responses/resp_1", map[string]string{"authorization": "Bearer g"}, "")
	if status != 404 || got != `{"gone":true}` || method != "DELETE" || up.path != "/v1/responses/resp_1" {
		t.Fatalf("%d %s %s %s", status, got, method, up.path)
	}
}

func TestMockPlatformAnswersLocally(t *testing.T) {
	d, srv, up := fixture(t, "mock", logAll, reply(`{}`))
	dbExec(t, d, false, `UPDATE platform SET extra = '{"mock":{"response_text":"hi there","chunk_count":2}}' WHERE id = 1`)
	req := `{"model":"m","messages":[{"role":"user","content":"q"}]}`
	status, _, got := post(t, srv, "/v1/chat/completions", "g", req)
	if status != 200 || up.path != "" || !strings.Contains(got, `"content":"hi there"},"finish_reason":"stop"`) {
		t.Fatalf("%d %s", status, got)
	}
	status, h, got := post(t, srv, "/v1/messages", "g", `{"model":"m","max_tokens":1,"messages":[{"role":"user","content":"q"}],"mock":{"error_mode":"rate_limit_429"}}`)
	if status != 429 || h.Get("retry-after") != "5" || got != `{"type":"error","error":{"type":"mock_error","message":"mock rate limit"}}` {
		t.Fatalf("%d %s", status, got)
	}
}

func TestGenerateImageToolAnswersMarkdown(t *testing.T) {
	d, srv, up := fixture(t, "openai", logAll, reply(`{"data":[{"url":"http://x/a.png"}]}`))
	dbExec(t, d, false, `UPDATE platform SET models = '{"image":["img-1"]}' WHERE id = 1`)
	_, _, got := post(t, srv, "/mcp", "g", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"generate_image","arguments":{"prompt":"cat"}}}`)
	eq(t, "answer", got, `{"jsonrpc":"2.0","id":7,"result":{"content":[{"type":"text","text":"![generated image](http://x/a.png)"}]}}`)
	eq(t, "upstream", up.body, `{"model":"img-1","prompt":"cat","n":1}`)
}

func TestWebSocketPassthrough(t *testing.T) {
	var auth string
	_, srv, _ := fixture(t, "passthrough", logAll, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("authorization")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		kind, b, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), kind, append([]byte("echo:"), b...))
		}
		_, _, _ = c.Read(r.Context())
	})
	front := httptest.NewServer(srv)
	defer front.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http")+"/v1/realtime", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer g"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, b, err := c.Read(ctx)
	if err != nil || string(b) != "echo:ping" || auth != "Bearer sk-real-key" {
		t.Fatalf("%q %v %q", b, err, auth)
	}
}
