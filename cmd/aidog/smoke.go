package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"

	"github.com/lazygophers/aidog/internal/appctx"
)

// AIDOG_SAMPLE_SMOKE=1 loads both pages in hidden windows, checks the channel from inside them,
// prints one line per page and quits. It proves commands and events, not anything visible.
const smokeScript = `(async () => {
  const invoke = async (cmd, args = {}) => {
    const r = await window.mygo.call("Desktop.Invoke", cmd, JSON.stringify(args));
    const v = r.body ? JSON.parse(r.body) : null;
    if (!r.ok) throw v;
    return v;
  };
  const got = [];
  window.mygo.on("aidog", ({ event, payload }) => { if (event === "smoke") got.push(JSON.parse(payload)); });
  const desktop = [await invoke("desktop_app_version"), await invoke("desktop_home_dir") !== "",
    await invoke("desktop_window_get", { label: "main" }).catch(String)];
  const settings = await invoke("kernel_settings_get", {});
  await invoke("kernel_settings_set", { settings: { ...settings, auth_token: "smoke-token" } });
  const after = await invoke("kernel_settings_get", {});
  await invoke("kernel_settings_set", { settings });
  for (let i = 0; i < 100 && !got.length; i++) await new Promise((r) => setTimeout(r, 50));
  return JSON.stringify({ desktop, path: location.pathname, token: after.auth_token, event: got[0] ?? null,
    rendered: (document.getElementById("root")?.textContent ?? "").slice(0, 60) });
})()`

func (s *shell) smoke() {
	// A hung page must not leave a process behind.
	time.AfterFunc(90*time.Second, func() { os.Exit(2) })
	code := 0
	for _, url := range []string{"/ui/", "/ui/popover.html"} {
		o := mygo.WindowOptions{URL: url, Hidden: true, Width: 1026, Height: 759}
		w := mygo.NewWindow(o)
		time.Sleep(3 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		go func() {
			time.Sleep(time.Second)
			appctx.Publish("smoke", "pong")
		}()
		out, err := w.Page().EvalContext(ctx, smokeScript)
		cancel()
		if err != nil {
			code = 1
			out = err.Error()
		}
		fmt.Println("SMOKE", url, out)
	}
	// The real main window: maximized at start, not full screen.
	s.showMain()
	time.Sleep(3 * time.Second)
	s.mu.Lock()
	w := s.main
	s.mu.Unlock()
	width, height := w.Size()
	area := mygo.Screen.PrimaryDisplay().WorkArea
	if !w.IsMaximized() || w.IsFullScreen() {
		code = 1
	}
	fmt.Printf("SMOKE main maximized=%v fullscreen=%v size=%dx%d workarea=%dx%d\n", w.IsMaximized(), w.IsFullScreen(), width, height, area.Width, area.Height)
	w.Unmaximize()
	time.Sleep(time.Second)
	width, height = w.Size()
	fmt.Printf("SMOKE main restored=%dx%d\n", width, height)
	s.quitting.Store(true) // no tray notification from the check
	w.Destroy()
	fmt.Println("SMOKE done", code)
	mygo.App.Quit()
}
