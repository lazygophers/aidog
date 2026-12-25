// Package appctx is the single seam between command code and the shell (desktop or headless kernel).
// Port of Rust aidog_ctx::AppCtx; one process-wide instance.
package appctx

import "sync"

// AppCtx lists the shell capabilities command code may use.
// TODO: Db / Middleware / ProxyHandle / UIExists / Autolaunch methods are added with the modules that define their types.
type AppCtx interface {
	// Emit broadcasts a UI event, fire-and-forget: no listener is not an error.
	Emit(event string, payload any)
	// ShowPopup shows a system notification; reports whether one was really shown.
	ShowPopup(title, body string) bool
}

// Autolauncher is the optional start-at-login capability; only the desktop shell has it.
type Autolauncher interface {
	AutolaunchEnabled() (bool, error)
	SetAutolaunch(enabled bool) error
}

var (
	mu  sync.RWMutex
	cur AppCtx
)

// Install sets the process-wide AppCtx. A second call panics: two shells in one
// process is a wiring bug, and silently keeping the first would make later commands read the wrong state.
func Install(c AppCtx) {
	mu.Lock()
	defer mu.Unlock()
	if cur != nil {
		panic("appctx.Install called twice")
	}
	cur = c
}

// TryCtx returns the installed AppCtx, or nil before Install (background tasks that may run early).
func TryCtx() AppCtx {
	mu.RLock()
	defer mu.RUnlock()
	return cur
}

// Ctx returns the installed AppCtx; panics if Install was not called (commands only run after the shell is ready).
func Ctx() AppCtx {
	c := TryCtx()
	if c == nil {
		panic("appctx.Install not called before command dispatch")
	}
	return c
}
