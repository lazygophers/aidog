package desktop

import (
	"os"
	"strings"
	"testing"
)

// The Go installer must land on the Tauri installation: same directory, same registry keys, same
// update switches (tauri-bundler 2.12.4 installer.nsi). makensis is not available to the tests.
func TestWindowsInstallerKeepsTheTauriInstallation(t *testing.T) {
	b, err := os.ReadFile("../../packaging/windows/installer.nsi")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`!define PRODUCTNAME "AiDog"`, `!define MANUFACTURER "aidog"`, `!define MAINBINARYNAME "aidog"`,
		`Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCTNAME}`, `Software\${MANUFACTURER}`,
		"RequestExecutionLevel user", `"$LOCALAPPDATA\${PRODUCTNAME}"`, "SetRegView 64",
		`"/P"`, `"/R"`, `"/NS"`, `"/UPDATE"`, `"/ARGS"`, `Software\Classes\aidog`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("installer.nsi lacks %s", want)
		}
	}
}

// The reinstall page, the downgrade choice and the "delete app data" box of Tauri's script.
func TestWindowsInstallerHasTheMaintenancePages(t *testing.T) {
	b, err := os.ReadFile("../../packaging/windows/installer.nsi")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Page custom PageReinstall PageLeaveReinstall", "${VersionCompare}", "Add/Reinstall components",
		"Uninstall before installing", "Do not uninstall", "A newer version of ${PRODUCTNAME} is already installed!",
		"StrCpy $R1 \"$R1 _?=$4\"", "Delete the application data", "un.ConfirmShow", "un.ConfirmLeave",
		"$DeleteAppDataCheckboxState = 1", `RmDir /r "$APPDATA\${BUNDLEID}"`, `RmDir /r "$LOCALAPPDATA\${BUNDLEID}"`,
		`RmDir /r "$LOCALAPPDATA\${PRODUCTNAME}\WebView2"`, `RmDir /r "$APPDATA\${PRODUCTNAME}"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("installer.nsi lacks %s", want)
		}
	}
}
