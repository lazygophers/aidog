package releasebuild

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lazygophers/aidog/internal/desktop"
	"github.com/lazygophers/aidog/internal/kernel"
)

// Checks real release files: AIDOG_RELEASE_DIR holds the assets and the latest.json written by
// latestjson. The public key is the official one unless AIDOG_UPDATE_PUBKEY_B64 is set (a test key).
func TestBuiltRelease(t *testing.T) {
	dir := os.Getenv("AIDOG_RELEASE_DIR")
	if dir == "" {
		t.Skip("set AIDOG_RELEASE_DIR to check built release files")
	}
	text, err := os.ReadFile(filepath.Join(dir, "latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version   string
		Platforms map[string]map[string]string
	}
	if err := json.Unmarshal(text, &m); err != nil || len(m.Platforms) == 0 {
		t.Fatalf("latest.json: %v, %d platforms", err, len(m.Platforms))
	}
	for key, p := range m.Platforms {
		data, err := os.ReadFile(filepath.Join(dir, path.Base(p["url"])))
		if err != nil {
			t.Fatal(err)
		}
		if err := kernel.VerifyPackage(data, p["signature"], m.Version); err != nil {
			t.Errorf("%s: %v", key, err)
		} else {
			t.Logf("%s: %s verified", key, path.Base(p["url"]))
		}
	}

	// The desktop updater installs this machine's archive over a stand-in bundle.
	if runtime.GOOS != "darwin" {
		return
	}
	srv := httptest.NewServer(nil)
	defer srv.Close()
	for _, p := range m.Platforms {
		p["url"] = srv.URL + "/" + path.Base(p["url"])
	}
	local, _ := json.Marshal(map[string]any{"version": m.Version, "platforms": m.Platforms})
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(dir)))
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, _ *http.Request) { w.Write(local) })
	srv.Config.Handler = mux
	t.Setenv("AIDOG_UPDATE_MANIFEST_URL", srv.URL+"/manifest")

	exe := filepath.Join(t.TempDir(), "AiDog.app", "Contents", "MacOS", "aidog")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &desktop.Updater{Current: "0.0.1", Exe: func() (string, error) { return exe, nil }, OS: "darwin"}
	info, err := u.Check()
	if err != nil || info == nil {
		t.Fatalf("check: %+v %v", info, err)
	}
	data, err := u.Download(info.RID, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Install(info.RID, data); err != nil {
		t.Fatal(err)
	}
	if got := output(t, exe, "--version"); got != m.Version {
		t.Errorf("installed --version = %q", got)
	}
}
