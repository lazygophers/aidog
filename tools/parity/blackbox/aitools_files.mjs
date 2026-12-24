// Runs the same MCP / subagent / variable / coding tool commands against the frozen Rust kernel and
// the Go kernel, each in its own temporary HOME, and compares every file written outside ~/.aidog's
// databases byte for byte.
//
//   node tools/parity/blackbox/aitools_files.mjs <rust-kernel> <go-kernel> [port]
import { spawn } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, relative } from "node:path";
import { connect } from "node:net";

const [rust, go, portArg = "19930"] = process.argv.slice(2);
const port = Number(portArg);
if (!rust || !go || port === 9890) throw new Error("usage: aitools_files.mjs <rust> <go> [port != 9890]");
const sandbox = '(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))(allow network-outbound (remote unix-socket))';

const skill = (dir, file, text) => {
  mkdirSync(join(dir, "src-agents"), { recursive: true });
  writeFileSync(join(dir, "src-agents", file), text);
};

export const steps = (home) => [
  ["mcp_add", { payload: { name: "s1", transport: "stdio", command: "npx", args: ["-y", "a b", "<x>&"], env: { API_TOKEN: "t", A: "é\n" }, url: "", headers: {} } }],
  ["mcp_add", { payload: { name: "h.1", transport: "http", command: "", args: [], env: {}, url: "http://x/<y>", headers: { Authorization: "Bearer k" } } }],
  ...["claude-code", "codex", "gemini-cli", "opencode", "jetbrains"].flatMap((agent) => [
    ["mcp_set_agent", { name: "s1", agent, enabled: true }],
    ["mcp_set_agent", { name: "h.1", agent, enabled: true }],
  ]),
  ["mcp_set_agent", { name: "h.1", agent: "opencode", enabled: false }],
  ["mcp_update", { oldName: "s1", payload: { name: "s2", transport: "stdio", command: "node", args: [], env: { API_TOKEN: "***" }, url: "", headers: {} } }],
  ["mcp_resync", {}],
  ["mcp_scan", {}],
  ["mcp_sync_status", {}],
  ["mcp_import_json", { json: '{"mcpServers":{"z":{"command":"z"},"a":{"type":"SSE","url":"u"},"s2":{}}}' }],
  ["subagents_save", { subagent: { name: "plain", description: "  two   words ", prompt: "line", agents: ["claude-code", "codex", "x"] } }],
  ["subagents_save", { subagent: { name: "multi", description: 'q"uote \\ <é>', prompt: "a\nb \"c\" \\d\n\ttab", agents: ["codex", "claude-code"], skills: [" s1 ", ""], mcp_servers: ["m"], codex_model: " o3 " } }],
  ["subagents_save", { subagent: { name: "q3", description: "d", prompt: 'x """ y\n\'\'\' z', agents: ["codex"] } }],
  ["subagents_save", { subagent: { name: "bs", description: "it's", prompt: "C:\\path\nnext", agents: ["codex"] } }],
  ["subagents_save", { subagent: { name: "ctl", description: "d\u0007", prompt: "a\u0001\r\nb\u007f", agents: ["codex"] } }],
  ["subagents_save", { oldName: "plain", subagent: { name: "plain2", description: "d", prompt: "p\n", agents: ["claude-code"] } }],
  ["subagents_delete", { name: "bs" }],
  ...[
    ['a', 'it\'s "q"'], ['b', 'it\'s "q"\nline'], ['c', 'ends"\n\'x""'], ['d', ''], ['e', 'say "hi"\nx\''], ['f', '"""" \'\'\'\nz"'],
    ['g', 'tail\\'], ['h', 'q" t\t\b\f'], ['i', 'say ""\nx'], ['j', 'a\'\'\nb"'], ['k', '\n'], ['l', 'x\'\'\' "\n'],
  ].map(([n, prompt]) => ["subagents_save", { subagent: { name: "t-" + n, description: prompt.replaceAll("\n", " ") || "d", prompt, agents: ["codex"] } }]),
  ["subagents_list", {}],
  ["subagents_import_preview", { source: join(home, "src-agents") }],
  ["subagents_import", { source: join(home, "src-agents"), agents: ["claude-code", "codex"] }],
  ["subagents_import", { source: join(home, "src-agents"), agents: [] }],
  ["variables_save", { variables: [{ key: "FOO", value: 'b"ar\\' }, { key: "ONLY_CC", value: "1", clients: ["claude_code"] }, { key: "ONLY_CX", value: "é\t\u0001", clients: ["codex"] }] }],
  ["variables_save", { variables: [{ key: "FOO", value: "2" }] }],
  ["variables_history", {}],
  ["coding_tools_settings_set", { applyToClaudePlugin: true, skipClaudeOnboarding: true }],
  ["coding_tools_settings_get", {}],
  ["coding_tools_settings_set", { applyToClaudePlugin: false }],
  ["set_script_executor", { executor: "bogus" }],
  ["group_create", { input: { name: "g1", routing_mode: "failover", auto_from_platform: "" } }],
  ["mcp_self_install", {}],
  ["mcp_self_install", {}],
  ["mcp_set_description", { name: "s2", description: "  hi  " }],
  ["mcp_set_description", { name: "nope", description: "x" }],
  ["mcp_set_agent", { name: "s2", agent: "vim", enabled: true }],
  ["mcp_set_agent", { name: "nope", agent: "codex", enabled: true }],
  ["mcp_set_agent", { name: "s2", agent: "codex", enabled: "yes" }],
  ["mcp_add", { payload: { name: "  ", transport: "stdio", command: "", args: [], env: {}, url: "", headers: {} } }],
  ["mcp_add", { payload: { name: "s2", transport: "stdio", command: "", args: [], env: {}, url: "", headers: {} } }],
  ["mcp_add", { payload: { name: "m" } }],
  ["mcp_add", {}],
  ["mcp_add", { payload: { name: "m", transport: "stdio", command: "", args: [1], env: {}, url: "", headers: {} } }],
  ["mcp_import_json", { json: "[1]" }],
  ["mcp_import_json", { json: '{"a":1}' }],
  ["mcp_import", { items: [{ name: "user", transport: "stdio", command: "", args: [], env: {}, url: "", headers: {}, sourceAgent: "codex" }, { name: "q", transport: "stdio", command: "", args: [], env: {}, url: "", headers: {}, sourceAgent: "no" }] }],
  ["mcp_list", {}],
  ["mcp_recommended_list", {}],
  ["subagents_save", { subagent: { name: "Bad Name", description: "d", prompt: "" } }],
  ["subagents_save", { subagent: { name: "x", description: "  ", prompt: "" } }],
  ["subagents_save", { subagent: { name: "multi", description: "d", prompt: "" } }],
  ["subagents_import_preview", { source: "/nonexistent-aidog" }],
  ["variables_save", { variables: [{ key: "1bad", value: "" }] }],
  ["variables_save", { variables: [{ key: "A", value: "v", clients: ["vim"] }] }],
  ["agent_config_uninstall", { dryRun: true }],
  ["agent_config_uninstall", { dryRun: false }],
  ["agent_config_uninstall", { dryRun: true }],
  ["mcp_delete", { name: "s2" }],
  ["mcp_delete", { name: "nope" }],
  ["mcp_list", {}],
];

