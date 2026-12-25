package kernel

// Port of Rust aidog_kernel/src/update_test.rs and update.rs::batch8, against a local fake download
// server. The key pair and signature are the Rust test's one-time TEST ONLY vectors.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/proxy"
)

const (
	testPubKey  = "dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWduIHB1YmxpYyBrZXk6IDQ1QkQ3NDlDMDI1MzE4MkIKUldRckdGTUNuSFM5UlpRcHZJNnM2Q0FKQjVuUTN5VVZtUEpBR1FWZnN0S0lNLzMxNUtndkthS00K"
	testSig     = "dW50cnVzdGVkIGNvbW1lbnQ6IHNpZ25hdHVyZSBmcm9tIHRhdXJpIHNlY3JldCBrZXkKUlVRckdGTUNuSFM5UlZKR0dCODJraGsrUjNxMHppbHZrREtnVFhDZ2NxaDkrZDNocVNUbzlUTmJhNXZtU1NURnhRdmNRcEh3UjBKSnNVRVdYelQ3NjdDMklYQWxLRUhhUFFrPQp0cnVzdGVkIGNvbW1lbnQ6IHRpbWVzdGFtcDoxNzk1NjI3MzM4CWZpbGU6cGF5bG9hZC5iaW4JdmVyc2lvbjo5LjkuOQo4UUtLZFpjcTBUeUlxLytHKytEMHlYVE1SOHNMMHlFQ1gxaWJaNzNQc0V1QWNwSm9zNjlFTm1HT1lZYVRiUEs4VzBkbUNtTS9COE9YTy9ydEhlaDJBQT09Cg=="
	testPayload = "aidog-kernel-update-test-payload-v1\n"
)

type fakeRelease struct {
	version, signature string
	pkg                string
	manifest           string // replaces the generated manifest
	status, pkgStatus  int
	truncate           bool
}

// fixture serves rel and returns an updater whose running binary is a fake one in a temp dir.
func fixture(t *testing.T, rel *fakeRelease) (*Updater, string) {
	t.Helper()
	srv := httptest.NewServer(nil)
	t.Cleanup(srv.Close)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest.json" {
			if rel.status != 0 {
				w.WriteHeader(rel.status)
				return
			}
			if rel.manifest != "" {
				_, _ = w.Write([]byte(rel.manifest))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": or(rel.version, "9.9.9"), "platforms": map[string]any{
				PlatformKey(): map[string]string{"url": srv.URL + "/pkg", "signature": or(rel.signature, testSig)}}})
			return
		}
		if rel.pkgStatus != 0 {
			w.WriteHeader(rel.pkgStatus)
			return
		}
		if rel.truncate {
			_, _ = w.Write([]byte("0123456789"))
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write([]byte(or(rel.pkg, testPayload)))
	})
	t.Setenv("AIDOG_UPDATE_MANIFEST_URL", srv.URL+"/latest.json")
	t.Setenv("AIDOG_UPDATE_PUBKEY_B64", testPubKey)
	dir := t.TempDir()
	exe := filepath.Join(dir, "bin", "aidog-kernel")
	must(t, os.MkdirAll(filepath.Dir(exe), 0o755))
	must(t, os.WriteFile(exe, []byte("old-binary"), 0o755))
	u := New("0.1.22", filepath.Join(dir, ".aidog"))
	u.Exe = func() (string, error) { return exe, nil }
	return u, exe
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func errorHas(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("error %v, want %q", err, part)
	}
}

func phaseName(u *Updater) string { s, _ := u.Status()["phase"].(map[string]any)["phase"].(string); return s }

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return string(b)
}

func TestDownloadVerifiesAndInstalls(t *testing.T) {
	u, exe := fixture(t, &fakeRelease{})
	v, err := u.Check()
	must(t, err)
	if v != "9.9.9" {
		t.Fatalf("check = %q", v)
	}
	must(t, u.Download())
	ready := u.Status()["phase"].(map[string]any)
	if ready["phase"] != "ready_to_install" || ready["version"] != "9.9.9" || read(t, ready["staged"].(string)) != testPayload {
		t.Fatalf("phase %v", ready)
	}
	if v, err := u.Install(); err != nil || v != "9.9.9" {
		t.Fatalf("install %q %v", v, err)
	}
	if read(t, exe) != testPayload || read(t, filepath.Join(filepath.Dir(exe), "aidog-kernel.bak")) != "old-binary" {
		t.Error("binary or backup wrong")
	}
	// The staged file is not executable; the installed one must stay so.
	info, err := os.Stat(exe)
	must(t, err)
	if info.Mode().Perm() != 0o755 {
		t.Errorf("installed mode %o", info.Mode().Perm())
	}
}

func TestBadPackagesAreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		rel  fakeRelease
		want string
	}{
		"tampered":      {fakeRelease{pkg: "tampered bytes"}, "signature verification failed"},
		"other version": {fakeRelease{version: "8.8.8"}, "signed version 9.9.9 does not match announced 8.8.8; refusing"},
		"bad base64":    {fakeRelease{signature: "%%%"}, "invalid base64"},
		"bad signature": {fakeRelease{signature: base64.StdEncoding.EncodeToString([]byte("garbage"))}, "decode package signature"},
		"truncated":     {fakeRelease{truncate: true}, "download interrupted after 10 bytes"},
		"not found":     {fakeRelease{pkgStatus: 404}, "fetch package"},
		"no platform":   {fakeRelease{manifest: `{"version":"9.9.9","platforms":{}}`}, `manifest has no entry for platform key "` + PlatformKey() + `"`},
	} {
		t.Run(name, func(t *testing.T) {
			u, _ := fixture(t, &c.rel)
			errorHas(t, u.Download(), c.want)
			if p := phaseName(u); p != "failed" {
				t.Errorf("phase %s", p)
			}
			_, err := u.Install()
			errorHas(t, err, "nothing ready to install (phase: failed)")
			if left, _ := os.ReadDir(filepath.Join(u.DataDir, "updates")); len(left) != 0 {
				t.Errorf("staged files left: %v", left)
			}
		})
	}
}

func TestCheckVersions(t *testing.T) {
	rel := &fakeRelease{}
	u, _ := fixture(t, rel)
	for version, want := range map[string]string{"9.9.9": "9.9.9", "v9.9.9": "v9.9.9", "0.1.23-rc.1": "0.1.23-rc.1", "0.1.22+1": "0.1.22+1", "0.1.22": "", "0.1.22-rc.1": "", "0.0.1": ""} {
		rel.version = version
		if got, err := u.Check(); err != nil || got != want {
			t.Errorf("check %s = %q %v, want %q", version, got, err, want)
		}
	}
	rel.version = "9.9"
	_, err := u.Check()
	errorHas(t, err, `invalid semver "9.9"`)
	for manifest, want := range map[string]string{
		"{bad":            "manifest is not valid latest.json",
		`{"platforms":{}}`: "manifest is not valid latest.json",
		`{"version":"9.9.9","platforms":null}`:        "manifest is not valid latest.json",
		`{"version":"9.9.9","platforms":{"x":{}}}`:    "manifest is not valid latest.json",
		`{"version":"9.9.9"}`:                         "manifest has no entry for platform key",
	} {
		rel.manifest = manifest
		_, err := u.Check()
		errorHas(t, err, want)
	}
	rel.status = 500
	_, err = u.Check()
	errorHas(t, err, "fetch manifest")
	if phaseName(u) != "idle" {
		t.Errorf("phase %s", phaseName(u))
	}
}

func TestHTTPSManifestRefusesPlainAsset(t *testing.T) {
	t.Setenv("AIDOG_UPDATE_MANIFEST_URL", "https://updates.example/latest.json")
	m := manifest{version: "9.9.9", platforms: map[string]pending{PlatformKey(): {url: "http://x/pkg"}}}
	_, err := entry(m)
	errorHas(t, err, "package url must be https when the manifest is served over TLS, got: http://x/pkg")
	t.Setenv("AIDOG_UPDATE_MANIFEST_URL", "http://127.0.0.1:1/latest.json")
	_, err = entry(m)
	must(t, err)
}

func TestReplaceFailureKeepsOldBinary(t *testing.T) {
	u, exe := fixture(t, &fakeRelease{})
	must(t, u.Download())
	backup := filepath.Join(filepath.Dir(exe), "aidog-kernel.bak")
	must(t, os.MkdirAll(filepath.Join(backup, "occupied"), 0o755))
	_, err := u.Install()
	errorHas(t, err, "backup current binary")
	if read(t, exe) != "old-binary" || phaseName(u) != "ready_to_install" {
		t.Errorf("binary %q phase %s", read(t, exe), phaseName(u))
	}
	must(t, os.RemoveAll(backup))
	_, err = u.Install()
	must(t, err)
	if read(t, exe) != testPayload {
		t.Error("retry did not install")
	}
	staged := u.Status()["phase"].(map[string]any)["staged"].(string)
	must(t, os.Remove(staged))
	_, err = u.Install()
	errorHas(t, err, "staged file missing: "+staged)
}

