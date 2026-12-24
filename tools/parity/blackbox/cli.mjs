// Parity of the cli_* / agent_update_* commands against a fake machine: no real CLI, npm or network.
//   node tools/parity/blackbox/cli.mjs <rpccase binary> <rust kernel> <go kernel> [--record]
// Read-only and rejected-argument samples live in testdata/rpc-cases (they expect this machine).
// Samples that install or upgrade live only here: a generic replay would run them on the real PATH.
import { execFileSync } from "node:child_process";
import { chmodSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync, existsSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const [rpccase, rust, go, flag] = process.argv.slice(2);
if (!go) throw new Error("usage: cli.mjs <rpccase> <rust kernel> <go kernel> [--record]");
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const box = "/tmp/aidog-rpc-cli", bin = join(box, ".nvm/bin"), old = join(box, "other"), log = join(box, "calls.log");

rmSync(box, { recursive: true, force: true });
for (const d of [bin, old, join(box, "node")]) mkdirSync(d, { recursive: true });
symlinkSync(process.execPath, join(box, "node/node"));
const script = (dir, name, body) => {
  writeFileSync(join(dir, name), "#!/bin/sh\n" + body);
  chmodSync(join(dir, name), 0o755);
};
const record = `echo "${"$"}{0##*/} $*" >> ${log}\n`;
script(box, "shell", 'echo "$PATH"\n');
script(bin, "claude", `[ "$1" = --version ] && { echo "2.0.0 (Claude Code)"; exit 0; }\n${record}echo nope >&2; exit 1\n`);
script(old, "claude", 'echo "1.0.0 (Claude Code)"\n');
script(bin, "codex", `[ "$1" = --version ] && exit 1\n${record}exit 0\n`);
script(bin, "npm", `${record}case "$*" in *pi-coding-agent*) echo "pi boom" >&2; exit 1;; esac\necho "added 1 package"; echo "warn" >&2\n`);
script(bin, "brew", record);
script(bin, "curl", `echo "curl" >> ${log}; exit 22\n`);

const env = { ...process.env, SHELL: join(box, "shell"), PATH: [bin, old, join(box, "node"), "/usr/bin", "/bin"].join(":") };
const mock = join(root, "scripts/perf/mock_upstream.mjs");
let failed = false;
const replay = (cases, kernel, port, extra = []) => {
  rmSync(log, { force: true });
  try {
    execFileSync(rpccase, ["-cases", cases, "-bin", kernel, "-mock", mock, "-port", String(port), "-mock-port", String(port - 1000), ...extra], { env, stdio: "inherit" });
  } catch {
    failed = true;
  }
  return existsSync(log) ? readFileSync(log, "utf8") : "";
};

const put = (dir, command, name, args) => {
  mkdirSync(join(dir, command), { recursive: true });
  writeFileSync(join(dir, command, name + ".json"), JSON.stringify({ command, args }, null, 2) + "\n");
};
const committed = join(box, "committed");
const names = ["cli_check_versions", "cli_check_updates", "cli_diagnose_conflicts", "agent_update_check", "cli_install", "cli_upgrade", "agent_update_apply"];
if (flag === "--record") {
  const dir = join(root, "testdata/rpc-cases");
  for (const c of names.slice(0, 4)) put(dir, c, "fake-machine", {});
  for (const c of names.slice(4)) put(dir, c, "unsupported", { tool: "powershell" });
  put(dir, "cli_install", "missing-tool", {});
}
// Only this ticket's samples.
for (const c of names) {
  mkdirSync(join(committed, c), { recursive: true });
  execFileSync("/bin/cp", ["-R", join(root, "testdata/rpc-cases", c) + "/.", join(committed, c)]);
}
if (flag === "--record") {
  replay(committed, rust, 19790, ["-record"]);
  for (const c of names) execFileSync("/bin/cp", ["-R", join(committed, c) + "/.", join(root, "testdata/rpc-cases", c)]);
}
console.log("committed samples: rust, go");
replay(committed, rust, 19790);
replay(committed, go, 19791);

const mutating = join(box, "mutating");
for (const tool of ["claude", "codex", "pi"]) {
  put(mutating, "cli_install", tool, { tool });
  put(mutating, "cli_upgrade", tool, { tool });
  put(mutating, "agent_update_apply", tool, { tool });
}
console.log("mutating samples: record on rust, replay on go");
replay(mutating, rust, 19790, ["-record"]);
const want = replay(mutating, rust, 19790);
const got = replay(mutating, go, 19791);
if (want !== got || !want) {
  failed = true;
  console.log("commands differ\n--- rust\n" + want + "--- go\n" + got);
} else {
  console.log("same external commands:\n" + want);
}
for (const f of ["cli_install/claude", "cli_install/pi", "cli_upgrade/codex", "agent_update_apply/claude", "agent_update_apply/pi"])
  console.log(f, JSON.stringify(JSON.parse(readFileSync(join(mutating, f + ".json"), "utf8")).expect));
rmSync(box, { recursive: true, force: true });
process.exit(failed ? 1 : 0);
