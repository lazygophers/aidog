package desktop

import (
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

// msiInstallDir is where packaging/windows/aidog.wxs says it installed, "" without an MSI install.
func msiInstallDir() string {
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\aidog\AiDog`, registry.QUERY_VALUE|view)
		if err != nil {
			continue
		}
		dir, _, err := k.GetStringValue("InstallDir")
		k.Close()
		if err == nil {
			return dir
		}
	}
	return ""
}

// startInstaller leaves the installer running. msiexec reads its own command line, so the already
// quoted arguments go through as they are.
func startInstaller(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if strings.HasSuffix(strings.ToLower(name), "msiexec.exe") {
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: syscall.EscapeArg(name) + " " + strings.Join(args, " ")}
	}
	return cmd.Start()
}