func TestBusyAndIdleGuards(t *testing.T) {
	u, _ := fixture(t, &fakeRelease{})
	_, err := u.Install()
	errorHas(t, err, "nothing ready to install (phase: idle)")
	errorHas(t, u.Confirm(), "nothing ready to install (phase: idle)")
	must(t, u.Download())
	_, err = u.Check()
	errorHas(t, err, "update already in progress (phase: ready_to_install)")
	errorHas(t, u.Download(), "update already in progress (phase: ready_to_install)")
}

func TestConfirmDrainsThenRestarts(t *testing.T) {
	u, _ := fixture(t, &fakeRelease{})
	must(t, u.Download())
	restarted := make(chan struct{})
	u.Restart = func() { close(restarted) }
	release, ok := proxy.Admit()
	if !ok {
		t.Fatal("not admitted before confirm")
	}
	t.Cleanup(func() { proxy.AbortDrain() })
	done := make(chan error, 1)
	go func() { done <- u.Confirm() }()
	select {
	case <-restarted:
		t.Fatal("restarted with a request in flight")
	case <-time.After(100 * time.Millisecond):
	}
	if _, ok := proxy.Admit(); ok {
		t.Error("admitted while draining")
	}
	if phaseName(u) != "restarting" || u.Status()["inflight"] != 1 {
		t.Errorf("status %v", u.Status())
	}
	release()
	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("no restart after drain")
	}
	must(t, <-done)
}

func TestConfirmRestartsAfterTheDrainTimeout(t *testing.T) {
	u, _ := fixture(t, &fakeRelease{})
	if u.DrainTimeout != 30*time.Second {
		t.Fatalf("timeout %s", u.DrainTimeout)
	}
	must(t, u.Download())
	u.DrainTimeout = 20 * time.Millisecond
	restarted := false
	u.Restart = func() { restarted = true }
	release, _ := proxy.Admit()
	t.Cleanup(func() { proxy.AbortDrain(); release() })
	must(t, u.Confirm())
	if !restarted {
		t.Error("no restart")
	}
}

// The five routes behind the management gate, on the Go kernel's own server.
func TestRoutes(t *testing.T) {
	u, _ := fixture(t, &fakeRelease{status: 500})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	must(t, err)
	t.Cleanup(func() { d.Close() })
	must(t, d.Migrate())
	admin := mgmt.New(d)
	front := httptest.NewServer(admin)
	t.Cleanup(front.Close)
	call := func(name string) (int, string) {
		resp, err := http.Post(front.URL+"/api/rpc/"+name, "text/plain", strings.NewReader("{"))
		must(t, err)
		defer resp.Body.Close()
		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)
		return resp.StatusCode, b.String()
	}
	want := func(name string, status int, body string) {
		t.Helper()
		if s, b := call(name); s != status || !strings.Contains(b, body) {
			t.Errorf("%s = %d %s, want %d %s", name, s, b, status, body)
		}
	}
	want("kernel_update_status", 404, "") // not installed: the desktop shell
	admin.Routes = u.Routes()
	want("kernel_update_status", 200, `{"current_version":"0.1.22","inflight":0,"phase":{"phase":"idle"},"platform_key":"`+PlatformKey()+`","updates_enabled":true}`)
	want("kernel_update_check", 502, `{"error":"fetch manifest: `)
	want("kernel_update_install", 400, `{"error":"nothing ready to install (phase: idle)"}`)
	want("kernel_update_confirm", 400, `{"error":"nothing ready to install (download and install first)"}`)
	want("kernel_update_download", 200, `{"started":true}`)
	for i := 0; phaseName(u) != "failed"; i++ {
		if i > 100 {
			t.Fatal("background download did not fail")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Both values must stay those of the desktop updater while tauri.conf.json exists.
func TestUpstreamMatchesTauriConfig(t *testing.T) {
	b, err := os.ReadFile("../../src-tauri/tauri.conf.json")
	if os.IsNotExist(err) {
		t.Skip("Rust removed")
	}
	must(t, err)
	var conf struct {
		Plugins struct {
			Updater struct {
				Endpoints []string
				Pubkey    string
			}
		}
	}
	must(t, json.Unmarshal(b, &conf))
	t.Setenv("AIDOG_UPDATE_MANIFEST_URL", "")
	t.Setenv("AIDOG_UPDATE_PUBKEY_B64", "")
	if ManifestURL() != conf.Plugins.Updater.Endpoints[0] || publicKey() != conf.Plugins.Updater.Pubkey {
		t.Error("endpoint or public key differ from tauri.conf.json")
	}
}
