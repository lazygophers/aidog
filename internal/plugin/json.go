package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"syscall"
)

// decodeJSON parses a whole document keeping number literals.
func decodeJSON(b []byte) (v any, ok bool) {
	if !json.Valid(b) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return v, d.Decode(&v) == nil
}

// encodeJSON writes compact JSON without HTML escaping.
func encodeJSON(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return []byte("null")
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// osErr words a file system error in the "<message> (os error N)" form of 0.1.22.
func osErr(err error) error {
	var e syscall.Errno
	if !errors.As(err, &e) {
		return err
	}
	s := e.Error()
	return fmt.Errorf("%s%s (os error %d)", strings.ToUpper(s[:1]), s[1:], int(e))
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
