package aitools

// Context compression tools: rtk, sqz and context-mode (ai_tools_cmd/context_compress.rs).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

const (
	rtkClaudeCmd = "rtk hook claude"
	rtkCodexCmd  = "rtk hook codex"
	sqzBin       = "sqz-mcp"
	compressKey  = "context_compress"
)

var sqzHooks = []struct{ event, matcher, command string }{
	{"PostToolUse", "Bash", "sqz hook claude-post"},
	{"PreCompact", "", "sqz hook precompact"},
}

var sqzSelfArgs = []string{"--transport", "stdio"}

var rtkCodexFiles = []string{"RTK.md", "hooks.json", "AGENTS.md"}

type ContextCompressStatus struct {
	RtkVersion         *string  `json:"rtk_version"`
	RtkClaude          bool     `json:"rtk_claude"`
	RtkCodex           bool     `json:"rtk_codex"`
	CodexPresent       bool     `json:"codex_present"`
	SqzVersion         *string  `json:"sqz_version"`
	SqzMcpVersion      *string  `json:"sqz_mcp_version"`
	SqzEnabled         bool     `json:"sqz_enabled"`
	SqzMissing         []string `json:"sqz_missing"`
	SqzClaude          bool     `json:"sqz_claude"`
	SqzCodex           bool     `json:"sqz_codex"`
	ContextModeVersion *string  `json:"context_mode_version"`
}

type RtkSetResult struct {
	Status      *ContextCompressStatus `json:"status"`
	ClaudeError *string                `json:"claude_error"`
	CodexError  *string                `json:"codex_error"`
}

// ── hook lists ──

func list(v any) []any { l, _ := v.([]any); return l }

func groupHas(group any, cmd string) bool {
	return slices.ContainsFunc(list(field(group, "hooks")), func(h any) bool { return text(field(h, "command")) == cmd && field(h, "command") != nil })
}

func hasHook(cfg any, event, cmd string) bool {
	return slices.ContainsFunc(list(field(field(cfg, "hooks"), event)), func(g any) bool { return groupHas(g, cmd) })
}

func addHook(cfg any, event, matcher, cmd string, hasMatcher bool) error {
	if hasHook(cfg, event, cmd) {
		return nil
	}
	root := object(cfg)
	if root == nil {
		return errors.New("config is not an object")
	}
	if !root.Has("hooks") {
		root.Set("hooks", extconf.NewObject())
	}
	hooks := object(root.Get("hooks"))
	if hooks == nil {
		return errors.New("hooks is not an object")
	}
	if !hooks.Has(event) {
		hooks.Set(event, []any{})
	}
	groups, ok := hooks.Get(event).([]any)
	if !ok {
		return fmt.Errorf("hooks.%s is not an array", event)
	}
	group := extconf.NewObject("hooks", []any{extconf.NewObject("type", "command", "command", cmd)})
	if hasMatcher {
		group.Set("matcher", matcher)
	}
	hooks.Set(event, append(groups, group))
	return nil
}

func removeHook(cfg any, event, cmd string) {
	hooks := object(field(cfg, "hooks"))
	if hooks == nil {
		return
	}
	groups, ok := hooks.Get(event).([]any)
	if !ok {
		return
	}
	before := len(groups)
	groups = slices.DeleteFunc(slices.Clone(groups), func(g any) bool {
		hs, ok := field(g, "hooks").([]any)
		if !ok {
			return false
		}
		n := len(hs)
		hs = slices.DeleteFunc(slices.Clone(hs), func(h any) bool { return field(h, "command") == cmd })
		object(g).Set("hooks", hs)
		return len(hs) == 0 && n > 0
	})
	hooks.Set(event, groups)
	if len(groups) == 0 && before > 0 {
		hooks.Del(event)
		if hooks.Len() == 0 {
			object(cfg).Del("hooks")
		}
	}
}

// ── MCP entry wrapping ──

type cmdline struct {
	cmd  string
	args []string
}

// MarshalJSON writes the pair as the Rust tuple.
func (c cmdline) MarshalJSON() ([]byte, error) { return json.Marshal([]any{c.cmd, c.args}) }

