package importexport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Detection is ccswitch_detect.
type Detection struct {
	Found         bool    `json:"found"`
	Path          *string `json:"path"`
	SourceType    string  `json:"sourceType"`
	ProviderCount int64   `json:"providerCount"`
}

// CodexParsed is the part of a codex config.toml the frontend matches on.
type CodexParsed struct {
	Model         *string `json:"model"`
	ModelProvider *string `json:"modelProvider"`
	BaseURL       *string `json:"baseUrl"`
	WireAPI       *string `json:"wireApi"`
	ProviderName  *string `json:"providerName"`
}

// Provider is one cc-switch provider.
type Provider struct {
	ID            string          `json:"id"`
	AppType       string          `json:"appType"`
	Name          string          `json:"name"`
	Settings      json.RawMessage `json:"settingsConfig"`
	Website       *string         `json:"websiteUrl"`
	BaseURL       *string         `json:"detectedBaseUrl"`
	APIKey        *string         `json:"detectedApiKey"`
	CodexSettings *CodexParsed    `json:"codexConfigParsed"`
}

// ReadResult is ccswitch_read.
type ReadResult struct {
	SourceType string     `json:"sourceType"`
	Path       string     `json:"path"`
	Providers  []Provider `json:"providers"`
}

// expandTilde replaces a leading ~ with the home directory.
func expandTilde(p string) string {
	rest, ok := strings.CutPrefix(p, "~")
	if home, err := os.UserHomeDir(); ok && err == nil {
		return filepath.Join(home, strings.TrimLeft(rest, "/"))
	}
	return p
}

// ccswitchDir is ~/.cc-switch unless its settings.json names an absolute configDir.
func ccswitchDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("cannot resolve home dir")
	}
	dir := filepath.Join(home, ".cc-switch")
	var s map[string]any
	if b, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil && json.Unmarshal(b, &s) == nil {
		if custom, _ := s["configDir"].(string); filepath.IsAbs(custom) {
			return custom, nil
		}
	}
	return dir, nil
}

// Detect is ccswitch_detect.
func Detect(override *string) (Detection, error) {
	var dir string
	if override != nil && *override != "" {
		dir = expandTilde(*override)
	} else {
		var err error
		if dir, err = ccswitchDir(); err != nil {
			return Detection{}, err
		}
	}
	for _, c := range []struct {
		file, kind string
		count      func(string) int64
	}{{"cc-switch.db", "sqlite", countSQLite}, {"config.json", "json", countJSON}} {
		if path := filepath.Join(dir, c.file); exists(path) {
			return Detection{true, &path, c.kind, c.count(path)}, nil
		}
	}
	return Detection{false, &dir, "none", 0}, nil
}

func countSQLite(path string) (n int64) {
	h, err := sql.Open("sqlite3", path)
	if err != nil {
		return -1
	}
	defer h.Close()
	_ = h.QueryRow("SELECT COUNT(*) FROM providers WHERE app_type IN ('claude','codex')").Scan(&n)
	return n
}

// ccConfig reads the old config.json.
func ccConfig(path string) (any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read json: %w", ioErr(err))
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("parse json: %w", err)
	}
	return v, nil
}

func get(v any, k string) any { o, _ := v.(map[string]any); return o[k] }
func optional(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}
func nonEmpty(v any) *string {
	if s, _ := v.(string); s != "" {
		return &s
	}
	return nil
}

var appKeys = [][2]string{{"claude", "claudeConfig"}, {"codex", "codexConfig"}}

func countJSON(path string) (n int64) {
	v, err := ccConfig(path)
	if err != nil {
		return -1
	}
	for _, k := range appKeys {
		list, _ := get(get(v, k[1]), "providers").([]any)
		n += int64(len(list))
	}
	return n
}

// Read is ccswitch_read: a path to a data file is read as is, else it is detected.
func Read(path *string) (ReadResult, error) {
	var kind, file string
	if path != nil && strings.TrimSpace(*path) != "" {
		p := expandTilde(strings.TrimSpace(*path))
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			kind, file = "sqlite", p
			if filepath.Base(p) == "config.json" {
				kind = "json"
			}
		}
	}
	if file == "" {
		det, err := Detect(path)
		if err != nil {
			return ReadResult{}, err
		}
		if !det.Found {
			return ReadResult{}, fmt.Errorf("cc-switch 配置未检测到（探测路径：%s）", *det.Path)
		}
		kind, file = det.SourceType, *det.Path
	}
	read := readSQLite
	if kind == "json" {
		read = readJSON
	}
	providers, err := read(file)
	if err != nil {
		return ReadResult{}, err
	}
	return ReadResult{kind, file, providers}, nil
}

