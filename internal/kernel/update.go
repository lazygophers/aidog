// Package kernel is the headless kernel's self-update: manifest, download, minisign check, atomic
// replacement with rollback, drain and restart. Port of Rust aidog_kernel/src/update.rs.
//
// Release contract: the desktop updater's Ed25519 key and latest.json; kernel assets sit under the
// platform keys OS-ARCH-kernel. latest.json itself is unsigned, so the signature's trusted comment
// must name the announced version (no old package under a new number). The binary lives in a
// directory the service user can write (systemd sample: /var/lib/aidog/bin; else ~/.local/bin).
package kernel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/plugin"
	"github.com/lazygophers/aidog/internal/proxy"
)

// RestartExitCode makes systemd's Restart=on-failure start the new binary (EX_TEMPFAIL).
const RestartExitCode = 75

const defaultManifestURL = "https://github.com/lazygophers/aidog/releases/latest/download/latest.json"

// Updater holds the update state of this process.
type Updater struct {
	// DataDir is ~/.aidog; packages are staged in its updates directory.
	DataDir string
	// Exe is the running binary, the one that gets replaced.
	Exe func() (string, error)
	// Restart is called once the drain after a confirmed update is over.
	Restart func()
	// DrainTimeout bounds that drain (the desktop waits longer, on purpose).
	DrainTimeout time.Duration

	current string
	mu      sync.Mutex
	phase   phase
}

type phase struct {
	name       string // idle checking downloading ready_to_install installing failed restarting
	downloaded uint64
	total      *uint64
	version    string
	staged     string
	err        string
}

// New is an idle updater for the version current.
func New(current, dataDir string) *Updater {
	return &Updater{DataDir: dataDir, Exe: os.Executable, Restart: func() { os.Exit(RestartExitCode) },
		DrainTimeout: 30 * time.Second, current: current, phase: phase{name: "idle"}}
}

// PlatformKey is this machine's key in latest.json.
func PlatformKey() string {
	osName, arch := runtime.GOOS, runtime.GOARCH
	if osName == "darwin" {
		osName = "macos"
	}
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	}
	return osName + "-" + arch + "-kernel"
}

// ManifestURL is the desktop updater's endpoint unless AIDOG_UPDATE_MANIFEST_URL names another source.
func ManifestURL() string {
	if v := os.Getenv("AIDOG_UPDATE_MANIFEST_URL"); v != "" {
		return v
	}
	return defaultManifestURL
}

// publicKey is the updater key unless AIDOG_UPDATE_PUBKEY_B64 names the self-hosted source's own.
func publicKey() string {
	if v := os.Getenv("AIDOG_UPDATE_PUBKEY_B64"); v != "" {
		return v
	}
	return plugin.OfficialPublicKeyB64
}

func (u *Updater) set(p phase) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.phase = p
}

func (u *Updater) get() phase {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.phase
}

// begin enters an active phase from idle or failed: the one place updates exclude each other.
func (u *Updater) begin(name string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.phase.name != "idle" && u.phase.name != "failed" {
		return fmt.Errorf("update already in progress (phase: %s)", u.phase.name)
	}
	u.phase = phase{name: name}
	return nil
}

type manifest struct {
	version   string
	platforms map[string]pending
}

type pending struct{ version, url, signature string }

func parseManifest(text []byte) (manifest, error) {
	m := manifest{platforms: map[string]pending{}}
	bad := func(why string) (manifest, error) { return m, fmt.Errorf("manifest is not valid latest.json: %s", why) }
	var raw struct {
		Version   *string
		Platforms json.RawMessage
	}
	if err := json.Unmarshal(text, &raw); err != nil {
		return bad(err.Error())
	}
	if raw.Version == nil {
		return bad("missing field `version`")
	}
	m.version = *raw.Version
	if raw.Platforms == nil {
		return m, nil
	}
	var platforms map[string]*struct{ URL, Signature *string }
	if err := json.Unmarshal(raw.Platforms, &platforms); err != nil {
		return bad(err.Error())
	}
	if platforms == nil {
		return bad("platforms is not a map")
	}
	for k, e := range platforms {
		if e == nil || e.URL == nil || e.Signature == nil {
			return bad("platform entry without url and signature")
		}
		m.platforms[k] = pending{url: *e.URL, signature: *e.Signature}
	}
	return m, nil
}

// entry is this platform's asset. A manifest read over TLS may not send the download to plain http.
func entry(m manifest) (pending, error) {
	p, ok := m.platforms[PlatformKey()]
	if !ok {
		return p, fmt.Errorf("manifest has no entry for platform key %q (asset not published?)", PlatformKey())
	}
	if strings.HasPrefix(ManifestURL(), "https://") && !strings.HasPrefix(p.url, "https://") {
		return p, fmt.Errorf("package url must be https when the manifest is served over TLS, got: %s", p.url)
	}
	p.version = m.version
	return p, nil
}

