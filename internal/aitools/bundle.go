package aitools

// Plugin bundles: a Claude plugin folder split into skills, subagents, hooks and MCP servers that
// Claude Code and Codex can both use (ai_tools_cmd/plugin_bundle.rs).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

const bundleKey = "claude_plugins"

var bundleAgents = []string{"claude-code", "codex"}

type Note struct {
	Code string            `json:"code"`
	Args map[string]string `json:"args"`
}

// UnmarshalJSON also reads the older plain string form.
func (n *Note) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*n = note("text", "text", s)
		return nil
	}
	type plainNote Note
	var p plainNote
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	if p.Args == nil {
		p.Args = map[string]string{}
	}
	*n = Note(p)
	return nil
}

func note(code string, kv ...string) Note {
	args := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		args[kv[i]] = kv[i+1]
	}
	return Note{code, args}
}

func (n Note) equal(o Note) bool {
	if n.Code != o.Code || len(n.Args) != len(o.Args) {
		return false
	}
	for k, v := range n.Args {
		if o.Args[k] != v {
			return false
		}
	}
	return true
}

type skillPart struct {
	Name    string            `json:"name"`
	Source  string            `json:"source"`
	Written map[string]string `json:"written"`
}

type hookPart struct {
	Event       string            `json:"event"`
	Matcher     *string           `json:"matcher"`
	Command     string            `json:"command"`
	Written     map[string]string `json:"written"`
	Preexisting []string          `json:"preexisting"`
}

type serverPart struct {
	Name   string   `json:"name"`
	Agents []string `json:"agents"`
}

type bundlePlugin struct {
	Name      string       `json:"name"`
	Source    string       `json:"source"`
	Pick      *string      `json:"pick"`
	Agents    []string     `json:"agents"`
	Off       bool         `json:"off"`
	Skills    []skillPart  `json:"skills"`
	Subagents []string     `json:"subagents"`
	Hooks     []hookPart   `json:"hooks"`
	Servers   []serverPart `json:"servers"`
	Left      []Note       `json:"left"`
}

func (p *bundlePlugin) fill() {
	for _, l := range []*[]string{&p.Agents, &p.Subagents} {
		if *l == nil {
			*l = []string{}
		}
	}
	for i := range p.Skills {
		if p.Skills[i].Written == nil {
			p.Skills[i].Written = map[string]string{}
		}
	}
	for i := range p.Hooks {
		if p.Hooks[i].Written == nil {
			p.Hooks[i].Written = map[string]string{}
		}
		if p.Hooks[i].Preexisting == nil {
			p.Hooks[i].Preexisting = []string{}
		}
	}
	for i := range p.Servers {
		if p.Servers[i].Agents == nil {
			p.Servers[i].Agents = []string{}
		}
	}
	if p.Skills == nil {
		p.Skills = []skillPart{}
	}
	if p.Hooks == nil {
		p.Hooks = []hookPart{}
	}
	if p.Servers == nil {
		p.Servers = []serverPart{}
	}
	if p.Left == nil {
		p.Left = []Note{}
	}
}

type PluginView struct {
	Name           string   `json:"name"`
	Source         string   `json:"source"`
	Scope          *string  `json:"scope"`
	ProjectPath    *string  `json:"project_path"`
	CanOperate     bool     `json:"can_operate"`
	OperationError *string  `json:"operation_error"`
	Pick           *string  `json:"pick"`
	Agents         []string `json:"agents"`
	On             bool     `json:"on"`
	Skills         []string `json:"skills"`
	Subagents      []string `json:"subagents"`
	Hooks          []string `json:"hooks"`
	Servers        []string `json:"servers"`
	Left           []Note   `json:"left"`
	External       bool     `json:"external"`
	Version        string   `json:"version"`
}

type PluginViewList struct {
	Plugins  []PluginView `json:"plugins"`
	Warnings []Note       `json:"warnings"`
}

type PluginCandidate struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Version     string  `json:"version"`
	Rel         string  `json:"rel"`
	Repository  *string `json:"repository"`
	Installed   bool    `json:"installed"`
}

type BundleUpdateInfo struct {
	Name            string  `json:"name"`
	Installed       string  `json:"installed"`
	Latest          *string `json:"latest"`
	UpdateAvailable bool    `json:"update_available"`
}

func viewOf(p bundlePlugin) PluginView {
	v := PluginView{Name: p.Name, Source: p.Source, CanOperate: true, Pick: p.Pick, Agents: p.Agents, On: !p.Off,
		Skills: []string{}, Subagents: p.Subagents, Hooks: []string{}, Servers: []string{}, Left: p.Left}
	for _, s := range p.Skills {
		v.Skills = append(v.Skills, s.Name)
	}
	for _, h := range p.Hooks {
		v.Hooks = append(v.Hooks, h.Event+": "+h.Command)
	}
	for _, s := range p.Servers {
		v.Servers = append(v.Servers, s.Name)
	}
	if dir, err := pluginDir(p.Name); err == nil {
		v.Version = pluginVersion(dir)
	}
	return v
}

func viewList(rows []bundlePlugin, warnings []Note) *PluginViewList {
	out := &PluginViewList{[]PluginView{}, warnings}
	for _, p := range rows {
		out.Plugins = append(out.Plugins, viewOf(p))
	}
	if out.Warnings == nil {
		out.Warnings = []Note{}
	}
	return out
}

