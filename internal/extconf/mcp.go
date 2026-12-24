package extconf

// The MCP server entry writers of each agent and the shared write path (aidog_mcp backend_*.rs,
// cfgwrite.rs). The mcp_* commands (ticket 31) call SetMCPServer and RemoveMCPServer.

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// MCPServer is McpConfigRaw: transport is stdio, http or sse.
type MCPServer struct {
	Transport, Command, URL string
	Args                    []string
	Env, Headers            map[string]string
}

type mcpAgent struct {
	file  []string // under home
	table string
	entry func(MCPServer) *Object
}

func stringObject(m map[string]string) *Object {
	o := NewObject()
	for _, k := range slices.Sorted(maps.Keys(m)) {
		o.Set(k, m[k])
	}
	return o
}

func stringList(l []string) []any {
	a := []any{}
	for _, s := range l {
		a = append(a, s)
	}
	return a
}

func setMap(o *Object, key string, m map[string]string) {
	if len(m) > 0 {
		o.Set(key, stringObject(m))
	}
}

var mcpAgents = map[string]mcpAgent{
	"claude-code": {[]string{".claude.json"}, "mcpServers", func(c MCPServer) *Object {
		o := NewObject("type", c.Transport)
		if c.Transport == "stdio" {
			o.Set("command", c.Command)
			o.Set("args", stringList(c.Args))
			setMap(o, "env", c.Env)
		} else {
			o.Set("url", c.URL)
			setMap(o, "headers", c.Headers)
		}
		return o
	}},
	"gemini-cli": {[]string{".gemini", "settings.json"}, "mcpServers", func(c MCPServer) *Object {
		o := NewObject()
		if c.Transport == "stdio" {
			o.Set("command", c.Command)
			o.Set("args", stringList(c.Args))
			setMap(o, "env", c.Env)
			return o
		}
		key := "url"
		if c.Transport == "http" {
			key = "httpUrl"
		}
		o.Set(key, c.URL)
		setMap(o, "headers", c.Headers)
		return o
	}},
	"opencode": {[]string{".config", "opencode", "opencode.json"}, "mcp", func(c MCPServer) *Object {
		o := NewObject()
		if c.Transport == "stdio" {
			o.Set("type", "local")
			o.Set("command", stringList(append([]string{c.Command}, c.Args...)))
			setMap(o, "environment", c.Env)
		} else {
			o.Set("type", "remote")
			o.Set("url", c.URL)
			setMap(o, "headers", c.Headers)
		}
		o.Set("enabled", true)
		return o
	}},
	"jetbrains": {[]string{".jetbrains", "mcp", "mcp.json"}, "mcpServers", func(c MCPServer) *Object {
		o := NewObject()
		if c.Transport == "stdio" {
			o.Set("command", c.Command)
			if len(c.Args) > 0 {
				o.Set("args", stringList(c.Args))
			}
			setMap(o, "env", c.Env)
		} else {
			o.Set("url", c.URL)
			setMap(o, "headers", c.Headers)
		}
		return o
	}},
}

func (a mcpAgent) path() (string, error) {
	h, err := home()
	return filepath.Join(append([]string{h}, a.file...)...), err
}

// SetMCPServer writes or replaces one server in an agent's file; agent is its slug.
func SetMCPServer(agent, name string, c MCPServer) error {
	if agent == "codex" {
		if c.Transport == "sse" {
			return nil
		}
		path, err := CodexConfigPath()
		if err != nil {
			return err
		}
		return updateCodex(path, name, &c)
	}
	a, ok := mcpAgents[agent]
	if !ok {
		return fmt.Errorf("unknown agent: %s", agent)
	}
	path, err := a.path()
	if err != nil {
		return err
	}
	return updateJSON(path, func(root any) error {
		o := obj(root)
		if o == nil {
			return fmt.Errorf("~/%s root is not an object", strings.Join(a.file, "/"))
		}
		if !o.Has(a.table) {
			o.Set(a.table, NewObject())
		}
		servers := obj(o.Get(a.table))
		if servers == nil {
			return fmt.Errorf("%s is not an object", a.table)
		}
		servers.Set(name, a.entry(c))
		return nil
	})
}

