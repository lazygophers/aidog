package importexport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/backup"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/mwpkg"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/router"
)

// object is a snapshot row; its values are in serde_json's compact form.
type object map[string]json.RawMessage

// obj is nil when raw is not a JSON object.
func obj(raw json.RawMessage) object {
	b, err := backup.Canonical(raw)
	var o object
	if err != nil || json.Unmarshal(b, &o) != nil {
		return nil
	}
	return o
}

func (o object) text(k string) (s string, ok bool) {
	v := o[k]
	if len(v) == 0 || v[0] != '"' {
		return "", false
	}
	return s, json.Unmarshal(v, &s) == nil
}

// str is the string value, else the JSON text of another value, else "".
func (o object) str(k string) string {
	if s, ok := o.text(k); ok {
		return s
	}
	return string(o[k])
}

func (o object) strOr(k, empty string) string {
	if s := o.str(k); strings.TrimSpace(s) != "" {
		return s
	}
	return empty
}

func (o object) boolean(k string) bool { return string(o[k]) == "true" }

func (o object) int(k string) int64 {
	n, err := strconv.ParseInt(string(o[k]), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (o object) float(k string) float64 {
	f, err := strconv.ParseFloat(string(o[k]), 64)
	if err != nil {
		return 0
	}
	return f
}

// value decodes JSON keeping number literals; nil when invalid.
func value(b []byte) any {
	if !json.Valid(b) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	_ = d.Decode(&v)
	return v
}

func compact(v any) string {
	b, _ := json.Marshal(v)
	b, _ = backup.Canonical(b)
	return string(b)
}

type breaker struct {
	FailureThreshold uint32 `json:"failure_threshold"`
	HalfOpenMax      uint32 `json:"half_open_max"`
}

// extraWithBreaker moves the old top level breaker columns into extra.breaker.
func extraWithBreaker(row object) string {
	extra := row.str("extra")
	var have struct{ Breaker breaker }
	if json.Unmarshal([]byte(extra), &have) == nil && have.Breaker != (breaker{}) {
		return extra
	}
	b := breaker{uint32(max(row.int("breaker_failure_threshold"), 0)), uint32(max(row.int("breaker_half_open_max"), 0))}
	if b == (breaker{}) {
		return extra
	}
	parsed, _ := extconf.Parse([]byte(strings.TrimSpace(extra)))
	root, ok := parsed.(*extconf.Object)
	if !ok {
		root = extconf.NewObject()
	}
	root.Set("breaker", extconf.NewObject("failure_threshold", json.Number(strconv.FormatUint(uint64(b.FailureThreshold), 10)),
		"half_open_max", json.Number(strconv.FormatUint(uint64(b.HalfOpenMax), 10))))
	return extconf.Compact(root)
}

// open reads and verifies an .aidogx file.
func open(path string) (*payload, error) {
	file, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read import file: %w", ioErr(err))
	}
	plain, err := decrypt(file)
	if err != nil {
		return nil, err
	}
	return parseImport(plain)
}

// parseImport is parsePayload plus the file-name check for files coming from outside.
func parseImport(plain []byte) (*payload, error) {
	p, err := parsePayload(plain)
	if err != nil {
		return nil, err
	}
	if err := checkFileNames(p); err != nil {
		return nil, err
	}
	return p, nil
}

// PreviewFile is import_read_file.
func PreviewFile(d *db.DB, path string) (Preview, error) {
	p, err := open(path)
	if err != nil {
		return Preview{}, err
	}
	conflicts, err := detectConflicts(d, p)
	if err != nil {
		return Preview{}, err
	}
	one := func(s *string) int {
		if s != nil {
			return 1
		}
		return 0
	}
	counts := map[string]int{}
	for scope, n := range map[string]int{
		scopePlatform: len(p.Platform), scopeGroup: len(p.Group), scopeGroupPlatform: len(p.GroupPlatform), scopeSetting: len(p.Setting),
		scopeCodex:      one(p.CodexGlobal) + len(p.CodexProfiles),
		scopeClaudeCode: one(p.ClaudeCodeGlobal) + len(p.ClaudeCodeGroupSettings),
		scopeSkills:     len(p.Skills), scopeMCP: len(p.MCP), scopeMiddleware: len(p.Middleware), scopeModelPrice: len(p.ModelPrice),
	} {
		if n > 0 {
			counts[scope] = n
		}
	}
	return Preview{p.Manifest, p.Manifest.Scopes, conflicts, counts, buildItems(p, conflicts)}, nil
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func detectConflicts(d *db.DB, p *payload) ([]ConflictItem, error) {
	out := []ConflictItem{}
	add := func(scope, key, existing, incoming string) {
		out = append(out, ConflictItem{scope, key, existing, incoming})
	}
	groups, err := platform.ListGroups(d)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, g := range groups {
		keys[g.GroupKey] = true
	}
	for _, g := range p.Group {
		key, ok := field(g, "group_key")
		if !ok {
			key, ok = field(g, "name")
		}
		name := nameOr(g, key)
		if ok && keys[key] {
			add(scopeGroup, key, "已存在同密钥分组「"+name+"」", "导入将覆盖分组「"+name+"」配置")
		}
	}
	rows, err := d.Main.Read.Query("SELECT scope, key FROM setting WHERE deleted_at = 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	settings := map[string]bool{}
	for rows.Next() {
		var s, k string
		if err := rows.Scan(&s, &k); err != nil {
			return nil, err
		}
		settings[s+":"+k] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, s := range p.Setting {
		if ck := s[0] + ":" + s[1]; !internalSetting(s[0], s[1]) && settings[ck] {
			add(scopeSetting, ck, "已存在设置「"+ck+"」", "导入将覆盖设置「"+ck+"」")
		}
	}
	codex, codexErr := extconf.CodexHome()
	if p.CodexGlobal != nil && codexErr == nil && exists(filepath.Join(codex, "config.toml")) {
		add(scopeCodex, "codex_global", "~/.codex/config.toml 已存在", fmt.Sprintf("导入将覆盖（备份原文件）, %d 字节", len(*p.CodexGlobal)))
	}
	for _, t := range p.CodexProfiles {
		if codexErr == nil && exists(filepath.Join(codex, t.Name+".config.toml")) {
			add(scopeCodex, "codex_profile:"+t.Name, "~/.codex/"+t.Name+".config.toml 已存在", fmt.Sprintf("覆盖（备份原文件），%d 字节", len(t.Text)))
		}
	}
	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return out, nil
	}
	if p.ClaudeCodeGlobal != nil && exists(filepath.Join(home, ".claude", "settings.json")) {
		add(scopeClaudeCode, "claude_code_global", "~/.claude/settings.json 已存在", "导入将覆盖（备份原文件）")
	}
	for _, t := range p.ClaudeCodeGroupSettings {
		if exists(filepath.Join(home, ".aidog", "settings."+t.Name+".json")) {
			add(scopeClaudeCode, "claude_code_group:"+t.Name, "~/.aidog/settings."+t.Name+".json 已存在", fmt.Sprintf("覆盖（备份原文件），%d 字节", len(t.Text)))
		}
	}
	return out, nil
}

// ImportFile is import_apply.
func ImportFile(d *db.DB, path string, decisions []Decision, sel Selection) (Report, error) {
	p, err := open(path)
	if err != nil {
		return Report{}, err
	}
	report, err := apply(d, p, decisions, sel)
	if err != nil {
		return report, err
	}
	// The settings were written directly: tell the store and the tray about a new currency.
	for _, s := range p.Setting {
		if s[0] == "display" && s[1] == "currency" {
			appctx.Emit("display-currency-updated", nil)
			appctx.Emit("tray-refresh", nil)
			break
		}
	}
	return report, nil
}

// ImportPlatforms is ccswitch_import and sub2api_import: platforms converted by the frontend,
// then attached to group ("" = none).
func ImportPlatforms(d *db.DB, source string, platforms []any, decisions []Decision, group string) (Report, error) {
	var before map[int64]bool
	if group != "" {
		var err error
		if before, err = ids(d.Platform.Write); err != nil {
			return Report{}, fmt.Errorf("snapshot platform ids: %w", err)
		}
	}
	p := &payload{Manifest: Manifest{SourceMachine: source}, Platform: raws(platforms)}
	p.defaults()
	report, err := apply(d, p, decisions, nil)
	if err != nil {
		return report, err
	}
	if group != "" {
		if err := ensureGroup(d, group, before); err != nil {
			return report, fmt.Errorf("ensure_group_and_attach: %w", err)
		}
		router.InvalidateSettings(d)
		router.InvalidateGroups(d)
	}
	return report, nil
}

// apply writes files, then database rows, then skills. A failing row is reported, not fatal.
func apply(d *db.DB, p *payload, decisions []Decision, sel Selection) (Report, error) {
	dec := map[[2]string]Decision{}
	for _, x := range decisions {
		dec[[2]string{x.Scope, x.Key}] = x
	}
	report := Report{map[string]int{}, map[string]int{}, []string{}}
	if err := applyFiles(p, dec, sel, &report); err != nil {
		return report, err
	}
	applyRows(d, p, dec, sel, &report)
	router.InvalidateSettings(d)
	router.InvalidateGroups(d)
	var skills []skillEntry
	for _, s := range p.Skills {
		if sel.has(scopeSkills, s.Name) {
			skills = append(skills, s)
		}
	}
	importSkills(skills, &report)
	return report, nil
}

func (r *Report) fail(format string, args ...any) {
	r.Errors = append(r.Errors, fmt.Sprintf(format, args...))
}

// done counts a written row or records why it failed.
func (r *Report) done(scope, what string, err error) {
	if err != nil {
		r.fail("%s: %v", what, err)
		return
	}
	r.Applied[scope]++
}

func applyRows(d *db.DB, p *payload, dec map[[2]string]Decision, sel Selection, report *Report) {
	// rename resolves the decision for a named row; false skips it.
	rename := func(scope, key, name string) (string, bool) {
		x := dec[[2]string{scope, key}]
		switch {
		case x.Kind == "skip":
			report.Skipped[scope]++
			return name, false
		case x.Kind == "rename" && x.NewKey != "":
			return x.NewKey, true
		}
		return name, true
	}
	for _, raw := range p.Group {
		row := obj(raw)
		name, ok := row.text("name")
		if !ok {
			continue
		}
		key, ok := row.text("group_key")
		if !ok {
			key = name
		}
		if !sel.has(scopeGroup, key) {
			continue
		}
		if effective, ok := rename(scopeGroup, key, name); ok {
			report.done(scopeGroup, "group「"+name+"」", db.UpsertGroupRow(d, key, effective, row))
		}
	}
	for i, raw := range p.Platform {
		row := obj(raw)
		name, ok := row.text("name")
		if !ok || !sel.has(scopePlatform, fmt.Sprintf("idx:%d", i)) {
			continue
		}
		if effective, ok := rename(scopePlatform, name, name); ok {
			report.done(scopePlatform, "platform「"+name+"」", insertPlatform(d, effective, row))
		}
	}
	for _, l := range p.GroupPlatform {
		if !sel.has(scopeGroupPlatform, l[0]+"::"+l[1]) {
			continue
		}
		if err := db.RelinkGroupPlatform(d, l[0], l[1]); err != nil {
			report.fail("link %s↔%s: %v", l[0], l[1], err)
		}
	}
	for _, s := range p.Setting {
		scope, key, ck := s[0], s[1], s[0]+":"+s[1]
		// mitm (with its CA key) and cc_proxy_auth no longer have readers.
		if scope == "mitm" || scope == "cc_proxy_auth" || internalSetting(scope, key) || !sel.has(scopeSetting, ck) {
			continue
		}
		if dec[[2]string{scopeSetting, ck}].Kind == "skip" {
			report.Skipped[scopeSetting]++
			continue
		}
		report.done(scopeSetting, "setting「"+ck+"」", upsertSetting(d, scope, key, s[2]))
	}
	for i, raw := range p.MCP {
		if !sel.has(scopeMCP, fmt.Sprintf("idx:%d", i)) {
			continue
		}
		var row McpServerRow
		if err := platform.Decode(value(raw), &row); err != nil {
			report.fail("mcp parse: %v", err)
			continue
		}
		report.done(scopeMCP, "mcp「"+row.Name+"」", upsertMCP(d, row))
	}
	for i, raw := range p.Middleware {
		if sel.has(scopeMiddleware, fmt.Sprintf("idx:%d", i)) {
			applyRule(d, value(raw), report)
		}
	}
	for _, raw := range p.ModelPrice {
		key, label, ok := modelKey(raw)
		if !ok || !sel.has(scopeModelPrice, key) {
			continue
		}
		var e ModelEntry
		if err := platform.Decode(value(raw), &e); err != nil {
			report.fail("model_entry「%s」parse: %v", label, err)
			continue
		}
		err := upsertModel(d, e)
		if err == nil {
			router.InvalidateModelEntries(d)
		}
		report.done(scopeModelPrice, "model_entry「"+label+"」", err)
	}
}

// MiddlewareRule is the part of a snapshot rule the create input does not carry.
type MiddlewareRule struct {
	ID       int64 `json:"id" serde:"req"`
	IsPlugin bool  `json:"is_plugin"`
	Failed   bool  `json:"failed"`
}

func applyRule(d *db.DB, v any, report *Report) {
	var meta MiddlewareRule
	if err := platform.Decode(v, &meta); err != nil {
		report.fail("middleware parse: %v", err)
		return
	}
	name, cols, err := mwpkg.Columns(v)
	if err != nil {
		report.fail("middleware parse: %v", err)
		return
	}
	if meta.IsPlugin {
		err = errors.New("plugin middleware rules cannot be imported")
	} else {
		err = upsertRule(d, name, cols, meta.Failed)
	}
	report.done(scopeMiddleware, "middleware「"+name+"」", err)
}

func applyFiles(p *payload, dec map[[2]string]Decision, sel Selection, report *Report) error {
	// write backs up and replaces one file unless it is unselected or skipped.
	write := func(scope, key, text string, path func() (string, error)) error {
		if !sel.has(scope, key) {
			return nil
		}
		if dec[[2]string{scope, key}].Kind == "skip" {
			report.Skipped[scope]++
			return nil
		}
		file, err := path()
		if err != nil {
			return err
		}
		if st, err := os.Stat(file); err == nil {
			bak := file + ".aidogbak"
			old, err := os.ReadFile(file)
			if err == nil {
				err = os.WriteFile(bak, old, st.Mode().Perm())
			}
			if err == nil {
				err = os.Chmod(bak, st.Mode().Perm())
			}
			if err != nil {
				report.fail("backup %s → %q: %v", file, bak, ioErr(err))
			}
		}
		if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
			return fmt.Errorf("write %s: %w", file, ioErr(err))
		}
		report.Applied[scope]++
		return nil
	}
	codex := func(name string) func() (string, error) {
		return func() (string, error) {
			dir, err := extconf.CodexHome()
			return filepath.Join(dir, name), err
		}
	}
	claude := func(dir, name string) func() (string, error) {
		return func() (string, error) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", errors.New("cannot resolve home")
			}
			if err := os.MkdirAll(filepath.Join(home, dir), 0o777); err != nil {
				return "", fmt.Errorf("mkdir ~/%s: %w", dir, ioErr(err))
			}
			return filepath.Join(home, dir, name), nil
		}
	}
	if p.CodexGlobal != nil {
		if err := write(scopeCodex, "codex_global", *p.CodexGlobal, codex("config.toml")); err != nil {
			return err
		}
	}
	for _, t := range p.CodexProfiles {
		if err := write(scopeCodex, "codex_profile:"+t.Name, t.Text, codex(t.Name+".config.toml")); err != nil {
			return err
		}
	}
	if p.ClaudeCodeGlobal != nil {
		if err := write(scopeClaudeCode, "claude_code_global", *p.ClaudeCodeGlobal, claude(".claude", "settings.json")); err != nil {
			return err
		}
	}
	for _, t := range p.ClaudeCodeGroupSettings {
		if err := write(scopeClaudeCode, "claude_code_group:"+t.Name, t.Text, claude(".aidog", "settings."+t.Name+".json")); err != nil {
			return err
		}
	}
	return nil
}

