package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPanicCutsOffAStartedAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tr := &tracked{ResponseWriter: w}
		defer tr.recoverPanic(r)
		_, _ = io.WriteString(tr, "half")
		_ = http.NewResponseController(tr).Flush()
		panic("boom mid-stream")
	}))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(resp.Body); err == nil {
		t.Fatalf("answer looks complete: %q", b)
	}
}
