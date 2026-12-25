package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) (func(string) (string, bool), func(string, string), func(string)) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok },
		func(k, v string) { m[k] = v },
		func(k string) { delete(m, k) }
}

func TestPrepareIsolatesRealHome(t *testing.T) {
	m := map[string]string{"HOME": "/Users/someone", "CLAUDE_CONFIG_DIR": "/x", "CODEX_HOME": "/y"}
	get, set, unset := env(m)
	tmp := t.TempDir()
	port, err := prepare(get, set, unset, "/Users/someone", func() (string, error) { return tmp, nil })
	if err != nil || port != 19750 {
		t.Fatal(port, err)
	}
	if m["HOME"] != tmp || m["AIDOG_DB_MASTER_KEY_FILE"] != filepath.Join(tmp, ".aidog", "master.key") {
		t.Fatal(m)
	}
	if _, ok := m["CLAUDE_CONFIG_DIR"]; ok {
		t.Fatal(m)
	}
	if _, ok := m["CODEX_HOME"]; ok {
		t.Fatal(m)
	}
}

func TestPrepareRefusesUserPortAndHonoursReal(t *testing.T) {
	get, set, unset := env(map[string]string{"HOME": "/h", "AIDOG_SAMPLE_PORT": "9890"})
	if _, err := prepare(get, set, unset, "/h", nil); err == nil {
		t.Fatal("9890 accepted")
	}
	m := map[string]string{"HOME": "/h", "AIDOG_SAMPLE_REAL": "1", "AIDOG_SAMPLE_PORT": "19751"}
	get, set, unset = env(m)
	port, err := prepare(get, set, unset, "/h", nil)
	if err != nil || port != 19751 || m["HOME"] != "/h" || m["AIDOG_DB_MASTER_KEY_FILE"] != "" {
		t.Fatal(port, err, m)
	}
}

// The preload script runs in node against a fake window.mygo: what @tauri-apps/api calls must reach Go and back.
func TestPreloadBehavesAsTauriInternals(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	driver := `
const events = {}, calls = [];
globalThis.location = { pathname: "/ui/" };
globalThis.window = { mygo: {
  on: (n, f) => { events[n] = f; },
  call: async (m, cmd, args) => { calls.push([m, cmd, args]); return cmd === "boom" ? { ok: false, body: '"bad"' } : { ok: true, body: '{"n":1}' }; },
} };
` + PreloadScript + `
const t = window.__TAURI_INTERNALS__;
(async () => {
  const r = await t.invoke("x", { a: 1 });
  if (r.n !== 1 || calls[0].join() !== 'Desktop.Invoke,x,{"a":1}') throw new Error("invoke " + calls);
  let e; try { await t.invoke("boom"); } catch (x) { e = x; }
  if (e !== "bad") throw new Error("reject " + e);
  const got = [];
  const id = await t.invoke("plugin:event|listen", { event: "ev", handler: t.transformCallback((m) => got.push(m.payload.v)) });
  events.aidog({ event: "ev", payload: '{"v":7}' });
  events.aidog({ event: "other", payload: '{"v":8}' });
  await t.invoke("plugin:event|unlisten", { event: "ev", eventId: id });
  events.aidog({ event: "ev", payload: '{"v":9}' });
  if (got.join() !== "7") throw new Error("events " + got);
  if (calls.length !== 2) throw new Error("event plugin reached Go");
  const msgs = [];
  const ch = t.transformCallback((m) => msgs.push(m.index + ":" + m.message.event));
  events.aidog({ event: "__channel__", payload: JSON.stringify({ id: ch, message: { event: "Started" } }) });
  events.aidog({ event: "__channel__", payload: JSON.stringify({ id: ch, message: { event: "Finished" } }) });
  if (msgs.join() !== "0:Started,1:Finished") throw new Error("channel " + msgs);
  if (window.Notification.permission !== "granted") throw new Error("notification permission");
  new window.Notification("T", { body: "B" });
  await new Promise((r) => setTimeout(r, 0));
  if (calls[2].join() !== 'Desktop.Invoke,plugin:notification|notify,{"options":{"title":"T","body":"B"}}') throw new Error("notify " + calls[2]);
  if (t.convertFileSrc("/h/a b.svg") !== "aidog-asset://localhost/%2Fh%2Fa%20b.svg") throw new Error("asset " + t.convertFileSrc("/h/a b.svg"));
  // WebView2 serves the page at http://mygo.localhost/ and the asset scheme at http://aidog-asset.localhost/.
  location.hostname = "mygo.localhost";
  if (t.convertFileSrc("/h/a b.svg") !== "http://aidog-asset.localhost/%2Fh%2Fa%20b.svg") throw new Error("windows asset " + t.convertFileSrc("/h/a b.svg"));
  console.log("PASS");
})().catch((x) => { console.error(x.message); process.exit(1); });
`
	file := filepath.Join(t.TempDir(), "drive.js")
	if err := os.WriteFile(file, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, file).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("%v: %s", err, out)
	}
}
