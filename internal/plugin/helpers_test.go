package plugin

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
)

func TestMain(m *testing.M) {
	allowLoopbackHTTP = true
	HTTPClient = func(*db.DB, *string) *http.Client {
		return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	ModelHeaders = func(string, string, string) (http.Header, map[string]string) {
		return http.Header{}, map[string]string{}
	}
	os.Exit(m.Run())
}

// testManager is a manager over three separate temporary database files and its own plugin root.
func testManager(t *testing.T) *Manager {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AIDOG_DB_MASTER_KEY_FILE", home+"/.aidog/master.key")
	d, err := db.OpenAll(home + "/.aidog")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return New(d)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// wantErr requires an error containing every part.
func wantErr(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Errorf("want an error containing %q, got none", parts)
		return
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error %q lacks %q", err, p)
		}
	}
}

// ---- signing with throwaway keys (the official private key is never used) ----

type testKeyPair struct {
	seed, num byte
}

var (
	officialTest = testKeyPair{7, 0xAB}
	authorTest   = testKeyPair{9, 0xCD}
)

func (k testKeyPair) private() ed25519.PrivateKey {
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = k.seed
	}
	return ed25519.NewKeyFromSeed(seed)
}

func (k testKeyPair) blob(rest []byte) string {
	b := []byte("Ed")
	for range 8 {
		b = append(b, k.num)
	}
	return base64.StdEncoding.EncodeToString(append(b, rest...))
}

func (k testKeyPair) text() string {
	return "untrusted comment: test\n" + k.blob(k.private().Public().(ed25519.PublicKey)) + "\n"
}

// b64 is the base64 of the whole .pub file.
func (k testKeyPair) b64() string { return base64.StdEncoding.EncodeToString([]byte(k.text())) }

func (k testKeyPair) public(t *testing.T) PublicKey {
	t.Helper()
	p, err := PublicKeyFromB64(k.b64())
	must(t, err)
	return p
}

func (k testKeyPair) sign(data []byte) string {
	sig := ed25519.Sign(k.private(), data)
	global := ed25519.Sign(k.private(), append(append([]byte{}, sig...), "test"...))
	return "untrusted comment: sig\n" + k.blob(sig) + "\ntrusted comment: test\n" + base64.StdEncoding.EncodeToString(global) + "\n"
}

// ---- package documents ----

type doc = map[string]any

func allLocales(text string) doc {
	m := doc{}
	for _, c := range locales {
		m[c] = text
	}
	return m
}

func platformEntry(id, code string) doc {
	return doc{"id": id, "kind": "platform", "version": "1.0.0", "code": code,
		"preset": doc{"endpoints": doc{"default": []any{doc{"protocol": "openai", "base_url": "https://acme.example/v1"}}}, "name": doc{"zh-Hans": code}},
		"models": []any{doc{"model_id": "glm-4.6", "canonical_model": "glm-4.6", "family": "glm",
			"supported_protocols": []any{"openai"}, "price": doc{"input": 1.0, "output": 2.0}}}}
}

func pkg(id string, codes ...string) doc {
	entries := []any{}
	for _, c := range codes {
		entries = append(entries, platformEntry(strings.ReplaceAll(c, "/", "_"), c))
	}
	return doc{"id": id, "name": allLocales(id), "version": "1.0.0", "author": allLocales("acme"), "description": allLocales("d"),
		"engines": doc{"aidog": ">=0.1.0"}, "permissions": []any{}, "entries": entries}
}

func with(d doc, k string, v any) doc {
	d[k] = v
	return d
}

func entry(d doc, i int) doc { return d["entries"].([]any)[i].(doc) }

func clone(t *testing.T, d doc) (out doc) {
	t.Helper()
	b, err := json.Marshal(d)
	must(t, err)
	must(t, json.Unmarshal(b, &out))
	return out
}

func text(t *testing.T, d doc) []byte {
	t.Helper()
	b, err := json.MarshalIndent(d, "", "  ")
	must(t, err)
	return b
}

// writePackage writes d into a fresh directory, signed by key when given.
func writePackage(t *testing.T, d doc, key ...testKeyPair) string {
	t.Helper()
	dir := t.TempDir()
	b := text(t, d)
	must(t, os.WriteFile(filepath.Join(dir, packageFile), b, 0o644))
	for _, k := range key {
		must(t, os.WriteFile(filepath.Join(dir, sigFile), []byte(k.sign(b)), 0o644))
	}
	return dir
}

type opts struct {
	trusted []testKeyPair
	confirm []string
	sha     string
}

// installDir sideloads dir with the test key as the official one.
func installDir(t *testing.T, m *Manager, dir string, o ...opts) (*Report, error) {
	t.Helper()
	r := request{key: officialTest.public(t), source: "sideload"}
	for _, x := range o {
		r.confirm, r.expectSHA = x.confirm, x.sha
		for _, k := range x.trusted {
			fp, err := fingerprint(k.b64())
			must(t, err)
			r.trusted = append(r.trusted, trustedKey{fp, k.public(t)})
		}
	}
	switchLock.Lock()
	defer switchLock.Unlock()
	return m.installStaged(dir, r)
}

func mustInstall(t *testing.T, m *Manager, d doc, key ...testKeyPair) *Report {
	t.Helper()
	r, err := installDir(t, m, writePackage(t, d, key...))
	must(t, err)
	return r
}

func summaries(t *testing.T, m *Manager) []Summary {
	t.Helper()
	s, err := m.Summaries()
	must(t, err)
	return s
}

// versionOf is the installed version, "" when not installed.
func versionOf(t *testing.T, m *Manager, id string) string {
	t.Helper()
	p, err := getPackage(m.d, id)
	must(t, err)
	if p == nil {
		return ""
	}
	return p.Version
}

func sourceOf(t *testing.T, m *Manager, id string) string {
	t.Helper()
	o, err := packageOrigin(m.d, id)
	must(t, err)
	if o == nil {
		return ""
	}
	return o.source
}

func count(t *testing.T, m *Manager, q string, args ...any) (n int) {
	t.Helper()
	must(t, m.d.Main.Read.QueryRow(q, args...).Scan(&n))
	return n
}

func exec(t *testing.T, m *Manager, q string, args ...any) {
	t.Helper()
	_, err := m.d.Main.Write.Exec(q, args...)
	must(t, err)
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// ---- local fake market ----

type fake struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string][]byte
	down  bool
	hits  map[string]int
}

// serveFiles serves a mutable path table with ETags; a path absent from it is a 404.
func serveFiles(t *testing.T) *fake {
	t.Helper()
	f := &fake{files: map[string][]byte{}, hits: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hits[r.URL.Path]++
		body, ok := f.files[r.URL.Path]
		switch {
		case f.down:
			w.WriteHeader(500)
		case r.URL.Path == "/redirect":
			http.Redirect(w, r, "/m/package", http.StatusTemporaryRedirect)
		case !ok:
			w.WriteHeader(404)
		default:
			etag := fmt.Sprintf("%q", sha256Hex(body)[:16])
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				f.hits["304"]++
				w.WriteHeader(304)
				return
			}
			_, _ = w.Write(body)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) put(path string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = body
}

func (f *fake) remove(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, path)
}

func (f *fake) setDown(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = v
}

func (f *fake) hit(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

// useCatalog points the official market at url, signed by the test key, for one test.
func useCatalog(t *testing.T, url string) {
	t.Helper()
	testCatalog = &struct{ url, key string }{url, officialTest.b64()}
	availableMu.Lock()
	available = nil
	availableMu.Unlock()
	t.Cleanup(func() { testCatalog = nil })
}
