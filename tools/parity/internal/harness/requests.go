package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Request is one file in testdata/blackbox/requests/.
type Request struct {
	Name     string            `json:"name"`
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	Headers  map[string]string `json:"headers"`
	Body     map[string]any    `json:"body"`
	PadBytes int               `json:"pad_bytes"` // grow messages[0].content to about this many bytes
	Raw      string            `json:"raw"`       // sent as is instead of Body (malformed JSON, non-JSON bodies)
}

// Response is what Send returns.
type Response struct {
	Status  int
	Headers http.Header
	Body    []byte
}

// LoadRequests reads every *.json in dir, sorted by file name.
func LoadRequests(dir string) ([]Request, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []Request
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var r Request
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if r.Name == "" {
			r.Name = strings.TrimSuffix(filepath.Base(f), ".json")
		}
		if r.Method == "" {
			r.Method = "POST"
		}
		out = append(out, r)
	}
	return out, nil
}

// Send plays r against base.
func Send(base string, r Request) (*Response, error) {
	var rd io.Reader
	if r.Body != nil {
		body := Clone(r.Body).(map[string]any) // Pad mutates; the same Request is sent to several kernels
		if r.PadBytes > 0 {
			Pad(body, r.PadBytes)
		}
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(r.Method, base+r.Path, rd)
	if err != nil {
		return nil, err
	}
	if r.Raw != "" {
		req.Body = io.NopCloser(strings.NewReader(r.Raw))
		req.ContentLength = int64(len(r.Raw))
	}
	if r.Body != nil || r.Raw != "" {
		req.Header.Set("content-type", "application/json")
	}
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return &Response{Status: resp.StatusCode, Headers: resp.Header, Body: body}, err
}
