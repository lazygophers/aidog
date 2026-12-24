package extconf

// Claude Code: ~/.claude.json and ~/.claude/settings.json (sync_settings.rs).

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
)

const (
	managedScope = "claude_default_group"
	managedKey   = "managed_paths"
	backupScope  = "agent_config_backup"
	// claudeJSONKey is the preset section that belongs in ~/.claude.json, not in settings files.
	claudeJSONKey = "_aidog_claude_json"
	presetNameKey = "_aidog_preset_name"
)

// ExportClaudeConfig points ~/.claude.json at the proxy, keeping the old value for uninstall.
func ExportClaudeConfig(d *db.DB, port int) (string, error) {
	h, err := home()
	if err != nil {
		return "", err
	}
	path := filepath.Join(h, ".claude.json")
	var config any = NewObject()
	if exists(path) {
		content, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read config: %w", err)
		}
		if v, err := Parse(content); err == nil {
			config = v
		}
	}
	if o := obj(config); o != nil {
		if _, ok := setting(d, backupScope, "claude_json.ANTHROPIC_BASE_URL"); !ok {
			_ = setSetting(d, backupScope, "claude_json.ANTHROPIC_BASE_URL", o.Get("ANTHROPIC_BASE_URL"))
		}
		o.Set("ANTHROPIC_BASE_URL", "http://localhost:"+strconv.Itoa(port)+"/claude/v1/messages")
	}
	return path, atomicWrite(path, Pretty(config), 0)
}

// leafPaths are the dot paths of every non-object member.
func leafPaths(v any, prefix string, out *[]any) {
	if o := obj(v); o != nil {
		for _, k := range o.keys {
			if strings.HasPrefix(k, "_aidog_") {
				continue
			}
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			leafPaths(o.m[k], path, out)
		}
	} else if prefix != "" {
		*out = append(*out, prefix)
	}
}

// writeDefaultSettings overwrites ~/.claude/settings.json with the default group's config.
func writeDefaultSettings(d *db.DB, config any) error {
	h, err := home()
	if err != nil {
		return err
	}
	dir := filepath.Join(h, ".claude")
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return fmt.Errorf("create ~/.claude dir: %w", err)
	}
	managed := []any{}
	leafPaths(config, "", &managed)
	if err := setSetting(d, managedScope, managedKey, managed); err != nil {
		return err
	}
	path, content := filepath.Join(dir, "settings.json"), Pretty(config)
	if readOr(path) == content {
		return nil
	}
	if err := writeFile(path, content); err != nil {
		return fmt.Errorf("write ~/.claude/settings.json: %w", err)
	}
	return nil
}

// ManagedPaths is the snapshot writeDefaultSettings stored.
func ManagedPaths(d *db.DB) []string {
	v, _ := setting(d, managedScope, managedKey)
	out := []string{}
	for _, x := range arr(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// mergeClaudeJSON overwrites only the keys of section; an unreadable file is left alone.
func mergeClaudeJSON(path string, section any) error {
	s := obj(section)
	if s == nil {
		return nil
	}
	var root any = NewObject()
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if root, err = Parse(raw); err != nil {
			return fmt.Errorf("%s is not valid JSON, left untouched: %w", path, err)
		}
	case !os.IsNotExist(err):
		return fmt.Errorf("read %s: %w", path, err)
	}
	o := obj(root)
	if o == nil {
		return fmt.Errorf("%s is not a JSON object, left untouched", path)
	}
	if !slices.ContainsFunc(s.keys, func(k string) bool { return !o.Has(k) || !equal(o.Get(k), s.m[k]) }) {
		return nil
	}
	for _, k := range s.keys {
		o.Set(k, s.m[k])
	}
	return atomicWrite(path, Pretty(o), modeOf(path))
}

// stripLocalHTTPSProxy removes an HTTPS_PROXY that points at the aidog proxy itself.
func stripLocalHTTPSProxy(env *Object, port int) {
	v, ok := env.Get("HTTPS_PROXY").(string)
	if !ok {
		return
	}
	if _, rest, ok := strings.Cut(v, "://"); ok {
		v = rest
	}
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		v = v[:i]
	}
	v = v[strings.LastIndex(v, "@")+1:]
	i := strings.LastIndex(v, ":")
	if i < 0 {
		return
	}
	p, err := strconv.ParseUint(v[i+1:], 10, 16)
	if host := v[:i]; (host == "127.0.0.1" || host == "localhost") && err == nil && int(p) == port {
		env.Del("HTTPS_PROXY")
	}
}

func proxyURL(config any) *string {
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY"} {
		if s, ok := get(get(config, "env"), k).(string); ok {
			if s == "" {
				return nil
			}
			return &s
		}
	}
	return nil
}

// mergeCustomHeaders keeps the user's header lines and replaces the group selector.
func mergeCustomHeaders(existing string, groupKey *string) string {
	lines := []string{}
	for _, l := range strings.Split(existing, "\n") {
		l = strings.TrimSpace(l)
		if n, _, ok := strings.Cut(l, ":"); l == "" || ok && strings.EqualFold(strings.TrimSpace(n), "x-aidog-group") {
			continue
		}
		lines = append(lines, l)
	}
	if groupKey != nil {
		lines = append(lines, "X-Aidog-Group: "+*groupKey)
	}
	return strings.Join(lines, "\n")
}

// headerSafe: visible ASCII and inner spaces only, so the key cannot inject a header.
func headerSafe(k string) bool {
	return k != "" && k == strings.TrimSpace(k) && !strings.ContainsFunc(k, func(r rune) bool { return r < ' ' || r > '~' })
}
