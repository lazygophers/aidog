package proxy

// Header capture, redaction, client detection and outbound headers.

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lazygophers/aidog/internal/proxylog"
	"github.com/lazygophers/aidog/internal/quota"
)

//go:embed client_types.json
var clientTypesJSON []byte

type simHeader struct{ Name, Value string }

type simulation struct {
	UserAgent string                 `json:"user_agent"`
	Auth      map[string][]simHeader `json:"auth"`
}

var simulations = func() map[string]simulation {
	var f struct {
		ClientTypes []struct {
			Value      string
			Simulation simulation
		} `json:"client_types"`
	}
	if err := json.Unmarshal(clientTypesJSON, &f); err != nil {
		panic("client_types.json: " + err.Error())
	}
	m := map[string]simulation{}
	for _, c := range f.ClientTypes {
		m[c.Value] = c.Simulation
	}
	return m
}()

func init() { quota.UserAgent = func(t string) string { return simulations[t].UserAgent } }

func authHeaders(sim simulation, protocol, key, uuid string) []simHeader {
	hs, ok := sim.Auth[protocol]
	if !ok {
		hs = sim.Auth["default"]
	}
	if len(hs) == 0 {
		hs = []simHeader{{"Authorization", "Bearer {api_key}"}}
	}
	out := make([]simHeader, len(hs))
	for i, h := range hs {
		out[i] = simHeader{h.Name, strings.ReplaceAll(strings.ReplaceAll(h.Value, "{api_key}", key), "{uuid}", uuid)}
	}
	return out
}

// Never forwarded from the client: hop-by-hop, credentials and the headers the proxy sets itself.
var stripped = map[string]bool{"host": true, "content-length": true, "connection": true, "keep-alive": true,
	"proxy-authenticate": true, "proxy-authorization": true, "te": true, "trailer": true, "trailers": true,
	"transfer-encoding": true, "upgrade": true, "authorization": true, "x-api-key": true, "api-key": true,
	"x-goog-api-key": true, "user-agent": true, "content-type": true}

func sensitive(name string) bool {
	switch name {
	case "authorization", "api-key", "x-api-key", "x-goog-api-key", "cookie", "set-cookie":
		return true
	}
	return false
}

func redactValue(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexFunc(v, unicode.IsSpace); i >= 0 {
		scheme, rest := v[:i], v[i:]
		if !strings.ContainsAny(scheme, "=;") && strings.TrimSpace(rest) != "" {
			return scheme + " [REDACTED]"
		}
	}
	return "[REDACTED]"
}

// visible mirrors HeaderValue::to_str: only tab and printable ASCII values are readable text.
func visible(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] != '\t' && (v[i] < 0x20 || v[i] > 0x7e) {
			return false
		}
	}
	return true
}

func header(h http.Header, name string) string {
	if v := h.Get(name); visible(v) {
		return v
	}
	return ""
}

// jsonString marshals without HTML escaping.
func jsonString(v any) string {
	if b, ok := appendPlain(make([]byte, 0, 4096), v); ok {
		return string(b)
	}
	return encodeJSON(v)
}

// jsonBytes is jsonString as bytes, without copying the text; size is the expected length.
func jsonBytes(v any, size int) []byte {
	if b, ok := appendPlain(make([]byte, 0, size), v); ok {
		return b
	}
	return []byte(encodeJSON(v))
}

// encodeJSON is encoding/json with HTML escaping off and no trailing newline; "" on error.
func encodeJSON(v any) string {
	var sb strings.Builder
	e := json.NewEncoder(&sb)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// logHeaders renders headers as the {name: value} JSON of a proxy_log column.
// Requests keep the last value of a repeated header, responses the first.
func logHeaders(h http.Header, last bool) string {
	m := map[string]string{}
	for k, vs := range h {
		name := strings.ToLower(k)
		for _, v := range vs {
			if !visible(v) {
				continue
			}
			if sensitive(name) {
				v = redactValue(v)
			}
			m[name] = v
			if !last {
				break
			}
		}
	}
	return jsonString(m)
}

func firstRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

const userAgentMax = 512

func detectClient(ua string) string {
	low := strings.ToLower(ua)
	for _, c := range clients {
		for _, r := range c.rules {
			var hit bool
			switch r.kind {
			case 'C':
				hit = strings.Contains(low, r.a)
			case 'P':
				hit = strings.HasPrefix(low, r.a)
			case 'E':
				hit = low == r.a
			case 'A':
				hit = strings.Contains(low, r.a) && strings.Contains(low, r.b)
			}
			if hit {
				return c.code
			}
		}
	}
	// Unknown UA: its product name.
	first := ua
	if i := strings.IndexFunc(ua, func(r rune) bool { return unicode.IsSpace(r) || r == '/' }); i >= 0 {
		first = ua[:i]
	}
	if first == "" || !asciiAlnum(rune(first[0])) {
		return "other"
	}
	var name []rune
	for _, r := range first {
		if (asciiAlnum(r) || r == '.' || r == '_' || r == '-') && len(name) < 32 {
			name = append(name, r)
		}
	}
	return "ua:" + string(name)
}

func asciiAlnum(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// hint reads an x-claude-code-* value: printable ASCII only, capped.
func hint(h http.Header, name string, max int) string {
	v := strings.TrimSpace(header(h, name))
	if strings.ContainsRune(v, '\t') {
		return ""
	}
	return firstRunes(v, max)
}

func percentDecode(s string, plus bool) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' && i+2 < len(s) {
			if b, err := hex.DecodeString(s[i+1 : i+3]); err == nil {
				out = append(out, b[0])
				i += 2
				continue
			}
		}
		if c == '+' && plus {
			c = ' '
		}
		out = append(out, c)
	}
	return strings.ToValidUTF8(string(out), string(utf8.RuneError))
}

// uuid4 is a random v4 UUID as 32 hex digits, the form of a request id.
func uuid4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x", b)
}

// goSession gives an OpenCode Go call the session id Go refuses to work without; the client's own id stays.
func goSession(out http.Header, logged map[string]string, target, session string) {
	const name = "x-opencode-session"
	if host(target) == "opencode.ai" && strings.Contains(target, "/go/") && out.Get(name) == "" {
		setHeader(out, logged, name, session, session)
	}
}

// conversationID is a stable id of the conversation a request belongs to: the client's own id, else
// the group and the opening user message.
func conversationID(l *proxylog.Log, h http.Header, raw []byte) string {
	id := cmp.Or(l.SessionID, h.Get("session_id"), h.Get("session-id"), l.SessionKey)
	if id == "" {
		v, _ := parseValue(raw)
		body := object(v)
		var opening any
		for _, k := range []string{"messages", "input", "contents"} {
			if opening = body[k]; opening != nil {
				break
			}
		}
		for _, m := range list(opening) {
			if str(object(m)["role"]) == "user" {
				opening = m
				break
			}
		}
		id = encodeJSON(opening)
	}
	sum := sha256.Sum256([]byte(l.GroupKey + "\n" + id))
	return "ses_" + hex.EncodeToString(sum[:16])
}

// ModelListHeaders are the simulated client's headers of a model list call, and their redacted form.
func ModelListHeaders(clientType, protocol, key string) (http.Header, map[string]string) {
	out, logged := upstreamRequest(http.Header{}, clientType, protocol, key, "")
	out.Del("Content-Type")
	out.Del("Accept-Encoding")
	delete(logged, "Content-Type")
	return out, logged
}
