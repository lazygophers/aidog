#!/usr/bin/env node
// 冻结版 Rust 之后禁止新增或改动数据库迁移：Go 版只认冻结版的库结构（ADR 0018 决策 7）。
// 比对 aidog_db 四个迁移源文件的 sha256 与 scripts/migration-freeze.json 快照，不一致即失败。
// 修缺陷确需改动这些文件时，确认不改库结构后用 --write 重写快照，并在提交说明里写明原因。
// 用法：node scripts/check-migration-freeze.mjs [--write] [--root <仓库根>]
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const args = process.argv.slice(2);
const rootIdx = args.indexOf('--root');
const ROOT = rootIdx >= 0 ? args[rootIdx + 1] : join(dirname(fileURLToPath(import.meta.url)), '..');
const FILES = ['schema.rs', 'schema_early.rs', 'schema_late.rs', 'schema_client_usage.rs'].map(
  (f) => `src-tauri/crates/aidog_db/src/${f}`,
);
const SNAPSHOT = join(ROOT, 'scripts/migration-freeze.json');

const current = Object.fromEntries(
  FILES.map((f) => [f, createHash('sha256').update(readFileSync(join(ROOT, f))).digest('hex')]),
);

if (args.includes('--write')) {
  writeFileSync(SNAPSHOT, `${JSON.stringify(current, null, 2)}\n`);
  console.log(`已写入快照：${FILES.length} 个文件`);
  process.exit(0);
}

const frozen = JSON.parse(readFileSync(SNAPSHOT, 'utf8'));
const changed = FILES.filter((f) => frozen[f] !== current[f]);
if (changed.length) {
  console.error('❌ 迁移源文件与冻结快照不一致（冻结版之后 Rust 不得新增或改动迁移）：');
  for (const f of changed) console.error(`  ${f}`);
  process.exit(1);
}
console.log(`✅ 迁移冻结检查通过：${FILES.length} 个文件`);
