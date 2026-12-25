package proxy

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/applog"
)

// A zero Server has no database, so every path that reads it panics.
func TestHandlerPanicIsRecordedAnd500(t *testing.T) {
	logs := t.TempDir()
	done, err := applog.CrashOutput(logs)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(old)
	srv := httptest.NewServer(&Server{})
	defer srv.Close()

	for i, c := range []struct{ path, body string }{
		{"/v1/messages", `{"type":"error","error":{"type":"internal_error","message":"internal server error"}}`},
		{"/api/group-info", `{"type":"error","error":{"type":"internal_error","message":"internal server error"}}`},
		{"/api/rpc/x", `"internal server error"`},
	} {
		req, _ := http.NewRequest("POST", srv.URL+c.path, strings.NewReader("{}"))
		req.Header.Set("authorization", "Bearer k")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 500 || string(b) != c.body || resp.Header.Get("content-type") != "application/json" {
			t.Errorf("%s: %d %s", c.path, resp.StatusCode, b)
		}
		rec, _ := os.ReadFile(filepath.Join(logs, applog.CrashFile))
		if n := strings.Count(string(rec), "=== panic (unix "); n != i+1 {
			t.Errorf("%s: %d crash records", c.path, n)
		}
	}
	if n := strings.Count(out.String(), "level=ERROR msg=\"request panicked\""); n != 3 {
		t.Errorf("error lines: %s", out.String())
	}
	resp, err := http.Get(srv.URL + "/proxy")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("next request: %v %v", resp, err)
	}
	resp.Body.Close()
}
