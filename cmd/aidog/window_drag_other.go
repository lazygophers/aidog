//go:build !(windows && (amd64 || arm64))

package main

import "github.com/egoist/mygo"

// hookDrag is for Windows; macOS hooks the web view class in showMain.
func (s *shell) hookDrag(*mygo.Window) {}
