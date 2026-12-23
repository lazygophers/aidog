package proxy

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"time"

	"github.com/lazygophers/aidog/internal/search"
	"github.com/lazygophers/aidog/internal/webfetch"
)

// decodingTransport is the client web_search / web_fetch used in Rust (reqwest with gzip, br,
// deflate and zstd, connect timeout 10s): it asks for compression and undoes it.
type decodingTransport struct{ base http.RoundTripper }

func (t decodingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.WithContext(context.WithValue(r.Context(), connectTimeout{}, 10*time.Second))
	if r.Header.Get("Accept-Encoding") == "" && r.Header.Get("Range") == "" {
		r.Header = r.Header.Clone()
		r.Header.Set("Accept-Encoding", acceptEncoding)
	}
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	// An empty encoded body is just empty (reqwest does not fail on it).
	br := bufio.NewReader(resp.Body)
	if _, err := br.Peek(1); err == io.EOF {
		return resp, nil
	}
	resp.Body = readCloser{br, resp.Body}
	if err := decompress(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// installWebToolClients routes search and fetch through the non-platform outbound proxy choice.
func (s *Server) installWebToolClients() {
	c := func() *http.Client { return &http.Client{Transport: decodingTransport{s.clientFor(nil).Transport}} }
	search.NewClient, webfetch.NewClient = c, c
}
