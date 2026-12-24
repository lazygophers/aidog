package extconf

// Read-only views of ~/.claude (settings.rs).

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ReadClaudeSettings is ~/.claude/settings.json.
func ReadClaudeSettings() (any, error) {
	h, err := home()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(h, ".claude", "settings.json")
	if !exists(path) {
		return nil, fmt.Errorf("~/.claude/settings.json not found")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	v, err := Parse(content)
	if err != nil {
		return nil, fmt.Errorf("parse settings: %w", err)
	}
	return v, nil
}

// OutputStyles are the names of ~/.claude/output-styles/*.md: frontmatter name, else file name.
func OutputStyles() ([]string, error) {
	h, err := home()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(h, ".claude", "output-styles")
	entries, _ := os.ReadDir(dir)
	names := []string{}
	for _, e := range entries {
		stem, ok := strings.CutSuffix(e.Name(), ".md")
		if !ok || stem == "" {
			continue
		}
		name := stem
		if rest, ok := strings.CutPrefix(readOr(filepath.Join(dir, e.Name())), "---"); ok {
			if front, _, ok := strings.Cut(rest, "\n---"); ok {
				var meta map[string]any
				if yaml.Unmarshal([]byte(front), &meta) == nil {
					if n, ok := meta["name"].(string); ok && n != "" {
						name = n
					}
				}
			}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
