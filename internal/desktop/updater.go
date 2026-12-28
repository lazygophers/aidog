package desktop

// The desktop updater: same latest.json, keys, signature check and installer arguments as
// tauri-plugin-updater 2.14.1, so a release serves old and new apps alike.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"github.com/lazygophers/aidog/internal/desktop/native"
	"github.com/lazygophers/aidog/internal/kernel"
)

// Updater finds, verifies and installs releases listed in latest.json.
type Updater struct {
	Current string
	Exe     func() (string, error)
	Run     func(name string, args ...string) error
	Quit    func()
	OS      string   // runtime.GOOS when empty
	Args    []string // passed to the restarted app

	Installer func() string // "msi", "nsis" or "" on Windows; detected when nil

	mu     sync.Mutex
	latest int // the release of the last check, 0 when it found none
	ready  int // the bytes DownloadLatest kept, 0 when none
	next   int
	found  map[int]release
	data   map[int][]byte
}

type release struct{ version, url, signature string }

// UpdateInfo is what desktop_update_check answers.
type UpdateInfo struct {
	RID            int     `json:"-"` // names the release to Download
	CurrentVersion string  `json:"current_version"`
	Version        string  `json:"version"`
	Date           *string `json:"date"`
	Body           *string `json:"body"`
}

// The system proxy applies.
var updateClient = &http.Client{Timeout: 30 * time.Minute, Transport: netproxy.Transport()}

func get(url string) (*http.Response, error) {
	r, err := updateClient.Get(url)
	if err == nil && r.StatusCode >= 300 {
		r.Body.Close()
		return nil, fmt.Errorf("HTTP status %s for url (%s)", r.Status, url)
	}
	return r, err
}

func (u *Updater) os() string {
	if u.OS != "" {
		return u.OS
	}
	return runtime.GOOS
}

// keys are tried in order: {os}-{arch}-{installer}, then {os}-{arch}.
func (u *Updater) keys() []string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	key := u.os() + "-" + arch
	if installer := u.installer(); installer != "" {
		return []string{key + "-" + installer, key}
	}
	return []string{key}
}

