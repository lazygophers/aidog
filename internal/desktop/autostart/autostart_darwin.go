package autostart

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func plist(home string) string { return filepath.Join(home, "Library", "LaunchAgents", Name+".plist") }

// Enable writes the LaunchAgent exactly as auto-launch 0.6.0 does (path not XML-escaped, as there).
func Enable(home, exe string) error {
	if err := os.MkdirAll(filepath.Dir(plist(home)), 0o755); err != nil {
		return err
	}
	data := `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n" +
		"<plist version=\"1.0\">\n  <dict>\n  <key>Label</key>\n  <string>" + Name + "</string>\n  " +
		"<key>AssociatedBundleIdentifiers</key>\n  <array></array>\n  " +
		"<key>ProgramArguments</key>\n  <array><string>" + exe + "</string></array>\n  " +
		"<key>RunAtLoad</key>\n  <true/>\n  </dict>\n</plist>"
	return os.WriteFile(plist(home), []byte(data), 0o644)
}

// Disable removes the LaunchAgent; none is fine.
func Disable(home string) error {
	if err := os.Remove(plist(home)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Enabled reports whether the LaunchAgent exists.
func Enabled(home string) bool {
	_, err := os.Stat(plist(home))
	return err == nil
}
