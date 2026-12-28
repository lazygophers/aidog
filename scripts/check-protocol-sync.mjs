#!/usr/bin/env node
// Protocol Go↔TS 跨层词表同步检查（失败一次列全部不匹配项，exit 1）。
// ① internal/platform/protocol.go 的 protocols 词表 ↔ manual.ts Protocol 联合类型字面量（双向零差集）。
//    协议名是数据库持久值，发布后禁改名；漏写一侧会让该平台被路由排除。
// ② internal/platform/registry.go 的 locked 词表 ↔ constants.ts ENDPOINTS_LOCKED_PROTOCOLS。
// ③ internal/mwpkg/vocab_ts.go 的 Target / MatchType / ActionKind 常量 ↔ MiddlewareRules.tsx
//    TARGETS / MATCH_TYPES / ACTION_KINDS 运行时数组（generated/*.ts 只有类型导出）。
// 用法：node scripts/check-protocol-sync.mjs

import { readFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const root = join(scriptDir, "..");
const read = (p) => readFileSync(join(root, p), "utf8");
const failures = [];

function report(name, goSide, tsSide, goOnly, tsOnly) {
  if (!goOnly.length && !tsOnly.length) {
    console.log(`${name}：一致（Go ${goSide} ↔ 前端 ${tsSide}）`);
    return;
  }
  for (const c of goOnly) failures.push([name, `Go 多出（前端缺失）：${c}`]);
  for (const c of tsOnly) failures.push([name, `前端多出（Go 缺失）：${c}`]);
}

// ── ① protocols 词表 ↔ manual.ts 联合类型 ──

/** 读取 `var <name> = strings.Fields(\`…\`)` 或 `strings.Fields("…")` 的词表。 */
function fields(file, name) {
  const body = read(file).match(new RegExp(`var ${name} = strings\\.Fields\\(["\`]([^"\`]*)["\`]\\)`))?.[1];
  if (!body) failures.push([file, `未找到词表 ${name}`]);
  return new Set(body ? body.trim().split(/\s+/) : []);
}

const goCodes = fields("internal/platform/protocol.go", "protocols");

const manualTs = read("src/services/api/types/manual.ts");
const unionBody = manualTs.match(/export type Protocol =([\s\S]*?);/)?.[1];
if (!unionBody) failures.push(["manual.ts", "未找到 `export type Protocol` 联合类型"]);
const tsLiterals = new Set(unionBody ? [...unionBody.matchAll(/"([^"]+)"/g)].map((m) => m[1]) : []);

if (!goCodes.size || !tsLiterals.size) {
  failures.push(["protocol-sync", `①解析结果为空（Go ${goCodes.size} / 前端 ${tsLiterals.size}）——检查文件是否被重构`]);
} else {
  report(
    "① Protocol 枚举（protocols ↔ manual.ts 联合类型）",
    `${goCodes.size} 个变体`,
    `${tsLiterals.size} 个字面量`,
    [...goCodes].filter((c) => !tsLiterals.has(c)).sort(),
    [...tsLiterals].filter((c) => !goCodes.has(c)).sort(),
  );
}

// ── ② locked 词表 ↔ ENDPOINTS_LOCKED_PROTOCOLS ──

// 有意差异白名单：透传平台无标准 wire endpoint，端点不参与（前端不锁编辑）。
// 依据：docs/adr/0008-passthrough-platform-semantics.md。
const INTENTIONAL_UNLOCKED = new Set(["passthrough"]);

const lockedCodes = fields("internal/platform/registry.go", "locked");

const constantsTs = read("src/domains/platforms/constants.ts");
const lockedArr = constantsTs.match(
  /export const ENDPOINTS_LOCKED_PROTOCOLS[\s\S]*?new Set<Protocol>\(\[([\s\S]*?)\]\)/,
)?.[1];
if (!lockedArr) failures.push(["constants.ts", "未找到 ENDPOINTS_LOCKED_PROTOCOLS 集合初始化"]);
const tsLocked = new Set(lockedArr ? [...lockedArr.matchAll(/"([^"]+)"/g)].map((m) => m[1]) : []);

if (lockedCodes.size && tsLocked.size) {
  const goOnly = [...lockedCodes].filter((c) => !tsLocked.has(c) && !INTENTIONAL_UNLOCKED.has(c)).sort();
  const tsOnly = [...tsLocked].filter((c) => !lockedCodes.has(c)).sort();
  const whitelisted = [...lockedCodes].filter((c) => INTENTIONAL_UNLOCKED.has(c)).sort();
  if (!goOnly.length && !tsOnly.length) {
    console.log(
      `② endpoints_locked：一致（Go ${lockedCodes.size} ↔ 前端 ${tsLocked.size}${whitelisted.length ? `，白名单豁免 ${whitelisted.join(", ")}（ADR 0008）` : ""}）`,
    );
  } else {
    for (const c of goOnly)
      failures.push(["endpoints_locked", `Go 多出（前端缺失）：${c}`]);
    for (const c of tsOnly) failures.push(["endpoints_locked", `前端多出（Go 缺失）：${c}`]);
    if (whitelisted.length && !goOnly.length)
      // 白名单项被前端补齐后：把它从 INTENTIONAL_UNLOCKED 删掉，防止白名单静默腐化
      failures.push(["endpoints_locked", `白名单项已被前端收录，请从 INTENTIONAL_UNLOCKED 移除：${whitelisted.join(", ")}`]);
  }
} else {
  failures.push(["endpoints_locked", `②解析结果为空（Go ${lockedCodes.size} / 前端 ${tsLocked.size}）`]);
}

// ── ③ middleware 词表 ↔ MiddlewareRules.tsx 运行时数组 ──

const vocabGo = read("internal/mwpkg/vocab_ts.go");
const rulesTsx = read("src/components/settings/MiddlewareRules.tsx");

for (const [typeName, arrayName] of [
  ["Target", "TARGETS"],
  ["MatchType", "MATCH_TYPES"],
  ["ActionKind", "ACTION_KINDS"],
]) {
  const goValues = [...vocabGo.matchAll(new RegExp(`\\b${typeName}\\s*=\\s*"([^"]+)"`, "g"))].map((m) => m[1]);
  const arr = rulesTsx.match(new RegExp(`const ${arrayName} = \\[([^\\]]*)\\]`))?.[1];
  const tsValues = arr ? [...arr.matchAll(/"([^"]+)"/g)].map((m) => m[1]) : [];
  if (!goValues.length || !tsValues.length) {
    failures.push([`${typeName}/${arrayName}`, `解析结果为空（Go ${goValues.length} / 前端 ${tsValues.length}）`]);
    continue;
  }
  report(
    `③ ${typeName} ↔ ${arrayName}`,
    `${goValues.length} 个值`,
    `${tsValues.length} 个值`,
    goValues.filter((c) => !tsValues.includes(c)),
    tsValues.filter((c) => !goValues.includes(c)),
  );
}

if (failures.length) {
  console.error(`protocol 跨层同步校验失败：${failures.length} 处`);
  for (const [where, msg] of failures) console.error(`  ${where}: ${msg}`);
  process.exit(1);
}
console.log("protocol 跨层同步校验通过（①枚举双写 ②端点锁定 ③middleware 词表）");
