//go:build !darwin

package native

import "errors"

// HideOnDeactivate is NSWindow.hidesOnDeactivate, macOS only.
func HideOnDeactivate(uintptr) {}

// HookFileDrag reports files dragged over web views of an Objective-C class, macOS only.
func HookFileDrag(string, func(Drag)) bool { return false }

// Swap exchanges two paths in one step, macOS only.
func Swap(string, string) error { return errors.ErrUnsupported }
