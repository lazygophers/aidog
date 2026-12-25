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
  const t = window.__TAURI_INTERNALS__;
  const got = [];
  await t.invoke("plugin:event|listen", { event: "smoke", handler: t.transformCallback((e) => got.push(e.payload)) });
  const settings = await t.invoke("kernel_settings_get", {});
  await t.invoke("kernel_settings_set", { settings: { ...settings, auth_token: "smoke-token" } });
  const after = await t.invoke("kernel_settings_get", {});
  await t.invoke("kernel_settings_set", { settings });
  for (let i = 0; i < 100 && !got.length; i++) await new Promise((r) => setTimeout(r, 50));
  return JSON.stringify({ path: location.pathname, token: after.auth_token, event: got[0] ?? null,
    rendered: (document.getElementById("root")?.textContent ?? "").slice(0, 60) });
})()`

func (s *shell) smoke() {
	// A hung page must not leave a process behind.
	time.AfterFunc(90*time.Second, func() { os.Exit(2) })
	code := 0
	for _, url := range []string{"/ui/", "/ui/popover.html"} {
		o := page(url)
		o.Hidden, o.Width, o.Height = true, 1026, 759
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
	fmt.Println("SMOKE done", code)
	mygo.App.Quit()
}
