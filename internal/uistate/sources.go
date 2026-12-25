package uistate

// Where wry 0.57 / tauri 2.12 kept localStorage:
//   - macOS: wry uses WKWebsiteDataStore.defaultDataStore, so WebKit puts it under
//     ~/Library/WebKit/<bundle id>/WebsiteData: LocalStorage/<origin>.localstorage (older
//     layout) or Default/<hash>/<hash>/LocalStorage/localstorage.sqlite3
//     (WebsiteDataStoreCocoa.mm, LocalStorageManager.cpp, OriginStorageManager.cpp).
//   - Windows and Linux: tauri sets the data directory to <local data>/<identifier>
//     (tauri manager/webview.rs). WebView2 keeps a Chromium profile in EBWebView/Default;
//     WebKitGTK gets it as base data directory (wry webkitgtk/web_context.rs).

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf16"
)

type source struct {
	path  string
	items func() (map[string]string, error)
}

func sources(r Roots, id string) []source {
	var patterns []string
	switch r.GOOS {
	case "darwin":
		base := filepath.Join(r.Home, "Library", "WebKit", id, "WebsiteData")
		patterns = []string{
			filepath.Join(base, "Default", "*", "*", "LocalStorage", "localstorage.sqlite3"),
			filepath.Join(base, "LocalStorage", "*.localstorage"),
		}
	case "windows":
		dir := filepath.Join(r.LocalAppData, id, "EBWebView", "Default", "Local Storage", "leveldb")
		if r.LocalAppData == "" {
			return nil
		}
		if _, err := os.Stat(dir); err != nil {
			return nil
		}
		return []source{{dir, func() (map[string]string, error) { return levelDBItems(dir) }}}
	default:
		data := r.XDGDataHome
		if data == "" {
			data = filepath.Join(r.Home, ".local", "share")
		}
		base := filepath.Join(data, id)
		patterns = []string{
			filepath.Join(base, "*", "*", "*", "LocalStorage", "localstorage.sqlite3"),
			filepath.Join(base, "localstorage", "*.localstorage"),
		}
	}
	type found struct {
		path string
		at   time.Time
	}
	var files []found
	for _, p := range patterns {
		names, _ := filepath.Glob(p) // only a malformed pattern fails
		for _, n := range names {
			at := time.Time{}
			// WebKit writes through the WAL, so it can be newer than the database.
			for _, f := range []string{n, n + "-wal"} {
				if st, err := os.Stat(f); err == nil && st.ModTime().After(at) {
					at = st.ModTime()
				}
			}
			files = append(files, found{n, at})
		}
	}
	slices.SortStableFunc(files, func(a, b found) int { return b.at.Compare(a.at) })
	var out []source
	for _, f := range files {
		out = append(out, source{f.path, func() (map[string]string, error) { return webkitItems(f.path) }})
	}
	return out
}

// webkitItems reads a copy of a WebKit LocalStorage database, so the old files stay untouched.
func webkitItems(path string) (map[string]string, error) {
	tmp, err := os.MkdirTemp("", "aidog-webview-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	copied := filepath.Join(tmp, "storage.db")
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(path + suffix)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(copied+suffix, b, 0o600); err != nil {
			return nil, err
		}
	}
	s, err := sql.Open("sqlite3", copied) // registered by the driver internal/db imports
	if err != nil {
		return nil, err
	}
	defer s.Close()
	rows, err := s.Query("SELECT key, value FROM ItemTable")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = utf16LE(v) // WebKit binds strings as UTF-16 blobs
	}
	return out, rows.Err()
}

func utf16LE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}
