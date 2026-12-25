//go:build !windows

package desktop

import (
	"os"
	"syscall"
)

// sameVolume reports whether a rename between the two can work.
func sameVolume(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Lstat(b)
	if errX != nil || errY != nil {
		return false
	}
	return x.Sys().(*syscall.Stat_t).Dev == y.Sys().(*syscall.Stat_t).Dev
}
