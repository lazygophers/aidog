package convert

import (
	"strings"
)

// Inline <think> tags in a text stream (reasoning_tags.rs).
var tagPairs = [][2]string{{"<thinking>", "</thinking>"}, {"<think>", "</think>"}}

type segment struct {
	text      string
	reasoning bool
}

// Splitter separates inline reasoning from a stream of text deltas.
type Splitter struct{ buf, close string }

func prefixOfAny(s string, tags []string) bool {
	for _, t := range tags {
		if len(t) > len(s) && strings.HasPrefix(t, s) {
			return true
		}
	}
	return false
}

func (p *Splitter) push(delta string) (out []segment) {
	p.buf += delta
	add := func(text string, reasoning bool) {
		if text != "" {
			out = append(out, segment{text, reasoning})
		}
	}
	for {
		if p.close != "" {
			if i := strings.Index(p.buf, p.close); i >= 0 {
				add(p.buf[:i], true)
				p.buf, p.close = p.buf[i+len(p.close):], ""
				continue
			}
			// hold back a tail that may be the start of the closing tag
			hold := 0
			for n := min(len(p.close), len(p.buf)); n > 0; n-- {
				if prefixOfAny(p.buf[len(p.buf)-n:], []string{p.close}) {
					hold = n
					break
				}
			}
			add(p.buf[:len(p.buf)-hold], true)
			p.buf = p.buf[len(p.buf)-hold:]
			return
		}
		i := strings.IndexByte(p.buf, '<')
		if i < 0 {
			add(p.buf, false)
			p.buf = ""
			return
		}
		add(p.buf[:i], false)
		p.buf = p.buf[i:]
		opened := false
		for _, pair := range tagPairs {
			if strings.HasPrefix(p.buf, pair[0]) {
				p.buf, p.close, opened = p.buf[len(pair[0]):], pair[1], true
				break
			}
		}
		if opened {
			continue
		}
		if prefixOfAny(p.buf, []string{tagPairs[0][0], tagPairs[1][0]}) {
			return
		}
		add("<", false)
		p.buf = p.buf[1:]
	}
}

func (p *Splitter) finish() []segment {
	rest, reasoning := p.buf, p.close != ""
	p.buf, p.close = "", ""
	if rest == "" {
		return nil
	}
	return []segment{{rest, reasoning}}
}

func splitReasoning(text string) (reasoning, rest string) {
	var p Splitter
	var thoughts []string
	var sb strings.Builder
	for _, s := range append(p.push(text), p.finish()...) {
		if !s.reasoning {
			sb.WriteString(s.text)
		} else if t := strings.TrimSpace(s.text); t != "" {
			thoughts = append(thoughts, t)
		}
	}
	return strings.Join(thoughts, "\n\n"), strings.TrimSpace(sb.String())
}

func hasReasoningTag(text string) bool {
	return strings.Contains(text, tagPairs[0][0]) || strings.Contains(text, tagPairs[1][0])
}

// Split turns one event into the events the client should see: inline reasoning becomes reasoning deltas.
func (p *Splitter) Split(e Event) []Event {
	events := func(segs []segment) (out []Event) {
		for _, s := range segs {
			t := "delta"
			if s.reasoning {
				t = "reasoning_delta"
			}
			out = append(out, Event{Type: t, Text: s.text})
		}
		return
	}
	switch e.Type {
	case "delta":
		return events(p.push(e.Text))
	case "stop":
		return append(events(p.finish()), e)
	}
	return []Event{e}
}
