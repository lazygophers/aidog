#!/usr/bin/env node
// 把 plugins/*/package.json 展开成临时 registry 目录，再用 AIDOG_REGISTRY_DIR 指向它跑 check-registry.mjs，
// 复用全部 schema / lint 规则。平台数据已从编译期 registry 迁入插件包，包内数据靠本脚本保持同等门禁。
// 用法：node scripts/check-plugin-registry.mjs
import { spawnSync } from "node:child_process";
import { mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { explodePluginRegistry } from "./plugin-registry.mjs";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const repoRoot = dirname(scriptDir);

// 包类型 lint（2026-12-11）：package.json 顶层 kind 必填（platform / middleware），
// 与全部 entries 的 kind 一致——Rust 侧 parse_package_manifest 同规则，这里拦仓库存量。
function checkPackageKinds(root) {
  const failures = [];
  for (const dir of readdirSync(join(root, "plugins"))) {
    const file = join(root, "plugins", dir, "package.json");
    let doc;
    try {
      doc = JSON.parse(readFileSync(file, "utf8"));
    } catch {
      continue; // JSON 合法性归 check-registry / 展开层管
    }
    const kinds = [...new Set((doc.entries ?? []).map((e) => e.kind))];
    if (!["platform", "middleware"].includes(doc.kind)) {
      failures.push(`${dir}: 顶层 kind 缺失或不在词表（实际 ${JSON.stringify(doc.kind)}）`);
    } else if (kinds.length !== 1 || kinds[0] !== doc.kind) {
      failures.push(`${dir}: entries kind [${kinds.join(",")}] 与包 kind "${doc.kind}" 不一致`);
    }
  }
  return failures;
}

const kindFailures = checkPackageKinds(repoRoot);
for (const f of kindFailures) console.error(`包类型检查失败: ${f}`);
if (kindFailures.length > 0) process.exit(1);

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
