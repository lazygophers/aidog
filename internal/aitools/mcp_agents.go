package aitools

// The read side of the five agent configuration files (aidog_mcp backend_*.rs); writing is
// extconf.SetMCPServer / RemoveMCPServer.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lazygophers/aidog/internal/extconf"
)

type agent struct {
	slug, display string
	file          []string // under home; codex uses CODEX_HOME
	label, table  string
}

// agents is McpAgent::all(), in order.
var agents = []agent{
	{"claude-code", "Claude Code", []string{".claude.json"}, "~/.claude.json", "mcpServers"},
	{"codex", "Codex", nil, "config.toml", "mcp_servers"},
	{"gemini-cli", "Gemini CLI", []string{".gemini", "settings.json"}, "~/.gemini/settings.json", "mcpServers"},
	{"opencode", "OpenCode", []string{".config", "opencode", "opencode.json"}, "opencode.json", "mcp"},
	{"jetbrains", "JetBrains AI", []string{".jetbrains", "mcp", "mcp.json"}, "~/.jetbrains/mcp/mcp.json", "mcpServers"},
}

func agentBySlug(slug string) (agent, bool) {
	i := slices.IndexFunc(agents, func(a agent) bool { return a.slug == slug })
	if i < 0 {
		return agent{}, false
	}
	return agents[i], true
}

// parseTransport is McpTransport::parse.
func parseTransport(s string) string {
	switch t := strings.Map(asciiLower, strings.TrimSpace(s)); t {
	case "http", "sse":
		return t
	}
	return "stdio"
}

func asciiLower(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + 32
	}
	return r
}

func supports(a agent, transport string) bool { return a.slug != "codex" || transport != "sse" }

type entry struct {
	name string
	cfg  extconf.MCPServer
	raw  string // the entry as written, what ownership records hash
}

func (a agent) path() (string, error) {
	if a.slug == "codex" {
		return extconf.CodexConfigPath()
	}
	return homeFile(a.file...)
}

// entries is read_all, in file order (codex: by name).
func (a agent) entries() ([]entry, error) {
	path, err := a.path()
	if err != nil || !exists(path) {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.label, err)
	}
	if strings.TrimSpace(string(content)) == "" {
		return nil, nil
	}
	if a.slug == "codex" {
		return codexEntries(string(content))
	}
	root, err := extconf.Parse(content)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", a.label, err)
	}
	servers := object(field(root, a.table))
	var out []entry
	if servers == nil {
		return out, nil
	}
	for _, name := range servers.Keys() {
		v := object(servers.Get(name))
		if v == nil {
			continue
		}
		out = append(out, entry{name, parseEntry(a.slug, v), extconf.Compact(v)})
	}
	return out, nil
}

func object(v any) *extconf.Object { o, _ := v.(*extconf.Object); return o }

func field(v any, k string) any {
	if o := object(v); o != nil {
		return o.Get(k)
	}
	return nil
}

func text(v any) string { s, _ := v.(string); return s }

func stringsOf(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func stringMap(v any) map[string]string {
	out := map[string]string{}
	if o := object(v); o != nil {
		for _, k := range o.Keys() {
			if s, ok := o.Get(k).(string); ok {
				out[k] = s
			}
		}
	}
	return out
}

func parseEntry(slug string, o *extconf.Object) extconf.MCPServer {
	s := func(k string) string { return text(o.Get(k)) }
	c := extconf.MCPServer{Transport: "stdio", Command: s("command"), Args: stringsOf(o.Get("args")),
		Env: stringMap(o.Get("env")), Headers: stringMap(o.Get("headers"))}
	switch slug {
	case "claude-code":
		c.Transport, c.URL = parseTransport(s("type")), s("url")
	case "gemini-cli":
		if u := s("httpUrl"); u != "" {
			c.Transport, c.URL = "http", u
		} else if u := s("url"); u != "" {
			c.Transport, c.URL = "sse", u
		}
	case "jetbrains":
		if u := s("url"); u != "" {
			c.Transport, c.URL = "http", u
			if s("type") == "sse" {
				c.Transport = "sse"
			}
		}
	case "opencode":
		if s("type") == "remote" {
			return extconf.MCPServer{Transport: "http", Args: []string{}, Env: map[string]string{}, URL: s("url"), Headers: c.Headers}
		}
		c.Command, c.Args, c.Env, c.Headers = "", stringsOf(o.Get("command")), stringMap(o.Get("environment")), map[string]string{}
		if len(c.Args) > 0 {
			c.Command, c.Args = c.Args[0], c.Args[1:]
		}
	}
	return c
}

func codexEntries(content string) ([]entry, error) {
	var root map[string]any
	if _, err := toml.Decode(content, &root); err != nil {
		return nil, fmt.Errorf("parse config.toml: %w", err)
	}
	servers, _ := root["mcp_servers"].(map[string]any)
	var out []entry
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		t, ok := servers[name].(map[string]any)
		if !ok {
			continue
		}
		str := func(k string) string { s, _ := t[k].(string); return s }
		table := func(k string) map[string]string {
			m := map[string]string{}
			sub, _ := t[k].(map[string]any)
			for key, v := range sub {
				if s, ok := v.(string); ok {
					m[key] = s
				}
			}
			return m
		}
		c := extconf.MCPServer{Transport: "stdio", Command: str("command"), Args: []string{}, Env: table("env"), Headers: map[string]string{}}
		if u, ok := t["url"].(string); ok {
			c = extconf.MCPServer{Transport: "http", Args: []string{}, Env: map[string]string{}, URL: u, Headers: table("http_headers")}
		} else {
			list, _ := t["args"].([]any)
			for _, x := range list {
				if s, ok := x.(string); ok {
					c.Args = append(c.Args, s)
				}
			}
		}
		out = append(out, entry{name, c, tomlValue(t)})
	}
	return out, nil
}

// tomlValue writes a decoded value as the toml crate displays it: inline, keys sorted.
func tomlValue(v any) string {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			return "{}"
		}
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			parts = append(parts, tomlName(k)+" = "+tomlValue(x[k]))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = tomlValue(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case string:
		return extconf.TOMLString(x)
	}
	return fmt.Sprint(v)
}

func tomlName(k string) string {
	if k != "" && strings.IndexFunc(k, func(r rune) bool {
		return !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) < 0 {
		return k
	}
	return tomlValue(k)
}

func (a agent) find(name string) (*entry, error) {
	list, err := a.entries()
	if i := slices.IndexFunc(list, func(e entry) bool { return e.name == name }); i >= 0 {
		return &list[i], nil
	}
	return nil, err
}

// fingerprint is current_hash: nil when the agent has no entry of that name.
func (a agent) fingerprint(name string) (*string, error) {
	path, err := a.path()
	if err != nil || !exists(path) {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.label, err)
	}
	var raw string
	if a.slug == "codex" {
		var root map[string]any
		if _, err := toml.Decode(string(content), &root); err != nil {
			return nil, fmt.Errorf("parse config.toml: %w", err)
		}
		servers, _ := root["mcp_servers"].(map[string]any)
		v, ok := servers[name]
		if !ok {
			return nil, nil
		}
		raw = tomlValue(v)
	} else {
		if strings.TrimSpace(string(content)) == "" {
			return nil, nil
		}
		root, err := extconf.Parse(content)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", a.label, err)
		}
		servers := object(field(root, a.table))
		if servers == nil || !servers.Has(name) {
			return nil, nil
		}
		raw = extconf.Compact(servers.Get(name))
	}
	sum := sha256.Sum256([]byte(raw))
	h := hex.EncodeToString(sum[:])
	return &h, nil
}
