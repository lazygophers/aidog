// Package jsonerr words JSON syntax errors as serde_json does, so Go error texts match the Rust ones.
package jsonerr

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Serde words the first syntax error of raw as serde_json does for the common cases
// (position = line and column of the offending character, or of the last one read at EOF).
func Serde(raw []byte) string {
	p := &jsonScan{b: raw}
	p.space()
	if msg := p.value(); msg != "" {
		return msg
	}
	p.space()
	if p.i < len(p.b) {
		return p.at("trailing characters", p.i)
	}
	return ""
}

type jsonScan struct {
	b []byte
	i int
}

// at reports msg at byte offset i (1-based column), or at the end of input.
func (p *jsonScan) at(msg string, i int) string {
	line, col := 1, 0
	for j := 0; j < i && j < len(p.b); j++ {
		if p.b[j] == '\n' {
			line, col = line+1, 0
		} else {
			col++
		}
	}
	if i < len(p.b) {
		col++
	}
	return fmt.Sprintf("%s at line %d column %d", msg, line, col)
}

func (p *jsonScan) eof(what string) string { return p.at("EOF while parsing "+what, len(p.b)) }

func (p *jsonScan) space() {
	for p.i < len(p.b) && strings.IndexByte(" \t\r\n", p.b[p.i]) >= 0 {
		p.i++
	}
}

func (p *jsonScan) value() string {
	if p.i >= len(p.b) {
		return p.eof("a value")
	}
	switch c := p.b[p.i]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		return p.str()
	case c == 'n' || c == 't' || c == 'f':
		word := map[byte]string{'n': "null", 't': "true", 'f': "false"}[c]
		for k := 0; k < len(word); k++ {
			if p.i >= len(p.b) {
				return p.eof("a value")
			}
			if p.b[p.i] != word[k] {
				return p.at("expected ident", p.i)
			}
			p.i++
		}
		return ""
	case c == '-' || c >= '0' && c <= '9':
		start := p.i
		for p.i < len(p.b) && strings.IndexByte("+-0123456789.eE", p.b[p.i]) >= 0 {
			p.i++
		}
		if !json.Valid(p.b[start:p.i]) {
			return p.at("invalid number", start)
		}
		return ""
	}
	return p.at("expected value", p.i)
}

func (p *jsonScan) str() string {
	p.i++
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case '"':
			p.i++
			return ""
		case '\\':
			p.i++
		}
		p.i++
	}
	return p.eof("a string")
}

func (p *jsonScan) object() string {
	p.i++
	p.space()
	if p.i < len(p.b) && p.b[p.i] == '}' {
		p.i++
		return ""
	}
	for {
		p.space()
		if p.i >= len(p.b) {
			return p.eof("an object")
		}
		if p.b[p.i] != '"' {
			return p.at("key must be a string", p.i)
		}
		if msg := p.str(); msg != "" {
			return msg
		}
		p.space()
		if p.i >= len(p.b) {
			return p.eof("an object")
		}
		if p.b[p.i] != ':' {
			return p.at("expected `:`", p.i)
		}
		p.i++
		p.space()
		if msg := p.value(); msg != "" {
			return msg
		}
		p.space()
		if p.i >= len(p.b) {
			return p.eof("an object")
		}
		switch p.b[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return ""
		default:
			return p.at("expected `,` or `}`", p.i)
		}
	}
}

func (p *jsonScan) array() string {
	p.i++
	p.space()
	if p.i < len(p.b) && p.b[p.i] == ']' {
		p.i++
		return ""
	}
	for {
		p.space()
		if msg := p.value(); msg != "" {
			return msg
		}
		p.space()
		if p.i >= len(p.b) {
			return p.eof("a list")
		}
		switch p.b[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return ""
		default:
			return p.at("expected `,` or `]`", p.i)
		}
	}
}
