//go:build !windows

package desktop

import "os/exec"

func msiInstallDir() string { return "" }

func startInstaller(name string, args ...string) error { return exec.Command(name, args...).Start() }
