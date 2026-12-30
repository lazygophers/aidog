package plugin

// Removing package files: uninstall, orphan directories, retired versions.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"entgo.io/ent/dialect/sql"

	"github.com/lazygophers/aidog/internal/db"
	pic "github.com/lazygophers/aidog/internal/db/ent/maindb/pluginindexcache"
)

// Removed counts deleted directories and their bytes.
type Removed struct {
	Dirs  uint32
	Bytes uint64
}

// CacheClearReport is the result of clearing the plugin caches.
type CacheClearReport struct {
	IndexEntries    uint32 `json:"index_entries"`
	RetiredVersions uint32 `json:"retired_versions"`
	Bytes           uint64 `json:"bytes"`
}

func dirSize(path string) (n uint64) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if info.Mode().IsRegular() {
		return uint64(info.Size())
	}
	if !info.IsDir() {
		return 0
	}
	entries, _ := os.ReadDir(path)
	for _, e := range entries {
		n += dirSize(filepath.Join(path, e.Name()))
	}
	return n
}

func (r *Removed) remove(path string) error {
	n := dirSize(path)
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	r.Dirs++
	r.Bytes += n
	return nil
}

// readDir is empty for a missing directory.
func readDir(path string) ([]os.DirEntry, error) {
	l, err := os.ReadDir(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return l, err
}

// isRealDir: exists and is a directory, not a link.
func isRealDir(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && info.IsDir(), err
}

func removePackageFiles(root, id string) (removed Removed, err error) {
	if !isFileName(id) {
		return removed, errors.New("invalid package id")
	}
	for _, kind := range kinds {
		parent := filepath.Join(root, kind, id)
		if ok, err := isRealDir(parent); err != nil {
			return removed, err
		} else if !ok {
			continue
		}
		items, err := os.ReadDir(parent)
		if err != nil {
			return removed, err
		}
		kept := false
		for _, item := range items {
			p := filepath.Join(parent, item.Name())
			switch {
			case item.Type()&fs.ModeSymlink != 0 || pinned(id, strings.TrimPrefix(item.Name(), ".retired-")):
				kept = true
			case item.IsDir():
				if err := removed.remove(p); err != nil {
					return removed, err
				}
			default:
				if err := os.Remove(p); err != nil {
					return removed, err
				}
			}
		}
		if !kept {
			_ = os.Remove(parent)
		}
	}
	return removed, nil
}

// CleanupOrphans removes temporary directories and directories of packages no longer installed.
func (m *Manager) CleanupOrphans() (removed Removed, err error) {
	switchLock.Lock()
	defer switchLock.Unlock()
	packages, err := listPackages(m.d)
	if err != nil {
		return removed, err
	}
	known := map[string]bool{}
	for _, p := range packages {
		known[p.ID] = true
	}
	temps := func(dir string) error {
		items, err := readDir(dir)
		if err != nil {
			return err
		}
		for _, item := range items {
			if item.IsDir() && isTempDir(item.Name()) {
				if err := removed.remove(filepath.Join(dir, item.Name())); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := temps(m.root); err != nil {
		return removed, err
	}
	for _, kind := range kinds {
		items, err := readDir(filepath.Join(m.root, kind))
		if err != nil {
			return removed, err
		}
		for _, item := range items {
			p := filepath.Join(m.root, kind, item.Name())
			switch {
			case !item.IsDir():
			case known[item.Name()]:
				err = temps(p)
			case !pinnedPackage(item.Name()):
				err = removed.remove(p)
			}
			if err != nil {
				return removed, err
			}
		}
	}
	return removed, nil
}

// CleanupRetired removes versions retired more than 7 days before at (unix seconds).
func (m *Manager) CleanupRetired(at int64) (removed Removed, err error) {
	switchLock.Lock()
	defer switchLock.Unlock()
	packages, err := listPackages(m.d)
	if err != nil {
		return removed, err
	}
	for _, pkg := range packages {
		for _, kind := range kinds {
			parent := filepath.Join(m.root, kind, pkg.ID)
			if ok, err := isRealDir(parent); err != nil {
				return removed, err
			} else if !ok {
				continue
			}
			items, err := os.ReadDir(parent)
			if err != nil {
				return removed, err
			}
			for _, item := range items {
				version, ok := strings.CutPrefix(item.Name(), ".retired-")
				if !ok || !item.Type().IsRegular() {
					continue
				}
				marker := filepath.Join(parent, item.Name())
				text, err := os.ReadFile(marker)
				if err != nil {
					continue
				}
				since, err := strconv.ParseInt(strings.TrimSpace(string(text)), 10, 64)
				if err != nil || since <= 0 || !mayRemove(since, at, version == pkg.Version, pinned(pkg.ID, version)) {
					continue
				}
				path, err := findVersion(m.root, pkg.ID, version)
				if err != nil || filepath.Dir(path) != parent {
					continue
				}
				data, err := os.ReadFile(filepath.Join(path, packageFile))
				if err != nil {
					continue
				}
				man, err := ParseManifest(data)
				if err != nil || man.ID != pkg.ID || !man.Version.EqualsText(version) {
					continue
				}
				if err := removed.remove(path); err != nil {
					return removed, err
				}
				if err := os.Remove(marker); err != nil {
					return removed, err
				}
			}
		}
	}
	return removed, nil
}

// ClearCache drops the market index cache and every retired version.
func (m *Manager) ClearCache() (*CacheClearReport, error) {
	var entries, size int64
	tx, err := m.d.Main.Writer.Tx(db.Bg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var rows []struct {
		Size    int64 `sql:"size"`
		Entries int64 `sql:"entries"`
	}
	err = tx.PluginIndexCache.Query().Modify(func(s *sql.Selector) {
		s.SelectExpr(sql.Raw("COALESCE(SUM(LENGTH("+s.C(pic.FieldBody)+")), 0) AS `size`"), db.CountAll("entries"))
	}).Scan(db.Bg, &rows)
	if err != nil {
		return nil, err
	}
	size, entries = rows[0].Size, rows[0].Entries
	if _, err := tx.PluginIndexCache.Delete().Exec(db.Bg); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	retired, err := m.CleanupRetired(1<<63 - 1)
	if err != nil {
		return nil, err
	}
	return &CacheClearReport{uint32(entries), retired.Dirs, uint64(max(size, 0)) + retired.Bytes}, nil
}
