// Package clientusage reads the local session files of coding clients into client_usage.db,
// The consent switch is the only gate: off means no file is read.
package clientusage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
)

const (
	debounceMs    = 2000
	alignInterval = 5 * time.Minute
	// pidKey marks the Claude pid file directory: events there only refresh the view.
	pidKey       = "claude_code_pid"
	updatedEvent = "client-usage-updated"
)

// watch holds the watched roots; the platform part is watchRoot (watch_darwin.go, watch_other.go).
var watch struct {
	sync.Mutex
	roots map[string]watched // wanted path -> running watch
}

type watched struct {
	path string // canonical path being watched
	stop func()
}

// pending has its own lock: stopping a watch waits for its callback, under watch's lock.
var pending = struct {
	sync.Mutex
	at map[string]int64 // path -> newest event time
}{at: map[string]int64{}}

func noteEvent(path string) {
	pending.Lock()
	defer pending.Unlock()
	pending.at[path] = nowMs()
}

type root struct{ code, path string }

func canonical(p string) string {
	if c, err := filepath.EvalSymlinks(p); err == nil {
		return c
	}
	return p
}

func enabledRoots(d *db.DB) (out []root) {
	for _, code := range enabled(d) {
		if p, ok := adapters[code].root(); ok {
			out = append(out, root{code, p})
		}
	}
	if LoadConsent(d).Enabled["claude_code"] {
		if dir, ok := claudeSessionsDir(); ok && isDir(dir) {
			out = append(out, root{pidKey, dir})
		}
	}
	return out
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// syncWatchers makes the watched trees equal to the wanted roots.
func syncWatchers(want []root) {
	watch.Lock()
	defer watch.Unlock()
	if watch.roots == nil {
		watch.roots = map[string]watched{}
	}
	wanted := map[string]bool{}
	for _, r := range want {
		wanted[r.path] = true
	}
	for p, old := range watch.roots {
		drop := !wanted[p]
		if c, err := filepath.EvalSymlinks(p); err == nil {
			drop = drop || c != old.path // a symlinked root was pointed elsewhere
		} else {
			// Forgotten so that it is added again once it is back.
			drop = drop || rewatchRemoved
		}
		if drop {
			old.stop()
			delete(watch.roots, p)
		}
	}
	for p := range wanted {
		if _, ok := watch.roots[p]; ok {
			continue
		}
		dir := canonical(p)
		stop, err := watchRoot(dir)
		if err != nil {
			slog.Debug("client usage watch failed", "root", dir, "error", err)
			continue
		}
		watch.roots[p] = watched{dir, stop}
	}
}

// duePaths takes the paths quiet for the debounce time.
func duePaths(now int64) (due []string) {
	pending.Lock()
	defer pending.Unlock()
	for p, t := range pending.at {
		if now >= t+debounceMs {
			due = append(due, p)
			delete(pending.at, p)
		}
	}
	return due
}

// processDue reads changed files, forgets deleted ones and emits one event when anything changed.
func processDue(d *db.DB, roots []root) {
	total, changed := int64(0), false
	for _, p := range duePaths(nowMs()) {
		var owner *root
		for i := range roots {
			if within(p, roots[i].path) || within(p, canonical(roots[i].path)) {
				owner = &roots[i]
				break
			}
		}
		switch {
		case owner == nil:
		case owner.code == pidKey:
			changed = true
		case !acceptsEvent(owner.code, p):
		default:
			if _, err := os.Stat(p); err != nil {
				if err := forget(d, owner.code, p); err != nil {
					slog.Warn("client usage watch delete failed", "path", p, "error", err)
				} else {
					changed = true
				}
				continue
			}
			n, err := scanFile(d, owner.code, p, owner.path)
			if err != nil {
				slog.Warn("client usage watch scan failed", "path", p, "error", err)
			}
			total += n
		}
	}
	if changed || total > 0 {
		appctx.Emit(updatedEvent, nil)
	}
}

// forget drops the rows of a deleted file.
func forget(d *db.DB, code, path string) error {
	scanning.Lock()
	defer scanning.Unlock()
	return deleteFile(d, code, path)
}

// AlignOnce compares every known file with the disk and returns the number of changes.
func AlignOnce(d *db.DB) int64 {
	total := int64(0)
	for _, code := range enabled(d) {
		scanning.Lock() // a file being read again has no progress row for a moment
		rows, err := listProgress(d, code)
		scanning.Unlock()
		if err != nil {
			slog.Warn("client usage align failed", "client", code, "error", err)
			continue
		}
		for _, r := range rows {
			info, err := os.Stat(r.path)
			if err != nil {
				if err := forget(d, code, r.path); err != nil {
					slog.Warn("client usage align delete failed", "path", r.path, "error", err)
				} else {
					total++
				}
				continue
			}
			if info.Size() == r.size && info.ModTime().UnixMilli() == r.mtime {
				continue
			}
			dir, _ := adapters[code].root()
			n, err := scanFile(d, code, r.path, dir)
			if err != nil {
				slog.Warn("client usage align scan failed", "path", r.path, "error", err)
			}
			total += n
		}
	}
	return total
}

func pause(ctx context.Context, wait time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

// Start runs the startup import, the file watcher and the periodic align until ctx ends.
func Start(ctx context.Context, d *db.DB) {
	go func() {
		defer applog.Task()()
		if err := runImport(d, enabled(d), true); err != nil {
			slog.Warn("client usage startup import failed", "error", err)
		}
		// 500 ms ticks while watching, 5 s while every client is off.
		for {
			roots := enabledRoots(d)
			syncWatchers(roots)
			wait := 500 * time.Millisecond
			if len(roots) == 0 {
				wait = 5 * time.Second
			}
			if !pause(ctx, wait) {
				syncWatchers(nil)
				return
			}
			if len(roots) > 0 {
				processDue(d, roots)
			}
		}
	}()
	go func() {
		defer applog.Task()()
		for pause(ctx, alignInterval) {
			if AlignOnce(d) > 0 {
				appctx.Emit(updatedEvent, nil)
			}
		}
	}()
}