// npx runs npx in dir with the login shell's PATH and returns its stderr.
var npx = func(dir string, args ...string) (string, error) {
	path, bin := aitools.RuntimePath(), "npx"
	for _, p := range filepath.SplitList(path) {
		f := filepath.Join(p, bin)
		if st, err := os.Stat(f); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			bin = f
			break
		}
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	if path != "" {
		cmd.Env = append(os.Environ(), "PATH="+path)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return "spawn npx: " + ioErr(err).Error(), err
	}
	return stderr.String(), err
}

// importSkills only adds: a disabled agent is left as it is.
func importSkills(list []skillEntry, report *Report) {
	slugs := map[string]string{"Claude Code": "claude-code", "Codex": "codex", "Gemini CLI": "gemini-cli", "OpenCode": "opencode"}
	for _, s := range list {
		for _, a := range s.Agents {
			slug := slugs[a.Display]
			if slug == "" {
				report.fail("skill「%s」unknown agent「%s」", s.Name, a.Display)
				continue
			}
			if !a.Enabled {
				continue
			}
			args := []string{"--yes", "skills", "add", s.Source, "-s", s.Name, "-a", slug}
			if s.Scope.Kind == "global" {
				args = append(args, "-g")
			}
			dir := ""
			if s.Scope.Kind == "project" && strings.TrimSpace(s.Scope.Path) != "" {
				dir = s.Scope.Path
			}
			if stderr, err := npx(dir, append(args, "-y")...); err != nil {
				report.fail("skill「%s」add for %s: %s", s.Name, a.Display, strings.TrimSpace(stderr))
			} else {
				report.Applied[scopeSkills]++
			}
		}
	}
}
