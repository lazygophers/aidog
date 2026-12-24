package plugin

// The versioned package directories: <root>/<kind>/<id>/<version>/ (Rust version_store.rs).

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

var kinds = []string{"platform", "middleware"}

// copyTree copies plain files and directories only.
func copyTree(source, target string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, e := range entries {
		from, to := filepath.Join(source, e.Name()), filepath.Join(target, e.Name())
		switch {
		case e.IsDir():
			if err := os.Mkdir(to, 0o755); err != nil {
				return err
			}
			if err := copyTree(from, to); err != nil {
				return err
			}
		case e.Type().IsRegular():
			b, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			if err := os.WriteFile(to, b, 0o644); err != nil {
				return err
			}
		default:
			return errors.New("unsupported package entry")
		}
	}
	return nil
}

// stagePackage copies a source directory under root; the caller removes it.
func stagePackage(root, source string) (string, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(root, ".staging-")
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		_ = os.RemoveAll(stage)
		return "", osErr(err)
	}
	from, err := canonical(source)
	if err != nil {
		return fail(err)
	}
	to, err := canonical(stage)
	if err != nil {
		return fail(err)
	}
	if rel, err := filepath.Rel(from, to); err == nil && filepath.IsLocal(rel) {
		return fail(errors.New("package directory contains the staging directory"))
	}
	if err := copyTree(from, stage); err != nil {
		return fail(err)
	}
	return stage, nil
}

func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func findVersion(root, id, version string) (string, error) {
	if !isFileName(id) || !isFileName(version) {
		return "", errors.New("invalid package id or version")
	}
	found := ""
	for _, kind := range kinds {
		p := filepath.Join(root, kind, id, version)
		info, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return "", err
		case !info.IsDir():
			return "", errors.New("invalid package version path")
		case found != "":
			return "", errors.New("package version exists in both kinds")
		default:
			found = p
		}
	}
	if found == "" {
		return "", errors.New("package version not found")
	}
	return found, nil
}

// sameDir reports whether two directories hold the same files.
func sameDir(left, right string) (bool, error) {
	a, err := os.ReadDir(left)
	if err != nil {
		return false, err
	}
	b, err := os.ReadDir(right)
	if err != nil {
		return false, err
	}
	if len(a) != len(b) {
		return false, nil
	}
	for i, e := range a {
		if e.Name() != b[i].Name() || e.Type() != b[i].Type() {
			return false, nil
		}
		x, y := filepath.Join(left, e.Name()), filepath.Join(right, e.Name())
		if e.IsDir() {
			if same, err := sameDir(x, y); err != nil || !same {
				return false, err
			}
			continue
		}
		p, err := os.ReadFile(x)
		if err != nil {
			return false, err
		}
		q, err := os.ReadFile(y)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(p, q) {
			return false, nil
		}
	}
	return true, nil
}

var errVersionContent = errors.New("package version conflicts with existing contents")

// saveFiles writes <kindRoot>/<id>/<version> atomically; an existing directory must be identical.
// published is true when the directory is new.
func saveFiles(kindRoot, id, version string, files map[string][]byte, conflict error) (published bool, err error) {
	if !isFileName(id) || !isFileName(version) {
		return false, errors.New("invalid package id or version")
	}
	parent := filepath.Join(kindRoot, id)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return false, err
	}
	stage, err := os.MkdirTemp(parent, ".stage-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(stage)
	for _, name := range sortedKeys(files) {
		if err := os.WriteFile(filepath.Join(stage, name), files[name], 0o644); err != nil {
			return false, err
		}
	}
	target := filepath.Join(parent, version)
	if _, err := os.Stat(target); err == nil {
		same, err := sameDir(stage, target)
		if err != nil {
			return false, err
		}
		if !same {
			return false, conflict
		}
		return false, nil
	}
	if err := os.Rename(stage, target); err != nil {
		return false, fmt.Errorf("发布插件版本失败：%w", err)
	}
	return true, nil
}

func retirementMarker(versionPath string) string {
	return filepath.Join(filepath.Dir(versionPath), ".retired-"+filepath.Base(versionPath))
}

func clearRetirement(versionPath string) error {
	err := os.Remove(retirementMarker(versionPath))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// markRetired records when a version stopped being current; an existing marker is not replaced.
func markRetired(versionPath string, at int64) error {
	f, err := os.OpenFile(retirementMarker(versionPath), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strconv.FormatInt(at, 10))
	return errors.Join(err, f.Sync(), f.Close())
}

const retentionSeconds = 7 * 24 * 60 * 60

func mayRemove(retiredAt, at int64, current, inFlight bool) bool {
	return !current && !inFlight && at-retiredAt >= retentionSeconds
}

var tempPrefixes = []string{".staging-", ".stage-", ".src-"}

func isTempDir(name string) bool {
	return slices.ContainsFunc(tempPrefixes, func(p string) bool { return len(name) >= len(p) && name[:len(p)] == p })
}