func pluginVersion(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json"))
	if err != nil {
		return ""
	}
	var v map[string]any
	_ = json.Unmarshal(b, &v)
	s, _ := v["version"].(string)
	return s
}

func versionIsNewer(latest, installed string) bool {
	if latest == "" || installed == "" || latest == installed {
		return false
	}
	nums := func(s string) (out []uint64, ok bool) {
		for _, p := range strings.Split(s, ".") {
			n, err := strconv.ParseUint(p, 10, 64)
			if err != nil {
				return nil, false
			}
			out = append(out, n)
		}
		return out, true
	}
	a, ok1 := nums(latest)
	b, ok2 := nums(installed)
	if !ok1 || !ok2 {
		return true
	}
	n := max(len(a), len(b))
	a, b = append(a, make([]uint64, n-len(a))...), append(b, make([]uint64, n-len(b))...)
	return slices.Compare(a, b) > 0
}

func loadBundles(d *db.DB) []bundlePlugin {
	var rows []bundlePlugin
	if !getSetting(d, "global", bundleKey, &rows) {
		return []bundlePlugin{}
	}
	for i := range rows {
		if rows[i].Agents == nil {
			return []bundlePlugin{}
		}
		rows[i].fill()
	}
	return rows
}

func saveBundles(d *db.DB, rows []bundlePlugin) error {
	if rows == nil {
		rows = []bundlePlugin{}
	}
	return setSetting(d, "global", bundleKey, rows)
}

func pluginDir(name string) (string, error)  { return homeFile(".aidog", "plugins", name) }
func pluginData(name string) (string, error) { return homeFile(".aidog", "plugin-data", name) }

func copyTree(src, dst string) error {
	if err := os.MkdirAll(dst, 0o777); err != nil {
		return errors.New(osErr(err))
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return errors.New(osErr(err))
	}
	for _, e := range entries {
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		st, err := os.Lstat(from)
		switch {
		case err != nil:
			return errors.New(osErr(err))
		case st.Mode()&fs.ModeSymlink != 0:
			return errors.New("plugin source contains symlink: " + from)
		case st.IsDir():
			if err := copyTree(from, to); err != nil {
				return err
			}
		case st.Mode().IsRegular():
			b, err := os.ReadFile(from)
			if err == nil {
				err = os.WriteFile(to, b, st.Mode().Perm())
			}
			if err == nil {
				err = os.Chmod(to, st.Mode().Perm())
			}
			if err != nil {
				return fmt.Errorf("copy %s: %s", from, osErr(err))
			}
		}
	}
	return nil
}

func removeOwnedTree(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.New(osErr(err))
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			if err := removeOwnedTree(p); err != nil {
				return err
			}
		} else if err := os.Remove(p); err != nil {
			return fmt.Errorf("remove %s: %s", p, osErr(err))
		}
	}
	if err := os.Remove(dir); err != nil {
		return fmt.Errorf("remove %s: %s", dir, osErr(err))
	}
	return nil
}

func removeLibraryDir(name string) error {
	root, err := homeFile(".aidog", "plugins")
	if err != nil {
		return err
	}
	dir := filepath.Join(root, name)
	if !exists(dir) {
		return nil
	}
	if root, err = canonicalize(root); err != nil {
		return err
	}
	if dir, err = canonicalize(dir); err != nil {
		return err
	}
	if filepath.Dir(dir) != root {
		return errors.New("refuse to delete outside library: " + dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove %s: %s", dir, osErr(err))
	}
	return nil
}

func hexSha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// treeHash is the fingerprint of an installed skill folder.
func treeHash(root string) (string, error) {
	var buf []byte
	var walk func(string) error
	walk = func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return errors.New(osErr(err))
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			switch {
			case e.Type()&fs.ModeSymlink != 0:
				return errors.New("skill contains symlink: " + p)
			case e.IsDir():
				if err := walk(p); err != nil {
					return err
				}
			case e.Type().IsRegular():
				b, err := os.ReadFile(p)
				if err != nil {
					return errors.New(osErr(err))
				}
				rel, _ := filepath.Rel(root, p)
				buf = append(append(append(append(buf, lossy([]byte(rel))...), 0), b...), 0)
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return "", err
	}
	return hexSha(buf), nil
}

func resolveVars(s, root, data string) string {
	root, data = strings.ReplaceAll(root, `\`, "/"), strings.ReplaceAll(data, `\`, "/")
	for _, v := range []struct{ name, value string }{{"CLAUDE_PLUGIN_ROOT", root}, {"CLAUDE_PLUGIN_DATA", data}} {
		for _, form := range []string{"${" + v.name + "}", "$" + v.name, "%" + v.name + "%"} {
			s = strings.ReplaceAll(s, form, v.value)
		}
	}
	return s
}

func resolveHook(command, root, data string) string {
	s := resolveVars(command, root, data)
	for _, v := range []struct{ name, path string }{{"CLAUDE_PLUGIN_ROOT", root}, {"CLAUDE_PLUGIN_DATA", data}} {
		p := strings.ReplaceAll(v.path, `\`, "/")
		s = strings.ReplaceAll(s, "process.env."+v.name, "'"+strings.ReplaceAll(p, "'", `\'`)+"'")
	}
	return s
}

func readJSONFile(path string) (any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %s", path, osErr(err))
	}
	v, err := extconf.Parse([]byte(strings.TrimLeft(string(b), "\ufeff")))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return v, nil
}

