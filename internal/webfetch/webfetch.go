// Package webfetch runs the web_fetch tool: fetch one http/https URL and return its text.
// Port of Rust aidog_search::fetch_url_text.
package webfetch

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lazygophers/aidog/internal/htmd"
	"github.com/lazygophers/aidog/internal/rustutf8"
)

// Format is the web_fetch output format for HTML pages.
type Format int

const (
	Markdown Format = iota
	HTML
	Text
)

const (
	MaxBytes  = 1024 * 1024
	Timeout   = 30 * time.Second
	truncMark = "\n\n[内容超过 1MB，已截断]"
)

// NewClient returns the outbound client (the gateway installs a proxy aware one).
var NewClient = func() *http.Client { return &http.Client{} }

// FetchURLText fetches url; HTML is converted per format, anything else is returned as is.
// The body is cut at 1MB before conversion.
func FetchURLText(url string, format Format) (string, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "", fmt.Errorf("仅支持 http/https URL，收到 `%s`", url)
	}
	req, err := http.NewRequest(http.MethodGet, EscapeStrayPercent(url), nil)
	if err != nil {
		return "", fmt.Errorf("request: %v", err)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", "") // reqwest sends none
	c := *NewClient()
	c.Timeout = Timeout
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	isHTML := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html")
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read body: %v", err)
	}
	truncated := len(body) > MaxBytes
	if truncated {
		body = body[:MaxBytes]
	}
	text := rustutf8.Lossy(body)
	if isHTML {
		switch format {
		case Markdown:
			// Rust falls back to text when conversion fails.
			if md, err := htmd.Convert(text); err == nil {
				text = trim(md)
			} else {
				text = htmlToText(text)
			}
		case Text:
			text = htmlToText(text)
		}
	}
	text = trim(text)
	if truncated {
		text += truncMark
	}
	return text, nil
}

// EscapeStrayPercent turns a '%' not followed by two hex digits into %25: WHATWG URL parsing
// (Rust) accepts it, Go's url.Parse rejects it.
func EscapeStrayPercent(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && (i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2])) {
			b.WriteString("%25")
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

// trim is Rust str::trim (Unicode White_Space).
func trim(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }

var blockTags = map[string]bool{"br": true, "p": true, "div": true, "li": true, "tr": true, "ul": true, "ol": true,
	"table": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "blockquote": true,
	"pre": true, "section": true, "article": true, "header": true, "footer": true}

// htmlToText strips script/style/comments/tags (block tags become a newline) and decodes
// common entities. Byte offsets in lower match html (ASCII lowering keeps lengths).
func htmlToText(html string) string {
	lower := asciiLower(html)
	n := len(lower)
	var out strings.Builder
	i := 0
	find := func(from int, sub string) int {
		if p := strings.Index(lower[from:], sub); p >= 0 {
			return from + p
		}
		return -1
	}
	for i < n {
		if lower[i] != '<' {
			end := find(i, "<")
			if end < 0 {
				end = n
			}
			out.WriteString(html[i:end])
			i = end
			continue
		}
		if strings.HasPrefix(lower[i:], "<!--") {
			if p := find(i, "-->"); p >= 0 {
				i = p + 3
			} else {
				i = n
			}
			continue
		}
		ns, ne := i+1, i+1
		for ne < n && isAlnum(lower[ne]) {
			ne++
		}
		name := lower[ns:ne]
		if name == "script" || name == "style" {
			start := i
			i = n
			if p := find(start, "</"+name); p >= 0 {
				if q := find(p+2+len(name), ">"); q >= 0 {
					i = q + 1
				}
			}
			continue
		}
		if p := find(i, ">"); p >= 0 {
			i = p + 1
		} else {
			i = n
		}
		if blockTags[name] {
			out.WriteByte('\n')
		}
	}
	decoded := decodeEntities(out.String())
	var collapsed strings.Builder
	nl := 0
	for _, r := range decoded {
		if r == '\n' {
			if nl++; nl > 2 {
				continue
			}
		} else {
			nl = 0
		}
		collapsed.WriteRune(r)
	}
	return trim(collapsed.String())
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// decodeEntities decodes amp/lt/gt/quot/apos/nbsp and &#NN; / &#xHH;. An entity runs from
// '&' to the first ';'; anything unrecognised keeps the '&' and moves on one byte.
func decodeEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var out strings.Builder
	rest := s
	for {
		p := strings.IndexByte(rest, '&')
		if p < 0 {
			break
		}
		out.WriteString(rest[:p])
		rest = rest[p:]
		end := strings.IndexByte(rest, ';')
		entity := ""
		if end >= 0 {
			entity = rest[1:end]
		}
		r, ok := rune(0), false
		switch {
		case entity == "amp":
			r, ok = '&', true
		case entity == "lt":
			r, ok = '<', true
		case entity == "gt":
			r, ok = '>', true
		case entity == "quot":
			r, ok = '"', true
		case entity == "apos":
			r, ok = '\'', true
		case entity == "nbsp":
			r, ok = ' ', true
		case strings.HasPrefix(entity, "#x") || strings.HasPrefix(entity, "#X"):
			r, ok = parseCodepoint(entity[2:], 16)
		case strings.HasPrefix(entity, "#"):
			r, ok = parseCodepoint(entity[1:], 10)
		}
		if ok && end >= 0 {
			out.WriteRune(r)
			rest = rest[end+1:]
		} else {
			out.WriteByte('&')
			rest = rest[1:]
		}
	}
	out.WriteString(rest)
	return out.String()
}

// parseCodepoint is Rust u32 parsing (one optional leading '+') then char::from_u32.
func parseCodepoint(s string, base int) (rune, bool) {
	v, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), base, 32)
	if err != nil || v > unicode.MaxRune || v >= 0xD800 && v <= 0xDFFF {
		return 0, false
	}
	return rune(v), true
}
