// 管理接口命令集合差集：Go 命令表（internal/mgmt）对 Rust 表（aidog_rpc）与前端 invoke。
// Go 版未迁完前 Go 表少于 Rust 是预期：只输出计数，缺失不算失败；
// Go 表里出现 Rust 没有的命令，或读写性质 / 密钥导出标记不一致才失败。
//
//   node scripts/check-go-rpc.mjs [-v]
import { readdirSync, readFileSync } from "fs";
import { join } from "path";
import { RPC_FILE, parseRpcTable } from "./lib/rpc-table.mjs";

const rust = new Map(parseRpcTable(readFileSync(RPC_FILE, "utf8")).entries.map((e) => [e.name, e]));

const go = new Map();
// get / act / install are commands_plugin.go wrappers over query / mutate.
const CMD = /\b(query|mutate|forbidden|get|act|install)\("([a-z0-9_]+)"(?:,\s*(true|false)\))?/g;
for (const f of readdirSync("internal/mgmt").filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"))) {
  for (const [, fn, name, mutating] of readFileSync(join("internal/mgmt", f), "utf8").matchAll(CMD)) {
    const kind = fn === "mutate" || fn === "act" || fn === "install" || (fn === "forbidden" && mutating === "true") ? "mutating" : "readonly";
    go.set(name, { kind, secret: fn === "forbidden" });
  }
}

const front = new Set();
const CALL = /\binvoke\s*(?:<[^(]*?>)?\s*\(\s*"([a-z0-9_]+)"/g;
for (const f of readdirSync("src", { recursive: true })) {
  if (!/\.tsx?$/.test(f) || /\.(test|spec)\.tsx?$/.test(f)) continue;
  for (const m of readFileSync(join("src", f), "utf8").matchAll(CALL)) front.add(m[1]);
}

const diff = (a, b) => [...a].filter((n) => !b.has(n)).sort();
const report = [
  ["Rust 有、Go 没有", diff(rust.keys(), go)],
  ["Go 有、Rust 没有", diff(go.keys(), rust)],
  ["前端调用、Go 没有", diff(front, go)],
  ["Go 有、前端不调用", diff(go.keys(), front)],
  ["性质不一致", [...go].filter(([n, c]) => rust.has(n) && (rust.get(n).kind !== c.kind || Boolean(rust.get(n).exportsSecret) !== c.secret)).map(([n]) => n)],
];
console.log(`Go ${go.size} 个命令；Rust ${rust.size} 个；前端 invoke ${front.size} 个`);
for (const [title, names] of report) {
  console.log(`${title}：${names.length}`);
  if (process.argv.includes("-v")) for (const n of names) console.log(`   ${n}`);
}
// 表解析为空说明声明写法变了，差集计数不可信。
if (go.size === 0 || rust.size === 0 || report[1][1].length > 0 || report[4][1].length > 0) process.exit(1);
