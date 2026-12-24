package importexport

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/lazygophers/aidog/internal/backup"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/mwpkg"
)

// collect is the export of the asked scopes. The seven scopes of a scheduled backup come from
// backup.Plaintext; mcp, middleware and model_price are added here.
func collect(d *db.DB, scopes []string) (*payload, error) {
	full, err := backup.Plaintext(d)
	if err != nil {
		return nil, err
	}
	p, err := parsePayload(full)
	if err != nil {
		return nil, err
	}
	p.Manifest.Scopes = slices.Clone(scopes)
	want := func(s string) bool { return slices.Contains(scopes, s) }
	// Rust reads the profile names from the exported groups.
	if !want(scopeGroup) {
		p.Group, p.CodexProfiles, p.ClaudeCodeGroupSettings = nil, nil, nil
	}
	if !want(scopePlatform) {
		p.Platform = nil
	}
	if !want(scopeGroupPlatform) {
		p.GroupPlatform = nil
	}
	if !want(scopeSetting) {
		p.Setting = nil
	}
	if !want(scopeCodex) {
		p.CodexGlobal, p.CodexProfiles = nil, nil
	}
	if !want(scopeClaudeCode) {
		p.ClaudeCodeGlobal, p.ClaudeCodeGroupSettings = nil, nil
	}
	if !want(scopeSkills) {
		p.Skills = nil
	}
	if want(scopeMCP) {
		rows, err := mcpRows(d)
		if err != nil {
			return nil, err
		}
		p.MCP = raws(rows)
	}
	if want(scopeMiddleware) {
		rules, err := mwpkg.List(d)
		if err != nil {
			return nil, err
		}
		p.Middleware = raws(slices.DeleteFunc(rules, func(r mwpkg.Rule) bool { return r.IsPlugin }))
	}
	if want(scopeModelPrice) {
		rows, err := modelRows(d)
		if err != nil {
			return nil, err
		}
		p.ModelPrice = raws(rows)
	}
	p.defaults()
	p.Manifest.Checksum = ""
	return p, nil
}

func raws[T any](list []T) []json.RawMessage {
	out := []json.RawMessage{}
	for _, v := range list {
		b, err := json.Marshal(v)
		if err != nil {
			panic(err) // the row types above always marshal
		}
		out = append(out, b)
	}
	return out
}

// ExportPreview is export_preview: everything the scopes would export, for selection.
func ExportPreview(d *db.DB, scopes []string) (Preview, error) {
	p, err := collect(d, scopes)
	if err != nil {
		return Preview{}, err
	}
	items := buildItems(p, nil)
	counts := map[string]int{}
	for _, i := range items {
		counts[i.Scope]++
	}
	return Preview{p.Manifest, p.Manifest.Scopes, []ConflictItem{}, counts, items}, nil
}

// ExportToFile is the body of export_to_file, for the desktop shell. The management API
// refuses the command: the file holds every secret in clear.
func ExportToFile(d *db.DB, scopes []string, path string, sel Selection) error {
	p, err := collect(d, scopes)
	if err != nil {
		return err
	}
	filter(p, sel)
	plain, err := p.sealed()
	if err != nil {
		return err
	}
	out, err := backup.Encrypt(plain)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, out, 0o666); err != nil {
		return fmt.Errorf("write export file: %w", ioErr(err))
	}
	return nil
}

// field is the string at key k of a row; ok is false when absent or not a string.
func field(row json.RawMessage, k string) (s string, ok bool) {
	var o map[string]any
	_ = json.Unmarshal(row, &o)
	s, ok = o[k].(string)
	return s, ok
}

func nameOr(row json.RawMessage, fallback string) string {
	if s, ok := field(row, "name"); ok {
		return s
	}
	return fallback
}

// groupKey is group_key, else the name (old export files).
func groupKey(row json.RawMessage) string {
	if s, ok := field(row, "group_key"); ok {
		return s
	}
	return nameOr(row, "")
}

// modelKey is the selection key and label of a model entry; false for old price rows.
func modelKey(row json.RawMessage) (key, label string, ok bool) {
	p, _ := field(row, "platform_code")
	m, _ := field(row, "model_id")
	if p == "" || m == "" {
		return "", "", false
	}
	return "model:" + p + ":" + m, p + "/" + m, true
}

