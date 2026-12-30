// Command emit prints the built-in status line script of the segments read from stdin
// (JSON array, or null for the defaults). Argument: main | subagent. Used by ../build.mjs.
package main

import (
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/extconf"
)

func main() {
	log.SetFlags(0)
	in, err := io.ReadAll(os.Stdin)
	check(err)
	segments, err := extconf.Parse(in)
	check(err)
	// A throwaway database with its own key file: neither ~/.aidog nor the keychain is touched.
	dir, err := os.MkdirTemp("", "statusline-emit-*")
	check(err)
	defer os.RemoveAll(dir)
	check(os.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(dir, "master.key")))
	d, err := db.OpenAll(dir)
	check(err)
	defer d.Close()
	check(d.Migrate())
	// The goldens carry the zh-Hans prefixes.
	check(extconf.PutSetting(d, "app", "locale", extconf.NewObject("locale", "zh-Hans")))
	stored := extconf.NewObject("enabled", true, "segments", segments)
	_, err = os.Stdout.WriteString(extconf.PreviewStatusline(d, stored, os.Args[1] == "main"))
	check(err)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