func (c *cmdline) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil || len(raw) != 2 {
		return errors.New("not a pair")
	}
	if err := json.Unmarshal(raw[0], &c.cmd); err != nil {
		return err
	}
	return json.Unmarshal(raw[1], &c.args)
}

func (c cmdline) equal(o cmdline) bool { return c.cmd == o.cmd && slices.Equal(c.args, o.args) }

type sqzLedger struct {
	Before map[string]*cmdline `json:"before"`
	After  map[string]cmdline  `json:"after"`
}

func newSqzLedger() *sqzLedger { return &sqzLedger{map[string]*cmdline{}, map[string]cmdline{}} }

func (l *sqzLedger) empty() bool { return len(l.Before) == 0 && len(l.After) == 0 }

type sqzHookLedger struct {
	Preexisting [][2]string `json:"preexisting"`
}

const (
	plain = iota
	wrapped
	selfServer
)

func dashNorm(s string) string {
	if t := strings.TrimLeft(s, "-—"); len(t) < len(s) {
		return "--" + t
	}
	return s
}

func allDashes(s string) bool { return s != "" && strings.Trim(s, "-—") == "" }

// proxyFlagsEnd is the index after "proxy" and its known flags.
func proxyFlagsEnd(args []string) int {
	i := 1
	for i < len(args) && slices.Contains([]string{"--no-desc", "--no-cache", "--lazy-tools"}, dashNorm(args[i])) {
		i++
	}
	return i
}

func kind(c cmdline) int {
	if filepath.Base(c.cmd) != sqzBin {
		return plain
	}
	if len(c.args) > 0 && c.args[0] == "proxy" {
		if i := proxyFlagsEnd(c.args); i < len(c.args) && allDashes(c.args[i]) {
			return wrapped
		}
	}
	if len(c.args) == 2 && dashNorm(c.args[0]) == sqzSelfArgs[0] && dashNorm(c.args[1]) == sqzSelfArgs[1] {
		return selfServer
	}
	return plain
}

func unwrap(args []string) (cmdline, bool) {
	i := proxyFlagsEnd(args)
	if i < len(args) && allDashes(args[i]) {
		i++
	}
	if i >= len(args) {
		return cmdline{}, false
	}
	return cmdline{args[i], append([]string{}, args[i+1:]...)}, true
}

func nextCmd(c cmdline, on bool) (cmdline, bool) {
	switch k := kind(c); {
	case k == plain && on:
		return cmdline{sqzBin, append([]string{"proxy", "--", c.cmd}, c.args...)}, true
	case k == wrapped && !on:
		return unwrap(c.args)
	}
	return cmdline{}, false
}

func (l *sqzLedger) undo(key string, c cmdline) (cmdline, bool) {
	after, ok := l.After[key]
	if !ok || !after.equal(c) || l.Before[key] == nil {
		return cmdline{}, false
	}
	return *l.Before[key], true
}

// stdio reads a command entry; typed rejects a JSON "type" that is not stdio.
func stdio(e any, typed bool) (cmdline, bool) {
	o := object(e)
	if o == nil || o.Has("url") {
		return cmdline{}, false
	}
	if t, ok := o.Get("type").(string); typed && ok && t != "stdio" {
		return cmdline{}, false
	}
	cmd, ok := o.Get("command").(string)
	if !ok {
		return cmdline{}, false
	}
	args := []string{}
	if o.Has("args") {
		raw, ok := o.Get("args").([]any)
		if !ok {
			return cmdline{}, false
		}
		for _, x := range raw {
			s, ok := x.(string)
			if !ok {
				return cmdline{}, false
			}
			args = append(args, s)
		}
	}
	return cmdline{cmd, args}, true
}

func isKind(e any, typed bool, k int) bool {
	c, ok := stdio(e, typed)
	return ok && kind(c) == k
}

func setCmd(e any, c cmdline) {
	args := make([]any, len(c.args))
	for i, a := range c.args {
		args[i] = a
	}
	object(e).Set("command", c.cmd)
	object(e).Set("args", args)
}

type serverMap struct {
	prefix string
	m      *extconf.Object
}