// buildItems lists the selectable entries with the keys apply uses.
func buildItems(p *payload, conflicts []ConflictItem) []ImportItem {
	clash := Selection{}
	for _, c := range conflicts {
		clash[[2]string{c.Scope, c.Key}] = true
	}
	out := []ImportItem{}
	add := func(scope, key, label string) {
		out = append(out, ImportItem{scope, key, label, clash[[2]string{scope, key}]})
	}
	indexed := func(scope string, rows []json.RawMessage) {
		for i, r := range rows {
			add(scope, fmt.Sprintf("idx:%d", i), nameOr(r, "(unnamed)"))
		}
	}
	indexed(scopePlatform, p.Platform)
	for _, g := range p.Group {
		add(scopeGroup, groupKey(g), nameOr(g, ""))
	}
	for _, l := range p.GroupPlatform {
		add(scopeGroupPlatform, l[0]+"::"+l[1], l[0]+" ↔ "+l[1])
	}
	for _, s := range p.Setting {
		if s[0] == "global" && (s[1] == "workbench_enabled" || len(s[1]) > 18 && s[1][:18] == "workbench_enabled_") {
			continue
		}
		add(scopeSetting, s[0]+":"+s[1], s[0]+":"+s[1])
	}
	if p.CodexGlobal != nil {
		add(scopeCodex, "codex_global", "~/.codex/config.toml")
	}
	for _, t := range p.CodexProfiles {
		add(scopeCodex, "codex_profile:"+t.Name, t.Name+".config.toml")
	}
	if p.ClaudeCodeGlobal != nil {
		add(scopeClaudeCode, "claude_code_global", "~/.claude/settings.json")
	}
	for _, t := range p.ClaudeCodeGroupSettings {
		add(scopeClaudeCode, "claude_code_group:"+t.Name, "settings."+t.Name+".json")
	}
	for _, s := range p.Skills {
		add(scopeSkills, s.Name, s.Name)
	}
	indexed(scopeMCP, p.MCP)
	indexed(scopeMiddleware, p.Middleware)
	for _, m := range p.ModelPrice {
		if key, label, ok := modelKey(m); ok {
			add(scopeModelPrice, key, label)
		}
	}
	return out
}

// keep filters list in place by the index-aware predicate.
func keep[T any](list []T, ok func(int, T) bool) []T {
	out := []T{}
	for i, v := range list {
		if ok(i, v) {
			out = append(out, v)
		}
	}
	return out
}

// filter trims the document to the selection; nil keeps everything.
func filter(p *payload, sel Selection) {
	if sel == nil {
		return
	}
	byIndex := func(scope string) func(int, json.RawMessage) bool {
		return func(i int, _ json.RawMessage) bool { return sel.has(scope, fmt.Sprintf("idx:%d", i)) }
	}
	p.Platform = keep(p.Platform, byIndex(scopePlatform))
	p.Group = keep(p.Group, func(_ int, g json.RawMessage) bool { return sel.has(scopeGroup, groupKey(g)) })
	p.GroupPlatform = keep(p.GroupPlatform, func(_ int, l [2]string) bool { return sel.has(scopeGroupPlatform, l[0]+"::"+l[1]) })
	p.Setting = keep(p.Setting, func(_ int, s [3]string) bool { return sel.has(scopeSetting, s[0]+":"+s[1]) })
	if !sel.has(scopeCodex, "codex_global") {
		p.CodexGlobal = nil
	}
	p.CodexProfiles = keep(p.CodexProfiles, func(_ int, t namedText) bool { return sel.has(scopeCodex, "codex_profile:"+t.Name) })
	if !sel.has(scopeClaudeCode, "claude_code_global") {
		p.ClaudeCodeGlobal = nil
	}
	p.ClaudeCodeGroupSettings = keep(p.ClaudeCodeGroupSettings, func(_ int, t namedText) bool { return sel.has(scopeClaudeCode, "claude_code_group:"+t.Name) })
	p.Skills = keep(p.Skills, func(_ int, s skillEntry) bool { return sel.has(scopeSkills, s.Name) })
	p.MCP = keep(p.MCP, byIndex(scopeMCP))
	p.Middleware = keep(p.Middleware, byIndex(scopeMiddleware))
	p.ModelPrice = keep(p.ModelPrice, func(_ int, m json.RawMessage) bool {
		key, _, ok := modelKey(m)
		return ok && sel.has(scopeModelPrice, key)
	})
}
