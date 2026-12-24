package plugin

// Rust plugin_cmd/test_cache.rs and the retention tests of test_plugin_cmd.rs.

import (
	"os"
	"path/filepath"
	"testing"
)

func versions(t *testing.T) *Manager {
	t.Helper()
	m := testManager(t)
	for _, v := range []string{"1.0.0", "2.0.0"} {
		mustInstall(t, m, with(pkg("acme", "acme/a"), "version", v))
	}
	return m
}

func (m *Manager) at(path string) string { return filepath.Join(m.root, path) }

func pin(id, version string) func() {
	switchLock.Lock()
	defer switchLock.Unlock()
	return pinVersion(id, version)
}

func TestUninstallKeepsPinnedVersion(t *testing.T) {
	m := versions(t)
	release := pin("acme", "2.0.0")
	must(t, m.Uninstall("acme"))
	if exists(m.at("platform/acme/1.0.0")) || !exists(m.at("platform/acme/2.0.0")) {
		t.Error("pinned version handling")
	}
	release()
	removed, err := m.CleanupOrphans()
	must(t, err)
	if removed.Dirs != 1 || exists(m.at("platform/acme")) {
		t.Errorf("removed %+v", removed)
	}
}

func TestOrphanCleanup(t *testing.T) {
	m := versions(t)
	for _, dir := range []string{"platform/ghost/1.0.0", "middleware/ghost-mw/0.1.0"} {
		must(t, os.MkdirAll(m.at(dir), 0o755))
		must(t, os.WriteFile(m.at(dir+"/package.json"), []byte("{}"), 0o644))
	}
	must(t, os.MkdirAll(m.at(".staging-abc"), 0o755))
	must(t, os.MkdirAll(m.at("platform/acme/.stage-xyz"), 0o755))
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("x"), 0o644))
	must(t, os.Symlink(outside, m.at("platform/linked")))
	removed, err := m.CleanupOrphans()
	must(t, err)
	if removed.Dirs != 4 || removed.Bytes < 4 {
		t.Errorf("removed %+v", removed)
	}
	if exists(m.at("platform/ghost")) || exists(m.at(".staging-abc")) || exists(m.at("platform/acme/.stage-xyz")) ||
		!exists(m.at("platform/acme/1.0.0")) || !exists(filepath.Join(outside, "keep.txt")) {
		t.Error("wrong directories removed")
	}
	if again, _ := m.CleanupOrphans(); again.Dirs != 0 {
		t.Error("not idempotent")
	}
}

func TestClearCache(t *testing.T) {
	m := versions(t)
	exec(t, m, "INSERT INTO plugin_index_cache (url, body, etag, last_modified, fetched_at) VALUES ('https://x/index.json', X'5B5D', '', '', 5)")
	release := pin("acme", "1.0.0")
	r, err := m.ClearCache()
	must(t, err)
	if r.IndexEntries != 1 || r.RetiredVersions != 0 || !exists(m.at("platform/acme/1.0.0")) {
		t.Errorf("pinned: %+v", r)
	}
	release()
	r, err = m.ClearCache()
	must(t, err)
	if r.IndexEntries != 0 || r.RetiredVersions != 1 || r.Bytes <= 2 || exists(m.at("platform/acme/1.0.0")) ||
		exists(m.at("platform/acme/.retired-1.0.0")) || !exists(m.at("platform/acme/2.0.0")) {
		t.Errorf("report %+v", r)
	}
}

func TestRetention(t *testing.T) {
	m := versions(t)
	for _, f := range []string{"platform/acme/.retired-1.0.0", "platform/acme/.retired-2.0.0"} {
		must(t, os.WriteFile(m.at(f), []byte("1000000"), 0o600))
	}
	must(t, os.MkdirAll(m.at("platform/unknown/1.0.0"), 0o755))
	must(t, os.WriteFile(m.at("platform/unknown/.retired-1.0.0"), []byte("1000000"), 0o600))
	deadline := int64(1_000_000 + retentionSeconds)
	run := func(at int64, kept bool) {
		t.Helper()
		_, err := m.CleanupRetired(at)
		must(t, err)
		if exists(m.at("platform/acme/1.0.0")) != kept {
			t.Errorf("at %d: kept=%v", at, !kept)
		}
	}
	run(deadline-1, true)
	first, second := pin("acme", "1.0.0"), pin("acme", "1.0.0")
	run(deadline, true)
	second()
	run(deadline, true)
	first()
	run(deadline, false)
	if !exists(m.at("platform/acme/2.0.0")) || !exists(m.at("platform/unknown/1.0.0")) {
		t.Error("current or unknown version removed")
	}
}
