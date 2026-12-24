// Package aitools is the MCP, skills, subagent, profile and variable commands (Rust aidog_mcp,
// aidog_skills and aidog_core/src/ai_tools_cmd).
package aitools

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
	"github.com/lazygophers/aidog/internal/router"
)

// home is dirs::home_dir: the HOME variable.
func home() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", errText("cannot resolve home directory")
	}
	return h, nil
}

type errText string

func (e errText) Error() string { return string(e) }

func homeFile(parts ...string) (string, error) {
	h, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{h}, parts...)...), nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func nowMs() int64 { return time.Now().UnixMilli() }

// jsonText is serde_json::to_string of a plain value: compact, no HTML escaping.
func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	o, err := extconf.Parse(b)
	if err != nil {
		return "null"
	}
	return extconf.Compact(o)
}

// getSetting decodes the stored JSON of scope/key into v; false when missing or not that shape.
func getSetting(d *db.DB, scope, key string, v any) bool {
	raw, ok := router.RawSetting(d, scope, key)
	return ok && json.Unmarshal([]byte(raw), v) == nil
}

func setSetting(d *db.DB, scope, key string, v any) error {
	err := db.SetSetting(d, scope, key, jsonText(v))
	router.InvalidateSettings(d)
	return err
}

func warn(msg string, err error, args ...any) {
	slog.Warn(msg, append(args, "error", err)...)
}
