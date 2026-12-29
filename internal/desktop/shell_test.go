package desktop

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/desktop/tauriupdate"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/proxy"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", filepath.Join(dir, "master.key"))
	d, err := db.OpenAll(filepath.Join(dir, ".aidog"))
	if err == nil {
		err = d.Migrate()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

type fakeShell struct {
	calls []string
	paths []string
	win   fakeWindow
	guard CloseGuard
}

type fakeWindow struct{ x, y, w, h, destroyed int }

func (w *fakeWindow) Position() (int, int)  { return w.x, w.y }
func (w *fakeWindow) Size() (int, int)      { return w.w, w.h }
func (w *fakeWindow) SetSize(a, b int)      { w.w, w.h = a, b }
func (w *fakeWindow) SetPosition(a, b int)  { w.x, w.y = a, b }
func (w *fakeWindow) Destroy()              { w.destroyed++ }
func (s *fakeShell) log(f string, a ...any) { s.calls = append(s.calls, fmt.Sprintf(f, a...)) }
func (s *fakeShell) OpenDialog(d FileDialog) ([]string, error) {
	s.log("open %s dir=%v multi=%v %v", d.Title, d.Directory, d.Multiple, d.Filters)
	return s.paths, nil
}
func (s *fakeShell) SaveDialog(d FileDialog) (string, error) {
	s.log("save %s", d.DefaultPath)
	return strings.Join(s.paths, ""), nil
}
func (s *fakeShell) ReadClipboard() string          { return "clip" }
func (s *fakeShell) WriteClipboard(v string)        { s.log("write %s", v) }
func (s *fakeShell) OpenURL(v string) error         { s.log("url %s", v); return nil }
func (s *fakeShell) OpenPath(v string) error        { s.log("path %s", v); return nil }
func (s *fakeShell) Reveal(v string) error          { s.log("reveal %s", v); return nil }
func (s *fakeShell) Notify(a, b string) bool        { s.log("notify %s|%s", a, b); return true }
func (s *fakeShell) GuardClose(on bool)             { s.guard.Enable(on) }
func (s *fakeShell) Relaunch()                      { s.log("relaunch") }
func (s *fakeShell) Quit()                          { s.log("quit") }
func (s *fakeShell) Window(l string) (Window, bool) { return &s.win, l == "popover" }

func TestDesktopPageCommands(t *testing.T) {
	s := &Service{version: "1.2.3", UI: &fakeShell{}}
	f := s.UI.(*fakeShell)
	t.Setenv("HOME", "/home/x")
	t.Setenv("USERPROFILE", "/home/x") // os.UserHomeDir on Windows
	for _, c := range []struct{ cmd, args, paths, want string }{
		{"desktop_dialog_open", `{"title":"T","directory":true,"filters":[{"name":"J","extensions":["json"]}]}`, "/a", `"/a"`},
		{"desktop_dialog_open", `{"multiple":true}`, "/a", `["/a"]`},
		{"desktop_dialog_open", `{}`, "", "null"},
		{"desktop_dialog_save", `{"defaultPath":"x.aidogx"}`, "/s", `"/s"`},
		{"desktop_dialog_save", `{}`, "", "null"},
		{"desktop_clipboard_write", `{"text":"hi"}`, "", "null"},
		{"desktop_clipboard_read", `{}`, "", `"clip"`},
		{"desktop_open_url", `{"url":"https://x.com"}`, "", "null"},
		{"desktop_open_path", `{"path":"/p"}`, "", "null"},
		{"desktop_reveal", `{"path":"/f"}`, "", "null"},
		{"desktop_notify", `{"title":"a","body":"b"}`, "", "null"},
		{"desktop_restart", `{}`, "", "null"},
		{"desktop_quit", `{}`, "", "null"},
		{"desktop_app_version", `{}`, "", `"1.2.3"`},
		{"desktop_home_dir", `{}`, "", `"/home/x"`},
		{"desktop_window_set", `{"label":"popover","width":320.4,"height":200}`, "", "null"},
		{"desktop_window_set", `{"label":"popover","x":10,"y":20}`, "", "null"},
		{"desktop_window_get", `{"label":"popover"}`, "", `{"height":200,"width":320,"x":10,"y":20}`},
		{"desktop_window_destroy", `{"label":"popover"}`, "", "null"},
	} {
		f.paths = nil
		if c.paths != "" {
			f.paths = []string{c.paths}
		}
		if r := s.Invoke(c.cmd, c.args); !r.OK || r.Body != c.want {
			t.Errorf("%s: ok=%v body=%s, want %s", c.cmd, r.OK, r.Body, c.want)
		}
	}
	for _, want := range []string{"open T dir=true multi=false [{J [json]}]", "save x.aidogx", "write hi", "url https://x.com", "path /p", "reveal /f", "notify a|b", "relaunch", "quit"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("no call %q in %q", want, f.calls)
		}
	}
	if f.win.destroyed != 1 {
		t.Errorf("destroyed %d", f.win.destroyed)
	}
	for _, c := range []struct{ cmd, args string }{{"desktop_window_set", `{"label":"gone"}`}, {"desktop_nope", `{}`}} {
		if r := s.Invoke(c.cmd, c.args); r.OK {
			t.Errorf("%s accepted", c.cmd)
		}
	}
	for _, on := range []bool{true, false} {
		if r := s.Invoke("desktop_close_guard", fmt.Sprintf(`{"enabled":%v}`, on)); !r.OK || f.guard.Enabled() != on {
			t.Errorf("close guard %v: %+v", on, r)
		}
	}
}

