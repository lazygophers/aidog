//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
)

// tryLock takes an exclusive file lock without blocking; held reports that someone else has it.
func tryLock(f *os.File) (held bool, err error) {
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}
