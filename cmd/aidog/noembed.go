//go:build !embedui

package main

import (
	"fmt"
	"io/fs"
	"os"
)

func frontend(dir string) (fs.FS, error) {
	if _, err := os.Stat(dir + "/ui/index.html"); err != nil {
		return nil, fmt.Errorf("no built frontend in %s (run yarn build, or pass --ui-dir): %w", dir, err)
	}
	return os.DirFS(dir), nil
}
