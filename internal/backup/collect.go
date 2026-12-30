package backup

// The full export with the scopes of a scheduled backup. Field order is the order 0.1.22 reads and
// re-serializes.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/db/ent/maindb/setting"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/group"
	"github.com/lazygophers/aidog/internal/db/ent/platformdb/groupplatform"
	platformrow "github.com/lazygophers/aidog/internal/db/ent/platformdb/platform"
	"github.com/lazygophers/aidog/internal/platform"
)

var allScopes = []string{"platform", "group", "group_platform", "setting", "codex", "claude_code", "skills"}

type manifest struct {
	FormatVersion int      `json:"format_version"`
	AidogVersion  string   `json:"aidog_version"`
	CreatedAt     string   `json:"created_at"`
	SourceMachine string   `json:"source_machine"`
	Scopes        []string `json:"scopes"`
	Checksum      string   `json:"checksum"`
}

type namedText struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type agentState struct {
	Display string `json:"display"`
	Enabled bool   `json:"enabled"`
}

type skill struct {
	Name   string            `json:"name"`
	Source string            `json:"source"`
	Scope  map[string]string `json:"scope"`
	Agents []agentState      `json:"agents"`
}

type document struct {
	Manifest                manifest         `json:"manifest"`
	Platform                []exportPlatform `json:"platform"`
	Group                   []platform.Group `json:"group"`
	GroupPlatform           [][2]string      `json:"group_platform"`
	Setting                 [][3]string      `json:"setting"`
	CodexGlobal             *string          `json:"codex_global"`
	CodexProfiles           []namedText      `json:"codex_profiles"`
	ClaudeCodeGlobal        *string          `json:"claude_code_global"`
	ClaudeCodeGroupSettings []namedText      `json:"claude_code_group_settings"`
	Skills                  []skill          `json:"skills"`
	MCP                     []any            `json:"mcp"`
	Middleware              []any            `json:"middleware"`
	ModelPrice              []any            `json:"model_price"`
}

// exportPlatform is the shareable part of a platform: no runtime state.
type exportPlatform struct {
	ID              uint64              `json:"id"`
	Name            string              `json:"name"`
	PlatformType    string              `json:"platform_type"`
	BaseURL         string              `json:"base_url"`
	APIKey          string              `json:"api_key"`
	Extra           json.RawMessage     `json:"extra,omitempty"`
	Models          json.RawMessage     `json:"models,omitempty"`
	AvailableModels []string            `json:"available_models,omitempty"`
	Endpoints       []platform.Endpoint `json:"endpoints,omitempty"`
	QuotaSource     string              `json:"quota_source,omitempty"`
	CreatedAt       int64               `json:"created_at"`
	UpdatedAt       int64               `json:"updated_at"`
}

