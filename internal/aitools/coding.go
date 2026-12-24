package aitools

// Coding tool switches (coding_tools.rs, claude_integration.rs) and the script executor.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

type CodingToolsSettings struct {
	ApplyToClaudePlugin  bool `json:"apply_to_claude_plugin"`
	SkipClaudeOnboarding bool `json:"skip_claude_onboarding"`
}

const backupScope = "agent_config_backup"

var (
	primaryAPIKey = claudeKey{"claude_config.primaryApiKey", []string{".claude", "config.json"}, "~/.claude/config.json", "primaryApiKey", "any"}
	onboarding    = claudeKey{"claude_json.hasCompletedOnboarding", []string{".claude.json"}, "~/.claude.json", "hasCompletedOnboarding", true}
)

// claudeKey is one value AiDog writes into a Claude Code file.
type claudeKey struct {
	backup      string
	file        []string
	label, key  string
	value       any
}

// readObject is {} for a missing or blank file.
func readObject(path string) (any, error) {
	if !exists(path) {
		return extconf.NewObject(), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return extconf.NewObject(), nil
	}
	v, err := extconf.Parse(b)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return v, nil
}

func (k claudeKey) edit(set bool) error {
	path, err := homeFile(k.file...)
	if err != nil || !set && !exists(path) {
		return err
	}
	root, err := readObject(path)
	if err != nil {
		return err
	}
	o := object(root)
	if o == nil {
		return errors.New(k.label + " root is not an object")
	}
	if set {
		if o.Get(k.key) == k.value {
			return nil
		}
		o.Set(k.key, k.value)
	} else if _, ok := o.Del(k.key); !ok {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return fmt.Errorf("create_dir_all %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(extconf.Pretty(o)), 0o666); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// backup keeps the value found before the first overwrite (null when there was no file or key).
func (k claudeKey) backupOld(d *db.DB) {
	path, err := homeFile(k.file...)
	if err != nil {
		return
	}
	var old any
	if exists(path) {
		root, err := readObject(path)
		if err != nil {
			return
		}
		old = field(root, k.key)
	}
	if _, ok := extconf.GetSetting(d, backupScope, k.backup); ok {
		return
	}
	if err := extconf.PutSetting(d, backupScope, k.backup, old); err != nil {
		warn("backup before overwrite failed", err)
	}
}

func CodingSettingsGet(d *db.DB) CodingToolsSettings {
	var raw any
	if !getSetting(d, "global", "coding_tools_settings", &raw) {
		return CodingToolsSettings{}
	}
	var s CodingToolsSettings
	m, ok := raw.(map[string]any)
	if !ok {
		return s
	}
	for key, dst := range map[string]*bool{"apply_to_claude_plugin": &s.ApplyToClaudePlugin, "skip_claude_onboarding": &s.SkipClaudeOnboarding} {
		if v, present := m[key]; present {
			b, ok := v.(bool)
			if !ok {
				return CodingToolsSettings{}
			}
			*dst = b
		}
	}
	return s
}

// EnsureCodingDefaults runs at start: without a stored record both Claude files get the values.
func EnsureCodingDefaults(d *db.DB) {
	if _, ok := extconf.GetSetting(d, "global", "coding_tools_settings"); ok {
		return
	}
	for _, k := range []claudeKey{primaryAPIKey, onboarding} {
		k.backupOld(d)
	}
	for _, k := range []claudeKey{primaryAPIKey, onboarding} {
		if err := k.edit(true); err != nil {
			warn("ensure_default_coding_tools_settings: write failed", err, "file", k.label)
		}
	}
}

// CodingSettingsSet writes the changed switches; a nil argument keeps the value.
func CodingSettingsSet(d *db.DB, apply, skip *bool) (CodingToolsSettings, error) {
	cur := CodingSettingsGet(d)
	for _, c := range []struct {
		want *bool
		have *bool
		k    claudeKey
	}{{apply, &cur.ApplyToClaudePlugin, primaryAPIKey}, {skip, &cur.SkipClaudeOnboarding, onboarding}} {
		if c.want == nil || *c.want == *c.have {
			continue
		}
		if *c.want {
			c.k.backupOld(d)
		}
		if err := c.k.edit(*c.want); err != nil {
			return cur, fmt.Errorf("write %s: %w", c.k.label, err)
		}
		*c.have = *c.want
	}
	return cur, setSetting(d, "global", "coding_tools_settings", cur)
}

func CheckUV() bool {
	_, err := run(runtimePath(), "uv", "--version")
	return err == nil
}

// SetScriptExecutor stores "uv", anything else as "python3".
func SetScriptExecutor(d *db.DB, executor string) error {
	if executor != "uv" {
		executor = "python3"
	}
	return setSetting(d, "app", "script_executor", executor)
}

func InstallUV(d *db.DB) (bool, error) {
	if !CheckUV() {
		if runtime.GOOS == "windows" {
			return false, errors.New("auto-install uv is only supported on Unix; please install uv manually")
		}
		if stderr, err := run(runtimePath(), "sh", "-c", "curl -LsSf https://astral.sh/uv/install.sh | sh"); err != nil {
			if stderr == "" {
				return false, fmt.Errorf("spawn uv installer: %w", err)
			}
			return false, errors.New("uv install failed: " + strings.TrimSpace(stderr))
		}
	}
	return true, SetScriptExecutor(d, "uv")
}