func marketplace(root string) ([]PluginCandidate, error) {
	path := filepath.Join(root, ".claude-plugin", "marketplace.json")
	if !exists(path) {
		path = filepath.Join(root, "marketplace.json")
	}
	if !exists(path) {
		return nil, errors.New("marketplace.json not found in " + root)
	}
	v, err := readJSONFile(path)
	if err != nil {
		return nil, err
	}
	out := []PluginCandidate{}
	for _, p := range list(field(v, "plugins")) {
		c := PluginCandidate{Name: text(field(p, "name")), Description: text(field(p, "description")), Version: text(field(p, "version"))}
		switch src := field(p, "source").(type) {
		case string:
			for strings.HasPrefix(src, "./") {
				src = src[2:]
			}
			c.Rel = src
		case *extconf.Object:
			c.Rel = text(src.Get("path"))
			for strings.HasPrefix(c.Rel, "./") {
				c.Rel = c.Rel[2:]
			}
			switch repo := text(src.Get("repo")); {
			case repo == "":
			case text(src.Get("source")) == "github" && !strings.HasPrefix(repo, "http"):
				url := "https://github.com/" + repo + ".git"
				c.Repository = &url
			case text(src.Get("source")) == "github" || text(src.Get("source")) == "git":
				c.Repository = &repo
			}
		}
		if c.Name == "" || c.Rel == "" && c.Repository == nil || filepath.IsAbs(c.Rel) || slices.Contains(strings.Split(c.Rel, "/"), "..") {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// pluginName is the slug, description and version of a plugin folder.
func pluginName(path, hint string) (name, description, version string, err error) {
	var v any = extconf.NewObject()
	if p := filepath.Join(path, ".claude-plugin", "plugin.json"); exists(p) {
		if v, err = readJSONFile(p); err != nil {
			return
		}
	}
	raw, ok := field(v, "name").(string)
	if !ok {
		raw = hint
	}
	if name = slug(raw); name == "" {
		err = errors.New("plugin name is empty")
	}
	return name, text(field(v, "description")), text(field(v, "version")), err
}

func candidates(root string, installed []bundlePlugin) ([]PluginCandidate, error) {
	has := func(n string) bool {
		return slices.ContainsFunc(installed, func(p bundlePlugin) bool { return p.Name == n })
	}
	if exists(filepath.Join(root, ".claude-plugin", "marketplace.json")) || exists(filepath.Join(root, "marketplace.json")) {
		c, err := marketplace(root)
		for i := range c {
			c[i].Installed = has(c[i].Name)
		}
		return c, err
	}
	if !slices.ContainsFunc([]string{".claude-plugin/plugin.json", "skills", "agents", ".mcp.json", "hooks/hooks.json"},
		func(p string) bool { return exists(filepath.Join(root, p)) }) {
		return nil, errors.New("no Claude plugin in " + root)
	}
	name, description, version, err := pluginName(root, filepath.Base(root))
	if err != nil {
		return nil, err
	}
	return []PluginCandidate{{Name: name, Description: description, Version: version, Installed: has(name)}}, nil
}

// stagePlugin is a local folder or marketplace.json, or a shallow clone removed by done.
func stagePlugin(source string) (root string, done func(), err error) {
	done = func() {}
	if isDir(source) {
		return source, done, nil
	}
	if isFile(source) {
		if filepath.Ext(source) != ".json" {
			return "", done, errors.New("source is not a folder or marketplace.json: " + source)
		}
		root = filepath.Dir(source)
		if filepath.Base(root) == ".claude-plugin" {
			root = filepath.Dir(root)
		}
		return root, done, nil
	}
	if trimSpace(source) == "" || strings.HasPrefix(source, "-") || strings.HasPrefix(source, "ext::") || strings.HasPrefix(source, "file::") {
		return "", done, errors.New("invalid git source")
	}
	base, err := homeFile(".aidog", "tmp")
	if err != nil {
		return "", done, err
	}
	if err := os.MkdirAll(base, 0o777); err != nil {
		return "", done, errors.New(osErr(err))
	}
	tmp, err := os.MkdirTemp(base, "plugin-source-")
	if err != nil {
		return "", done, errors.New(osErr(err))
	}
	done = func() { os.RemoveAll(tmp) }
	dest := filepath.Join(tmp, "repo")
	r := spawn(cmdSpec{name: "git", args: []string{"-c", "protocol.ext.allow=never", "clone", "--depth", "1", "--", source, dest}})
	if r.err != nil {
		done()
		return "", done, errors.New("git clone: " + osErr(r.err))
	}
	if !r.ok {
		done()
		return "", done, errors.New("git clone failed: " + trimSpace(r.stderr))
	}
	return dest, done, nil
}

func skillEntries(root string) (out []string) {
	entries, _ := os.ReadDir(filepath.Join(root, "skills"))
	for _, e := range entries {
		p := filepath.Join(root, "skills", e.Name())
		if isDir(p) && isFile(filepath.Join(p, "SKILL.md")) {
			out = append(out, p)
		}
	}
	return out
}

// freeName is base, plugin-base or plugin-base-N, the first not taken.
func freeName(base, plugin string, taken func(string) bool) string {
	if !taken(base) {
		return base
	}
	name := plugin + "-" + base
	for i := 2; taken(name); i++ {
		name = plugin + "-" + base + "-" + strconv.Itoa(i)
	}
	return name
}

func chooseServerName(d *db.DB, base, plugin string) (string, error) {
	var failure error
	name := freeName(base, plugin, func(n string) bool {
		row, err := getServer(d, n)
		if err != nil {
			failure = err
			return false
		}
		return row != nil || len(agentsWithEntry(n)) > 0
	})
	return name, failure
}

func skillsDir(agent string) (string, error) {
	dirs, err := resolveDirs()
	if agent == "codex" {
		return filepath.Join(dirs.codex, "skills"), err
	}
	return filepath.Join(dirs.claude, "skills"), err
}

func unsupportedParts(root string) ([]Note, error) {
	var manifest any = extconf.NewObject()
	var err error
	if p := filepath.Join(root, ".claude-plugin", "plugin.json"); exists(p) {
		if manifest, err = readJSONFile(p); err != nil {
			return nil, err
		}
	}
	has := func(k string) bool { o := object(manifest); return o != nil && o.Has(k) }
	left := []Note{}
	if isDir(filepath.Join(root, "commands")) || has("commands") {
		left = append(left, note("commands"))
	}
	if has("lspServers") || has("lsp") {
		left = append(left, note("lsp"))
	}
	for _, k := range []string{"agents", "hooks", "mcpServers", "outputStyles"} {
		if has(k) {
			left = append(left, note("manifest_parts", "key", k))
		}
	}
	if p := filepath.Join(root, "hooks", "hooks.json"); exists(p) {
		v, err := readJSONFile(p)
		if err != nil {
			return nil, err
		}
		if hooks := object(field(v, "hooks")); hooks != nil {
			for _, event := range hooks.Keys() {
				for _, g := range list(hooks.Get(event)) {
					for _, h := range list(field(g, "hooks")) {
						if t, ok := field(h, "type").(string); ok && t != "command" {
							left = append(left, note("hook_type", "event", event))
						}
					}
				}
			}
		}
	}
	return left, nil
}

type mcpEntry struct {
	name  string
	entry *extconf.Object
}

func mcpServerList(v any) ([]mcpEntry, error) {
	m := object(field(v, "mcpServers"))
	if m == nil {
		m = object(v)
	}
	if m == nil {
		return nil, errors.New(".mcp.json is not an object")
	}
	var out []mcpEntry
	for _, n := range m.Keys() {
		if e := object(m.Get(n)); e != nil {
			out = append(out, mcpEntry{n, e})
		}
	}
	return out, nil
}

type pluginHook struct {
	event   string
	matcher *string
	command string
}

func readPluginHooks(root string) (out []pluginHook, err error) {
	path := filepath.Join(root, "hooks", "hooks.json")
	if !exists(path) {
		return nil, nil
	}
	v, err := readJSONFile(path)
	if err != nil {
		return nil, err
	}
	hooks := object(field(v, "hooks"))
	if hooks == nil {
		return nil, nil
	}
	for _, event := range hooks.Keys() {
		for _, g := range list(hooks.Get(event)) {
			var matcher *string
			if m, ok := field(g, "matcher").(string); ok {
				matcher = &m
			}
			for _, h := range list(field(g, "hooks")) {
				if t, ok := field(h, "type").(string); ok && t != "command" {
					continue
				}
				if c, ok := field(h, "command").(string); ok {
					out = append(out, pluginHook{event, matcher, c})
				}
			}
		}
	}
	return out, nil
}

// codexHook is the matcher Codex can express for a hook, false when it cannot.
func codexHook(event string, matcher *string) (*string, bool) {
	all := matcher == nil || trimSpace(*matcher) == "" || trimSpace(*matcher) == "*"
	tool := event == "PreToolUse" || event == "PostToolUse"
	if !tool && event != "Stop" && event != "UserPromptSubmit" && event != "SessionStart" {
		return nil, false
	}
	if all {
		return nil, true
	}
	if !tool {
		return nil, false
	}
	set := strings.Split(*matcher, "|")
	for i := range set {
		set[i] = trimSpace(set[i])
	}
	slices.Sort(set)
	var m string
	switch strings.Join(set, "|") {
	case "Bash":
		m = "Bash"
	case "Edit|Write", "Edit|MultiEdit|Write":
		m = "apply_patch"
	default:
		return nil, false
	}
	return &m, true
}

// groupIndex finds the group holding only this command (with the recorded hash when given).
func groupIndex(cfg any, event, command, hash string) (int, []any) {
	groups := list(field(field(cfg, "hooks"), event))
	return slices.IndexFunc(groups, func(g any) bool {
		items := list(field(g, "hooks"))
		return len(items) == 1 && field(items[0], "command") == command && (hash == "" || hexSha([]byte(extconf.Compact(g))) == hash)
	}), groups
}

func syncHooksValue(cfg any, p *bundlePlugin, agent string, enabled bool, warnings *[]Note) error {
	for i := range p.Hooks {
		h := &p.Hooks[i]
		matcher := h.Matcher
		if agent == "codex" {
			m, ok := codexHook(h.Event, h.Matcher)
			if !ok {
				continue
			}
			matcher = m
		}
		existed := slices.Contains(h.Preexisting, agent)
		expected, written := h.Written[agent]
		switch {
		case enabled && existed:
		case enabled && written:
			if at, groups := groupIndex(cfg, h.Event, h.Command, ""); at >= 0 && hexSha([]byte(extconf.Compact(groups[at]))) == expected {
				continue
			}
			h.Preexisting = append(h.Preexisting, agent)
			delete(h.Written, agent)
			*warnings = append(*warnings, note("hook_modified", "command", h.Command))
		case enabled:
			if hasHook(cfg, h.Event, h.Command) {
				h.Preexisting = append(h.Preexisting, agent)
				continue
			}
			m := ""
			if matcher != nil {
				m = *matcher
			}
			if err := addHook(cfg, h.Event, m, h.Command, matcher != nil); err != nil {
				return err
			}
			if at, groups := groupIndex(cfg, h.Event, h.Command, ""); at >= 0 {
				h.Written[agent] = hexSha([]byte(extconf.Compact(groups[at])))
			}
		case !existed && written:
			at, groups := groupIndex(cfg, h.Event, h.Command, expected)
			if at < 0 {
				*warnings = append(*warnings, note("hook_modified", "command", h.Command))
				continue
			}
			hooks := object(field(cfg, "hooks"))
			if rest := slices.Delete(slices.Clone(groups), at, at+1); len(rest) == 0 {
				hooks.Del(h.Event)
			} else {
				hooks.Set(h.Event, rest)
			}
			delete(h.Written, agent)
		}
	}
	return nil
}

func syncHooks(d *db.DB, p *bundlePlugin, warnings *[]Note) error {
	if len(p.Hooks) == 0 {
		return nil
	}
	on := func(a string) bool { return !p.Off && slices.Contains(p.Agents, a) }
	claude := loadClaudeCfg(d)
	before := extconf.Compact(claude)
	if err := syncHooksValue(claude, p, "claude-code", on("claude-code"), warnings); err != nil {
		return err
	}
	if extconf.Compact(claude) != before {
		if err := storeClaudeCfg(d, claude); err != nil {
			return err
		}
	}
	if !on("codex") && !slices.ContainsFunc(p.Hooks, func(h hookPart) bool { _, ok := h.Written["codex"]; return ok }) {
		return nil
	}
	dirs, err := resolveDirs()
	if err != nil {
		return err
	}
	path := filepath.Join(dirs.codex, "hooks.json")
	var codex any = extconf.NewObject()
	if b, err := os.ReadFile(path); err == nil {
		if codex, err = extconf.Parse(b); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errors.New(osErr(err))
	}
	before = extconf.Compact(codex)
	if err := syncHooksValue(codex, p, "codex", on("codex"), warnings); err != nil {
		return err
	}
	if extconf.Compact(codex) != before {
		if err := os.MkdirAll(dirs.codex, 0o777); err != nil {
			return errors.New(osErr(err))
		}
		if err := os.WriteFile(path, []byte(extconf.Pretty(codex)), 0o666); err != nil {
			return fmt.Errorf("write %s: %s", path, osErr(err))
		}
	}
	return nil
}

// syncParts brings every part of one bundle in line with its switch and agents.
func syncParts(d *db.DB, p *bundlePlugin, warnings *[]Note) error {
	on := !p.Off
	dirs, err := resolveDirs()
	if err != nil {
		return err
	}
	subs := loadSubagents(d)
	for i := range subs {
		s := &subs[i]
		if s.Bundle == nil || *s.Bundle != p.Name {
			continue
		}
		s.Agents = []string{}
		if on {
			s.Agents = slices.Clone(p.Agents)
		}
		for _, e := range syncSubagent(s, dirs) {
			*warnings = append(*warnings, note("subagent_error", "name", s.Name, "error", e))
		}
	}
	if err := storeSubagents(d, subs); err != nil {
		return err
	}
	root, err := pluginDir(p.Name)
	if err != nil {
		return err
	}
	data, err := pluginData(p.Name)
	if err != nil {
		return err
	}
	for i := range p.Skills {
		skill := &p.Skills[i]
		for _, agent := range bundleAgents {
			dir, err := skillsDir(agent)
			if err != nil {
				return err
			}
			target := filepath.Join(dir, skill.Name)
			current := ""
			if exists(target) {
				current, _ = treeHash(target)
			}
			expected, written := skill.Written[agent]
			switch {
			case on && slices.Contains(p.Agents, agent):
				if current != "" {
					if !written || current != expected {
						*warnings = append(*warnings, note("skill_modified", "name", skill.Name, "agent", agent))
					}
					continue
				}
				if err := copyTree(filepath.Join(root, "skills", skill.Source), target); err != nil {
					return err
				}
				md := filepath.Join(target, "SKILL.md")
				b, err := os.ReadFile(md)
				if err != nil {
					return errors.New(osErr(err))
				}
				if err := os.WriteFile(md, []byte(resolveVars(string(b), root, data)), 0o666); err != nil {
					return errors.New(osErr(err))
				}
				if skill.Written[agent], err = treeHash(target); err != nil {
					return err
				}
			case written:
				if current == expected {
					if err := removeOwnedTree(target); err != nil {
						return err
					}
					delete(skill.Written, agent)
				} else if current != "" {
					*warnings = append(*warnings, note("skill_modified", "name", skill.Name, "agent", agent))
				}
			}
		}
	}
	if err := syncHooks(d, p, warnings); err != nil {
		return err
	}
	for _, s := range p.Servers {
		for _, agent := range bundleAgents {
			if err := McpSetAgent(d, s.Name, agent, on && slices.Contains(p.Agents, agent)); err != nil {
				*warnings = append(*warnings, note("mcp_error", "name", s.Name, "agent", agent, "error", err.Error()))
			}
		}
	}
	return nil
}

func removeParts(d *db.DB, p *bundlePlugin) error {
	subs := slices.DeleteFunc(loadSubagents(d), func(s Subagent) bool { return s.Bundle != nil && *s.Bundle == p.Name })
	if err := storeSubagents(d, subs); err != nil {
		return err
	}
	for _, s := range p.Servers {
		if err := McpDelete(d, s.Name); err != nil {
			return err
		}
	}
	return nil
}

// distribute splits the freshly copied folder into its parts and switches them on.
func distribute(d *db.DB, p *bundlePlugin, dest string, warnings *[]Note) error {
	name := p.Name
	data, err := pluginData(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(data, 0o777); err != nil {
		return errors.New(osErr(err))
	}
	if p.Left, err = unsupportedParts(dest); err != nil {
		return err
	}
	for _, sdir := range skillEntries(dest) {
		source := filepath.Base(sdir)
		target := freeName(source, name, func(n string) bool {
			return slices.ContainsFunc(bundleAgents, func(a string) bool {
				dir, err := skillsDir(a)
				return err == nil && exists(filepath.Join(dir, n))
			})
		})
		p.Skills = append(p.Skills, skillPart{target, source, map[string]string{}})
	}
	dirs, err := resolveDirs()
	if err != nil {
		return err
	}
	subs := loadSubagents(d)
	agentsDir := filepath.Join(dest, "agents")
	entries, _ := os.ReadDir(agentsDir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".md" || e.Name() == ".md" {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".md")
		for _, c := range scanSubagents(agentsDir) {
			if c.Name != stem {
				continue
			}
			assigned := freeName(c.Name, name, func(n string) bool {
				return slices.ContainsFunc(subs, func(s Subagent) bool { return s.Name == n })
			})
			s := Subagent{Name: assigned, Description: c.Description, Prompt: resolveVars(c.Prompt, dest, data), Agents: slices.Clone(p.Agents), Bundle: &name}
			s.fill()
			syncSubagent(&s, dirs)
			p.Subagents = append(p.Subagents, assigned)
			subs = append(subs, s)
		}
	}
	if err := storeSubagents(d, subs); err != nil {
		return err
	}
	hooks, err := readPluginHooks(dest)
	if err != nil {
		return err
	}
	for _, h := range hooks {
		p.Hooks = append(p.Hooks, hookPart{h.event, h.matcher, resolveHook(h.command, dest, data), map[string]string{}, []string{}})
	}
	for _, h := range p.Hooks {
		n := note("hook_claude_only", "event", h.Event)
		if _, ok := codexHook(h.Event, h.Matcher); !ok && !slices.ContainsFunc(p.Left, n.equal) {
			p.Left = append(p.Left, n)
		}
	}
	if file := filepath.Join(dest, ".mcp.json"); exists(file) {
		v, err := readJSONFile(file)
		if err != nil {
			return err
		}
		servers, err := mcpServerList(v)
		if err != nil {
			return err
		}
		for _, s := range servers {
			transport := "stdio"
			switch t, ok := s.entry.Get("type").(string); {
			case !ok:
				if _, url := s.entry.Get("url").(string); url {
					transport = "http"
				}
			case t == "sse":
				transport = "sse"
			case t == "http" || t == "streamable-http":
				transport = "http"
			case t != "stdio":
				p.Left = append(p.Left, note("mcp_transport", "name", s.name, "transport", t))
				continue
			}
			server, err := chooseServerName(d, s.name, name)
			if err != nil {
				return err
			}
			strMap := func(key string) map[string]string {
				out := map[string]string{}
				if o := object(s.entry.Get(key)); o != nil {
					for _, k := range o.Keys() {
						if x, ok := o.Get(k).(string); ok {
							out[k] = resolveVars(x, dest, data)
						}
					}
				}
				return out
			}
			env := strMap("env")
			env["CLAUDE_PLUGIN_ROOT"], env["CLAUDE_PLUGIN_DATA"] = dest, data
			args := []string{}
			for _, a := range stringsOf(s.entry.Get("args")) {
				args = append(args, resolveVars(a, dest, data))
			}
			if _, err := McpAdd(d, McpPayload{Name: server, Transport: transport, Command: resolveVars(text(s.entry.Get("command")), dest, data),
				Args: args, Env: env, URL: resolveVars(text(s.entry.Get("url")), dest, data), Headers: strMap("headers")}); err != nil {
				return err
			}
			p.Servers = append(p.Servers, serverPart{server, slices.Clone(p.Agents)})
			for _, agent := range bundleAgents {
				if err := MarkBundleEntry(d, server, agent, name); err != nil {
					return err
				}
			}
		}
	}
	return syncParts(d, p, warnings)
}

func clonePlugin(p bundlePlugin) bundlePlugin {
	var c bundlePlugin
	_ = json.Unmarshal([]byte(jsonText(p)), &c)
	c.fill()
	return c
}

func installOne(d *db.DB, plugins *[]bundlePlugin, c PluginCandidate, staged, source string, many bool, agents []string, warnings *[]Note) error {
	root := staged
	if c.Repository != nil {
		r, done, err := stagePlugin(*c.Repository)
		if err != nil {
			return err
		}
		defer done()
		root = r
	}
	if c.Rel != "" {
		root = filepath.Join(root, c.Rel)
	}
	name, _, _, err := pluginName(root, c.Name)
	if err != nil {
		return err
	}
	dest, err := pluginDir(name)
	if err != nil {
		return err
	}
	index := func() int {
		return slices.IndexFunc(*plugins, func(p bundlePlugin) bool { return p.Name == name })
	}
	old := index()
	if exists(dest) && old < 0 {
		return errors.New("plugin folder already exists: " + dest)
	}
	library := filepath.Dir(dest)
	if err := os.MkdirAll(library, 0o777); err != nil {
		return errors.New(osErr(err))
	}
	work, err := os.MkdirTemp(library, "plugin-install-")
	if err != nil {
		return errors.New(osErr(err))
	}
	defer os.RemoveAll(work)
	copied := filepath.Join(work, "bundle")
	if err := copyTree(root, copied); err != nil {
		return err
	}
	if _, _, _, err := pluginName(copied, c.Name); err != nil {
		return err
	}
	if _, err := readPluginHooks(copied); err != nil {
		return err
	}
	if f := filepath.Join(copied, ".mcp.json"); exists(f) {
		v, err := readJSONFile(f)
		if err != nil {
			return err
		}
		if _, err := mcpServerList(v); err != nil {
			return err
		}
	}
	var p bundlePlugin
	if old >= 0 {
		previous := clonePlugin((*plugins)[old])
		previous.Off = true
		withdrawn := syncParts(d, &previous, warnings)
		if withdrawn == nil {
			withdrawn = removeParts(d, &previous)
		}
		if withdrawn == nil {
			previous.Subagents, previous.Servers = []string{}, []serverPart{}
		}
		previous.Off = (*plugins)[old].Off
		(*plugins)[old] = previous
		if err := saveBundles(d, *plugins); err != nil {
			return err
		}
		if withdrawn != nil {
			return withdrawn
		}
		p = clonePlugin(previous)
	}
	backup := filepath.Join(work, "old")
	if exists(dest) {
		if err := os.Rename(dest, backup); err != nil {
			return errors.New("stage old plugin: " + osErr(err))
		}
	}
	restore := func() {
		if exists(backup) {
			_ = os.Rename(backup, dest)
		}
	}
	if err := os.Rename(copied, dest); err != nil {
		restore()
		return errors.New("replace plugin folder: " + osErr(err))
	}
	p.Name, p.Source, p.Pick = name, source, nil
	if many {
		p.Pick = &c.Name
	}
	if len(p.Agents) == 0 {
		for _, a := range agents {
			if slices.Contains(bundleAgents, a) {
				p.Agents = append(p.Agents, a)
			}
		}
	}
	p.Skills, p.Subagents, p.Hooks, p.Servers = nil, nil, nil, nil
	p.fill()
	if err := distribute(d, &p, dest, warnings); err != nil {
		undo := clonePlugin(p)
		undo.Off = true
		_ = syncParts(d, &undo, &[]Note{})
		_ = removeParts(d, &undo)
		_ = removeLibraryDir(name)
		restore()
		return err
	}
	if i := index(); i >= 0 {
		*plugins = slices.Delete(*plugins, i, i+1)
	}
	*plugins = append(*plugins, p)
	return saveBundles(d, *plugins)
}

// BundleInstall installs the selected plugins of a source; selected nil means all.
func BundleInstall(d *db.DB, source string, agents []string, selected *[]string) (*PluginViewList, error) {
	source = trimSpace(source)
	staged, done, err := stagePlugin(source)
	if err != nil {
		return nil, err
	}
	defer done()
	plugins := loadBundles(d)
	found, err := candidates(staged, plugins)
	if err != nil {
		return nil, err
	}
	picked := []PluginCandidate{}
	for _, c := range found {
		if selected == nil || slices.Contains(*selected, c.Name) {
			picked = append(picked, c)
		}
	}
	if len(picked) == 0 {
		return nil, errors.New("no plugin selected")
	}
	warnings := []Note{}
	for _, c := range picked {
		if err := installOne(d, &plugins, c, staged, source, len(found) > 1, agents, &warnings); err != nil {
			return nil, err
		}
	}
	return viewList(plugins, warnings), nil
}

func BundleProbe(d *db.DB, source string) ([]PluginCandidate, error) {
	root, done, err := stagePlugin(trimSpace(source))
	if err != nil {
		return nil, err
	}
	defer done()
	return candidates(root, loadBundles(d))
}

// listWithNative adds Claude Code's own plugins to the bundles.
func listWithNative(d *db.DB) *PluginViewList {
	out := viewList(loadBundles(d), nil)
	native, err := nativePlugins()
	if err != nil {
		out.Warnings = append(out.Warnings, note("native_list_unavailable", "error", err.Error()))
	}
	for _, p := range native {
		v := PluginView{Name: p.id, Source: p.installPath, Scope: &p.scope, ProjectPath: p.project, CanOperate: p.canOperate,
			Agents: []string{"claude-code"}, On: p.enabled, Skills: []string{}, Subagents: []string{}, Hooks: []string{},
			Servers: []string{}, Left: []Note{}, External: true, Version: p.version}
		if !p.canOperate {
			e := "plugins.nativeProjectUnavailable"
			v.OperationError = &e
		}
		out.Plugins = append(out.Plugins, v)
	}
	return out
}

func BundleList(d *db.DB) *PluginViewList {
	watch := ensurePluginWatcher(cwd())
	out := listWithNative(d)
	if watch != nil {
		out.Warnings = append(out.Warnings, note("native_watch_unavailable", "error", watch.Error()))
	}
	return out
}

// editBundle changes one installed bundle and syncs it; nil when there is none of that name.
func editBundle(d *db.DB, name string, edit func(*bundlePlugin)) (*PluginViewList, error) {
	rows := loadBundles(d)
	i := slices.IndexFunc(rows, func(p bundlePlugin) bool { return p.Name == name })
	if i < 0 {
		return nil, nil
	}
	edit(&rows[i])
	warnings := []Note{}
	if err := syncParts(d, &rows[i], &warnings); err != nil {
		return nil, err
	}
	if err := saveBundles(d, rows); err != nil {
		return nil, err
	}
	return viewList(rows, warnings), nil
}

func hasBundle(d *db.DB, name string) bool {
	return slices.ContainsFunc(loadBundles(d), func(p bundlePlugin) bool { return p.Name == name })
}

func BundleSet(d *db.DB, name string, on bool) (*PluginViewList, error) {
	if hasBundle(d, name) {
		return editBundle(d, name, func(p *bundlePlugin) { p.Off = !on })
	}
	verb := "disable"
	if on {
		verb = "enable"
	}
	if err := nativeDo(verb, name); err != nil {
		return nil, err
	}
	return listWithNative(d), nil
}

func BundleSetAgents(d *db.DB, name string, agents []string) (*PluginViewList, error) {
	v, err := editBundle(d, name, func(p *bundlePlugin) {
		p.Agents = []string{}
		for _, a := range agents {
			if slices.Contains(bundleAgents, a) {
				p.Agents = append(p.Agents, a)
			}
		}
	})
	if v == nil && err == nil {
		err = errors.New("no plugin called " + name)
	}
	return v, err
}

func BundleRemove(d *db.DB, name string) (*PluginViewList, error) {
	rows := loadBundles(d)
	i := slices.IndexFunc(rows, func(p bundlePlugin) bool { return p.Name == name })
	if i < 0 {
		return nil, errors.New("no plugin called " + name)
	}
	p := clonePlugin(rows[i])
	warnings := []Note{}
	p.Off = true
	if err := syncParts(d, &p, &warnings); err != nil {
		return nil, err
	}
	if err := removeParts(d, &p); err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(x bundlePlugin) bool { return x.Name == name })
	if err := saveBundles(d, rows); err != nil {
		return nil, err
	}
	if err := removeLibraryDir(name); err != nil {
		warnings = append(warnings, note("library_remove_failed", "error", err.Error()))
	}
	return viewList(rows, warnings), nil
}

func BundleUpdate(d *db.DB, name string) (*PluginViewList, error) {
	rows := loadBundles(d)
	if i := slices.IndexFunc(rows, func(p bundlePlugin) bool { return p.Name == name }); i >= 0 {
		var selected *[]string
		if rows[i].Pick != nil {
			selected = &[]string{*rows[i].Pick}
		}
		return BundleInstall(d, rows[i].Source, nil, selected)
	}
	if err := nativeDo("update", name); err != nil {
		return nil, err
	}
	return listWithNative(d), nil
}

func BundleCheckUpdates(d *db.DB) ([]BundleUpdateInfo, error) {
	out := []BundleUpdateInfo{}
	add := func(name, installed string, latest *string) {
		out = append(out, BundleUpdateInfo{name, installed, latest, latest != nil && versionIsNewer(*latest, installed)})
	}
	for _, p := range loadBundles(d) {
		installed := ""
		if dir, err := pluginDir(p.Name); err == nil {
			installed = pluginVersion(dir)
		}
		var latest *string
		if isDir(p.Source) {
			dir := p.Source
			if p.Pick != nil && exists(filepath.Join(p.Source, *p.Pick, ".claude-plugin", "plugin.json")) {
				dir = filepath.Join(p.Source, *p.Pick)
			}
			if v := pluginVersion(dir); v != "" {
				latest = &v
			}
		}
		add(p.Name, installed, latest)
	}
	claude, claudeErr := claudeDir()
	native, err := nativePlugins()
	if err != nil {
		return nil, err
	}
	for _, p := range native {
		var latest *string
		if claudeErr == nil {
			latest = marketplaceLatest(claude, p.id)
		}
		add(p.id, p.version, latest)
	}
	return out, nil
}