// exportExtra drops the _ui_ keys, keeping the order of the rest; nil leaves extra out.
func exportExtra(s string) json.RawMessage {
	raw := bytes.TrimSpace([]byte(s))
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	if raw[0] != '{' {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	var fields []string
	for dec.More() {
		k, err := dec.Token()
		var v json.RawMessage
		if err != nil || dec.Decode(&v) != nil {
			return nil
		}
		if key := k.(string); !strings.HasPrefix(key, "_ui_") {
			q, _ := json.Marshal(key)
			fields = append(fields, string(q)+":"+string(v))
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return json.RawMessage("{" + strings.Join(fields, ",") + "}")
}

func optionalText(path string) *string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	s := strings.ToValidUTF8(string(b), "")
	if s != string(b) {
		return nil // invalid UTF-8 is refused
	}
	return &s
}

func collect(d *db.DB) (document, error) {
	machine := "unknown"
	if v, ok := os.LookupEnv("HOSTNAME"); ok {
		machine = v
	} else if v, ok := os.LookupEnv("COMPUTERNAME"); ok {
		machine = v
	}
	p := document{
		Manifest: manifest{FormatVersion: 1, AidogVersion: Version, SourceMachine: machine, Scopes: allScopes,
			CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.999999999-07:00")},
		Platform: []exportPlatform{}, Group: []platform.Group{}, GroupPlatform: [][2]string{}, Setting: [][3]string{},
		CodexProfiles: []namedText{}, ClaudeCodeGroupSettings: []namedText{}, MCP: []any{}, Middleware: []any{}, ModelPrice: []any{},
	}
	platforms, err := platform.List(d)
	if err != nil {
		return p, err
	}
	for _, x := range platforms {
		e := exportPlatform{ID: x.ID, Name: x.Name, PlatformType: x.PlatformType, BaseURL: x.BaseURL, APIKey: x.APIKey,
			Extra: exportExtra(x.Extra), AvailableModels: x.AvailableModels, Endpoints: x.Endpoints,
			CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt}
		if x.QuotaSource == "manual" {
			e.QuotaSource = x.QuotaSource
		}
		models, err := json.Marshal(x.Models)
		if err != nil {
			return p, err
		}
		if string(models) != "{}" {
			e.Models = models
		}
		p.Platform = append(p.Platform, e)
	}
	if p.Group, err = platform.ListGroups(d); err != nil {
		return p, err
	}
	if p.GroupPlatform, err = pairs(d); err != nil {
		return p, err
	}
	rows, err := d.Main.Reader.Setting.Query().Where(setting.DeletedAt(0)).Order(setting.ByScope(), setting.ByKey()).
		Select(setting.FieldScope, setting.FieldKey, setting.FieldValue).All(db.Bg)
	if err != nil {
		return p, err
	}
	for _, r := range rows {
		s, k, v := r.Scope, r.Key, r.Value
		// Internal rows: restoring them would flip the workbench switches or the upgrade marks.
		// Scope "ui" is window state (uistate.Scope), so it is kept out.
		internal := s == "global" && (k == "workbench_enabled" || strings.HasPrefix(k, "workbench_enabled_")) ||
			s == "plugin" && k == "auto_update_default_on" || s == "ui"
		if !internal {
			p.Setting = append(p.Setting, [3]string{s, k, v})
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return p, errors.New("cannot resolve home directory")
	}
	codex := os.Getenv("CODEX_HOME")
	if strings.TrimSpace(codex) == "" {
		codex = filepath.Join(home, ".codex")
	}
	p.CodexGlobal = optionalText(filepath.Join(codex, "config.toml"))
	p.ClaudeCodeGlobal = optionalText(filepath.Join(home, ".claude", "settings.json"))
	for _, g := range p.Group {
		if t := optionalText(filepath.Join(codex, g.GroupKey+".config.toml")); t != nil {
			p.CodexProfiles = append(p.CodexProfiles, namedText{g.GroupKey, *t})
		}
		if t := optionalText(filepath.Join(home, ".aidog", "settings."+g.GroupKey+".json")); t != nil {
			p.ClaudeCodeGroupSettings = append(p.ClaudeCodeGroupSettings, namedText{g.GroupKey, *t})
		}
	}
	p.Skills = skills(home)
	return p, nil
}

// pairs are the (group name, platform name) links, sorted.
func pairs(d *db.DB) ([][2]string, error) {
	// Soft-deleted groups and platforms still name their live links.
	groups, platforms := map[int64]string{}, map[int64]string{}
	gs, err := d.Platform.Reader.Group.Query().Select(group.FieldName).All(db.Bg)
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		groups[g.ID] = g.Name
	}
	ps, err := d.Platform.Reader.Platform.Query().Select(platformrow.FieldName).All(db.Bg)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		platforms[p.ID] = p.Name
	}
	links, err := d.Platform.Reader.GroupPlatform.Query().Where(groupplatform.DeletedAt(0)).
		Select(groupplatform.FieldGroupID, groupplatform.FieldPlatformID).All(db.Bg)
	if err != nil {
		return nil, err
	}
	out := [][2]string{}
	for _, l := range links {
		gn, ok1 := groups[l.GroupID]
		pn, ok2 := platforms[l.PlatformID]
		if ok1 && ok2 {
			out = append(out, [2]string{gn, pn})
		}
	}
	slices.SortFunc(out, func(a, b [2]string) int { return slices.Compare(a[:], b[:]) })
	return out, nil
}

// skills are the globally installed skills of ~/.agents/.skill-lock.json and the agents that
// have them. shortcut: the skills module owns this list; use it once that is ported.
func skills(home string) []skill {
	out := []skill{}
	var lock struct {
		Version int64
		Skills  map[string]struct{}
	}
	b, err := os.ReadFile(filepath.Join(home, ".agents", ".skill-lock.json"))
	if err != nil || json.Unmarshal(b, &lock) != nil || lock.Version != 3 {
		return out
	}
	dir := func(env, fallback string) string {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return filepath.Join(v, "skills")
		}
		return filepath.Join(home, fallback, "skills")
	}
	agents := []struct{ name, dir string }{
		{"Claude Code", dir("CLAUDE_CONFIG_DIR", ".claude")}, {"Codex", dir("CODEX_HOME", ".codex")},
		{"Gemini CLI", filepath.Join(home, ".gemini", "skills")}, {"OpenCode", filepath.Join(home, ".config", "opencode", "skills")},
	}
	names := make([]string, 0, len(lock.Skills))
	for n := range lock.Skills {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		s := skill{Name: n, Source: filepath.Join(home, ".agents", "skills", n), Scope: map[string]string{"kind": "global"}, Agents: []agentState{}}
		var off []agentState
		for i, a := range agents {
			safe := n != "" && !strings.ContainsAny(n, `/\`) && !strings.Contains(n, "..")
			if _, err := os.Stat(filepath.Join(a.dir, n)); safe && err == nil {
				s.Agents = append(s.Agents, agentState{a.name, true})
			} else if i < 2 {
				off = append(off, agentState{a.name, false})
			}
		}
		s.Agents = append(s.Agents, off...)
		out = append(out, s)
	}
	return out
}

// payload is the plaintext document with its checksum: SHA-256 of itself with the field empty.
func payload(d *db.DB) ([]byte, error) {
	p, err := collect(d)
	if err != nil {
		return nil, err
	}
	serialize := func() ([]byte, error) {
		b, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		return canonical(b)
	}
	b, err := serialize()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(b)
	p.Manifest.Checksum = hex.EncodeToString(sum[:])
	return serialize()
}
