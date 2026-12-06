#!/usr/bin/env node
// 把 plugins/*/package.json 展开成临时 registry 目录，再用 AIDOG_REGISTRY_DIR 指向它跑 check-registry.mjs，
// 复用全部 schema / lint 规则。平台数据已从编译期 registry 迁入插件包，包内数据靠本脚本保持同等门禁。
// 用法：node scripts/check-plugin-registry.mjs
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { explodePluginRegistry } from "./plugin-registry.mjs";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const tmp = mkdtempSync(join(tmpdir(), "aidog-plugin-registry-"));
let status = 1;
try {
  explodePluginRegistry(tmp);
  const run = spawnSync(process.execPath, [join(scriptDir, "check-registry.mjs")], {
    env: { ...process.env, AIDOG_REGISTRY_DIR: tmp },
    stdio: "inherit",
  });
  status = run.status ?? 1;
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
process.exit(status);
