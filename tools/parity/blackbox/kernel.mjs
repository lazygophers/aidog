// Headless kernel parity: command line, single-instance lock, self-update and drain, run against one
// kernel binary; prints a normalised transcript so two binaries can be diffed.
//   node tools/parity/blackbox/kernel.mjs <aidog-kernel> [port] [fake-port]
// HOME is a temp dir, the binary is copied there, the kernel is sandboxed to loopback (macOS) and
// only processes started here are signalled. The key pair is the TEST ONLY one of update_test.rs.
import { spawn } from "node:child_process";
import { copyFileSync, chmodSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, existsSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [bin, port = "19760", fakePort = "18760"] = process.argv.slice(2);
if (!bin || port === "9890" || fakePort === "9890") throw new Error("usage: kernel.mjs <aidog-kernel> [port] [fake-port]");
const PUB = "dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWduIHB1YmxpYyBrZXk6IDQ1QkQ3NDlDMDI1MzE4MkIKUldRckdGTUNuSFM5UlpRcHZJNnM2Q0FKQjVuUTN5VVZtUEpBR1FWZnN0S0lNLzMxNUtndkthS00K";
const SIG = "dW50cnVzdGVkIGNvbW1lbnQ6IHNpZ25hdHVyZSBmcm9tIHRhdXJpIHNlY3JldCBrZXkKUlVRckdGTUNuSFM5UlZKR0dCODJraGsrUjNxMHppbHZrREtnVFhDZ2NxaDkrZDNocVNUbzlUTmJhNXZtU1NURnhRdmNRcEh3UjBKSnNVRVdYelQ3NjdDMklYQWxLRUhhUFFrPQp0cnVzdGVkIGNvbW1lbnQ6IHRpbWVzdGFtcDoxNzk1NjI3MzM4CWZpbGU6cGF5bG9hZC5iaW4JdmVyc2lvbjo5LjkuOQo4UUtLZFpjcTBUeUlxLytHKytEMHlYVE1SOHNMMHlFQ1gxaWJaNzNQc0V1QWNwSm9zNjlFTm1HT1lZYVRiUEs4VzBkbUNtTS9COE9YTy9ydEhlaDJBQT09Cg==";
const PAYLOAD = Buffer.from("YWlkb2cta2VybmVsLXVwZGF0ZS10ZXN0LXBheWxvYWQtdjEK", "base64");
const KEY = `${process.platform === "darwin" ? "macos" : process.platform}-${process.arch === "arm64" ? "aarch64" : "x86_64"}-kernel`;

const home = mkdtempSync(join(tmpdir(), "aidog-kernel-bb-"));
mkdirSync(join(home, "bin"));
mkdirSync(join(home, ".aidog"));
mkdirSync(join(home, "ui"));
const exe = join(home, "bin", "aidog-kernel");
copyFileSync(bin, exe);
chmodSync(exe, 0o755);
const { writeFileSync } = await import("node:fs");
writeFileSync(join(home, ".aidog", "proxy_settings.json"), JSON.stringify({ port: Number(port), autostart: true, bind_lan: false }));
writeFileSync(join(home, "ui", "index.html"), "<p>ui</p>");

// Fake update server and slow upstream.
let mode = {}, held = [];
const fake = `http://127.0.0.1:${fakePort}`;
const server = createServer((req, res) => {
  if (req.url === "/latest.json") {
    if (mode.status) return res.writeHead(mode.status).end("x");
    const body = mode.body ?? JSON.stringify({ version: mode.version ?? "9.9.9", platforms: mode.platforms ?? { [KEY]: { url: `${fake}/pkg`, signature: mode.signature ?? SIG } } });
    return res.writeHead(200, { "content-type": "application/json" }).end(body);
  }
  if (req.url === "/pkg") {
    if (mode.pkgStatus) return res.writeHead(mode.pkgStatus).end();
    if (mode.truncate) { res.writeHead(200); res.write("x".repeat(10)); return setTimeout(() => res.destroy(), 100); }
    return res.writeHead(200).end(mode.pkg ?? PAYLOAD);
  }
  held.push(res); // upstream chat call: answered when the script releases it
});
await new Promise((ok) => server.listen(Number(fakePort), "127.0.0.1", ok));

const env = { ...process.env, HOME: home, AIDOG_DB_MASTER_KEY_FILE: join(home, ".aidog", "master.key"), AIDOG_UPDATE_MANIFEST_URL: `${fake}/latest.json`, AIDOG_UPDATE_PUBKEY_B64: PUB };
for (const k of ["HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"]) delete env[k];
const sandbox = `(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))(allow network-outbound (remote unix-socket))`;
const children = [];
function start(args) {
  const [cmd, argv] = process.platform === "darwin" ? ["/usr/bin/sandbox-exec", ["-p", sandbox, exe, ...args]] : [exe, args];
  const child = spawn(cmd, argv, { env, cwd: home });
  const p = { child, out: "", err: "" };
  child.stdout.on("data", (d) => (p.out += d));
  child.stderr.on("data", (d) => (p.err += d));
  p.exit = new Promise((ok) => child.on("close", (code, signal) => ok(code ?? signal)));
  children.push(p);
  return p;
}
const sleep = (ms) => new Promise((ok) => setTimeout(ok, ms));
async function until(what, fn) {
  for (let i = 0; i < 300; i++) {
    const v = await fn();
    if (v) return v;
    await sleep(100);
  }
  throw new Error("timeout: " + what);
}
const out = [];
// Object keys are sorted: field order is an allowed difference.
const sorted = (_, v) => (v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort()) : v);
const norm = (s) => s.replaceAll(join("/private", home), "<home>").replaceAll(home, "<home>");
const say = (name, v) => out.push(`${name}: ${norm(typeof v === "string" ? v : JSON.stringify(v, sorted))}`);

