package proxy

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/http"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/mgmt"
)

// tracked remembers whether an answer was started, which decides what a panic can still send.
type tracked struct {
	http.ResponseWriter
	started bool
}

func (t *tracked) WriteHeader(status int) {
	t.started = t.started || status >= 200 || status == http.StatusSwitchingProtocols
	t.ResponseWriter.WriteHeader(status)
}

func (t *tracked) Write(b []byte) (int, error) {
	t.started = true
	return t.ResponseWriter.Write(b)
}

func (t *tracked) FlushError() error {
	t.started = true
	return http.NewResponseController(t.ResponseWriter).Flush()
}

func (t *tracked) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(t.ResponseWriter).Hijack()
	t.started = t.started || err == nil
	return conn, rw, err
}

func (t *tracked) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// unwrap is the server's own writer: MaxBytesReader closes the connection only through it.
func unwrap(w http.ResponseWriter) http.ResponseWriter {
	if t, ok := w.(*tracked); ok {
		return t.ResponseWriter
	}
	return w
}

// recoverPanic is deferred around a request: it records the panic, answers 500 and keeps the
// process running. An answer already started is cut off, so that it does not look complete.
func (t *tracked) recoverPanic(r *http.Request) {
	p := recover()
	if p == nil {
		return
	}
	if p == http.ErrAbortHandler {
		panic(p)
	}
	applog.Report(p)
	slog.Error("request panicked", "method", r.Method, "path", r.URL.Path, "panic", p)
	if t.started {
		panic(http.ErrAbortHandler)
	}
	body := `{"type":"error","error":{"type":"internal_error","message":"internal server error"}}`
	if !r.URL.IsAbs() && mgmt.Matches(r.URL.EscapedPath()) {
		body = `"internal server error"` // the UI transport parses every answer
	}
	t.Header().Del("content-length")
	t.Header().Del("content-encoding")
	t.Header().Set("content-type", "application/json")
	t.WriteHeader(http.StatusInternalServerError)
	_, _ = io.WriteString(t, body)
}
