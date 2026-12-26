package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The main page tells the shell how many close-requested listeners it holds; the popover does not.
func TestPreloadReportsCloseListeners(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	drive := func(path string) string {
		return `
const calls = [];
globalThis.location = { pathname: "` + path + `" };
globalThis.window = { mygo: { on: () => {}, call: async (m, cmd, args) => { calls.push(cmd + " " + args); return { ok: true, body: "null" }; } } };
` + PreloadScript + `
const t = window.__TAURI_INTERNALS__;
(async () => {
  const a = await t.invoke("plugin:event|listen", { event: "tauri://close-requested", handler: 1 });
  await t.invoke("plugin:event|listen", { event: "other", handler: 2 });
  const b = await t.invoke("plugin:event|listen", { event: "tauri://close-requested", handler: 3 });
  await t.invoke("plugin:event|unlisten", { event: "tauri://close-requested", eventId: a });
  window.__TAURI_EVENT_PLUGIN_INTERNALS__.unregisterListener("tauri://close-requested", b);
  console.log(calls.map((c) => c.replace(/^plugin:event\|emit /, "")).join("\n"));
})();
`
	}
	run := func(path string) string {
		file := filepath.Join(t.TempDir(), "drive.js")
		if err := os.WriteFile(file, []byte(drive(path)), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(node, file).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	report := func(n string) string { return `{"event":"aidog-close-listeners","payload":` + n + "}" }
	if got, want := run("/ui/"), strings.Join([]string{report("1"), report("2"), report("1"), report("0")}, "\n"); got != want {
		t.Errorf("main page reports:\n%s\nwant:\n%s", got, want)
	}
	if got := run("/ui/popover.html"); got != "" {
		t.Errorf("popover reports: %s", got)
	}
}

// Without a close-requested listener the window closes at once; with one the guard waits for the page.
func TestCloseGuardListening(t *testing.T) {
	var g CloseGuard
	if g.Listening() {
		t.Fatal("listening before the page reported")
	}
	g.Listeners(1)
	if !g.Listening() {
		t.Fatal("not listening with one listener")
	}
	g.Listeners(0)
	if g.Listening() {
		t.Fatal("listening after the listener went away")
	}
}
