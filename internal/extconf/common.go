package extconf

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// home is dirs::home_dir().
func home() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot resolve home directory")
	}
	return h, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// writeFile is std::fs::write: truncate in place, keep the mode of an existing file.
func writeFile(p, content string) error { return os.WriteFile(p, []byte(content), 0o666) }

// readOr is read_to_string(..).unwrap_or_default().
func readOr(p string) string { b, _ := os.ReadFile(p); return string(b) }

// atomicWrite writes a sibling temp file, restores the mode bits and renames it over path
// (ai_tools_cmd/profile.rs::atomic_write). A zero mode leaves the default one.
func atomicWrite(path, content string, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmp := filepath.Join(dir, filepath.Base(path)+"."+rand.Text()+".aidogtmp")
	err := writeFile(tmp, content)
	if err == nil && mode != 0 {
		err = os.Chmod(tmp, mode.Perm())
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// modeOf is the permission bits of an existing file, else zero.
func modeOf(p string) fs.FileMode {
	if i, err := os.Stat(p); err == nil {
		return i.Mode().Perm()
	}
	return 0
}

// setting is db get_setting: the parsed value, false when there is none.
func setting(d *db.DB, scope, key string) (any, bool) {
	raw, ok := router.RawSetting(d, scope, key)
	if !ok {
		return nil, false
	}
	v, err := Parse([]byte(raw))
	return v, err == nil
}

func setSetting(d *db.DB, scope, key string, v any) error {
	err := db.SetSetting(d, scope, key, Compact(v))
	router.InvalidateSettings(d)
	return err
}

// ProxyPort lets other packages read the same port.
func ProxyPort(d *db.DB) (int, error) { return proxyPort(d) }

// GetSetting and PutSetting keep the key order of the stored JSON.
func GetSetting(d *db.DB, scope, key string) (any, bool)   { return setting(d, scope, key) }
func PutSetting(d *db.DB, scope, key string, v any) error { return setSetting(d, scope, key, v) }

// proxyPort is load_proxy_settings().port.
func proxyPort(d *db.DB) (int, error) {
	raw, ok := router.RawSetting(d, "proxy", "settings")
	if !ok {
		return 9890, nil
	}
	v, err := Parse([]byte(raw))
	if err == nil {
		if n, ok := get(v, "port").(interface{ Int64() (int64, error) }); ok {
			if p, e := n.Int64(); e == nil && p >= 0 && p <= 65535 {
				return int(p), nil
			}
		}
		err = fmt.Errorf("invalid port")
	}
	return 0, fmt.Errorf("parse proxy settings: %w", err)
}
