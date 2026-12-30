package mgmt

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/aitools"
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/applog"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/importexport"
	"github.com/lazygophers/aidog/internal/platform"
)

// Invoke runs a command for the desktop window, in process: no HTTP gate (the auth_token never
// shows a login page there) and no secret masking or restoring, as Tauri IPC. It returns the JSON
// of the result, or of the reject value when ok is false.
func (s *Server) Invoke(name string, body []byte) (ok bool, reply []byte) {
	defer applog.Bind("")()
	fail := func(v any) (bool, []byte) {
		b, _ := encode(v)
		return false, b
	}
	c, found := s.commands[name]
	if !found {
		return fail("Command " + name + " not found")
	}
	args, valid := decodeJSON(body)
	if !valid {
		return fail("invalid arguments")
	}
	var out any
	var err error
	if c.Ordered {
		body, err = seqRaw(name, body)
		args = json.RawMessage(body)
	} else {
		err = seqForm(name, args)
	}
	if err == nil {
		out, err = c.Run(args)
	}
	if err != nil {
		slog.Error("command failed", "command", name, "error", err)
		if e, isError := err.(*Error); isError {
			return fail(e.Body)
		}
		return fail(err.Error())
	}
	b, err := encode(out)
	if err != nil {
		return fail("failed to serialize command result")
	}
	return true, b
}

// The autostart commands reach the shell when it can register one; the kernel answers kernelOnly.
func getAutolaunch(kernelOnly error) (any, error) {
	if a, ok := appctx.TryCtx().(appctx.Autolauncher); ok {
		return a.AutolaunchEnabled()
	}
	return nil, kernelOnly
}

func setAutolaunch(enabled bool, kernelOnly error) error {
	if a, ok := appctx.TryCtx().(appctx.Autolauncher); ok {
		return a.SetAutolaunch(enabled)
	}
	return kernelOnly
}

// runs gives a secret exporting command its body: the desktop window calls it in process, the
// management API still refuses it before running.
func (c Command) runs(run func(any) (any, error)) Command {
	c.Run = run
	return c
}

func shareExport(d *db.DB) func(any) (any, error) {
	return with1("platform_id", func(id uint64) (any, error) {
		p, err := platform.Get(d, id)
		switch {
		case err != nil:
			return nil, err
		case p == nil:
			return nil, fmt.Errorf("platform %d not found", id)
		}
		return platform.SharePlatform{Version: 1, Name: p.Name, PlatformType: platform.ProtocolName(p.PlatformType), BaseURL: p.BaseURL, APIKey: p.APIKey,
			Extra: p.Extra, Models: p.Models, AvailableModels: p.AvailableModels, Endpoints: p.Endpoints, ManualBudgets: p.ManualBudgets, ExpiresAt: p.ExpiresAt}, nil
	})
}

func exportToFile(d *db.DB) func(any) (any, error) {
	return func(args any) (any, error) {
		scopes, err := argument[[]string](args, "scopes")
		if err != nil {
			return nil, err
		}
		file, err := argument[string](args, "path")
		if err != nil {
			return nil, err
		}
		var selection importexport.Selection
		if Arg(args, "selection") != nil {
			pairs, err := argument[[][]string](args, "selection")
			if err != nil {
				return nil, err
			}
			selection = importexport.Selection{}
			for _, p := range pairs {
				if len(p) != 2 {
					return nil, badArg("selection", fmt.Sprintf("invalid length %d, expected a tuple of size 2", len(p)))
				}
				selection[[2]string{p[0], p[1]}] = true
			}
		}
		return nil, importexport.ExportToFile(d, scopes, file, selection)
	}
}

func mcpShare(d *db.DB) func(any) (any, error) {
	return with1("name", func(name string) (any, error) { return aitools.McpShareExport(d, name) })
}

// FSUI is DirUI over files built into the app: the /ui/ of the desktop's management API.
func FSUI(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("allow", "GET,HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		data, err := fs.ReadFile(files, name)
		if err != nil {
			name = "index.html"
			if data, err = fs.ReadFile(files, name); err != nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
		}
		t := mimeTypes[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]
		if t == "" {
			t = "application/octet-stream"
		}
		w.Header().Set("content-type", t)
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(data)))
	})
}