// claudeMaps is every mcpServers object of ~/.claude.json: the top one and each project's.
func claudeMaps(root any) (out []serverMap) {
	o := object(root)
	if o == nil {
		return nil
	}
	for _, k := range o.Keys() {
		if k == "mcpServers" {
			if m := object(o.Get(k)); m != nil {
				out = append(out, serverMap{"", m})
			}
		} else if ps := object(o.Get(k)); k == "projects" && ps != nil {
			for _, p := range ps.Keys() {
				if m := object(field(ps.Get(p), "mcpServers")); m != nil {
					out = append(out, serverMap{p + ":", m})
				}
			}
		}
	}
	return out
}

func freeSqzName(m *extconf.Object) string {
	for _, n := range []string{"sqz", "sqz-mcp", "sqz-mcp-self"} {
		if !m.Has(n) {
			return n
		}
	}
	for i := 2; ; i++ {
		if n := "sqz-mcp-self-" + strconv.Itoa(i); !m.Has(n) {
			return n
		}
	}
}

func selfEntry(typed bool) *extconf.Object {
	args := []any{sqzSelfArgs[0], sqzSelfArgs[1]}
	if typed {
		return extconf.NewObject("type", "stdio", "command", sqzBin, "args", args)
	}
	// TOML tables are written with sorted keys.
	return extconf.NewObject("args", args, "command", sqzBin)
}

// sqzWrap wraps or unwraps every entry of one server map; a nil ledger is the legacy blind unwrap.
func sqzWrap(m *extconf.Object, prefix string, typed, on bool, l *sqzLedger) (changed bool) {
	for _, n := range m.Keys() {
		e := m.Get(n)
		c, ok := stdio(e, typed)
		if !ok {
			continue
		}
		key := prefix + n
		switch {
		case on:
			next, ok := nextCmd(c, true)
			if !ok {
				continue
			}
			if l != nil {
				l.Before[key], l.After[key] = &c, next
			}
			setCmd(e, next)
			changed = true
		case l != nil:
			if old, ok := l.undo(key, c); ok {
				setCmd(e, old)
				changed = true
			}
		default:
			if next, ok := nextCmd(c, false); ok {
				setCmd(e, next)
				changed = true
			}
		}
	}
	return changed
}

// sqzSelf adds sqz's own server, or removes the ones it added.
func sqzSelf(top *extconf.Object, prefix string, typed, on bool, l *sqzLedger) (changed bool) {
	if on {
		if slices.ContainsFunc(top.Keys(), func(n string) bool { return isKind(top.Get(n), typed, selfServer) }) {
			return false
		}
		name := freeSqzName(top)
		top.Set(name, selfEntry(typed))
		if l != nil {
			if _, ok := l.Before[prefix+name]; !ok {
				l.Before[prefix+name] = nil
			}
			l.After[prefix+name] = cmdline{sqzBin, sqzSelfArgs}
		}
		return true
	}
	if l == nil {
		for _, n := range top.Keys() {
			if isKind(top.Get(n), typed, selfServer) {
				top.Del(n)
				changed = true
			}
		}
		return changed
	}
	keys := []string{}
	for k, before := range l.Before {
		if before == nil && strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		content, ok := l.After[k]
		if !ok {
			continue
		}
		matches := func(n string) bool { c, ok := stdio(top.Get(n), typed); return ok && c.equal(content) }
		name := k[strings.LastIndex(k, ":")+1:]
		if name == "" || !top.Has(name) || !matches(name) {
			i := slices.IndexFunc(top.Keys(), matches)
			if i < 0 {
				continue
			}
			name = top.Keys()[i]
		}
		top.Del(name)
		changed = true
	}
	return changed
}

func sqzApplyClaude(root any, on bool, l *sqzLedger) (bool, error) {
	o := object(root)
	if o == nil {
		return false, errors.New("~/.claude.json root is not an object")
	}
	if on {
		if !o.Has("mcpServers") {
			o.Set("mcpServers", extconf.NewObject())
		}
		if object(o.Get("mcpServers")) == nil {
			return false, errors.New("mcpServers is not an object")
		}
	}
	changed := false
	for _, s := range claudeMaps(root) {
		changed = sqzWrap(s.m, "claude:"+s.prefix, true, on, l) || changed
	}
	if top := object(o.Get("mcpServers")); top != nil {
		changed = sqzSelf(top, "claude:", true, on, l) || changed
	}
	return changed, nil
}

