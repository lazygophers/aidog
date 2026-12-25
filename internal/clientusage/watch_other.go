//go:build !darwin

package clientusage

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/fsnotify/fsnotify"

	"github.com/lazygophers/aidog/internal/applog"
)

// A removed directory takes its inotify / ReadDirectoryChangesW watch with it.
const rewatchRemoved = true

// notifier is the one fsnotify watcher. fsnotify is not recursive: every directory is added.
var notifier struct {
	sync.Mutex // serialises adding and removing trees
	w          *fsnotify.Watcher
}

// watchRoot watches dir and all below it.
func watchRoot(dir string) (func(), error) {
	notifier.Lock()
	defer notifier.Unlock()
	if notifier.w == nil {
		w, err := fsnotify.NewWatcher()
		if err != nil {
			return nil, err
		}
		notifier.w = w
		applog.Go(func() { consume(w) })
	}
	if err := addTree(dir, false); err != nil {
		return nil, err
	}
	return func() {
		notifier.Lock()
		defer notifier.Unlock()
		for _, p := range notifier.w.WatchList() {
			if within(p, dir) {
				_ = notifier.w.Remove(p)
			}
		}
	}, nil
}

// addTree watches p (a file or a directory with all below); found also queues the files,
// which may have been written before the watch existed.
func addTree(p string, found bool) error {
	if err := notifier.w.Add(p); err != nil {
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
			noteEvent(child)
		}
	}
	return nil
}

func consume(w *fsnotify.Watcher) {
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			noteEvent(ev.Name)
			if ev.Has(fsnotify.Create) && isDir(ev.Name) {
				notifier.Lock()
				if err := addTree(ev.Name, true); err != nil {
					slog.Warn("client usage watch failed", "path", ev.Name, "error", err)
				}
				notifier.Unlock()
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			slog.Debug("client usage watcher", "error", err)
		}
	}
}