func readSQLite(path string) ([]Provider, error) {
	h, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("open cc-switch db: %w", err)
	}
	defer h.Close()
	rows, err := h.Query(`SELECT id, app_type, name, settings_config, website_url
		FROM providers WHERE app_type IN ('claude','codex') ORDER BY app_type, sort_index, name`)
	if err != nil {
		return nil, fmt.Errorf("prepare select: %w", err)
	}
	defer rows.Close()
	out := []Provider{}
	for rows.Next() {
		var id, app, name, config, website any
		if err := rows.Scan(&id, &app, &name, &config, &website); err != nil {
			return nil, fmt.Errorf("row: %w", err)
		}
		var text [4]string
		for i, v := range []any{id, app, name, config} {
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("row: Invalid column type at index: %d", i)
			}
			text[i] = s
		}
		out = append(out, provider(text[0], text[1], text[2], []byte(text[3]), optional(website)))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row: %w", err)
	}
	return out, nil
}

func readJSON(path string) ([]Provider, error) {
	if _, err := ccConfig(path); err != nil {
		return nil, err
	}
	// Decoded again keeping settingsConfig as written.
	var doc map[string]json.RawMessage
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read json: %w", ioErr(err))
	}
	_ = json.Unmarshal(b, &doc)
	out := []Provider{}
	for _, k := range appKeys {
		var app struct{ Providers []json.RawMessage }
		if json.Unmarshal(doc[k[1]], &app) != nil {
			continue
		}
		for i, raw := range app.Providers {
			var o map[string]json.RawMessage
			_ = json.Unmarshal(raw, &o)
			str := func(key string) (v any) { _ = json.Unmarshal(o[key], &v); return v }
			id, ok := str("id").(string)
			if !ok {
				id = fmt.Sprintf("json-%s-%d", k[0], i)
			}
			name, ok := str("name").(string)
			if !ok {
				name = "unnamed"
			}
			out = append(out, provider(id, k[0], name, o["settingsConfig"], optional(str("websiteUrl"))))
		}
	}
	return out, nil
}

// provider adds the base url and key found in settings_config.
func provider(id, app, name string, config []byte, website *string) Provider {
	p := Provider{ID: id, AppType: app, Name: name, Settings: json.RawMessage("null"), Website: website}
	v := value(config)
	if v != nil {
		p.Settings = json.RawMessage(compact(json.RawMessage(config)))
	}
	switch app {
	case "claude":
		env := get(v, "env")
		p.BaseURL = optional(get(env, "ANTHROPIC_BASE_URL"))
		if p.APIKey = nonEmpty(get(env, "ANTHROPIC_AUTH_TOKEN")); p.APIKey == nil {
			p.APIKey = nonEmpty(get(env, "ANTHROPIC_API_KEY"))
		}
	case "codex":
		if text, ok := get(v, "config").(string); ok {
			p.CodexSettings = parseCodexConfig(text)
			p.BaseURL = p.CodexSettings.BaseURL
		}
		p.APIKey = nonEmpty(get(get(v, "auth"), "OPENAI_API_KEY"))
	}
	return p
}

// parseCodexConfig reads the top level model keys and the chosen [model_providers.<id>] table.
func parseCodexConfig(config string) *CodexParsed {
	var out CodexParsed
	section, top := "", true
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section, top = strings.TrimSpace(line[1:len(line)-1]), false
			continue
		}
		key, val, ok := tomlPair(line)
		if !ok {
			continue
		}
		if top {
			switch key {
			case "model":
				out.Model = &val
			case "model_provider":
				out.ModelProvider = &val
			}
			continue
		}
		id, ok := strings.CutPrefix(section, "model_providers.")
		for ok && strings.HasPrefix(id, "model_providers.") {
			id = strings.TrimPrefix(id, "model_providers.")
		}
		if ok && out.ModelProvider != nil && *out.ModelProvider == strings.TrimSpace(id) {
			switch key {
			case "base_url":
				out.BaseURL = &val
			case "wire_api":
				out.WireAPI = &val
			case "name":
				out.ProviderName = &val
			}
		}
	}
	return &out
}

// tomlPair splits key = value; a quoted value keeps any '#' inside it.
func tomlPair(line string) (key, val string, ok bool) {
	key, raw, ok := strings.Cut(line, "=")
	key, raw = strings.TrimSpace(key), strings.TrimSpace(raw)
	if !ok || key == "" {
		return "", "", false
	}
	if raw != "" && (raw[0] == '"' || raw[0] == '\'') {
		if len(raw) < 2 {
			return "", "", false
		}
		val, _, _ = strings.Cut(raw[1:], raw[:1])
		return key, val, true
	}
	val, _, _ = strings.Cut(raw, " #")
	return key, strings.TrimSpace(val), true
}
