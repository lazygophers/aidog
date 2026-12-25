package desktop

import (
	"os"
	"path/filepath"
	"strings"
)

// installerKind is the package type that installed the app. Tauri stamps it into the binary when it
// bundles; the Go build ships one binary in both Windows packages, so what each package leaves is
// read: the MSI writes its directory under HKLM, NSIS puts uninstall.exe beside the app. MSI comes
// first because it can install over an NSIS directory. "" (a portable copy) asks for no
// installer's key.
func installerKind(goos, exeDir, msiDir string, hasUninstaller bool) string {
	switch goos {
	case "darwin":
		return "app"
	case "linux":
		return "appimage"
	}
	if msiDir != "" && strings.EqualFold(strings.TrimRight(msiDir, `\`), strings.TrimRight(exeDir, `\`)) {
		return "msi"
	}
	if hasUninstaller {
		return "nsis"
	}
	return ""
}

func (u *Updater) installer() string {
	if u.Installer != nil {
		return u.Installer()
	}
	dir, uninstaller := "", false
	if u.Exe != nil {
		if exe, err := u.Exe(); err == nil {
			dir = filepath.Dir(exe)
			_, err = os.Stat(filepath.Join(dir, "uninstall.exe"))
			uninstaller = err == nil
		}
	}
	return installerKind(u.os(), dir, msiInstallDir(), uninstaller)
}