func TestAssetHandlerServesOnlyLogos(t *testing.T) {
	home := t.TempDir()
	logos := filepath.Join(home, ".aidog", "logos")
	if err := os.MkdirAll(logos, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(logos, "a.svg"), []byte("<svg/>"), 0o644)
	os.WriteFile(filepath.Join(home, ".aidog", "master.key"), []byte("secret"), 0o600)
	h := AssetHandler(home)
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = "/" + path
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := get(filepath.Join(logos, "a.svg")); code != 200 || body != "<svg/>" {
		t.Errorf("logo: %d %q", code, body)
	}
	for _, p := range []string{filepath.Join(home, ".aidog", "master.key"), logos + "/../master.key", "/etc/hosts"} {
		if code, _ := get(p); code == 200 {
			t.Errorf("served %s", p)
		}
	}
}

func TestDesktopOnlyCommands(t *testing.T) {
	d := testDB(t)
	f := &fakeShell{}
	s := &Service{mgmt: mgmt.New(d), db: d, UI: f}
	old := adminVerify
	t.Cleanup(func() { adminVerify = old; proxy.AbortDrain() })
	adminVerify = func() error { return fmt.Errorf("admin verification failed or cancelled") }
	if r := s.Invoke("db_master_key_reveal", "{}"); r.OK || r.Body != `"admin verification failed or cancelled"` {
		t.Errorf("refused reveal: %+v", r)
	}
	adminVerify = func() error { return nil }
	key, _ := os.ReadFile(os.Getenv("AIDOG_DB_MASTER_KEY_FILE"))
	if r := s.Invoke("db_master_key_reveal", "{}"); !r.OK || r.Body != fmt.Sprintf(`"%x"`, key) {
		t.Errorf("reveal: %+v", r)
	}
	for i, want := range []struct{ cmd, body string }{{"update_begin_drain", "true"}, {"update_begin_drain", "false"}, {"update_abort_drain", "true"}, {"update_abort_drain", "false"}} {
		if r := s.Invoke(want.cmd, "{}"); !r.OK || r.Body != want.body {
			t.Errorf("%d %s: %+v", i, want.cmd, r)
		}
	}
	if drainTimeout != 120*time.Second {
		t.Errorf("desktop drain timeout %v", drainTimeout)
	}
	relaunched := make(chan struct{})
	s.UI = relaunchShell{f, relaunched}
	if r := s.Invoke("update_relaunch_when_drained", "{}"); !r.OK {
		t.Fatalf("%+v", r)
	}
	select {
	case <-relaunched:
	case <-time.After(2 * time.Second):
		t.Error("never relaunched with nothing in flight")
	}
}

type relaunchShell struct {
	*fakeShell
	done chan struct{}
}

func (r relaunchShell) Relaunch() { close(r.done) }

