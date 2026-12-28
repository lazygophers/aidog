// 管理接口命令表解析：internal/mgmt 里的 query / mutate / forbidden 声明即命令清单与读写性质。
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = join(dirname(fileURLToPath(import.meta.url)), "../..");

// get / act / install 是 commands_plugin.go 对 query / mutate 的包装。
const CMD = /\b(query|mutate|forbidden|get|act|install)\("([a-z0-9_]+)"(?:,\s*(true|false)\))?/g;

/** 单个 Go 源文件里的命令声明。 */
export function parseCommands(src) {
  return [...src.matchAll(CMD)].map(([, fn, name, mutating]) => ({
    name,
    kind: fn === "mutate" || fn === "act" || fn === "install" || mutating === "true" ? "mutating" : "readonly",
    exportsSecret: fn === "forbidden",
  }));
}

/** 整张命令表：name -> {name, kind, exportsSecret, file}。 */
export function readRpcTable() {
  const table = new Map();
  const dir = join(ROOT, "internal/mgmt");
  for (const f of readdirSync(dir).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"))) {
    for (const c of parseCommands(readFileSync(join(dir, f), "utf8"))) table.set(c.name, { ...c, file: `internal/mgmt/${f}` });
  }
  if (!table.size) throw new Error("internal/mgmt 命令表解析为空：声明写法变了");
  return table;
}

export const DESKTOP_FILE = "internal/desktop/commands.go";

/** 只在桌面外壳实现、没有 HTTP 形态的命令（DESKTOP_FILE 的 case 中不在命令表里的）。 */
export function readDesktopOnly(table = readRpcTable()) {
  const src = readFileSync(join(ROOT, DESKTOP_FILE), "utf8");
  const cases = [...src.matchAll(/^\s*case (.+):$/gm)].flatMap((m) => [...m[1].matchAll(/"([a-z0-9_]+)"/g)].map((x) => x[1]));
  return [...new Set(cases)].filter((n) => !table.has(n));
}
