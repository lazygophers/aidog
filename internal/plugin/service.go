package plugin

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/middleware"
	"github.com/lazygophers/aidog/internal/router"
)

// The gateway's outbound plumbing, injected so that the gateway can import this package.
var (
	// HTTPClient is a proxy-aware client; platformExtra is nil for a call that belongs to no platform.
	HTTPClient func(d *db.DB, platformExtra *string) *http.Client
	// ModelHeaders builds the headers of a model list call and their redacted form.
	ModelHeaders func(clientType, protocol, key string) (http.Header, map[string]string)
)

var (
	// switchLock serialises installs, uninstalls, version switches and cleanups.
	switchLock sync.Mutex
	pinsMu     sync.Mutex
	pins       = map[[2]string]int{}
)

// pinVersion keeps a version's files while a call uses them; call with switchLock held.
func pinVersion(id, version string) (release func()) {
	key := [2]string{id, version}
	pinsMu.Lock()
	pins[key]++
	pinsMu.Unlock()
	return sync.OnceFunc(func() {
		pinsMu.Lock()
		defer pinsMu.Unlock()
		if pins[key]--; pins[key] == 0 {
			delete(pins, key)
		}
	})
}

func pinned(id, version string) bool {
	pinsMu.Lock()
	defer pinsMu.Unlock()
	return pins[[2]string{id, version}] > 0
}

func pinnedPackage(id string) bool {
	pinsMu.Lock()
	defer pinsMu.Unlock()
	for k := range pins {
		if k[0] == id {
			return true
		}
	}
	return false
}

// Manager is the plugin system of one data directory.
type Manager struct {
	d    *db.DB
	root string // <data dir>/plugins
}

// New is the manager of $HOME/.aidog.
func New(d *db.DB) *Manager {
	home, _ := os.UserHomeDir()
	return &Manager{d, filepath.Join(home, ".aidog", "plugins")}
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// invalidate drops everything the request path cached from the tables plugins write.
func (m *Manager) invalidate() {
	router.InvalidateDisabledCodes(m.d)
	router.InvalidateModelEntries(m.d)
	router.InvalidatePresets(m.d)
	router.InvalidatePlatforms(m.d)
	middleware.InvalidateRules(m.d)
}

func (m *Manager) client(platformExtra *string) (*http.Client, error) {
	if HTTPClient == nil {
		return nil, errors.New("plugin: no HTTP client installed")
	}
	return HTTPClient(m.d, platformExtra), nil
}

func ctx() context.Context { return context.Background() }
