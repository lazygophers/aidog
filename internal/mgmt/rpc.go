package mgmt

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/lazygophers/aidog/internal/jsonerr"
)

// Command is one management command. Later modules add theirs to the table in commands.go.
type Command struct {
	Name string
	// Mutating changes data: the test panel asks before sending.
	Mutating bool
	// ExportsSecret commands are refused over HTTP and never run.
	ExportsSecret bool
	// Run gets the parsed args object; a *Error sets the status, any other error is a 500 string.
	Run func(args any) (any, error)
	// RestoreArg names the argument whose "***" secrets are filled back from Old(arg).
	RestoreArg string
	Old        func(arg any) any
	// Ordered commands get the request body as json.RawMessage and encode their own reply.
	Ordered bool
}

// Error is a command rejection: the status and the JSON reject value.
type Error struct {
	Status int
	Body   any
}

func (e *Error) Error() string { b, _ := encode(e.Body); return string(b) }

const (
	bodyLimit  = 256 << 20 // Rust secret_fields guard
	jsonLimit  = 2 << 20   // axum DefaultBodyLimit
	parseError = "Failed to parse the request body as JSON: "
)

// encode writes compact JSON without HTML escaping.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

// decodeJSON parses a whole document keeping number literals.
func decodeJSON(b []byte) (v any, ok bool) {
	if !json.Valid(b) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return v, dec.Decode(&v) == nil
}

func isJSONType(contentType string) bool {
	t, _, err := mime.ParseMediaType(contentType)
	sub, ok := strings.CutPrefix(t, "application/")
	return err == nil && ok && (sub == "json" || strings.HasSuffix(sub, "+json"))
}

func (s *Server) rpc(r *http.Request, name string) response {
	c, ok := s.commands[name]
	if !ok {
		return s.route(name)
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
	if err != nil || len(body) > bodyLimit {
		return response{status: 413}
	}
	sent := body
	args, valid := decodeJSON(body)
	if valid {
		s.restore(c, args)
		if b, err := encode(args); err == nil {
			body = b
		}
	}
	if c.ExportsSecret {
		return jsonResponse(403, `{"error":"exports_secret_forbidden","message":"该命令导出密钥信息，管理接口不对外开放；请在 aidog 桌面界面中操作"}`)
	}
	switch {
	case !isJSONType(head(r, "content-type")):
		return textResponse(415, "Expected request with `Content-Type: application/json`")
	case len(body) > jsonLimit:
		return textResponse(413, "Failed to buffer the request body: length limit exceeded")
	case !valid:
		return textResponse(400, parseError+errorPath(body)+jsonerr.Serde(body))
	}
	status := 200
	var out any
	if c.Ordered {
		sent, err = seqRaw(name, sent)
		args = json.RawMessage(sent)
	} else {
		err = seqForm(name, args)
	}
	if err == nil {
		out, err = c.Run(args)
	}
	if err != nil {
		status, out = 500, err.Error()
		if e, ok := err.(*Error); ok {
			status, out = e.Status, e.Body
		}
		slog.Error("command failed", "command", name, "error", err)
	}
	// Through the generic form: keys come out sorted as Rust's Value, and secrets get masked.
	b, err := encode(out)
	if v, ok := decodeJSON(b); err == nil && ok && !c.Ordered {
		maskValue(v)
		b, err = encode(v)
	}
	if err != nil {
		status, b = 500, []byte(`"failed to serialize command result"`)
	}
	return response{status: status, header: map[string]string{"content-type": "application/json"}, body: b}
}

// restore puts stored secrets back where the request says "***".
func (s *Server) restore(c Command, args any) {
	o, ok := args.(map[string]any)
	if !ok || c.Old == nil {
		return
	}
	arg, ok := o[c.RestoreArg]
	if !ok {
		return
	}
	if old := c.Old(arg); old != nil {
		o[c.RestoreArg] = restoreValue(arg, old)
	}
}
