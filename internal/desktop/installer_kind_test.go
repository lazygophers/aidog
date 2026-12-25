package desktop

import (
	"os"
	"runtime"
	"slices"
	"testing"
)

func TestInstallerKind(t *testing.T) {
	for _, c := range []struct {
		os, exeDir, msiDir string
		uninstaller        bool
		want               string
	}{
		{"windows", `C:\Program Files\AiDog`, `c:\program files\aidog\`, false, "msi"},
		{"windows", `C:\Users\a\AppData\Local\AiDog`, `C:\Users\a\AppData\Local\AiDog`, true, "msi"}, // MSI over an NSIS directory
		{"windows", `C:\Users\a\AppData\Local\AiDog`, "", true, "nsis"},
		{"windows", `C:\Users\a\AppData\Local\AiDog`, `C:\Program Files\AiDog\`, true, "nsis"},
		{"windows", `D:\portable`, "", false, ""},
		{"darwin", "/x", "", false, "app"},
		{"linux", "/x", "", false, "appimage"},
	} {
		if got := installerKind(c.os, c.exeDir, c.msiDir, c.uninstaller); got != c.want {
			t.Errorf("installerKind(%+v) = %q", c, got)
		}
	}
}

// As tauri-plugin-updater: {os}-{arch}-{installer}, then {os}-{arch}.
func TestUpdaterKeysFollowTheInstaller(t *testing.T) {
	base := "windows-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	for kind, want := range map[string][]string{
		"msi": {base + "-msi", base}, "nsis": {base + "-nsis", base}, "": {base},
	} {
		u := &Updater{OS: "windows", Installer: func() string { return kind }}
		if got := u.keys(); !slices.Equal(got, want) {
			t.Errorf("%q: keys %v, want %v", kind, got, want)
		}
	}
}

// An .msi package runs through msiexec with the arguments of the Tauri updater.
func TestUpdaterRunsTheMSI(t *testing.T) {
	t.Setenv("SYSTEMROOT", "")
	var name, ext string
	var ran []string
	pkg := "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1msi"
	u := &Updater{OS: "windows", Args: []string{"--flag", "a b"}, Quit: func() {},
		Run: func(n string, args ...string) error {
			name, ran = n, args
			if len(args) > 1 {
				p := args[1][1 : len(args[1])-1]
				b, err := os.ReadFile(p)
				if string(b) == pkg {
					ext = p[len(p)-4:]
				}
				os.Remove(p)
				return err
			}
			return nil
		}}
	if err := u.apply([]byte(pkg)); err != nil {
		t.Fatal(err)
	}
	want := []string{"/passive", "/promptrestart", "AUTOLAUNCHAPP=True", `LAUNCHAPPARGS="--flag ""a b"""`}
	if name != "msiexec.exe" || len(ran) != 6 || ran[0] != "/i" || ext != ".msi" || !slices.Equal(ran[2:], want) {
		t.Errorf("ran %s %q (ext %q)", name, ran, ext)
	}
}