// The three secret exporting commands run for the desktop window and stay refused over HTTP.
func TestSecretExportsRunInProcess(t *testing.T) {
	d := testDB(t)
	server := mgmt.New(d)
	s := &Service{mgmt: server, db: d}
	r := s.Invoke("platform_create", `{"input":{"name":"p","platform_type":"openai","base_url":"http://127.0.0.1:1/v1","api_key":"sk-plain"}}`)
	if !r.OK {
		t.Fatal(r.Body)
	}
	var p platform.Platform
	json.Unmarshal([]byte(r.Body), &p)
	r = s.Invoke("platform_share_export", fmt.Sprintf(`{"platformId":%d}`, p.ID))
	if !r.OK || !strings.HasPrefix(r.Body, `{"aidog_platform_share":1,"name":"p","platform_type":"openai","base_url":"http://127.0.0.1:1/v1","api_key":"sk-plain"`) {
		t.Errorf("share: %+v", r)
	}
	if r = s.Invoke("platform_share_export", `{"platformId":999}`); r.OK || r.Body != `"platform 999 not found"` {
		t.Errorf("missing platform: %+v", r)
	}
	if r = s.Invoke("mcp_share_export", `{"name":"nope"}`); r.OK || !strings.Contains(r.Body, "nope") {
		t.Errorf("mcp share: %+v", r)
	}
	out := filepath.Join(t.TempDir(), "x.aidogx")
	b, _ := json.Marshal(map[string]any{"scopes": []string{"setting"}, "path": out, "selection": [][]string{{"setting", "none"}}})
	if r = s.Invoke("export_to_file", string(b)); !r.OK || r.Body != "null" {
		t.Errorf("export: %+v", r)
	}
	if info, err := os.Stat(out); err != nil || info.Size() == 0 {
		t.Errorf("export file: %v", err)
	}
	for _, cmd := range []string{"platform_share_export", "mcp_share_export", "export_to_file"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/rpc/"+cmd, strings.NewReader("{}"))
		req.Header.Set("content-type", "application/json")
		req.RemoteAddr = "127.0.0.1:5"
		server.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Errorf("%s over HTTP: %d %s", cmd, w.Code, w.Body)
		}
	}
}

type autoShell struct{ on *bool }

func (autoShell) Emit(string, any)                   {}
func (autoShell) ShowPopup(string, string) bool      { return false }
func (a autoShell) AutolaunchEnabled() (bool, error) { return *a.on, nil }
func (a autoShell) SetAutolaunch(enabled bool) error { *a.on = enabled; return nil }

func TestAutolaunchCommandsReachTheShell(t *testing.T) {
	d := testDB(t)
	on := false
	appctx.Install(autoShell{&on})
	s := &Service{mgmt: mgmt.New(d), db: d}
	if r := s.Invoke("app_set_autolaunch", `{"enabled":true}`); !r.OK || !on {
		t.Errorf("set: %+v", r)
	}
	if r := s.Invoke("app_get_autolaunch", "{}"); !r.OK || r.Body != "true" {
		t.Errorf("get: %+v", r)
	}
}

func TestDeepLink(t *testing.T) {
	for raw, want := range map[string]DeepLink{
		"aidog://platform/import?data=dGVzdA==":      {"platform", "import", "dGVzdA=="},
		"aidog://mcp?data=ew==":                      {"mcp", "import", "ew=="},
		"aidog://skill/import":                       {"skill", "import", ""},
		"aidog://platform/import?data=YQ%2B%2F":      {"platform", "import", "YQ+/"},
		"aidog://platform/?data=x":                   {"platform", "import", "x"},
		"aidog://app/open":                           {"app", "open", ""},
		"aidog://platform/import?data=a&data=second": {"platform", "import", "a"},
	} {
		if got, ok := ParseDeepLink(raw); !ok || got != want {
			t.Errorf("%s: %v %+v", raw, ok, got)
		}
	}
	for _, raw := range []string{"https://aidog.app/platform/import", "aidog://?data=x", "aidog:///import?data=x"} {
		if _, ok := ParseDeepLink(raw); ok {
			t.Errorf("accepted %s", raw)
		}
	}
	var in Inbox
	var opened, emitted int
	open := func() { opened++ }
	emit := func(DeepLink) { emitted++ }
	in.Deliver(DeepLink{Entity: "a"}, open, emit)
	if opened != 1 || emitted != 0 || !in.HasPending() {
		t.Errorf("before ready: %d %d", opened, emitted)
	}
	in.Ready(emit)
	in.Ready(emit)
	in.Deliver(DeepLink{Entity: "b"}, open, emit)
	if emitted != 2 || in.HasPending() {
		t.Errorf("after ready: %d", emitted)
	}
	in.Closed()
	in.Deliver(DeepLink{Entity: "c"}, open, emit)
	if emitted != 2 || !in.HasPending() {
		t.Errorf("after close: %d", emitted)
	}
}

