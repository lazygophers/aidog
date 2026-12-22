//go:build !windows

package db

import (
	"os"
	"syscall"
)

// lockFile takes the exclusive lock Rust's File::lock takes; closing f releases it.
func lockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
