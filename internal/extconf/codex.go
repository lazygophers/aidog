package extconf

// Codex: $CODEX_HOME/config.toml and the per group <group>.config.toml (gateway/codex.rs).

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func codexHome() (string, error) {
	if c := os.Getenv("CODEX_HOME"); strings.TrimSpace(c) != "" {
		return c, nil
	}
	h, err := home()
	return filepath.Join(h, ".codex"), err
}

// CodexConfigPath is $CODEX_HOME/config.toml.
func CodexConfigPath() (string, error) {
	dir, err := codexHome()
	return filepath.Join(dir, "config.toml"), err
}

// CodexConfigRead is config.toml as JSON; an empty object without a file.
func CodexConfigRead() (*Object, error) {
	path, err := CodexConfigPath()
	if err != nil {
		return nil, err
	}
	if !exists(path) {
		return NewObject(), nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config.toml: %w", err)
	}
	if strings.TrimSpace(string(content)) == "" {
		return NewObject(), nil
	}
	o, err := parseTOML(string(content))
	if err != nil {
		return nil, fmt.Errorf("parse config.toml: %w", err)
	}
	return o, nil
}

// CodexConfigWrite rewrites config.toml from a JSON object (comments are not kept).
func CodexConfigWrite(v any) error {
	o := obj(v)
	if o == nil {
		return errors.New("codex config must be a JSON object")
	}
	text, err := tomlDocument(obj(stripNulls(o)))
	if err != nil {
		return fmt.Errorf("json→toml: %w", err)
	}
	dir, err := codexHome()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return fmt.Errorf("create ~/.codex: %w", err)
	}
	path := filepath.Join(dir, "config.toml")
	if err := atomicWrite(path, text, modeOf(path)); err != nil {
		return fmt.Errorf("write config.toml: %w", err)
	}
	return nil
}

func codexProvider(port int) *Object {
	return NewObject("name", "aidog proxy", "base_url", "http://127.0.0.1:"+strconv.Itoa(port)+"/proxy",
		"wire_api", "responses", "env_key", "AIDOG_KEY")
}

// writeGroupProfile writes <group>.config.toml when it changes and returns its path then.
func writeGroupProfile(group string, port int) (string, error) {
	dir, err := codexHome()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", fmt.Errorf("create codex home: %w", err)
	}
	path := filepath.Join(dir, group+".config.toml")
	content, err := tomlDocument(NewObject("model_provider", "aidog", "model_providers", NewObject("aidog", codexProvider(port))))
	if err != nil || readOr(path) == content {
		return "", err
	}
	if err := atomicWrite(path, content, modeOf(path)); err != nil {
		return "", fmt.Errorf("write codex profile %s: %w", group, err)
	}
	return path, nil
}

// cleanupGroupProfiles removes the profiles of groups that no longer exist.
func cleanupGroupProfiles(keep map[string]bool) {
	dir, err := codexHome()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		group, ok := strings.CutSuffix(e.Name(), ".config.toml")
		if ok && group != "" && !keep[group] {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				slog.Warn("cleanup codex profile", "group", group, "error", err)
			}
		}
	}
}

// writeDefaultProfile merges the aidog provider into the global config.toml.
func writeDefaultProfile(port int) error {
	config, err := CodexConfigRead()
	if err != nil {
		return err
	}
	config.Set("model_provider", "aidog")
	providers := obj(config.Get("model_providers"))
	if providers == nil {
		providers = NewObject()
		config.Set("model_providers", providers)
	}
	providers.Set("aidog", codexProvider(port))
	if old, err := CodexConfigRead(); err == nil && equal(old, config) {
		return nil
	}
	return CodexConfigWrite(config)
}

// removeDefaultProfile takes back what writeDefaultProfile added.
func removeDefaultProfile() error {
	config, err := CodexConfigRead()
	if err != nil {
		return err
	}
	changed := false
	if config.Get("model_provider") == "aidog" {
		config.Del("model_provider")
		changed = true
	}
	if providers := obj(config.Get("model_providers")); providers != nil {
		if _, ok := providers.Del("aidog"); ok {
			changed = true
		}
		if providers.Len() == 0 {
			config.Del("model_providers")
		}
	}
	if !changed {
		return nil
	}
	return CodexConfigWrite(config)
}

// RemoveDefaultCodexProfile takes the aidog provider out of config.toml.
func RemoveDefaultCodexProfile() error { return removeDefaultProfile() }

// CodexHome is $CODEX_HOME, else ~/.codex.
func CodexHome() (string, error) { return codexHome() }
