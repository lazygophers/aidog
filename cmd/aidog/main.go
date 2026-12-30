// aidog: desktop entry, the MyGo shell: in-process commands, single instance, main window, tray or
// menu bar, popover, deep links, notifications, dialogs and updates.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/desktop"
)

// version is injected at build time: go build -ldflags "-X main.version=$(cat .version)".
var version = "dev"

// event carries every backend event to the pages, which dispatch them by name.
type backendEvent struct {
	Event   string `json:"event"`
	Payload string `json:"payload"`
}

var toPage = mygo.NewEvent[backendEvent]("aidog")

// crashLogs is where every goroutine of the shell records its panic.
var crashLogs string

// defaultMemLimit is the soft heap limit shipped with the Go build; GOMEMLIMIT overrides it.
const defaultMemLimit = 150 << 20

// applyDefaultMemLimit is cmd/aidog-kernel's: it sets the limit unless GOMEMLIMIT is set.
func applyDefaultMemLimit(getenv func(string) string) bool {
	if getenv("GOMEMLIMIT") != "" {
		return false
	}
	debug.SetMemoryLimit(defaultMemLimit)
	return true
}

func main() {
	applyDefaultMemLimit(os.Getenv)
	v := flag.Bool("version", false, "print version and exit")
	uiDir := flag.String("ui-dir", "dist", "built frontend, unless compiled in with -tags embedui")
	// The updater restarts the app with its old arguments, a deep link among them.
	flag.Parse()
	if *v {
		fmt.Println(version)
		return
	}
	if err := run(*uiDir); err != nil {
		fmt.Fprintln(os.Stderr, "aidog: fatal:", err)
		os.Exit(1)
	}
}

func run(uiDir string) error {
	port, err := desktop.Prepare()
	if err != nil {
		return err
	}
	// After Prepare, so that the smoke check records into its temporary HOME.
	if home, err := os.UserHomeDir(); err == nil {
		crashLogs = filepath.Join(home, ".aidog", "logs")
		done, err := applog.CrashOutput(crashLogs)
		if err != nil {
			slog.Warn("crash record not available", "error", err)
		}
		defer done()
	}
	defer applog.Recover(crashLogs)
	web, err := frontend(uiDir)
	if err != nil {
		return err
	}
	mygo.App.SetName("AiDog")
	mygo.App.SetVersion(version)
	if !mygo.App.RequestSingleInstanceLock() {
		return nil // the running instance gets OnSecondInstance and the link
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := mygo.Protocol.Handle("aidog-asset", recordPanics(desktop.AssetHandler(home))); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &shell{}
	// Registered before Run so that the link or notification that launched the app arrives.
	links := make(chan string, 16)
	mygo.App.OnOpenURL(func(u string) {
		select {
		case links <- u:
		default:
			slog.Warn("deep link dropped")
		}
	})
	mygo.App.OnWindowAllClosed(func() {}) // the tray keeps the app running
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { s.quitting.Store(true) })

	backend, err := desktop.Start(ctx, desktop.Options{Version: version, Web: web, UI: s, UIExists: s.exists, Port: port,
		Offline: os.Getenv("AIDOG_SAMPLE_SMOKE") == "1"})
	if err != nil {
		if os.Getenv("AIDOG_SAMPLE_SMOKE") != "1" {
			showStartFailure(filepath.Join(home, ".aidog"), err)
		}
		return err
	}
	defer backend.Close()
	s.backend = backend
	// Only now: these open the main window, which needs the backend.
	mygo.App.OnNotificationClick(func(string) { applog.GoKeep(s.showMain) })
	mygo.App.OnSecondInstance(func([]string, string) { applog.GoKeep(s.showMain) })
	mygo.App.OnActivate(func(bool) { applog.GoKeep(s.showMain) })
	mygo.SetFrontend(web)
	if err := mygo.Protocol.Handle("mygo", recordPanics(pageHandler(web))); err != nil {
		return err
	}
	mygo.BindAs("Desktop", backend.Service)

	mygo.App.WhenReady(func() {
		defer applog.Recover(crashLogs)
		smoke := os.Getenv("AIDOG_SAMPLE_SMOKE") == "1"
		mygo.RunOnMain(func() { installTray(s) })
		desktop.Forward(ctx, s.event)
		if runtime.GOOS == "windows" {
			if err := mygo.App.RegisterURLScheme("aidog"); err != nil {
				s.warn("register aidog://", err)
			}
		}
		if smoke {
			applog.GoKeep(s.smoke)
			return
		}
		if backend.Settings.SilentLaunch {
			mygo.App.Dock.Hide()
		} else {
			applog.GoKeep(s.showMain)
		}
		applog.Go(func() { s.links(ctx, links) })
		applog.GoKeep(backend.ReportStartError) // a notification needs the running loop
		applog.Go(func() { s.redraw(ctx) })
		applog.Go(func() { backend.RunUpdateChecks(ctx) })
	})
	return mygo.App.Run()
}

// showStartFailure logs why the backend did not start and shows it until the user closes the dialog:
// started from the Finder, the app has no console. The language setting is in the database, which
// may be what failed, so the title is in both languages.
func showStartFailure(dir string, cause error) {
	closeLog := applog.Init(dir, applog.Settings{FileEnabled: true, Level: "info"})
	defer closeLog()
	slog.Error("startup failed", "error", cause)
	mygo.App.WhenReady(func() {
		applog.GoKeep(func() {
			defer mygo.App.Quit()
			mygo.Dialog.Error("AiDog 无法启动 / AiDog could not start", cause.Error()+"\n\n"+filepath.Join(dir, "logs"))
		})
	})
	if err := mygo.App.Run(); err != nil {
		slog.Error("startup failure dialog", "error", err)
	}
}

// recordPanics writes the crash record of a panicking asset handler; mygo recovers and answers 500.
func recordPanics(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				applog.Report(p)
				panic(p)
			}
		}()
		h.ServeHTTP(w, r)
	})
}
