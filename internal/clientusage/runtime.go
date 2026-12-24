// Package clientusage reads the local session files of coding clients into client_usage.db,
// mirroring Rust client_usage_cmd. The consent switch is the only gate: off means no file is read.
package clientusage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
)

const (
	debounceMs    = 2000
	alignInterval = 5 * time.Minute
	// pidKey marks the Claude pid file directory: events there only refresh the view.
	pidKey       = "claude_code_pid"
	updatedEvent = "client-usage-updated"
)

// watch holds the one file watcher. fsnotify is not recursive: every directory is added.
var watch struct {
	sync.Mutex
	w       *fsnotify.Watcher
	roots   map[string]bool
	pending map[string]int64 // path -> newest event time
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

// addTree watches p (a file or a directory with all below); found also queues the files,
// which may have been written before the watch existed.
func addTree(p string, found bool) error {
	if err := watch.w.Add(p); err != nil {
		return err
	}
	entries, _ := os.ReadDir(p)
	for _, e := range entries {
		child := filepath.Join(p, e.Name())
		if e.IsDir() {
			if err := addTree(child, found); err != nil {
				slog.Warn("client usage watch failed", "path", child, "error", err)
			}
		} else if found {
			watch.pending[child] = nowMs()
		}
	}
	return nil
}

// syncWatchers makes the watched trees equal to the wanted roots.
func syncWatchers(want []root) {
	watch.Lock()
	defer watch.Unlock()
	if watch.w == nil {
		if len(want) == 0 {
			return
		}
		w, err := fsnotify.NewWatcher()
		if err != nil {
			slog.Warn("client usage watcher create failed", "error", err)
			return
		}
		watch.w, watch.roots, watch.pending = w, map[string]bool{}, map[string]int64{}
		go consume(w)
	}
	wanted := map[string]bool{}
	for _, r := range want {
		wanted[canonical(r.path)] = true
	}
	for old := range watch.roots {
		// A removed root is forgotten so that it is added again once it is back.
		if _, err := os.Stat(old); !wanted[old] || err != nil {
			for _, p := range watch.w.WatchList() {
				if within(p, old) {
					_ = watch.w.Remove(p)
				}
			}
			delete(watch.roots, old)
		}
	}
	for p := range wanted {
		if !watch.roots[p] {
			if err := addTree(p, false); err != nil {
				slog.Debug("client usage watch failed", "root", p, "error", err)
				continue
			}
			watch.roots[p] = true
		}
	}
}

func consume(w *fsnotify.Watcher) {
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			watch.Lock()
			watch.pending[ev.Name] = nowMs()
			if ev.Has(fsnotify.Create) && isDir(ev.Name) {
				if err := addTree(ev.Name, true); err != nil {
					slog.Warn("client usage watch failed", "path", ev.Name, "error", err)
				}
			}
			watch.Unlock()
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			slog.Debug("client usage watcher", "error", err)
		}
	}
}

// duePaths takes the paths quiet for the debounce time.
func duePaths(now int64) (due []string) {
	watch.Lock()
	defer watch.Unlock()
	for p, t := range watch.pending {
		if now >= t+debounceMs {
			due = append(due, p)
			delete(watch.pending, p)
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
				if err := deleteFile(d, owner.code, p); err != nil {
					slog.Warn("client usage watch delete failed", "path", p, "error", err)
				} else {
					changed = true
				}
				continue
			}
			var prog *progress
			if rows, err := listProgress(d, owner.code, p); err == nil && len(rows) > 0 {
				prog = &rows[0]
			}
			n, err := scanFile(d, owner.code, p, prog, owner.path)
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

// AlignOnce compares every known file with the disk and returns the number of changes.
func AlignOnce(d *db.DB) int64 {
	total := int64(0)
	for _, code := range enabled(d) {
		rows, _ := listProgress(d, code)
		for _, r := range rows {
			info, err := os.Stat(r.path)
			if err != nil {
				if err := deleteFile(d, code, r.path); err != nil {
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
			n, err := scanFile(d, code, r.path, &r, dir)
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
		for pause(ctx, alignInterval) {
			if AlignOnce(d) > 0 {
				appctx.Emit(updatedEvent, nil)
			}
		}
	}()
}
