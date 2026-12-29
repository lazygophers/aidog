// Package body is the stored form of the large log columns, the same as 0.1.22: values of 4096
// bytes and more are a zstd BLOB when that is smaller, else TEXT.
package body

import (
	"bytes"
	"database/sql/driver"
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
	// SpeedFastest is the counterpart of zstd level 1. EncodeAll is concurrency safe.
	zstdEncoder, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
)

// Text is a large column in memory: always the plain text.
type Text string

// Value is what gets stored: []byte (zstd) or the text itself.
func (t Text) Value() (driver.Value, error) { return Encode(string(t)), nil }

func (t *Text) Scan(v any) error {
	s, err := Decode(v)
	*t = Text(s)
	return err
}

// Encode returns the value to bind: []byte (zstd) or v itself.
func Encode(v string) any {
	if len(v) >= compressThreshold && len(v) <= decompressLimit {
		if c := zstdEncoder.EncodeAll([]byte(v), nil); len(c) < len(v) {
			return c
		}
	}
	return v
}

// Decode turns a scanned large column (TEXT, BLOB or NULL) back into text.
func Decode(v any) (string, error) {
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
