package db

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, ^uint32(0), ^uint32(0), &windows.Overlapped{})
}

// As in Rust, a rewrite is refused where the directory entry cannot be made durable.
func syncDir(path string) error {
	return errors.New("database migration refused: durable directory sync is unavailable for " + path)
}