func sqzApplyCodex(root *extconf.Object, on bool, l *sqzLedger) (bool, error) {
	if on && !root.Has("mcp_servers") {
		root.Set("mcp_servers", extconf.NewObject())
	}
	if !root.Has("mcp_servers") {
		return false, nil
	}
	servers := object(root.Get("mcp_servers"))
	if servers == nil {
		return false, errors.New("mcp_servers is not a table")
	}
	changed := sqzWrap(servers, "codex:", false, on, l)
	return sqzSelf(servers, "codex:", false, on, l) || changed, nil
}

func sqzMissing(cfg, claude any, codex *extconf.Object) []string {
	out := []string{}
	for _, h := range sqzHooks {
		if !hasHook(cfg, h.event, h.command) {
			out = append(out, "hook:"+h.event)
		}
	}
	for _, s := range claudeMaps(claude) {
		for _, n := range s.m.Keys() {
			if isKind(s.m.Get(n), true, plain) {
				out = append(out, "wrap:claude:"+s.prefix+n)
			}
		}
	}
	hasSelf := func(m *extconf.Object, typed bool) bool {
		return m != nil && slices.ContainsFunc(m.Keys(), func(n string) bool { return isKind(m.Get(n), typed, selfServer) })
	}
	if !hasSelf(object(field(claude, "mcpServers")), true) {
		out = append(out, "self:claude")
	}
	if codex == nil {
		return append(out, "codex:unavailable")
	}
	servers := object(codex.Get("mcp_servers"))
	if servers != nil {
		for _, n := range servers.Keys() {
			if isKind(servers.Get(n), false, plain) {
				out = append(out, "wrap:codex:"+n)
			}
		}
	}
	if !hasSelf(servers, false) {
		out = append(out, "self:codex")
	}
	return out
}

// sqzResidue is what a copy of a wrapped entry leaves behind after switching off.
func sqzResidue(claude any, codex *extconf.Object, l *sqzLedger) (out []string) {
	stale := func(e any, typed bool, key string) {
		c, ok := stdio(e, typed)
		if !ok || kind(c) != wrapped {
			return
		}
		if _, ok := l.undo(key, c); ok {
			return
		}
		for _, a := range l.After {
			if a.equal(c) {
				out = append(out, "stale-wrap:"+key)
				return
			}
		}
	}
	for _, s := range claudeMaps(claude) {
		for _, n := range s.m.Keys() {
			stale(s.m.Get(n), true, "claude:"+s.prefix+n)
		}
	}
	if codex != nil {
		if servers := object(codex.Get("mcp_servers")); servers != nil {
			for _, n := range servers.Keys() {
				stale(servers.Get(n), false, "codex:"+n)
			}
		}
	}
	return out
}

func sqzClientFlags(missing []string) (bool, bool) {
	claude, codex := true, true
	for _, m := range missing {
		m = strings.TrimPrefix(m, "stale-")
		switch {
		case strings.HasPrefix(m, "hook:") || strings.Contains(m, ":claude"):
			claude = false
		case strings.Contains(m, ":codex") || strings.HasPrefix(m, "codex:"):
			codex = false
		}
	}
	return claude, codex
}

// ── files ──

// readOriginal is the file's text, nil when there is none.
func readOriginal(path string) (*string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %s", path, osErr(err))
	}
	s := string(b)
	return &s, nil
}

func blank(s *string) bool { return s == nil || trimSpace(*s) == "" }

func parseJSONText(path string, s *string) (any, error) {
	if blank(s) {
		return extconf.NewObject(), nil
	}
	v, err := extconf.Parse([]byte(*s))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return v, nil
}

func parseTOMLText(path string, s *string) (*extconf.Object, error) {
	if blank(s) {
		return extconf.NewObject(), nil
	}
	v, err := extconf.ParseTOML(*s)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return v, nil
}

func writeKeepMode(path, content string) error {
	var mode fs.FileMode
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return atomicWrite(path, content, mode)
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %s", path, osErr(err))
	}
	return nil
}