// The system proxy applies, as reqwest's system-proxy feature did for the Rust kernel.
var client = &http.Client{Timeout: 300 * time.Second, Transport: netproxy.Transport()}

// fetch is a GET that fails on 4xx and 5xx.
func fetch(url string) (*http.Response, error) {
	resp, err := client.Get(url)
	if err == nil && resp.StatusCode >= 400 {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP status %s for url (%s)", resp.Status, url)
	}
	return resp, err
}

func fetchManifest() (manifest, error) {
	resp, err := fetch(ManifestURL())
	if err != nil {
		return manifest{}, fmt.Errorf("fetch manifest: %w", err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		return manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	return parseManifest(text)
}

// Check returns the announced version when it is newer than this one, "" otherwise.
func (u *Updater) Check() (string, error) {
	if err := u.begin("checking"); err != nil {
		return "", err
	}
	defer u.set(phase{name: "idle"})
	m, err := fetchManifest()
	if err != nil {
		return "", err
	}
	latest, err := parseVersion(m.version)
	if err != nil {
		return "", err
	}
	current, err := parseVersion(u.current)
	if err != nil || latest.compare(current) <= 0 {
		return "", err
	}
	p, err := entry(m)
	return p.version, err
}

// Download fetches, verifies and stages the package; nothing unverified reaches the disk.
func (u *Updater) Download() error {
	if err := u.begin("downloading"); err != nil {
		return err
	}
	err := u.download()
	if err != nil {
		u.set(phase{name: "failed", err: err.Error()})
	}
	return err
}

// progress counts the bytes into the downloading phase.
type progress struct {
	u     *Updater
	total *uint64
	data  []byte
}

func (p *progress) Write(b []byte) (int, error) {
	p.data = append(p.data, b...)
	p.u.set(phase{name: "downloading", downloaded: uint64(len(p.data)), total: p.total})
	return len(b), nil
}

func (u *Updater) download() error {
	m, err := fetchManifest()
	if err != nil {
		return err
	}
	next, err := entry(m)
	if err != nil {
		return err
	}
	resp, err := fetch(next.url)
	if err != nil {
		return fmt.Errorf("fetch package: %w", err)
	}
	defer resp.Body.Close()
	got := &progress{u: u}
	if resp.ContentLength >= 0 {
		n := uint64(resp.ContentLength)
		got.total = &n
	}
	if _, err := io.Copy(got, resp.Body); err != nil {
		return fmt.Errorf("download interrupted after %d bytes: %w", len(got.data), err)
	}
	if err := verifyPackage(got.data, next.signature, next.version); err != nil {
		return err
	}
	dir := filepath.Join(u.DataDir, "updates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	staged := filepath.Join(dir, "kernel-"+next.version+".pkg")
	if err := os.WriteFile(staged, got.data, 0o666); err != nil {
		return fmt.Errorf("write staged: %w", err)
	}
	u.set(phase{name: "ready_to_install", version: next.version, staged: staged})
	return nil
}

// verifyPackage is tauri-plugin-updater's check plus the version binding.
func verifyPackage(data []byte, signatureB64, announced string) error {
	key, err := base64.StdEncoding.DecodeString(publicKey())
	if err != nil {
		return fmt.Errorf("invalid base64: %w", err)
	}
	signature, err := base64.StdEncoding.DecodeString(signatureB64)
	if err != nil {
		return fmt.Errorf("invalid base64: %w", err)
	}
	pub, err := plugin.PublicKeyFromB64(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		return fmt.Errorf("decode updater pubkey: %w", err)
	}
	comment, ok, err := pub.VerifyComment(data, string(signature))
	if err != nil {
		return fmt.Errorf("decode package signature: %w", err)
	}
	if !ok {
		return errors.New("signature verification failed: invalid signature")
	}
	for _, field := range strings.Split(comment, "\t") {
		signed, ok := strings.CutPrefix(field, "version:")
		if !ok {
			continue
		}
		a, errA := parseVersion(signed)
		b, errB := parseVersion(announced)
		if signed == announced || errA == nil && errB == nil && a.compare(b) == 0 {
			return nil
		}
		return fmt.Errorf("signed version %s does not match announced %s; refusing", signed, announced)
	}
	return errors.New("signature carries no signed version; refusing (downgrade protection)")
}

// VerifyPackage is the same check for the desktop updater (internal/desktop).
var VerifyPackage = verifyPackage

var errRollbackFailed = errors.New("rollback: FAILED")

// Install swaps the verified package in for the running binary. On error the binary is untouched
// unless the rollback failed, which is the only case that leaves the failed phase.
func (u *Updater) Install() (string, error) {
	ready := u.get()
	if ready.name != "ready_to_install" {
		return "", fmt.Errorf("nothing ready to install (phase: %s)", ready.name)
	}
	u.set(phase{name: "installing"})
	err := u.replace(ready.staged)
	if errors.Is(err, errRollbackFailed) {
		u.set(phase{name: "failed", err: err.Error()})
	} else {
		u.set(ready)
	}
	return ready.version, err
}

func (u *Updater) replace(staged string) error {
	if info, err := os.Stat(staged); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("staged file missing: %s", staged)
	}
	exe, err := u.Exe()
	if err != nil {
		return fmt.Errorf("current_exe unavailable: %w", err)
	}
	dir := filepath.Dir(exe)
	probe := filepath.Join(dir, fmt.Sprintf(".aidog-upd-probe-%d", os.Getpid()))
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return fmt.Errorf("no write permission in %s (deploy the kernel to a service-user-writable dir): %w", dir, err)
	}
	_ = os.Remove(probe)
	// The data directory may be on another filesystem: copy next to the binary, then rename.
	// Frozen Rust leaves the staged file's 0644 on the new binary, which then cannot be started;
	// the replaced binary's mode is kept here (intended difference).
	mode := fs.FileMode(0o755)
	if info, err := os.Stat(exe); err == nil {
		mode = info.Mode().Perm()
	}
	backup := filepath.Join(dir, "aidog-kernel.bak")
	tmp := filepath.Join(dir, fmt.Sprintf(".aidog-upd-new-%d", os.Getpid()))
	data, err := os.ReadFile(staged)
	if err == nil {
		err = os.WriteFile(tmp, data, mode)
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("stage copy: %w", err)
	}
	if err := os.Rename(exe, backup); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("backup current binary: %w", err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		back := os.Rename(backup, exe)
		_ = os.Remove(tmp)
		if back != nil {
			return fmt.Errorf("replace binary: %w; %w: %v", err, errRollbackFailed, back)
		}
		return fmt.Errorf("replace binary: %w; rollback: ok", err)
	}
	return nil
}

// Confirm refuses new requests, waits for those in flight and restarts.
func (u *Updater) Confirm() error {
	if p := u.get(); p.name != "ready_to_install" {
		return fmt.Errorf("nothing ready to install (phase: %s)", p.name)
	}
	if !proxy.BeginDrain() {
		return errors.New("restart already in progress")
	}
	u.set(phase{name: "restarting"})
	ctx, cancel := context.WithTimeout(context.Background(), u.DrainTimeout)
	defer cancel()
	_ = proxy.WaitEmpty(ctx)
	slog.Info("update confirmed: drained (or timeout), exiting for restart")
	u.Restart()
	return nil
}

// Status is kernel_update_status.
func (u *Updater) Status() map[string]any {
	p := u.get()
	state := map[string]any{"phase": p.name}
	switch p.name {
	case "downloading":
		state["downloaded"], state["total"] = p.downloaded, p.total
	case "ready_to_install":
		state["version"], state["staged"] = p.version, p.staged
	case "failed":
		state["error"] = p.err
	}
	return map[string]any{"current_version": u.current, "platform_key": PlatformKey(), "updates_enabled": true,
		"inflight": proxy.Inflight(), "phase": state}
}

func failure(err error) (int, any) {
	status := 400
	if e := err.Error(); strings.HasPrefix(e, "fetch") || strings.HasPrefix(e, "download interrupted") {
		status = 502
	}
	return status, map[string]any{"error": err.Error()}
}

// Routes are the five kernel_update_* management paths; only the kernel installs them.
func (u *Updater) Routes() map[string]mgmt.Route {
	return map[string]mgmt.Route{
		"kernel_update_status": func() (int, any) { return 200, u.Status() },
		"kernel_update_check": func() (int, any) {
			version, err := u.Check()
			switch {
			case err != nil:
				return failure(err)
			case version == "":
				return 200, map[string]any{"available": false}
			}
			return 200, map[string]any{"available": true, "version": version}
		},
		// Long: runs in the background, progress is polled through status.
		"kernel_update_download": func() (int, any) {
			go func() {
				defer applog.Keep()
				if err := u.Download(); err != nil {
					slog.Warn("kernel update download failed", "error", err)
				}
			}()
			return 200, map[string]any{"started": true}
		},
		"kernel_update_install": func() (int, any) {
			version, err := u.Install()
			if err != nil {
				return failure(err)
			}
			return 200, map[string]any{"installed": true, "version": version}
		},
		// The restart would cut this connection: answer first, drain in the background.
		"kernel_update_confirm": func() (int, any) {
			if u.get().name != "ready_to_install" {
				return failure(errors.New("nothing ready to install (download and install first)"))
			}
			go func() {
				defer applog.Keep()
				if err := u.Confirm(); err != nil {
					slog.Warn("kernel update confirm failed", "error", err)
				}
			}()
			return 200, map[string]any{"restarting": true}
		},
	}
}
