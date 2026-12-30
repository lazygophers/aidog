package proxy

import "io"

// releaseBody is a request body that drops its buffer once the transport is done sending it.
// net/http keeps the Request (and its Body) alive until the response has been read (ADR 0018).
type releaseBody struct{ b []byte }

func (r *releaseBody) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b)
	r.b = r.b[n:]
	return n, nil
}

func (r *releaseBody) Close() error { r.b = nil; return nil }