func TestCloseGuard(t *testing.T) {
	var g CloseGuard
	var n atomic.Int32
	destroy := func() { n.Add(1) }
	g.Request(20*time.Millisecond, destroy)
	g.Ack()
	g.Request(time.Hour, destroy)
	time.Sleep(60 * time.Millisecond)
	if n.Load() != 0 {
		t.Error("destroyed although acked")
	}
	g.Request(20*time.Millisecond, destroy)
	time.Sleep(60 * time.Millisecond)
	if n.Load() != 1 {
		t.Errorf("destroyed %d times without an ack", n.Load())
	}
}

func TestTrayDelay(t *testing.T) {
	metrics := []string{"reset_in:five_hour"}
	cfg := platform.TrayConfig{Items: []platform.TrayItem{{ItemType: "platform", Enabled: true, Metrics: &metrics}}}
	if !HasCountdown(cfg) {
		t.Error("countdown item not seen")
	}
	at := []string{"reset_at:five_hour"}
	cfg.Items[0].Metrics = &at
	if HasCountdown(cfg) {
		t.Error("an absolute time does not tick")
	}
	for _, c := range []struct {
		countdown bool
		second    int
		midnight  time.Duration
		want      time.Duration
	}{{true, 45, time.Hour, 15 * time.Second}, {true, 0, 10 * time.Second, 10 * time.Second}, {false, 45, time.Hour, time.Hour}} {
		if got := TrayDelay(c.countdown, c.second, c.midnight); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestNotices(t *testing.T) {
	d := testDB(t)
	var events, popups []string
	ui := false
	n := &Notices{D: d, UIExists: func() bool { return ui },
		Popup: func(_, b string) bool { popups = append(popups, b); return true },
		Emit: func(e string, p any) {
			b, _ := json.Marshal(p)
			events = append(events, e+" "+string(b))
		}}
	checks := 0
	check := func() (string, error) { checks++; return "9.9.9", nil }
	const day = int64(24 * time.Hour / time.Millisecond)
	now := 10 * day
	if delay, on := n.NextCheckDelay(now); !on || delay != 24*time.Hour {
		t.Errorf("never checked: %v %v", delay, on)
	}
	n.DailyCheck(now, check)
	n.DailyCheck(now+1000, check)
	if checks != 1 || len(popups) != 1 || popups[0] != "AiDog has a new version available" {
		t.Errorf("throttle and popup: %d %q", checks, popups)
	}
	if delay, _ := n.NextCheckDelay(now + 1000); delay != 24*time.Hour-time.Second {
		t.Errorf("next: %v", delay)
	}
	ui = true
	n.FlushPending()
	n.Ack()
	n.FlushPending()
	n.DailyCheck(now+2*day, check)
	want := `aidog-update-available {"version":"9.9.9"}`
	if !slices.Equal(events, []string{want, want}) {
		t.Errorf("events: %q", events)
	}
	popups = nil
	n.FirstTrayClose()
	n.FirstTrayClose()
	n.ProxyStartFailed(9, fmt.Errorf("listen: %w", syscall.EADDRINUSE))
	n.ProxyStartFailed(9, fmt.Errorf("other"))
	if !slices.Equal(popups, []string{"AiDog is still running in the tray", "Port 9 is already in use, proxy did not start", "Failed to bind port 9, proxy did not start"}) {
		t.Errorf("popups: %q", popups)
	}
	if err := db.SetSetting(d, "app", "auto_update_enabled", "false"); err != nil {
		t.Fatal(err)
	}
	if _, on := n.NextCheckDelay(now); on {
		t.Error("timer armed with auto update off")
	}
}

// A release signed as the Tauri updater expects it is found, verified and put in place of the bundle.
func TestUpdaterFindsVerifiesAndReplacesTheBundle(t *testing.T) {
	var pkg bytes.Buffer
	gz := gzip.NewWriter(&pkg)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{{"AiDog.app/", ""}, {"AiDog.app/Contents/", ""}, {"AiDog.app/Contents/MacOS/", ""}, {"AiDog.app/Contents/MacOS/aidog", "new"}} {
		h := &tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(f.name, "/") {
			h.Typeflag = tar.TypeDir
		}
		tw.WriteHeader(h)
		tw.Write([]byte(f.body))
	}
	tw.Close()
	gz.Close()
	pub, priv, _ := ed25519.GenerateKey(nil)
	id := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	pubText := "untrusted comment: test\n" + base64.StdEncoding.EncodeToString(append(append([]byte("Ed"), id[:]...), pub...)) + "\n"
	t.Setenv("AIDOG_UPDATE_PUBKEY_B64", base64.StdEncoding.EncodeToString([]byte(pubText)))
	sig, err := tauriupdate.Sign(pkg.Bytes(), id, priv, "timestamp:1\tfile:AiDog.app.tar.gz\tversion:2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	served := pkg.Bytes()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest.json" {
			e := map[string]string{"url": srv.URL + "/pkg", "signature": sig}
			json.NewEncoder(w).Encode(map[string]any{"version": "2.0.0", "notes": "n", "platforms": map[string]any{
				"darwin-aarch64": e, "darwin-x86_64": e, "windows-x86_64": e, "linux-x86_64": e, "linux-aarch64": e}})
			return
		}
		w.Write(served)
	}))
	defer srv.Close()
	t.Setenv("AIDOG_UPDATE_MANIFEST_URL", srv.URL+"/latest.json")

	apps := t.TempDir()
	exe := filepath.Join(apps, "AiDog.app", "Contents", "MacOS", "aidog")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("old"), 0o755)
	u := &Updater{Current: "1.0.0", Exe: func() (string, error) { return exe, nil }, OS: "darwin"}
	s := &Service{Updater: u}
	if r := s.Invoke("desktop_update_download", "{}"); r.OK {
		t.Error("downloaded before any check")
	}
	if r := s.Invoke("desktop_update_install", "{}"); r.OK {
		t.Error("installed before any download")
	}
	want := `{"current_version":"1.0.0","version":"2.0.0","date":null,"body":"n"}`
	if r := s.Invoke("desktop_update_check", "{}"); !r.OK || r.Body != want {
		t.Fatalf("check: %+v", r)
	}
	ch, cancel := appctx.Subscribe()
	defer cancel()
	if r := s.Invoke("desktop_update_download", "{}"); !r.OK || r.Body != "null" {
		t.Fatalf("download: %+v", r)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("download replaced the executable: %q", b)
	}
	if r := s.Invoke("desktop_update_install", "{}"); !r.OK || r.Body != "null" {
		t.Fatalf("install: %+v", r)
	}
	var events []string
	for len(ch) > 0 {
		if e := <-ch; e.Name == "update-progress" {
			events = append(events, string(e.Payload))
		}
	}
	if len(events) < 3 || !strings.HasPrefix(events[0], `{"event":"Started","data":{"contentLength":`) ||
		!strings.Contains(events[1], "chunkLength") || events[len(events)-1] != `{"event":"Finished"}` {
		t.Errorf("events: %q", events)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new" {
		t.Errorf("executable: %q", b)
	}
	if left, _ := os.ReadDir(apps); len(left) != 1 {
		t.Errorf("leftovers beside the app: %v", left)
	}

	served = append([]byte("x"), served...)
	if r := s.Invoke("desktop_update_download", "{}"); r.OK {
		t.Error("tampered package accepted")
	}
	u.Current = "2.0.0"
	if r := s.Invoke("desktop_update_check", "{}"); !r.OK || r.Body != "null" {
		t.Errorf("same version: %+v", r)
	}
	if r := s.Invoke("desktop_update_download", "{}"); r.OK {
		t.Error("downloaded after a check that found nothing")
	}
}

// On Windows the verified installer runs with the arguments of the Tauri updater, then the app quits.
func TestUpdaterRunsTheWindowsInstaller(t *testing.T) {
	var ran []string
	quit := false
	u := &Updater{OS: "windows", Args: []string{"--flag"},
		Run: func(name string, args ...string) error {
			b, err := os.ReadFile(name)
			ran = append([]string{filepath.Ext(name), string(b)}, args...)
			os.Remove(name)
			return err
		},
		Quit: func() { quit = true }}
	if err := u.apply([]byte("MZ-installer")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ran, []string{".exe", "MZ-installer", "/P", "/R", "/UPDATE", "/ARGS", "--flag"}) || !quit {
		t.Errorf("ran %q quit %v", ran, quit)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.0.1", "1.0.0", true}, {"1.10.0", "1.9.0", true}, {"v2.0.0", "1.9.9", true}, {"1.0.0", "1.0.0", false}, {"1.0.0", "1.0.1", false},
		{"1.0.0", "1.0.0-rc1", true}, {"1.0.0-rc1", "1.0.0", false}, {"1.0.0", "dev", false}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s,%s)=%v", c.a, c.b, got)
		}
	}
}
