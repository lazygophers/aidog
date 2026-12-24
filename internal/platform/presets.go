package platform

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// Copies of src-tauri/defaults/{settings,codex,pi}; a test keeps them identical. Release builds
// that must ship only the oss presets (Rust: GITHUB_ACTIONS=true) pass -tags oss_only.
//
//go:embed presets/*/oss.json
var ossPresets embed.FS

var presetFiles fs.FS = ossPresets

// Preset is one recommended configuration.
type Preset struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Config any    `json:"config"`
}

// OSSSettings is the bundled open-source Claude Code preset as shipped (display name included).
func OSSSettings() []byte {
	b, _ := fs.ReadFile(ossPresets, "presets/settings/oss.json")
	return b
}

var presetDirs = map[string]string{"claude": "settings", "codex": "codex", "pi": "pi"}

// Presets lists the recommended configurations of a tool.
func Presets(kind string) ([]Preset, error) {
	dir, ok := presetDirs[kind]
	if !ok {
		return nil, fmt.Errorf("unsupported preset kind: %s", kind)
	}
	files, err := fs.Glob(presetFiles, "presets/"+dir+"/*.json")
	if err != nil {
		return nil, err
	}
	out := []Preset{}
	for _, f := range files {
		id := strings.TrimSuffix(path.Base(f), ".json")
		raw, err := fs.ReadFile(presetFiles, f)
		if err != nil {
			return nil, err
		}
		v, ok := jsonValue(string(raw))
		if !ok {
			return nil, fmt.Errorf("preset %s: invalid JSON", id)
		}
		p := Preset{id, id, v}
		if o, ok := v.(map[string]any); ok {
			if n, ok := o["_aidog_preset_name"].(string); ok {
				p.Name = n
			}
			delete(o, "_aidog_preset_name")
		}
		out = append(out, p)
	}
	return out, nil
}
