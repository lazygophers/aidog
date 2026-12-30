//go:build !darwin && !windows

package autostart

import "errors"

// There is no Linux desktop build.
func Enable(string, string) error { return errors.ErrUnsupported }
func Disable(string) error        { return errors.ErrUnsupported }
func Enabled(string) bool         { return false }
