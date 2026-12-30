package uistate

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func openDB(t *testing.T) *db.DB {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	// An explicit key file: the lookup never reaches the system keychain.
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(home, "master.key"))
	d, err := db.OpenAll(filepath.Join(home, ".aidog"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func u16(s string) []byte {
	var out []byte
	for _, c := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, c)
	}
	return out
}

// webkitDB writes a LocalStorage database as WebKit does (WAL, ItemTable, UTF-16LE blobs).
func webkitDB(t *testing.T, path string, age time.Duration, items map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	s.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "CREATE TABLE ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB NOT NULL ON CONFLICT FAIL)"} {
		if _, err := s.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range items {
		if _, err := s.Exec("INSERT INTO ItemTable VALUES (?, ?)", k, u16(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func stored(d *db.DB, key string) string {
	router.InvalidateSettings(d)
	v, _ := router.RawSetting(d, Scope, key)
	return v
}

func want(t *testing.T, d *db.DB, values map[string]string) {
	t.Helper()
	for k, v := range values {
		if got := stored(d, k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestMigrateMac(t *testing.T) {
	d := openDB(t)
	home := t.TempDir()
	cur := filepath.Join(home, "Library/WebKit/com.aidog.desktop/WebsiteData")
	old := filepath.Join(home, "Library/WebKit/com.aidog.app/WebsiteData")
	webkitDB(t, filepath.Join(cur, "Default/h1/h1/LocalStorage/localstorage.sqlite3"), 0, map[string]string{
		"aidog.lastNav": "logs", "aidog.platforms.view": "platform", "aidog.home.startHidden": "1",
		"aidog-popover-config-cache": `{"items":[],"t":"中😀"}`, "aidog-settings": "not moved",
	})
	// Older file of the same app and the old identifier only fill what is still missing.
	webkitDB(t, filepath.Join(cur, "LocalStorage/tauri_localhost_0.localstorage"), time.Hour, map[string]string{
		"aidog.lastNav": "stale", "aidog.sidebar.collapsed": "1",
	})
	webkitDB(t, filepath.Join(old, "LocalStorage/tauri_localhost_0.localstorage"), 0, map[string]string{
		"aidog.lastNav": "old-app", "aidog.plugins.marketIntroDismissed": "1",
	})
	if err := db.SetSetting(d, Scope, "aidog.platforms.view", `"group"`); err != nil {
		t.Fatal(err)
	}

	Migrate(d, Roots{GOOS: "darwin", Home: home})

	want(t, d, map[string]string{
		"aidog.lastNav":                      `"logs"`,
		"aidog.sidebar.collapsed":            `"1"`,
		"aidog.plugins.marketIntroDismissed": `"1"`,
		"aidog.home.startHidden":             `"1"`,
		"aidog.platforms.view":               `"group"`,
		"aidog-popover-config-cache":         `"{\"items\":[],\"t\":\"中😀\"}"`,
		"aidog-settings":                     "",
		marker:                               "true",
	})
}

func TestMigrateRunsOnce(t *testing.T) {
	d := openDB(t)
	home := t.TempDir()
	Migrate(d, Roots{GOOS: "darwin", Home: home}) // nothing to find
	webkitDB(t, filepath.Join(home, "Library/WebKit/com.aidog.desktop/WebsiteData/LocalStorage/tauri_localhost_0.localstorage"), 0,
		map[string]string{"aidog.lastNav": "logs"})
	Migrate(d, Roots{GOOS: "darwin", Home: home})
	want(t, d, map[string]string{marker: "true", "aidog.lastNav": ""})
}

func TestMigrateBrokenFileStillReadsTheRest(t *testing.T) {
	d := openDB(t)
	home := t.TempDir()
	base := filepath.Join(home, "Library/WebKit/com.aidog.desktop/WebsiteData/LocalStorage")
	webkitDB(t, filepath.Join(base, "tauri_localhost_0.localstorage"), time.Hour, map[string]string{"aidog.lastNav": "logs"})
	if err := os.WriteFile(filepath.Join(base, "broken.localstorage"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	Migrate(d, Roots{GOOS: "darwin", Home: home})
	want(t, d, map[string]string{marker: "true", "aidog.lastNav": `"logs"`})
}

func TestMigrateLinux(t *testing.T) {
	d := openDB(t)
	home := t.TempDir()
	webkitDB(t, filepath.Join(home, ".local/share/com.aidog.desktop/localstorage/tauri_localhost_0.localstorage"), 0,
		map[string]string{"aidog.lastNav": "logs"})
	webkitDB(t, filepath.Join(home, "xdg/com.aidog.app/storage/a/b/LocalStorage/localstorage.sqlite3"), 0,
		map[string]string{"aidog.home.startHidden": "1"})
	Migrate(d, Roots{GOOS: "linux", Home: home})
	want(t, d, map[string]string{"aidog.lastNav": `"logs"`, "aidog.home.startHidden": ""})

	d = openDB(t)
	Migrate(d, Roots{GOOS: "linux", Home: home, XDGDataHome: filepath.Join(home, "xdg")})
	want(t, d, map[string]string{"aidog.lastNav": "", "aidog.home.startHidden": `"1"`})
}

// LevelDB encoders for the WebView2 fixture.
func lp(b []byte, s string) []byte { return append(binary.AppendUvarint(b, uint64(len(s))), s...) }

func logRecord(seq uint64, ops ...[2]string) []byte { // value "" deletes
	batch := binary.LittleEndian.AppendUint64(nil, seq)
	batch = binary.LittleEndian.AppendUint32(batch, uint32(len(ops)))
	for _, op := range ops {
		if op[1] == "" {
			batch = lp(append(batch, 0), op[0])
		} else {
			batch = lp(lp(append(batch, 1), op[0]), op[1])
		}
	}
	rec := binary.LittleEndian.AppendUint16(make([]byte, 4), uint16(len(batch)))
	return append(append(rec, 1), batch...)
}

// table is one SSTable with a single data block, stored snappy compressed.
func table(seq uint64, items ...[2]string) []byte {
	block := func(kv [][2]string) []byte {
		var b []byte
		for _, e := range kv {
			b = binary.AppendUvarint(binary.AppendUvarint(append(b, 0), uint64(len(e[0]))), uint64(len(e[1])))
			b = append(append(b, e[0]...), e[1]...)
		}
		return binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(b, 0), 1)
	}
	var internal [][2]string
	for _, e := range items {
		internal = append(internal, [2]string{string(binary.LittleEndian.AppendUint64([]byte(e[0]), seq<<8|1)), e[1]})
	}
	raw := block(internal)
	// A snappy stream of one literal.
	packed := append(binary.AppendUvarint(nil, uint64(len(raw))), 61<<2, byte(len(raw)-1), byte((len(raw)-1)>>8))
	packed = append(packed, raw...)
	file := append(append([]byte{}, packed...), 1, 0, 0, 0, 0)
	handle := func(off, n int) string {
		return string(binary.AppendUvarint(binary.AppendUvarint(nil, uint64(off)), uint64(n)))
	}
	index := block([][2]string{{"zzzzzzzzz", handle(0, len(packed))}})
	indexAt := len(file)
	file = append(append(file, index...), 0, 0, 0, 0, 0)
	footer := append([]byte(handle(0, 0)), handle(indexAt, len(index))...)
	footer = append(footer, make([]byte, 40-len(footer))...)
	return append(file, binary.LittleEndian.AppendUint64(footer, 0xdb4775248b80fb57)...)
}

func TestMigrateWindows(t *testing.T) {
	d := openDB(t)
	local := t.TempDir()
	dir := filepath.Join(local, "com.aidog.desktop/EBWebView/Default/Local Storage/leveldb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	key := func(origin, k string) string { return "_" + origin + "\x00\x01" + k }
	prod, dev := "http://tauri.localhost", "http://localhost:1420"
	latin1 := func(v string) string { return "\x01" + v }
	utf := func(v string) string { return "\x00" + string(u16(v)) }
	must := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	must("000005.ldb", table(1,
		[2]string{key(prod, "aidog.lastNav"), latin1("old")},
		[2]string{key(prod, "aidog.home.startHidden"), latin1("1")},
		[2]string{key(prod, "aidog-popover-config-cache"), utf("中")},
		[2]string{key(dev, "aidog.lastNav"), latin1("dev")},
		[2]string{key(dev, "aidog.sidebar.collapsed"), latin1("1")},
	))
	must("000006.log", logRecord(10,
		[2]string{key(prod, "aidog.lastNav"), latin1("logs")},
		[2]string{key(prod, "aidog.home.startHidden"), ""},
	))
	Migrate(d, Roots{GOOS: "windows", LocalAppData: local})
	want(t, d, map[string]string{
		"aidog.lastNav":              `"logs"`,
		"aidog.home.startHidden":     "",
		"aidog.sidebar.collapsed":    `"1"`,
		"aidog-popover-config-cache": `"中"`,
	})
}