// Check returns the newer release, nil when this one is current.
func (u *Updater) Check() (*UpdateInfo, error) {
	address := kernel.ManifestURL()
	r, err := get(address)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	var m struct {
		Version   string
		Notes     *string
		PubDate   *string `json:"pub_date"`
		Platforms map[string]struct{ URL, Signature string }
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("manifest is not valid latest.json: %w", err)
	}
	if !newer(m.Version, u.Current) {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.latest = 0
		return nil, nil
	}
	for _, key := range u.keys() {
		p, ok := m.Platforms[key]
		if !ok {
			continue
		}
		if strings.HasPrefix(address, "https://") && !strings.HasPrefix(p.URL, "https://") {
			return nil, fmt.Errorf("package url must be https, got: %s", p.URL)
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		u.next++
		if u.found == nil {
			u.found, u.data = map[int]release{}, map[int][]byte{}
		}
		u.found[u.next] = release{m.Version, p.URL, p.Signature}
		u.latest = u.next
		return &UpdateInfo{u.next, u.Current, m.Version, m.PubDate, m.Notes}, nil
	}
	return nil, fmt.Errorf("manifest has no entry for platform keys %v", u.keys())
}

type downloadEvent struct {
	Event string `json:"event"`
	Data  any    `json:"data,omitempty"`
}

type counter struct {
	buf     bytes.Buffer // not embedded: its ReadFrom would bypass Write
	event   func(any)
	pending int
	last    time.Time
}

// progressEvery spaces Progress events: the page's event queue keeps 256, so one per chunk drops some.
const progressEvery = 100 * time.Millisecond

func (c *counter) Write(b []byte) (int, error) {
	c.pending += len(b)
	if now := time.Now(); now.Sub(c.last) >= progressEvery {
		c.flush()
		c.last = now
	}
	return c.buf.Write(b)
}

// flush reports the bytes not yet reported.
func (c *counter) flush() {
	if c.pending > 0 {
		c.event(downloadEvent{"Progress", map[string]int{"chunkLength": c.pending}})
		c.pending = 0
	}
}

// Download fetches and verifies the package of rid; the returned id names the bytes.
func (u *Updater) Download(rid int, event func(any)) (int, error) {
	u.mu.Lock()
	next, ok := u.found[rid]
	u.mu.Unlock()
	if !ok {
		return 0, fmt.Errorf("resource id %d is invalid", rid)
	}
	r, err := get(next.url)
	if err != nil {
		return 0, fmt.Errorf("fetch package: %w", err)
	}
	defer r.Body.Close()
	started := map[string]any{"contentLength": nil}
	if r.ContentLength >= 0 {
		started["contentLength"] = r.ContentLength
	}
	event(downloadEvent{"Started", started})
	got := &counter{event: event}
	if _, err := io.Copy(got, r.Body); err != nil {
		return 0, fmt.Errorf("download interrupted: %w", err)
	}
	got.flush()
	if err := kernel.VerifyPackage(got.buf.Bytes(), next.signature, next.version); err != nil {
		return 0, err
	}
	event(downloadEvent{Event: "Finished"})
	u.mu.Lock()
	defer u.mu.Unlock()
	u.next++
	u.data = map[int][]byte{u.next: got.buf.Bytes()} // only the latest download is kept
	return u.next, nil
}

// Install applies downloaded bytes; only Download puts them there, so they are verified.
func (u *Updater) Install(rid, bytesRID int) error {
	u.mu.Lock()
	data, ok := u.data[bytesRID]
	u.mu.Unlock()
	if !ok {
		return fmt.Errorf("resource id %d is invalid", bytesRID)
	}
	return u.apply(data)
}

// DownloadLatest downloads and verifies the release the last Check found and keeps it for
// InstallDownloaded.
func (u *Updater) DownloadLatest(event func(any)) error {
	u.mu.Lock()
	rid := u.latest
	u.mu.Unlock()
	if rid == 0 {
		return errors.New("no update to download: check first")
	}
	n, err := u.Download(rid, event)
	if err != nil {
		return err
	}
	u.mu.Lock()
	u.ready = n
	u.mu.Unlock()
	return nil
}

// InstallDownloaded installs what DownloadLatest kept.
func (u *Updater) InstallDownloaded() error {
	u.mu.Lock()
	n := u.ready
	u.mu.Unlock()
	if n == 0 {
		return errors.New("no update to install: download first")
	}
	return u.Install(0, n)
}

func (u *Updater) apply(data []byte) error {
	switch u.os() {
	case "windows":
		return u.runInstaller(data)
	case "darwin":
		return u.replaceBundle(data)
	}
	return errors.New("this platform installs updates by hand")
}

// runInstaller starts the downloaded NSIS or MSI installer in passive update mode and leaves, as
// the Tauri updater; the bytes say which of the two it is.
func (u *Updater) runInstaller(data []byte) error {
	msi := bytes.HasPrefix(data, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")) // OLE compound file
	ext := ".exe"
	if msi {
		ext = ".msi"
	}
	f, err := os.CreateTemp("", "AiDog-*-installer"+ext)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	name, args := f.Name(), []string{"/P", "/R", "/UPDATE"}
	if msi {
		name, args = msiCommand(f.Name(), u.Args)
	} else if len(u.Args) > 0 {
		args = append(append(args, "/ARGS"), u.Args...)
	}
	run := u.Run
	if run == nil {
		run = startInstaller
	}
	if err := run(name, args...); err != nil {
		return fmt.Errorf("start installer: %w", err)
	}
	u.Quit()
	return nil
}

// msiCommand is the msiexec call of tauri-plugin-updater; the arguments are already quoted for it.
func msiCommand(path string, restart []string) (string, []string) {
	name := "msiexec.exe"
	if root := os.Getenv("SYSTEMROOT"); root != "" {
		name = root + `\System32\msiexec.exe`
	}
	escaped := make([]string, len(restart))
	for i, a := range restart {
		escaped[i] = msiPropertyArg(a)
	}
	return name, []string{"/i", `"` + path + `"`, "/passive", "/promptrestart", "AUTOLAUNCHAPP=True",
		`LAUNCHAPPARGS="` + strings.Join(escaped, " ") + `"`}
}

// msiPropertyArg is escape_msi_property_arg of tauri-plugin-updater.
func msiPropertyArg(a string) string {
	if a == "" {
		return `""""`
	}
	if !strings.ContainsAny(a, ` "`) {
		return a
	}
	a = strings.ReplaceAll(a, `"`, `""""`)
	if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(k, "-") {
		return k + `=""` + v + `""`
	}
	return `""` + a + `""`
}

// replaceBundle swaps the .app.tar.gz content in for the running bundle, keeping its path, as
// tauri-plugin-updater does: unpack on the app's volume, exchange, and ask for an administrator
// when this user cannot write there.
func (u *Updater) replaceBundle(data []byte) error {
	exe, err := u.Exe()
	if err != nil {
		return err
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(app, ".app") {
		return fmt.Errorf("not running from an app bundle: %s", exe)
	}
	root := os.TempDir()
	if !sameVolume(root, app) {
		root = filepath.Dir(app)
	}
	tmp, err := os.MkdirTemp(root, ".aidog-update-"+strconv.Itoa(os.Getpid())+"-")
	if err != nil {
		return fmt.Errorf("stage the update: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(tmp)
		}
	}()
	top, err := untar(data, filepath.Join(tmp, "new"))
	if err != nil {
		return fmt.Errorf("unpack the update: %w", err)
	}
	// Every user of the machine must be able to start it.
	if err := os.Chmod(top, 0o755); err != nil {
		return err
	}
	old := filepath.Join(tmp, "old")
	err = native.Swap(top, app)
	if err != nil && !errors.Is(err, fs.ErrPermission) {
		err = os.Rename(app, old)
		if err == nil {
			if err = os.Rename(top, app); err != nil {
				err = errors.Join(fmt.Errorf("put the new app in place: %w", err), os.Rename(old, app))
			}
		}
	}
	if errors.Is(err, fs.ErrPermission) {
		run := u.Run
		if run == nil {
			run = runWait
		}
		err = run("/usr/bin/osascript", "-e", privilegedScript(app, top, old))
	}
	if err != nil {
		if kept := keepPrevious(app, old); kept != "" {
			keep = kept == old
			return fmt.Errorf("the previous app is at %s: %w", kept, err)
		}
		return fmt.Errorf("move the new app into place: %w", err)
	}
	now := time.Now()
	_ = os.Chtimes(app, now, now) // Finder and Launch Services notice the new bundle
	return nil
}

func runWait(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// keepPrevious moves the backup somewhere lasting when the app never made it back: beside the app,
// else into the home directory. It returns where the previous app is, "" when nothing is lost.
func keepPrevious(app, backup string) string {
	if _, err := os.Lstat(app); err == nil {
		return ""
	}
	if _, err := os.Lstat(backup); err != nil {
		return ""
	}
	name := strings.TrimSuffix(filepath.Base(app), ".app") + " (previous version).app"
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Dir(app), home} {
		kept := filepath.Join(dir, name)
		if _, err := os.Lstat(kept); errors.Is(err, fs.ErrNotExist) && dir != "" && os.Rename(backup, kept) == nil {
			return kept
		}
	}
	return backup
}

// untar unpacks a .tar.gz whose one top entry is a .app directory; nothing may leave dir.
func untar(data []byte, dir string) (string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir) // refuses paths and symlinks that leave dir
	if err != nil {
		return "", err
	}
	defer root.Close()
	top := ""
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			return "", err
		}
		name := filepath.Clean(h.Name)
		first, _, _ := strings.Cut(filepath.ToSlash(name), "/")
		if !strings.HasSuffix(first, ".app") || top != "" && first != top {
			return "", fmt.Errorf("unexpected entry %q", h.Name)
		}
		top = first
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeSymlink:
			err = errors.Join(root.MkdirAll(filepath.Dir(name), 0o755), root.Symlink(h.Linkname, name))
		case tar.TypeReg:
			err = writeEntry(root, name, fs.FileMode(h.Mode).Perm(), tr)
		}
		if err != nil {
			return "", err
		}
	}
	if top == "" {
		return "", errors.New("empty archive")
	}
	return filepath.Join(dir, top), nil
}

func writeEntry(root *os.Root, name string, mode fs.FileMode, r io.Reader) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}

// newer compares dotted release numbers; a pre-release sorts before its release. A version that
// does not parse ("dev") is never updated.
func newer(latest, current string) bool {
	parse := func(v string) (n [3]int, pre string, ok bool) {
		v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "+")
		v, pre, _ = strings.Cut(v, "-")
		parts := strings.Split(v, ".")
		if len(parts) != 3 {
			return n, pre, false
		}
		for i, p := range parts {
			x, err := strconv.Atoi(p)
			if err != nil {
				return n, pre, false
			}
			n[i] = x
		}
		return n, pre, true
	}
	a, ap, okA := parse(latest)
	b, bp, okB := parse(current)
	if !okA || !okB {
		return false
	}
	if a != b {
		return slices.Compare(a[:], b[:]) > 0
	}
	return ap != bp && (ap == "" || bp != "" && ap > bp)
}
