package db

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// foreignFiles read database files that belong to other programs, which have no ent schema here.
var foreignFiles = []string{
	"internal/aitools/compress_stats.go",
	"internal/clientusage/opencode.go",
	"internal/clientusage/transcript.go",
	"internal/importexport/ccswitch.go",
	"internal/rest2/session.go",
	"internal/uistate/sources.go",
}

// Queries on AiDog's own files go through the ent clients, which only know the tables and
// columns of the schemas.
func TestOnlyThisPackageWritesSQL(t *testing.T) {
	root, err := filepath.Abs("../..")
	must(t, err)
	handle := regexp.MustCompile(`\.(Write|Read)\.(Query|Exec|Begin|Prepare|Conn)|\.(Main|Platform|Log|ClientUsage)\.(Write|Read)\b`)
	var found []string
	for _, dir := range []string{"cmd", "internal", "tools"} {
		must(t, filepath.WalkDir(filepath.Join(root, dir), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if e.IsDir() {
				if rel == "internal/db" {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if m := handle.Find(src); m != nil {
				t.Errorf("%s uses %s; use Writer and Reader", rel, m)
			}
			// A column added later but not set here would go back to its default on every write.
			if strings.Contains(string(src), "UpdateNewValues()") {
				t.Errorf("%s uses UpdateNewValues; name the columns to update", rel)
			}
			f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, i := range f.Imports {
				if i.Path.Value == `"database/sql"` {
					found = append(found, rel)
				}
			}
			return nil
		}))
	}
	for _, f := range found {
		if !slices.Contains(foreignFiles, f) {
			t.Errorf("%s uses database/sql; use the ent clients of internal/db", f)
		}
	}
	for _, f := range foreignFiles {
		if !slices.Contains(found, f) {
			t.Errorf("%s no longer uses database/sql; remove it from foreignFiles", f)
		}
	}
}
