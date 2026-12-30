package db

import "github.com/lazygophers/aidog/internal/db/ent/body"

// CompressCol returns the value to bind for column col: []byte (zstd) or v itself.
func CompressCol(col, v string) any {
	switch col {
	case "request_headers", "request_body", "upstream_request_headers", "upstream_request_body",
		"response_body", "upstream_response_headers", "user_response_headers", "user_response_body":
		return body.Encode(v)
	}
	return v
}

// DecodeLarge turns a scanned large column (TEXT, BLOB or NULL) back into text.
func DecodeLarge(v any) (string, error) { return body.Decode(v) }
