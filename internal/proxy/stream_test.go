package proxy

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestBrokenStreamSendsErrorFrame(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[]}\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	_, _, got := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","stream":true,"messages":[]}`)
	if !strings.Contains(got, "upstream stream interrupted") || !strings.HasSuffix(got, "data: [DONE]\n\n") {
		t.Errorf("body %q", got)
	}
	eq(t, "status_code", one(t, d, "status_code")[0], "502")
}

func TestEmptyStreamIs502(t *testing.T) {
	d, srv, _ := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		io.WriteString(w, "data: [DONE]\n\n")
	})
	status, _, _ := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","stream":true,"messages":[]}`)
	if status != 502 {
		t.Errorf("status %d", status)
	}
	eq(t, "row", strings.Join(one(t, d, "status_code, upstream_status_code"), ","), "502,200")
}

// Frozen Rust treats :streamGenerateContent as non-stream; streaming it is an intended difference.
func TestGeminiStreamGenerateContent(t *testing.T) {
	for _, c := range []struct{ upstream, path, frame string }{
		{"openai", "/v1/chat/completions", `data: {"choices":[{"index":0,"delta":{"content":"hi"}}]}` + "\n\ndata: [DONE]\n\n"},
		{"gemini", "/v1beta/models/m:streamGenerateContent?alt=sse", `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]}}]}` + "\n\n"},
	} {
		t.Run(c.upstream, func(t *testing.T) {
			var uri string
			d, srv, up := fixture(t, c.upstream, logAll, func(w http.ResponseWriter, r *http.Request) {
				uri = r.URL.RequestURI()
				w.Header().Set("content-type", "text/event-stream")
				io.WriteString(w, c.frame)
			})
			_, h, got := post(t, srv, "/v1beta/models/m:streamGenerateContent", "g", `{"contents":[{"role":"user","parts":[{"text":"x"}]}]}`)
			eq(t, "upstream uri", uri, c.path)
			eq(t, "content-type", h.Get("content-type"), "text/event-stream")
			if c.upstream == "openai" && !strings.Contains(up.body, `"stream":true`) {
				t.Errorf("upstream body %s", up.body)
			}
			if !strings.HasPrefix(got, `data: {"candidates":`) {
				t.Errorf("body %q", got)
			}
			eq(t, "is_stream", one(t, d, "is_stream")[0], "1")
		})
	}
}

func TestCompressedResponseIsDecoded(t *testing.T) {
	const answer = `{"model":"m","choices":[{"message":{}}]}`
	_, srv, up := fixture(t, "openai", logAll, func(w http.ResponseWriter, r *http.Request) {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		io.WriteString(z, answer)
		z.Close()
		w.Header().Set("content-encoding", "gzip")
		w.Write(b.Bytes())
	})
	_, h, got := post(t, srv, "/v1/chat/completions", "g", `{"model":"m","messages":[]}`)
	eq(t, "body", got, answer)
	eq(t, "content-encoding", h.Get("content-encoding"), "")
	eq(t, "upstream accept-encoding", up.header.Get("accept-encoding"), "gzip")
}
