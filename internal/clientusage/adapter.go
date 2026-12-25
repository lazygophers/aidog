package clientusage

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

var itoa = strconv.Itoa

// codes are the supported clients, in registry order.
var codes = []string{"claude_code", "codex", "gemini_cli", "opencode"}

// adapter is what differs between the clients. Callers check the consent switch first.
type adapter struct {
	// billing is the official platform used for pricing; empty matches by model name.
	billing string
	root    func() (string, bool)
	// scan reads an appended file from an offset; nil for replaced-as-a-whole files (opencode).
	scan func(path string, offset int64, lastID, root string) (scan, error)
}

func underHome(parts ...string) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	return filepath.Join(append([]string{home}, parts...)...), true
}

var adapters = map[string]adapter{
	"claude_code": {"anthropic", func() (string, bool) { return underHome(".claude", "projects") }, scanClaude},
	// Rust read ~/sessions without CODEX_HOME; corrected by decision (2026-12-25).
	"codex": {"openai", func() (string, bool) {
		if home, ok := os.LookupEnv("CODEX_HOME"); ok {
			return filepath.Join(home, "sessions"), true
		}
		return underHome(".codex", "sessions")
	}, scanCodex},
	"gemini_cli": {"gemini", func() (string, bool) { return underHome(".gemini", "tmp") }, scanGemini},
	"opencode":   {"", opencodeRoot, nil},
}

// sortPaths orders by path components, as Rust sorts PathBuf.
func sortPaths(p []string) {
	slices.SortFunc(p, func(a, b string) int {
		return cmp.Compare(strings.ReplaceAll(filepath.ToSlash(a), "/", "\x00"), strings.ReplaceAll(filepath.ToSlash(b), "/", "\x00"))
	})
}

// files lists the files of one client below root.
func files(code, root string) []string {
	if code == "opencode" {
		return opencodeFiles(root)
	}
	var out []string
	var walk func(string)
	walk = func(dir string) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if isDir(p) {
				walk(p)
			} else if filepath.Ext(p) == ".jsonl" {
				out = append(out, p)
			}
		}
	}
	walk(root)
	sortPaths(out)
	return out
}

func acceptsEvent(code, path string) bool {
	switch filepath.Ext(path) {
	case ".jsonl":
		return true
	case ".json", ".db", ".db-wal":
		return code == "opencode"
	}
	return false
}
