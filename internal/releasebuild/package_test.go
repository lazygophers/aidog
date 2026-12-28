package releasebuild

import (
	"crypto/sha1"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"testing"
)

// plistValues flattens a property list: key -> the strings (or true/false) below it.
func plistValues(t *testing.T, path string) map[string]string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	d := xml.NewDecoder(strings.NewReader(string(text)))
	key, element := "", ""
	for {
		token, err := d.Token()
		if err == io.EOF {
			return values
		}
		if err != nil {
			t.Fatal(err)
		}
		switch v := token.(type) {
		case xml.StartElement:
			element = v.Name.Local
			if element == "true" || element == "false" {
				values[key] += element
			}
		case xml.EndElement:
			element = ""
		case xml.CharData:
			switch element {
			case "key":
				key = string(v)
				values[key] += ""
			case "string":
				values[key] += string(v)
			}
		}
	}
}

// The keys and values of the Info.plist that tauri-bundler wrote into the installed 0.1.22 app. Only
// the minimum system differs: Tauri declared 10.13, the Go 1.27 runtime starts on macOS 13.
func TestInfoPlistMatchesTauri(t *testing.T) {
	want := map[string]string{
		"CFBundleDevelopmentRegion":     "English",
		"CFBundleDisplayName":           "AiDog",
		"CFBundleExecutable":            "aidog",
		"CFBundleIdentifier":            "com.aidog.desktop",
		"CFBundleInfoDictionaryVersion": "6.0",
		"CFBundleName":                  "AiDog",
		"CFBundlePackageType":           "APPL",
		"CFBundleShortVersionString":    "@VERSION@",
		"CFBundleVersion":               "@VERSION@",
		"CSResourcesFileMapped":         "true",
		"LSMinimumSystemVersion":        "13.0",
		"CFBundleIconFile":              "icon.icns",
		"CFBundleURLTypes":              "",
		"CFBundleURLSchemes":            "aidog",
		"CFBundleURLName":               "com.aidog.desktop aidog",
		"CFBundleTypeRole":              "Editor",
		"LSRequiresCarbon":              "true",
		"NSHighResolutionCapable":       "true",
	}
	got := plistValues(t, root+"/packaging/macos/Info.plist")
	for k := range maps.Keys(want) {
		if v, ok := got[k]; !ok || v != want[k] {
			t.Errorf("%s = %q (present %v), want %q", k, v, ok, want[k])
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected key %s", k)
		}
	}
}

// Tauri's installer opened with a welcome page, hidden in passive mode (the auto update).
func TestNSISWelcomePage(t *testing.T) {
	text, err := os.ReadFile(root + "/packaging/windows/installer.nsi")
	if err != nil {
		t.Fatal(err)
	}
	const page = "!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive\n!insertmacro MUI_PAGE_WELCOME\n"
	welcome, license := strings.Index(string(text), page), strings.Index(string(text), "MUI_PAGE_LICENSE")
	if welcome < 0 || license < welcome {
		t.Errorf("welcome page before the license: welcome at %d, license at %d", welcome, license)
	}
}

// uuidV5 is the name based UUID (RFC 9562) tauri-bundler derives the MSI identifiers with.
func uuidV5(namespace [16]byte, name string) string {
	b := sha1.Sum(append(namespace[:], name...))
	b[6], b[8] = b[6]&0x0f|0x50, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// The Go MSI upgrades a Tauri MSI install only with the same UpgradeCode and main component.
func TestMSIKeepsTauriIdentifiers(t *testing.T) {
	dns := [16]byte{0x6b, 0xa7, 0xb8, 0x10, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	tauri := [16]byte{0xfd, 0x85, 0x95, 0xa8, 0x17, 0xa3, 0x47, 0x4e, 0xa6, 0x16, 0x76, 0x14, 0x8d, 0xfa, 0x0c, 0x7b}
	text, err := os.ReadFile(root + "/packaging/windows/aidog.wxs")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`UpgradeCode="` + uuidV5(dns, "AiDog.exe.app.x64") + `"`,
		`<Component Id="Path" Guid="` + uuidV5(tauri, "com.aidog.desktop") + `"`,
		`Manufacturer="aidog"`,
		`Key="Software\aidog\AiDog"`,
		`Key="Software\Classes\aidog"`,
	} {
		if !strings.Contains(string(text), want) {
			t.Errorf("aidog.wxs lacks %s", want)
		}
	}
}
