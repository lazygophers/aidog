// Package releasebuild checks the release build entry points (make go-kernel / go-desktop,
// scripts/go-build.sh, also used by .github/workflows/release-go.yml).
package releasebuild

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	root    = "../.."
	version = "9.9.9-selftest"
	// Present only in a preset that is not oss (the marker of the Rust self-check).
	privateMarker = "lazygophers/ccplugin"
)

func output(t *testing.T, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s%s", name, args, err, out, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// build runs a Makefile target and returns the binary path.
func build(t *testing.T, target, binary, tags string) string {
	t.Helper()
	dir := t.TempDir()
	output(t, "make", "-s", "-C", root, target, "VERSION="+version, "GO_TAGS="+tags, "GO_OUT="+dir)
	return filepath.Join(dir, binary)
}

func TestInjectedVersionAndPresetSet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs make") // shortcut: the Windows build is only exercised by the release workflow
	}
	for _, tags := range []string{"", "oss_only"} {
		kernel := build(t, "go-kernel", "aidog-kernel", tags)
		if got := output(t, kernel, "--version"); got != "aidog-kernel "+version {
			t.Errorf("tags %q: kernel --version = %q", tags, got)
		}
		bin, err := os.ReadFile(kernel)
		if err != nil {
			t.Fatal(err)
		}
		if got := bytes.Contains(bin, []byte(privateMarker)); got != (tags == "") {
			t.Errorf("tags %q: non-oss preset in the binary = %v", tags, got)
		}
	}
	desktop := build(t, "go-desktop", "aidog", "oss_only")
	if got := output(t, desktop, "--version"); got != version {
		t.Errorf("desktop --version = %q", got)
	}
}

func TestDefaults(t *testing.T) {
	if got := output(t, "go", "-C", root, "run", "./cmd/aidog-kernel", "--version"); got != "aidog-kernel dev" {
		t.Errorf("version without injection = %q", got)
	}
	count := func(tags string) (n int) {
		files := output(t, "go", "-C", root, "list", "-tags", tags, "-f", `{{join .EmbedFiles "\n"}}`, "./internal/platform")
		for _, f := range strings.Fields(files) {
			if strings.HasPrefix(f, "presets/") {
				n++
			}
		}
		return n
	}
	// One oss preset for each of claude, codex and pi.
	if oss, all := count("oss_only"), count(""); oss != 3 || all <= oss {
		t.Errorf("embedded presets: oss_only %d, default %d", oss, all)
	}
}
