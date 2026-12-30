package desktop

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var pkg bytes.Buffer
	gz := gzip.NewWriter(&pkg)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return pkg.Bytes()
}

func TestPrivilegedInstallScriptIsTauris(t *testing.T) {
	got := privilegedScript("/Apps/Ai'Dog.app", "/tmp/new", `/tmp/o"ld`)
	jxa := "function run(argv) {\n  ObjC.import(\"stdio\");\n  return $.renamex_np(argv[0], argv[1], 2) === 0 ? \"swapped\" : \"failed\";\n}"
	command := `case "$(/usr/bin/osascript -l JavaScript -e '` + jxa + `' '/tmp/new' '/Apps/Ai'\''Dog.app' 2>/dev/null)" in swapped) rm -rf '/tmp/new';; failed) mv -f '/Apps/Ai'\''Dog.app' '/tmp/o"ld' && { mv -f '/tmp/new' '/Apps/Ai'\''Dog.app' || { mv -f '/tmp/o"ld' '/Apps/Ai'\''Dog.app'; exit 1; }; } && rm -rf '/tmp/o"ld';; *) exit 1;; esac`
	want := "do shell script \"" + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(command) + "\" with administrator privileges"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestUpdateAsksForAdministratorWhenTheAppDirectoryIsNotWritable(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getuid() == 0 {
		t.Skip("macOS, not root")
	}
	root := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir())
	apps := filepath.Join(root, "Applications")
	exe := filepath.Join(apps, "AiDog.app", "Contents", "MacOS", "aidog")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("old"), 0o755)
	os.Chmod(apps, 0o500)
	defer os.Chmod(apps, 0o755)
	var ran []string
	u := &Updater{OS: "darwin", Exe: func() (string, error) { return exe, nil },
		Run: func(name string, args ...string) error {
			ran = append([]string{name}, args...)
			return nil
		}}
	if err := u.apply(tarball(t, map[string]string{"AiDog.app/Contents/MacOS/aidog": "new"})); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 3 || ran[0] != "/usr/bin/osascript" || ran[1] != "-e" ||
		!strings.HasSuffix(ran[2], "with administrator privileges") || !strings.Contains(ran[2], filepath.Join(apps, "AiDog.app")) {
		t.Errorf("ran %q", ran)
	}
	// A refused prompt leaves the app as it was.
	u.Run = func(string, ...string) error { return os.ErrPermission }
	if err := u.apply(tarball(t, map[string]string{"AiDog.app/Contents/MacOS/aidog": "new"})); err == nil {
		t.Error("refusal not reported")
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("app holds %q", b)
	}
}

// An app that never made it back keeps its backup beside itself (tauri's keep_backup_if_not_restored).
func TestPreviousAppIsKeptWhenTheInstallLosesIt(t *testing.T) {
	dir := t.TempDir()
	app, backup := filepath.Join(dir, "AiDog.app"), filepath.Join(dir, "tmp", "old")
	os.MkdirAll(backup, 0o755)
	want := filepath.Join(dir, "AiDog (previous version).app")
	if got := keepPrevious(app, backup); got != want {
		t.Errorf("kept at %q", got)
	}
	if _, err := os.Stat(want); err != nil {
		t.Error(err)
	}
	if got := keepPrevious(want, backup); got != "" {
		t.Errorf("app in place, yet %q", got)
	}
}
