#!/usr/bin/env node
/** 从 Go 命令表、桌面外壳命令和 TS wrapper 生成命令字典。 */

import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { DESKTOP_FILE, readDesktopOnly, readRpcTable } from "./lib/rpc-table.mjs";

const root = path.resolve(import.meta.dirname, "..");
const tsRoot = path.join(root, "src/services/api");
const outputPath = path.join(root, "docs/docs/zh/api/commands.generated.mdx");

function filesUnder(dir, suffix) {
  const result = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const file = path.join(dir, entry.name);
    if (entry.isDirectory()) result.push(...filesUnder(file, suffix));
    else if (entry.isFile() && file.endsWith(suffix)) result.push(file);
  }
  return result;
}

function sorted(values) {
  return [...values].sort((a, b) => a.localeCompare(b));
}

function parseTs(files) {
  const commands = new Map();
  for (const file of files) {
    const source = fs.readFileSync(file, "utf8");
    for (const match of source.matchAll(/\binvoke(?:\s*<[^;]*?>)?\s*\(\s*["']([^"']+)["']/gs)) {
      commands.set(match[1], path.relative(root, file));
    }
  }
  return commands;
}

function difference(left, right) {
  return sorted([...left].filter((value) => !right.has(value)));
}

function render(commands, ts) {
  const rows = sorted(commands.keys()).map((name) => {
    const wrapper = ts.has(name) ? `\`${ts.get(name)}\`` : "无 TS wrapper";
    return `| \`${name}\` | ${ts.has(name) ? "否" : "是"} | \`${commands.get(name)}\` | ${wrapper} |`;
  });
  return `---
title: 命令字典
description: 由 Go 命令表、桌面外壳命令和 TypeScript wrapper 生成的 command 清单。
---

# 命令字典

此页由 \`scripts/gen-command-docs.mjs\` 生成，请勿手工编辑。

| Command | Internal | Go 实现 | TypeScript wrapper |
| --- | --- | --- | --- |
${rows.join("\n")}
`;
}

try {
  const table = readRpcTable();
  const commands = new Map([...table].map(([name, c]) => [name, c.file]));
  for (const name of readDesktopOnly(table)) commands.set(name, DESKTOP_FILE);
  const ts = parseTs(filesUnder(tsRoot, ".ts"));
  // 内核专属路由只在内核进程实现，不进字典。
  const unknown = difference(new Set(ts.keys()), new Set(commands.keys())).filter((n) => !n.startsWith("kernel_update_"));
  if (unknown.length) throw new Error(`TS wrapper 调用了不存在的命令: ${unknown.join(", ")}`);

  const generated = render(commands, ts);
  const checking = process.argv.includes("--check");
  if (checking) {
    if (!fs.existsSync(outputPath)) throw new Error(`生成文件不存在: ${path.relative(root, outputPath)}`);
    if (fs.readFileSync(outputPath, "utf8") !== generated) {
      throw new Error("生成文件已漂移，请运行 node scripts/gen-command-docs.mjs");
    }
  } else {
    fs.mkdirSync(path.dirname(outputPath), { recursive: true });
    fs.writeFileSync(outputPath, generated);
  }
  process.stdout.write(`${checking ? "command 文档检查通过" : `已生成 ${path.relative(root, outputPath)}`}（${commands.size} 个 command）\n`);
} catch (error) {
  process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`);
  process.exitCode = 1;
}
