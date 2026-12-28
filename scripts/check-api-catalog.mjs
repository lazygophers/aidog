#!/usr/bin/env node
// 「API」分页接口清单 src/generated/apiCatalog.json（手工维护）与 Go 命令表比对：
// 命令表里的命令都要在清单中且读写性质、密钥导出标记一致，清单不得有多余命令。
//   yarn check:api-catalog
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { readDesktopOnly, readRpcTable } from "./lib/rpc-table.mjs";

export function diffCatalog(commands, table, desktopOnly) {
  const listed = new Map(commands.map((c) => [c.name, c]));
  const errors = [];
  for (const [name, c] of table) {
    const row = listed.get(name);
    if (!row) errors.push(`清单缺命令：${name}`);
    else if (row.kind !== c.kind || row.exportsSecret !== c.exportsSecret) errors.push(`性质或密钥导出标记不一致：${name}`);
  }
  for (const c of commands) {
    if (!table.has(c.name) && !(c.desktopOnly && desktopOnly.includes(c.name))) errors.push(`清单多出命令：${c.name}`);
  }
  return errors;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { commands } = JSON.parse(readFileSync(new URL("../src/generated/apiCatalog.json", import.meta.url), "utf8"));
  const table = readRpcTable();
  const errors = diffCatalog(commands, table, readDesktopOnly(table));
  if (errors.length) {
    console.error(errors.join("\n"));
    process.exit(1);
  }
  console.log(`check-api-catalog: ${commands.length} 个命令与命令表一致`);
}