const base = `http://127.0.0.1:${port}`;
async function rpc(name, init = { method: "POST" }) {
  const r = await fetch(`${base}/api/rpc/${name}`, init);
  const t = await r.text();
  let body = t;
  try { body = JSON.parse(t); } catch {}
  return { status: r.status, type: r.headers.get("content-type"), body };
}
const status = async () => (await rpc("kernel_update_status")).body;
const settle = () => until("download", async () => { const s = await status(); return s.phase.phase !== "downloading" && s; });
const mask = (v) => JSON.parse(JSON.stringify(v), (k, x) => (k === "error" && typeof x === "string" ? x.replace(/^(fetch manifest|read manifest|fetch package|download interrupted after \d+ bytes|manifest is not valid latest.json|invalid base64|decode updater pubkey|decode package signature|signature verification failed|backup current binary|invalid semver "[^"]*"):.*$/s, "$1: <detail>") : x));

try {
  for (const args of [["--version"], ["-V"], ["--help"], ["-h"], ["--bogus"], ["--port", "1"], ["--ui-dir"], ["--ui-dir=x"], ["-ui"], ["--version", "--bogus"], ["--bogus", "--version"]]) {
    const p = start(args);
    const code = await p.exit;
    say(`cli ${args.join(" ")}`, { code, out: p.out, err: p.err });
  }

  const k = start(["--ui", "--ui-dir", join(home, "ui")]);
  await until("listen line", () => k.out.includes("AIDOG_KERNEL_LISTEN="));
  await until("port", () => rpc("kernel_update_status").then((r) => r.status === 200, () => false));
  say("listen", k.out.split("\n").find((l) => l.startsWith("AIDOG_KERNEL_LISTEN=")));
  say("lock", readFileSync(join(home, ".aidog", "kernel.lock"), "utf8"));
  for (const args of [[], ["--ui"]]) {
    const p = start(args);
    const code = await p.exit;
    say(`second instance ${args.join(" ")}`, { code, out: p.out.split("\n").filter((l) => /aidog-kernel:|LISTEN/.test(l)) });
  }

  say("status", await rpc("kernel_update_status"));
  say("status with junk body", await rpc("kernel_update_status", { method: "POST", body: "{" }));
  say("status GET", (await rpc("kernel_update_status", { method: "GET" })).status);
  say("unknown kernel route", (await rpc("kernel_update_nope")).status);
  say("install idle", await rpc("kernel_update_install"));
  say("confirm idle", await rpc("kernel_update_confirm"));
  for (const [name, m] of [["newer", {}], ["same", { version: "0.1.22" }], ["older", { version: "0.0.1" }], ["v prefix", { version: "v9.9.9" }], ["bad version", { version: "9.9" }], ["bad json", { body: "{" }], ["no platforms", { platforms: {} }], ["http 500", { status: 500 }]]) {
    mode = m;
    say(`check ${name}`, mask(await rpc("kernel_update_check")));
  }
  for (const [name, m] of [["tampered", { pkg: "tampered bytes" }], ["pkg 404", { pkgStatus: 404 }], ["truncated", { truncate: true }], ["bad signature b64", { signature: "%%%" }], ["bad signature", { signature: "Z2FyYmFnZQ==" }], ["other version", { version: "8.8.8" }], ["no platform entry", { platforms: {} }]]) {
    mode = m;
    say(`download ${name} reply`, await rpc("kernel_update_download"));
    say(`download ${name}`, mask((await settle()).phase));
  }
  mode = {};
  say("download good reply", await rpc("kernel_update_download"));
  say("download good", (await settle()).phase);
  say("updates dir", readdirSync(join(home, ".aidog", "updates")));
  say("check while ready", await rpc("kernel_update_check"));
  say("download while ready", await rpc("kernel_update_download"));
  await sleep(200);
  say("phase kept", (await status()).phase);

  // Replace failure: a non-empty directory sits on the backup path.
  mkdirSync(join(home, "bin", "aidog-kernel.bak", "x"), { recursive: true });
  const size = statSync(exe).size;
  say("install blocked", mask(await rpc("kernel_update_install")));
  say("binary kept", statSync(exe).size === size);
  say("phase after blocked", (await status()).phase);
  rmSync(join(home, "bin", "aidog-kernel.bak"), { recursive: true });
  say("install", await rpc("kernel_update_install"));
  say("installed bytes", readFileSync(exe).equals(PAYLOAD));
  say("installed mode", (statSync(exe).mode & 0o777).toString(8));
  say("backup", existsSync(join(home, "bin", "aidog-kernel.bak")) && statSync(join(home, "bin", "aidog-kernel.bak")).size === size);
  say("bin dir", readdirSync(join(home, "bin")).sort());

  // Drain: one chat request hangs on the upstream while the update is confirmed.
  const call = async (name, args) => (await rpc(name, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(args) })).body;
  const platform = await call("platform_create", { input: { name: "bb", platform_type: "openai", base_url: `${fake}/v1`, api_key: "sk-fake", models: { default: "m" }, endpoints: [{ protocol: "openai", base_url: `${fake}/v1`, client_type: "default" }], auto_group: false, quota_source: "manual" } });
  const group = await call("group_create", { input: { name: "bb", group_key: "bb", routing_mode: "failover", source_protocol: "openai", model_mappings: [] } });
  await call("group_set_platforms", { input: { group_id: group.id, platforms: [{ platform_id: platform.id, priority: 1, weight: 1 }] } });
  const chat = () => fetch(`${base}/v1/chat/completions`, { method: "POST", headers: { "content-type": "application/json", authorization: "Bearer bb" }, body: JSON.stringify({ model: "m", messages: [{ role: "user", content: "hi" }] }) }).then(async (r) => ({ status: r.status, type: r.headers.get("content-type"), body: await r.text() }));
  const inflight = chat();
  await until("upstream call", () => held.length > 0);
  say("inflight", (await status()).inflight);
  say("confirm", await rpc("kernel_update_confirm"));
  await until("restarting", async () => (await status()).phase.phase === "restarting");
  say("status while draining", await status());
  const refused = await chat();
  say("request while draining", { status: refused.status, type: refused.type, body: JSON.parse(refused.body) });
  say("health while draining", (await fetch(`${base}/proxy`)).status);
  say("confirm again", await rpc("kernel_update_confirm"));
  say("still running", k.child.exitCode === null);
  held[0].writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ id: "x", object: "chat.completion", model: "m", choices: [{ index: 0, message: { role: "assistant", content: "ok" }, finish_reason: "stop" }], usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } }));
  say("drained request", (await inflight).status);
  say("exit code", await k.exit);
} finally {
  for (const p of children) if (p.child.exitCode === null && p.child.signalCode === null) p.child.kill("SIGTERM");
  server.closeAllConnections();
  server.close();
  console.log(out.join("\n"));
  if (process.env.KEEP_HOME) console.error("home kept: " + home);
  else rmSync(home, { recursive: true, force: true });
}
