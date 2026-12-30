package rest3

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

// testDB opens the three separate database files below a temporary HOME.
func testDB(t *testing.T) (*db.DB, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err == nil {
		err = d.Migrate()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, home
}

func TestSyncLogoFallsBackAndFollowsSource(t *testing.T) {
	d, home := testDB(t)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/icons/good":
			_, _ = w.Write([]byte("<svg/>"))
		case "/site/a.example.com/favicon.ico":
			_, _ = w.Write([]byte("ico"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	oldI, oldS, oldC := simpleIcons, siteRoot, clearbit
	defer func() { simpleIcons, siteRoot, clearbit = oldI, oldS, oldC }()
	simpleIcons, clearbit = srv.URL+"/icons/", srv.URL+"/clearbit/"
	siteRoot = func(host string) string { return srv.URL + "/site/" + host }

	dir := filepath.Join(home, ".aidog")
	set := func(preset string) {
		t.Helper()
		if _, err := d.Main.Write.Exec("DELETE FROM platform_preset WHERE code = 'x'"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Main.Write.Exec("INSERT INTO platform_preset (code, preset_data, updated_at, deleted_at, source) VALUES ('x', ?, 0, 0, 'bundled')", preset); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(dir, "logos", name))
		return string(raw)
	}

	// The slug 404s, the favicon answers.
	set(`{"logo_url":"bad","homepage":"HTTPS://A.Example.com/x"}`)
	if err := syncLogo(d, dir, "x"); err != nil {
		t.Fatal(err)
	}
	if read("x.ico") != "ico" || read("x.src") != "bad|HTTPS://A.Example.com/x" {
		t.Errorf("favicon not cached: %q %q %v", read("x.ico"), read("x.src"), asked)
	}
	// Same source: nothing is requested.
	n := len(asked)
	if err := syncLogo(d, dir, "x"); err != nil || len(asked) != n {
		t.Errorf("fresh cache downloaded again: %v %v", err, asked)
	}
	// A new slug downloads again and drops the old file.
	set(`{"logo_url":"good","homepage":"a.example.com"}`)
	if err := syncLogo(d, dir, "x"); err != nil {
		t.Fatal(err)
	}
	if read("x.svg") != "<svg/>" || read("x.ico") != "" {
		t.Errorf("new slug not applied: %q %q", read("x.svg"), read("x.ico"))
	}
	set(`{}`)
	if err := syncLogo(d, dir, "x"); err == nil || !strings.Contains(err.Error(), "no homepage") {
		t.Errorf("err = %v", err)
	}
	if err := syncLogo(d, dir, "nope"); err == nil {
		t.Error("unknown protocol accepted")
	}
}

func TestApiTest(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = []string{r.Method, r.URL.Path, string(body), r.Header.Get("x-aidog-source"), r.Header.Get("authorization"), r.Header.Get("content-type")}
		w.WriteHeader(418)
		_, _ = w.Write([]byte("tea"))
	}))
	defer srv.Close()
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)

	status, _, body, err := ApiTest(uint16(port), " tok ", "settings_get", "  ")
	if err != nil || status != 418 || body != "tea" {
		t.Fatalf("%d %q %v", status, body, err)
	}
	want := "POST|/api/rpc/settings_get|{}|settings-test|Bearer tok|application/json"
	if strings.Join(got, "|") != want {
		t.Errorf("sent %q", got)
	}
	for _, cmd := range []string{"", "a/b", "../x", "é"} {
		if _, _, _, err := ApiTest(uint16(port), "", cmd, "{}"); err == nil || err.Error() != "invalid_command" {
			t.Errorf("%q: %v", cmd, err)
		}
	}
	srv.Close()
	if _, _, _, err := ApiTest(uint16(port), "", "x", "{}"); err == nil || err.Error() != "proxy_unreachable" {
		t.Errorf("closed port: %v", err)
	}
}