type fileUpdate struct {
	path, content string
	before        *string
}

// writeAll writes every file, putting the earlier ones back when one fails.
func writeAll(updates []fileUpdate) error {
	for i, u := range updates {
		err := writeKeepMode(u.path, u.content)
		if err == nil {
			continue
		}
		var undo []string
		for _, done := range slices.Backward(updates[:i]) {
			var e error
			if done.before != nil {
				e = writeKeepMode(done.path, *done.before)
			} else {
				e = removeIfExists(done.path)
			}
			if e != nil {
				undo = append(undo, done.path+": "+e.Error())
			}
		}
		if len(undo) > 0 {
			return fmt.Errorf("%w; rollback failed for %s", err, strings.Join(undo, "; "))
		}
		return err
	}
	return nil
}

// ── settings ──

// loadClaudeCfg is the stored Claude Code configuration, the oss preset while there is none.
func loadClaudeCfg(d *db.DB) any {
	if v, ok := extconf.GetSetting(d, "global", "claude_code"); ok {
		if o := object(v); o != nil && o.Len() > 0 {
			return o
		}
	}
	return extconf.OSSPreset()
}

func storeClaudeCfg(d *db.DB, cfg any) error {
	if err := extconf.PutSetting(d, "global", "claude_code", cfg); err != nil {
		return err
	}
	extconf.TrySync(d)
	return nil
}

// compressSetting is global/context_compress with its key order.
func compressSetting(d *db.DB) *extconf.Object {
	v, _ := extconf.GetSetting(d, "global", compressKey)
	if o := object(v); o != nil {
		return o
	}
	return extconf.NewObject()
}

func decodeMember(o *extconf.Object, key string, v any) bool {
	return o.Has(key) && json.Unmarshal([]byte(extconf.Compact(o.Get(key))), v) == nil
}

func storeMembers(d *db.DB, members ...any) error {
	o := compressSetting(d)
	for i := 0; i < len(members); i += 2 {
		v, err := extconf.Parse([]byte(jsonText(members[i+1])))
		if err != nil {
			return err
		}
		o.Set(members[i].(string), v)
	}
	return extconf.PutSetting(d, "global", compressKey, o)
}

func loadSqzLedgers(d *db.DB) (*sqzLedger, *sqzHookLedger) {
	o := compressSetting(d)
	l, h := newSqzLedger(), &sqzHookLedger{}
	var stored sqzLedger
	if decodeMember(o, "sqz_ledger", &stored) && stored.Before != nil && stored.After != nil {
		l = &stored
	}
	var hooks sqzHookLedger
	if decodeMember(o, "sqz_hooks", &hooks) {
		h = &hooks
	}
	if h.Preexisting == nil {
		h.Preexisting = [][2]string{}
	}
	return l, h
}

// ── status and switches ──

type compressPaths struct{ claudeJSON, codex string }

func resolveCompressPaths() (p compressPaths, err error) {
	if p.claudeJSON, err = homeFile(".claude.json"); err != nil {
		return p, err
	}
	p.codex, err = codexDir()
	return p, err
}

func (p compressPaths) codexConfig() string {
	if !isDir(p.codex) {
		return ""
	}
	return filepath.Join(p.codex, "config.toml")
}

// files reads ~/.claude.json and, when there is a codex home, its config.toml.
func (p compressPaths) files() (claude any, codex *extconf.Object, err error) {
	s, err := readOriginal(p.claudeJSON)
	if err != nil {
		return nil, nil, err
	}
	if claude, err = parseJSONText(p.claudeJSON, s); err != nil {
		return nil, nil, err
	}
	if path := p.codexConfig(); path != "" {
		if s, err = readOriginal(path); err != nil {
			return nil, nil, err
		}
		codex, err = parseTOMLText(path, s)
	}
	return claude, codex, err
}