const up = () => new Promise((ok) => {
  const c = connect(port, "127.0.0.1", () => { c.end(); ok(true); });
  c.on("error", () => ok(false));
});
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function run(bin) {
  const home = mkdtempSync(join(tmpdir(), "aidog-aitools-"));
  mkdirSync(join(home, ".aidog"));
  writeFileSync(join(home, ".aidog", "proxy_settings.json"), JSON.stringify({ port, autostart: true, bind_lan: false }));
  mkdirSync(join(home, ".codex"));
  writeFileSync(join(home, ".codex", "config.toml"), '# mine\nmodel = "m" # keep\n\n[mcp_servers.user]\ncommand = "u"\n');
  skill(home, "one.md", "---\nname: Code Reviewer!\ndescription: >\n  reviews\n  code\n---\nBody\nmore");
  skill(home, "two.md", "---\ndescription: second\n---\n\nB2");
  skill(home, "skip.md", "no front matter");
  const env = { PATH: process.env.PATH, HOME: home, SHELL: "/bin/sh", AIDOG_DB_MASTER_KEY_FILE: join(home, ".aidog", "master.key") };
  if (await up()) throw new Error(`port ${port} busy`);
  const child = spawn("/usr/bin/sandbox-exec", ["-p", sandbox, bin], { env, cwd: home, stdio: "ignore" });
  try {
    for (let i = 0; !(await up()); i++) {
      if (i > 300 || child.exitCode !== null) throw new Error("kernel did not start: " + bin);
      await sleep(200);
    }
    const replies = [];
    for (const [cmd, args] of steps(home)) {
      const r = await fetch(`http://127.0.0.1:${port}/api/rpc/${cmd}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(args) });
      let body = await r.text();
      body = body.replaceAll(home, "$HOME").replace(/gk_[0-9a-f]{32}/g, "GK").replace(/"(createdAt|updatedAt|created_at|updated_at|at_ms|lastReconciledAt)":\d+/g, '"$1":0');
      replies.push([cmd, r.status, body ? sorted(JSON.parse(body)) : null]);
    }
    const files = {};
    const walk = (dir) => {
      for (const e of readdirSync(dir, { withFileTypes: true })) {
        const p = join(dir, e.name), rel = relative(home, p);
        if (rel === ".aidog" || rel === "src-agents" || rel === "Library" || rel.startsWith(".cache")) continue;
        if (e.isDirectory()) walk(p);
        else files[rel.replace(/gk_[0-9a-f]{32}/g, "GK")] = readFileSync(p, "utf8").replaceAll(home, "$HOME").replace(/gk_[0-9a-f]{32}/g, "GK");
      }
    };
    walk(home);
    return { files, replies };
  } finally {
    child.kill("SIGTERM");
    await new Promise((r) => (child.exitCode !== null ? r() : child.on("exit", r)));
    rmSync(home, { recursive: true, force: true });
  }
}

const sorted = (v) => Array.isArray(v) ? v.map(sorted)
  : v && typeof v === "object" ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, sorted(v[k])])) : v;

const a = await run(rust);
if (go === "-") {
  console.log(JSON.stringify(a, null, 1));
  process.exit(0);
}
const b = await run(go);
let bad = 0;
for (const k of new Set([...Object.keys(a.files), ...Object.keys(b.files)])) {
  if (a.files[k] !== b.files[k]) { bad++; console.log("FILE", k, "\n rust", JSON.stringify(a.files[k]), "\n go  ", JSON.stringify(b.files[k])); }
}
a.replies.forEach((r, i) => {
  if (JSON.stringify(r) !== JSON.stringify(b.replies[i])) { bad++; console.log("REPLY", i, r[0], "\n rust", JSON.stringify(r.slice(1)), "\n go  ", JSON.stringify(b.replies[i]?.slice(1))); }
});
console.log(`aitools_files: ${Object.keys(a.files).length} files, ${a.replies.length} replies, ${bad} differences`);
process.exit(bad ? 1 : 0);