// RemoveMCPServer drops one server; a missing file is fine.
func RemoveMCPServer(agent, name string) error {
	if agent == "codex" {
		path, err := CodexConfigPath()
		if err != nil || !exists(path) {
			return err
		}
		return updateCodex(path, name, nil)
	}
	a, ok := mcpAgents[agent]
	if !ok {
		return fmt.Errorf("unknown agent: %s", agent)
	}
	path, err := a.path()
	if err != nil || !exists(path) {
		return err
	}
	return updateJSON(path, func(root any) error {
		if servers := obj(get(root, a.table)); servers != nil {
			servers.Del(name)
		}
		return nil
	})
}

// readExisting is nil without a file.
func readExisting(path string) ([]byte, error) {
	if !exists(path) {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: io error: %w", path, err)
	}
	return b, nil
}

func updateJSON(path string, merge func(any) error) error {
	before, err := readExisting(path)
	if err != nil {
		return err
	}
	var root any = NewObject()
	if len(bytes.TrimSpace(before)) > 0 {
		if root, err = Parse(before); err != nil {
			return fmt.Errorf("%s: config file is not valid, not overwritten: %w", path, err)
		}
	}
	if err := merge(root); err != nil {
		return fmt.Errorf("%s: merge failed, not overwritten: %w", path, err)
	}
	return commit(path, []byte(Pretty(root)), before)
}

// commit backs the file up to <file>.aidog-bak and replaces it through <file>.aidog-tmp.
func commit(path string, content, before []byte) error {
	fail := func(kind string, err error) error { return fmt.Errorf("%s: %s: %w", path, kind, err) }
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return fail("io error", err)
	}
	current, err := readExisting(path)
	if err != nil {
		return err
	}
	if (current == nil) != (before == nil) || !bytes.Equal(current, before) {
		return fmt.Errorf("%s: file changed concurrently, aborted without writing", path)
	}
	if exists(path) {
		if err := copyFile(path, path+".aidog-bak"); err != nil {
			return fail("backup failed", err)
		}
	}
	tmp := path + ".aidog-tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return fail("io error", err)
	}
	_, err = f.Write(content)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return fail("io error", err)
	}
	if written, err := os.ReadFile(path); err != nil || !bytes.Equal(written, content) {
		_ = copyFile(path+".aidog-bak", path)
		return fmt.Errorf("%s: post-write hash mismatch, aborted", path)
	}
	return nil
}

// copyFile copies content and permission bits, as std::fs::copy.
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// tomlSection is one [header] block with the comments and blank lines above it.
type tomlSection struct {
	path         []string
	lead, header string
	body         []string
}

type tomlFile struct {
	root     []string
	sections []tomlSection
	trailing string
}

// statements cuts a document into top level statements: a line, or several while a multi line
// string or array is open.
func statements(s string) []string {
	var out []string
	start, depth, quote := 0, 0, ""
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != "":
			if c == '\\' && quote[0] == '"' {
				i++
			} else if strings.HasPrefix(s[i:], quote) {
				i += len(quote) - 1
				// A multi line string may end in up to two extra quotes.
				for len(quote) == 3 && i+1 < len(s) && s[i+1] == quote[0] {
					i++
				}
				quote = ""
			}
		case c == '#':
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		case c == '"' || c == '\'':
			quote = string(c)
			if strings.HasPrefix(s[i:], strings.Repeat(quote, 3)) {
				quote = strings.Repeat(quote, 3)
				i += 2
			}
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		case c == '\n' && depth <= 0:
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:]+"\n")
	}
	return out
}

// keyPath is the dotted key a header or a "key = value" statement names.
func keyPath(statement string) []string {
	var m map[string]any
	meta, err := toml.Decode(statement, &m)
	if err != nil || len(meta.Keys()) == 0 {
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(statement), "[") {
		return meta.Keys()[0]
	}
	// The assigned key, read as a header so quoted and dotted parts split the same way.
	left, _, _ := strings.Cut(strings.TrimSpace(statement), "=")
	var header map[string]any
	if meta, err = toml.Decode("["+left+"]", &header); err != nil || len(meta.Keys()) == 0 {
		return nil
	}
	return meta.Keys()[0]
}

func isBlank(statement string) bool {
	t := strings.TrimSpace(statement)
	return t == "" || t[0] == '#'
}

func splitTOML(s string) tomlFile {
	var f tomlFile
	var pending []string // comments and blank lines not yet owned
	add := func(lines ...string) {
		if n := len(f.sections); n > 0 {
			f.sections[n-1].body = append(f.sections[n-1].body, lines...)
		} else {
			f.root = append(f.root, lines...)
		}
	}
	for _, st := range statements(s) {
		switch {
		case isBlank(st):
			pending = append(pending, st)
		case strings.HasPrefix(strings.TrimSpace(st), "["):
			f.sections = append(f.sections, tomlSection{path: keyPath(st), lead: strings.Join(pending, ""), header: st})
			pending = nil
		default:
			add(pending...)
			add(st)
			pending = nil
		}
	}
	f.trailing = strings.Join(pending, "")
	return f
}

