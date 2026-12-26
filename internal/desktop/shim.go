package desktop

// PreloadScript gives the unchanged frontend window.__TAURI_INTERNALS__ on top of MyGo's in-process
// channel, so services/transport.ts takes its desktop branch: commands go to Desktop.Invoke and
// Tauri event subscriptions are fed by the "aidog" MyGo event.
const PreloadScript = `
(() => {
  if (!window.mygo) return;
  const callbacks = new Map(), listeners = new Map();
  let next = 1;
  const transformCallback = (cb, once) => {
    const id = next++;
    callbacks.set(id, (v) => { if (once) callbacks.delete(id); return cb && cb(v); });
    return id;
  };
  const sent = new Map(); // messages delivered per channel
  window.mygo.on("aidog", ({ event, payload }) => {
    const data = JSON.parse(payload);
    if (event === "__channel__") {
      const index = sent.get(data.id) ?? 0;
      sent.set(data.id, index + 1);
      callbacks.get(data.id)?.({ index, message: data.message });
      return;
    }
    for (const [id, l] of listeners) if (l.event === event) callbacks.get(l.handler)?.({ event, id, payload: data });
  });
  // The shell closes the main window at once while its page holds no close-requested listener.
  const closeEvent = "tauri://close-requested";
  const removeListener = (id) => {
    const l = listeners.get(id);
    listeners.delete(id);
    if (l?.event === closeEvent) reportClose();
  };
  async function invoke(cmd, args) {
    if (cmd === "plugin:event|listen") {
      const id = next++;
      listeners.set(id, { event: args.event, handler: args.handler });
      if (args.event === closeEvent) reportClose();
      return id;
    }
    if (cmd === "plugin:event|unlisten") { removeListener(args.eventId); return null; }
    const r = await window.mygo.call("Desktop.Invoke", cmd, JSON.stringify(args ?? {}));
    const v = r.body ? JSON.parse(r.body) : null;
    if (!r.ok) throw v;
    return v;
  }
  const label = location.pathname.endsWith("popover.html") ? "popover" : "main";
  function reportClose() {
    if (label !== "main") return;
    let n = 0;
    for (const l of listeners.values()) if (l.event === closeEvent) n++;
    window.mygo.call("Desktop.Invoke", "plugin:event|emit", JSON.stringify({ event: "aidog-close-listeners", payload: n }));
  }
  window.__TAURI_INTERNALS__ = {
    invoke, transformCallback,
    unregisterCallback: (id) => callbacks.delete(id),
    // On Windows MyGo serves custom schemes at http://<scheme>.localhost/, which an <img> must use.
    convertFileSrc: (p) => (location.hostname?.endsWith(".localhost") ? "http://aidog-asset.localhost/" : "aidog-asset://localhost/") + encodeURIComponent(p),
    metadata: { currentWindow: { label }, currentWebview: { windowLabel: label, label } },
  };
  // WKWebView has no web notifications; Tauri replaces window.Notification the same way.
  window.Notification = Object.assign(function (title, options) { invoke("plugin:notification|notify", { options: { title, ...options } }); },
    { permission: "granted", requestPermission: async () => "granted" });
  window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener: (_, id) => removeListener(id) };
})();
`
