package db

// proxy_log large columns, mirroring Rust aidog_db/src/proxy_log_compress.rs:
// values >= 4096 bytes are stored as a zstd BLOB when that is smaller, else as TEXT.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

const (
	compressThreshold = 4096
	decompressLimit   = 256 << 20
)

var (
	zstdMagic = []byte{0x28, 0xB5, 0x2F, 0xFD}
	// SpeedFastest is the counterpart of Rust's level 1. EncodeAll is concurrency safe.
	zstdEncoder, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
)

// CompressCol returns the value to bind for column col: []byte (zstd) or v itself.
func CompressCol(col, v string) any {
	switch col {
	case "request_headers", "request_body", "upstream_request_headers", "upstream_request_body",
		"response_body", "upstream_response_headers", "user_response_headers", "user_response_body":
		if len(v) >= compressThreshold && len(v) <= decompressLimit {
			if c := zstdEncoder.EncodeAll([]byte(v), nil); len(c) < len(v) {
				return c
			}
		}
	}
	return v
}

// DecodeLarge turns a scanned large column (TEXT, BLOB or NULL) back into text.
func DecodeLarge(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return strings.ToValidUTF8(x, string(utf8.RuneError)), nil
	case []byte:
		if !bytes.HasPrefix(x, zstdMagic) {
			return "", errors.New("large column: blob is not a zstd frame")
		}
		r, err := zstd.NewReader(bytes.NewReader(x), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(1<<28))
		if err != nil {
			return "", err
		}
		defer r.Close()
		// One byte past the limit tells "exactly at" from "over"; never return a truncated body.
		out, err := io.ReadAll(io.LimitReader(r, decompressLimit+1))
		if err != nil {
			return "", fmt.Errorf("large column: %w", err)
		}
		if len(out) > decompressLimit || !utf8.Valid(out) {
			return "", errors.New("large column: too large or not UTF-8")
		}
		return string(out), nil
	}
	return "", fmt.Errorf("large column: unexpected type %T", v)
}