func sqzApplyFiles(d *db.DB, p compressPaths, on bool) error {
	claudeBefore, err := readOriginal(p.claudeJSON)
	if err != nil {
		return err
	}
	cj, err := parseJSONText(p.claudeJSON, claudeBefore)
	if err != nil {
		return err
	}
	var cxPath string
	var cxBefore *string
	var cx *extconf.Object
	if isDir(p.codex) || on {
		cxPath = filepath.Join(p.codex, "config.toml")
		if cxBefore, err = readOriginal(cxPath); err != nil {
			return err
		}
		if cx, err = parseTOMLText(cxPath, cxBefore); err != nil {
			return err
		}
	}
	stored, _ := loadSqzLedgers(d)
	ledger := stored
	if stored.empty() && !on {
		ledger = nil // entries wrapped before there was a ledger
	}
	claudeChanged, err := sqzApplyClaude(cj, on, ledger)
	if err != nil {
		return err
	}
	codexChanged := false
	if cx != nil {
		if codexChanged, err = sqzApplyCodex(cx, on, ledger); err != nil {
			return err
		}
	}
	if on {
		if err := os.MkdirAll(p.codex, 0o777); err != nil {
			return fmt.Errorf("create %s: %s", p.codex, osErr(err))
		}
	}
	var updates []fileUpdate
	if claudeChanged {
		updates = append(updates, fileUpdate{p.claudeJSON, extconf.Pretty(cj), claudeBefore})
	}
	if codexChanged {
		content, err := extconf.TOMLDocument(cx)
		if err != nil {
			return fmt.Errorf("serialize %s: %w", cxPath, err)
		}
		updates = append(updates, fileUpdate{cxPath, content, cxBefore})
	}
	if err := writeAll(updates); err != nil {
		return err
	}
	if ledger != nil {
		_, hooks := loadSqzLedgers(d)
		return storeMembers(d, "sqz_ledger", ledger, "sqz_hooks", hooks)
	}
	return nil
}

func cliRun(c cmdSpec) (string, error) {
	c.path = runtimePath()
	r := spawn(c)
	if r.err != nil {
		return "", errors.New(c.name + ": " + osErr(r.err))
	}
	if !r.ok {
		return "", errors.New(c.name + " " + strings.Join(c.args, " ") + ": " + trimSpace(r.stdout+r.stderr))
	}
	return r.stdout + r.stderr, nil
}

func toolVersion(bin string) *string {
	out, err := cliRun(cmdSpec{name: bin, args: []string{"--version"}})
	if f := strings.Fields(out); err == nil && len(f) > 0 {
		return &f[len(f)-1]
	}
	return nil
}

func rtkCodexOn(codex string) bool {
	b, err := os.ReadFile(filepath.Join(codex, "hooks.json"))
	if err != nil {
		return false
	}
	v, err := extconf.Parse(b)
	return err == nil && hasHook(v, "PreToolUse", rtkCodexCmd)
}

func CompressStatus(d *db.DB) (*ContextCompressStatus, error) {
	p, err := resolveCompressPaths()
	if err != nil {
		return nil, err
	}
	cfg := loadClaudeCfg(d)
	cj, cx, err := p.files()
	if err != nil {
		return nil, err
	}
	missing := sqzMissing(cfg, cj, cx)
	if len(missing) > 0 {
		if l, _ := loadSqzLedgers(d); !l.empty() {
			missing = append(missing, sqzResidue(cj, cx, l)...)
		}
	}
	s := &ContextCompressStatus{RtkClaude: hasHook(cfg, "PreToolUse", rtkClaudeCmd), RtkCodex: rtkCodexOn(p.codex),
		CodexPresent: isDir(p.codex), SqzEnabled: len(missing) == 0, SqzMissing: missing}
	s.SqzClaude, s.SqzCodex = sqzClientFlags(missing)
	s.RtkVersion, s.SqzVersion = toolVersion("rtk"), toolVersion("sqz")
	s.SqzMcpVersion, s.ContextModeVersion = toolVersion(sqzBin), toolVersion("context-mode")
	return s, nil
}

func installScript(tool string, brew bool) (string, bool) {
	switch {
	case tool == "rtk" && brew:
		return "brew install rtk", true
	case tool == "rtk":
		return "curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh", true
	case tool == "sqz" && brew:
		return "brew install ojuschugh1/sqz/sqz", true
	case tool == "sqz":
		return "curl -fsSL https://raw.githubusercontent.com/ojuschugh1/sqz/main/install.sh | sh", true
	case tool == "context-mode":
		return "npm install -g context-mode", true
	}
	return "", false
}

