package middleware

import (
	"log/slog"
	"strings"
	"unicode/utf8"
)

// Outbound applies the response rules to a non-stream body.
func (e *Engine) Outbound(body string, s Scope, headers string) string {
	for _, r := range e.phase(true, mountAny, s) {
		if !r.conditions.eval(&view{response: true, model: s.Model, respBody: body, respHeaders: headers}) {
			continue
		}
		for _, a := range r.actions {
			switch a.Kind {
			case "mask", "override":
				for _, l := range r.conditions.patterns("response_body") {
					out := l.replace(body, a.Params.Replacement)
					e.fixed(r, a.Kind, body, out)
					body = out
				}
			case "warn":
				slog.Warn("middleware outbound: warn rule matched", "rule", r.id, "name", r.name)
			}
		}
	}
	return body
}

// Class is what an error rule says about an upstream failure.
type Class struct {
	By, Category   string
	Retryable      bool
	OverrideStatus *uint16
	OverrideBody   *string
}

// Classify returns the first error rule that matches the failure.
func (e *Engine) Classify(status int, body string, s Scope, headers string) *Class {
	v := &view{response: true, model: s.Model, respBody: body, respHeaders: headers, status: status}
	for _, r := range e.phase(true, mountAny, s) {
		if !r.conditions.eval(v) {
			continue
		}
		for _, a := range r.actions {
			if a.Kind == "classify" {
				p := a.Params
				return &Class{r.label(), p.Category, p.Retryable, p.OverrideStatus, p.OverrideBody}
			}
		}
	}
	return nil
}

const regexWindow = 256

// Masker rewrites a stream, holding back enough to catch a match split across chunks.
type Masker struct {
	e             *Engine
	s             Scope
	window        int
	pending, tail string // tail is an incomplete UTF-8 sequence
}

// Stream returns the masker of a response; Active is false when no rule rewrites it.
func (e *Engine) Stream(s Scope) *Masker {
	m := &Masker{e: e, s: s}
	for _, r := range e.phase(true, mountAny, s) {
		for _, a := range r.actions {
			if a.Kind != "mask" && a.Kind != "override" {
				continue
			}
			for _, l := range r.conditions.patterns("response_body") {
				w := regexWindow
				if l.MatchType != "regex" {
					w = len(l.Pattern)
				}
				m.window = max(m.window, w)
			}
		}
	}
	return m
}

// Active reports whether chunks have to pass through the masker.
func (m *Masker) Active() bool { return m.window > 0 }

func (m *Masker) mask(text string) string {
	for _, r := range m.e.phase(true, mountAny, m.s) {
		leaves := r.conditions.patterns("response_body")
		for _, a := range r.actions {
			if a.Kind != "mask" && a.Kind != "override" {
				continue
			}
			for _, l := range leaves {
				out := l.replace(text, a.Params.Replacement)
				m.e.fixed(r, a.Kind, text, out)
				text = out
			}
		}
	}
	return text
}

// completeUTF8 is the length of b up to a trailing incomplete character.
func completeUTF8(b string) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRuneInString(b[i:]) {
				break
			}
			return i
		}
	}
	return len(b)
}

// Push takes one chunk and returns what is safe to send.
func (m *Masker) Push(b []byte) string {
	buf := m.tail + string(b)
	n := completeUTF8(buf)
	m.tail = buf[n:]
	if n == 0 {
		return ""
	}
	text := strings.ToValidUTF8(buf[:n], string(utf8.RuneError))
	if m.window == 0 {
		return m.mask(text)
	}
	masked := m.mask(m.pending + text)
	cut := max(len(masked)-m.window, 0)
	for cut > 0 && !utf8.RuneStart(masked[cut]) {
		cut--
	}
	m.pending = masked[cut:]
	return masked[:cut]
}

// Finish returns what was held back.
func (m *Masker) Finish() string {
	m.pending += strings.ToValidUTF8(m.tail, string(utf8.RuneError))
	m.tail = ""
	if m.pending == "" {
		return ""
	}
	out := m.mask(m.pending)
	m.pending = ""
	return out
}