func (f tomlFile) String() string {
	var b strings.Builder
	b.WriteString(strings.Join(f.root, ""))
	for _, s := range f.sections {
		lead := s.lead
		if b.Len() == 0 && lead == "\n" {
			lead = ""
		}
		b.WriteString(lead + s.header + strings.Join(s.body, ""))
	}
	b.WriteString(f.trailing)
	return b.String()
}

func under(path []string, name string) bool {
	return len(path) >= 2 && path[0] == "mcp_servers" && path[1] == name
}

// edit replaces [mcp_servers.<name>] with entry (nil removes it) and keeps everything else.
func (f *tomlFile) edit(name string, entry *tomlSection) {
	drop := func(prefix []string, body []string) []string {
		return slices.DeleteFunc(body, func(st string) bool {
			return !isBlank(st) && under(append(slices.Clone(prefix), keyPath(st)...), name)
		})
	}
	// Dotted keys define the table without a header, also once the replaced ones are gone.
	dotted := slices.ContainsFunc(f.root, func(st string) bool { p := keyPath(st); return len(p) > 1 && p[0] == "mcp_servers" })
	f.root = drop(nil, f.root)
	at, last, known := -1, -1, dotted
	var kept []tomlSection
	for _, s := range f.sections {
		if under(s.path, name) {
			known = true
			if at < 0 {
				at = len(kept)
			}
			continue
		}
		if len(s.path) > 0 && s.path[0] == "mcp_servers" {
			s.body = drop(s.path, s.body)
			known, last = true, len(kept)
		}
		kept = append(kept, s)
	}
	f.sections = kept
	if entry == nil {
		return
	}
	if at < 0 {
		if last >= 0 {
			at = last + 1
		} else {
			at = len(f.sections)
		}
	}
	add := []tomlSection{*entry}
	if !known {
		add = []tomlSection{{path: []string{"mcp_servers"}, lead: "\n", header: "[mcp_servers]\n"}, *entry}
	}
	f.sections = slices.Insert(f.sections, at, add...)
}

func inlineStrings(m map[string]string) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, tomlKey(k)+" = "+tomlString(m[k]))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func codexSection(name string, c MCPServer) tomlSection {
	var body []string
	add := func(k, v string) { body = append(body, k+" = "+v+"\n") }
	if c.Transport == "http" {
		add("url", tomlString(c.URL))
		if len(c.Headers) > 0 {
			add("http_headers", inlineStrings(c.Headers))
		}
	} else {
		add("command", tomlString(c.Command))
		args := make([]string, len(c.Args))
		for i, a := range c.Args {
			args[i] = tomlString(a)
		}
		add("args", "["+strings.Join(args, ", ")+"]")
		if len(c.Env) > 0 {
			add("env", inlineStrings(c.Env))
		}
	}
	return tomlSection{path: []string{"mcp_servers", name}, lead: "\n", header: "[mcp_servers." + tomlKey(name) + "]\n", body: body}
}

func updateCodex(path, name string, c *MCPServer) error {
	before, err := readExisting(path)
	if err != nil {
		return err
	}
	text := ""
	if len(bytes.TrimSpace(before)) > 0 {
		if !utf8.Valid(before) {
			return fmt.Errorf("%s: config file is not valid, not overwritten: invalid utf-8", path)
		}
		text = strings.ReplaceAll(string(before), "\r\n", "\n")
		if _, err := parseTOML(text); err != nil {
			return fmt.Errorf("%s: config file is not valid, not overwritten: %w", path, err)
		}
	}
	f := splitTOML(text)
	// A value assigned to mcp_servers itself (inline table or scalar) cannot take a sub table.
	if c != nil && slices.ContainsFunc(f.root, func(st string) bool { p := keyPath(st); return !isBlank(st) && len(p) == 1 && p[0] == "mcp_servers" }) {
		return fmt.Errorf("%s: merge failed, not overwritten: mcp_servers is not a table", path)
	}
	var entry *tomlSection
	if c != nil {
		s := codexSection(name, *c)
		entry = &s
	}
	f.edit(name, entry)
	return commit(path, []byte(f.String()), before)
}