func CompressInstall(d *db.DB, tool string) (*ContextCompressStatus, error) {
	_, brewErr := cliRun(cmdSpec{name: "brew", args: []string{"--version"}})
	script, ok := installScript(tool, brewErr == nil)
	if !ok {
		return nil, errors.New("unknown tool: " + tool)
	}
	if _, err := cliRun(cmdSpec{name: "sh", args: []string{"-c", script}}); err != nil {
		return nil, err
	}
	return CompressStatus(d)
}

type fileRec struct {
	Before *string `json:"before"`
	After  *string `json:"after"`
}

func snapshot(codex string) map[string]*string {
	m := map[string]*string{}
	for _, f := range rtkCodexFiles {
		if b, err := os.ReadFile(filepath.Join(codex, f)); err == nil {
			s := string(b)
			m[f] = &s
		}
	}
	return m
}

func sameText(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }

func rtkCodexDisable(codex string, rec map[string]fileRec) error {
	for _, f := range rtkCodexFiles {
		path := filepath.Join(codex, f)
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		cur := string(b)
		r, ok := rec[f]
		if !ok {
			continue
		}
		if r.After != nil && *r.After == cur {
			if r.Before != nil {
				err = writeKeepMode(path, *r.Before)
			} else {
				err = removeIfExists(path)
			}
			if err != nil {
				return err
			}
			continue
		}
		if r.After == nil {
			continue
		}
		switch f {
		case "hooks.json":
			if r.Before != nil {
				if v, err := extconf.Parse([]byte(*r.Before)); err == nil && hasHook(v, "PreToolUse", rtkCodexCmd) {
					continue
				}
			}
			v, err := extconf.Parse(b)
			if err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			if !hasHook(v, "PreToolUse", rtkCodexCmd) {
				continue
			}
			removeHook(v, "PreToolUse", rtkCodexCmd)
			if o := object(v); o != nil && o.Len() == 0 {
				err = removeIfExists(path)
			} else {
				err = writeKeepMode(path, extconf.Pretty(v))
			}
			if err != nil {
				return err
			}
		case "AGENTS.md":
			line := "@" + filepath.Join(codex, "RTK.md")
			if r.Before != nil && slices.Contains(textLines(*r.Before), line) {
				continue
			}
			if !slices.Contains(textLines(cur), line) {
				continue
			}
			var kept strings.Builder
			for _, l := range strings.SplitAfter(cur, "\n") {
				if strings.TrimRight(l, "\r\n") != line {
					kept.WriteString(l)
				}
			}
			if err := writeKeepMode(path, kept.String()); err != nil {
				return err
			}
		case "RTK.md":
			added := *r.After
			if user, ok := strings.CutPrefix(cur, added); ok {
				if user == "" {
					err = removeIfExists(path)
				} else {
					err = writeKeepMode(path, user)
				}
				if err != nil {
					return err
				}
				continue
			}
			pos := strings.Index(cur, added)
			end := pos + len(added)
			if pos < 0 || !(pos == 0 || cur[pos-1] == '\n') || !(end == len(cur) || strings.HasSuffix(added, "\n") || cur[end] == '\n') {
				return errors.New("RTK.md: cannot locate the recorded rtk block; re-run `rtk init -g --codex` or restore it manually")
			}
			before, after := cur[:pos], cur[end:]
			if strings.HasSuffix(before, "\n") && strings.HasPrefix(after, "\n") {
				before = before[:len(before)-1]
			}
			if out := before + after; trimSpace(out) == "" {
				err = removeIfExists(path)
			} else {
				err = writeKeepMode(path, out)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// compressLock keeps the two concurrent rtk switches from interleaving their setting writes.
var compressLock sync.Mutex

func rtkSetClaude(d *db.DB, on bool) error {
	compressLock.Lock()
	defer compressLock.Unlock()
	cfg := loadClaudeCfg(d)
	if on {
		if err := addHook(cfg, "PreToolUse", "", rtkClaudeCmd, false); err != nil {
			return err
		}
	} else {
		removeHook(cfg, "PreToolUse", rtkClaudeCmd)
	}
	return storeClaudeCfg(d, cfg)
}

func rtkSetCodex(d *db.DB, on bool) error {
	compressLock.Lock()
	defer compressLock.Unlock()
	codex, err := codexDir()
	if err != nil {
		return err
	}
	rec := map[string]fileRec{}
	if !decodeMember(compressSetting(d), "rtk_codex", &rec) || rec == nil {
		rec = map[string]fileRec{}
	}
	if !on {
		if err := rtkCodexDisable(codex, rec); err != nil {
			return err
		}
		return storeMembers(d, "rtk_codex", map[string]fileRec{})
	}
	if !isDir(codex) {
		return errors.New(codex + " does not exist")
	}
	before := snapshot(codex)
	_, runErr := cliRun(cmdSpec{name: "rtk", args: []string{"init", "-g", "--codex"}, env: []string{"CODEX_HOME=" + codex}})
	after := snapshot(codex)
	for _, f := range rtkCodexFiles {
		if sameText(before[f], after[f]) {
			continue
		}
		r, ok := rec[f]
		if !ok {
			r.Before = before[f]
		}
		r.After = after[f]
		rec[f] = r
	}
	if err := storeMembers(d, "rtk_codex", rec); err != nil {
		return err
	}
	return runErr
}

func errString(err error) *string {
	if err == nil {
		return nil
	}
	s := err.Error()
	return &s
}

func rtkInstalled(on bool) error {
	if on && toolVersion("rtk") == nil {
		return errors.New("rtk is not installed")
	}
	return nil
}

func CompressRtkSetClient(d *db.DB, client string, on bool) (*RtkSetResult, error) {
	if client != "claude_code" && client != "codex" {
		return nil, errors.New("unknown client: " + client)
	}
	if err := rtkInstalled(on); err != nil {
		return nil, err
	}
	var res RtkSetResult
	if client == "claude_code" {
		res.ClaudeError = errString(rtkSetClaude(d, on))
	} else {
		res.CodexError = errString(rtkSetCodex(d, on))
	}
	var err error
	res.Status, err = CompressStatus(d)
	return &res, err
}

func CompressRtkSet(d *db.DB, on bool) (*RtkSetResult, error) {
	if err := rtkInstalled(on); err != nil {
		return nil, err
	}
	res := RtkSetResult{ClaudeError: errString(rtkSetClaude(d, on)), CodexError: errString(rtkSetCodex(d, on))}
	var err error
	res.Status, err = CompressStatus(d)
	return &res, err
}

func CompressSqzSet(d *db.DB, on bool) (*ContextCompressStatus, error) {
	if on && (toolVersion("sqz") == nil || toolVersion(sqzBin) == nil) {
		return nil, errors.New("sqz / sqz-mcp is not installed")
	}
	p, err := resolveCompressPaths()
	if err != nil {
		return nil, err
	}
	if err := sqzApplyFiles(d, p, on); err != nil {
		return nil, err
	}
	cfg := loadClaudeCfg(d)
	ledger, hooks := loadSqzLedgers(d)
	before := extconf.Compact(cfg)
	for _, h := range sqzHooks {
		was := slices.Contains(hooks.Preexisting, [2]string{h.event, h.command})
		switch {
		case on:
			if hasHook(cfg, h.event, h.command) && !was {
				hooks.Preexisting = append(hooks.Preexisting, [2]string{h.event, h.command})
			}
			if err := addHook(cfg, h.event, h.matcher, h.command, h.matcher != ""); err != nil {
				return nil, err
			}
		case !was:
			removeHook(cfg, h.event, h.command)
		}
	}
	if on || extconf.Compact(cfg) != before {
		if err := storeClaudeCfg(d, cfg); err != nil {
			return nil, err
		}
	}
	if on || !ledger.empty() || len(hooks.Preexisting) > 0 {
		if !on {
			ledger, hooks = newSqzLedger(), &sqzHookLedger{[][2]string{}}
		}
		if err := storeMembers(d, "sqz_ledger", ledger, "sqz_hooks", hooks); err != nil {
			return nil, err
		}
	}
	return CompressStatus(d)
}
