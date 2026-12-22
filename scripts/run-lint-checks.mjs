#!/usr/bin/env node
// lint-run 中段检查合批执行器（原 Makefile 逐条 recipe → 单条 spawn）。
// 共 27 条命令、16 个 ▶ 分组，顺序与分组照抄原 Makefile lint-run（check:holidays → check-orphan-tests）。
// 任一条非 0 退出码立即停并以该码退出；stdio inherit 保持原始输出（含 ▶ 标记），
// make lint 的 .tmp/lint.log 解析契约（scripts/lint-report.mjs 按 ▶ 行计数与切段）不变。
import { spawnSync } from 'node:child_process';

const CYAN = '\x1b[36m';
const RESET = '\x1b[0m';

// [▶ 分组标题, [命令...]]
const groups = [
  ['▶ Holiday calendar check...', ['yarn check:holidays']],
  ['▶ Defaults JSON syntax check...', ['yarn check:defaults']],
  ['▶ i18n key completeness...', ['yarn check:i18n', 'yarn test:i18n-dup']],
  ['▶ Protocol sync check...', ['node scripts/check-protocol-sync.mjs']],
  ['▶ Modal centering check...', ['yarn check:modal']],
  ['▶ Command annotation check...', ['yarn check:annotations', 'yarn test:annotations']],
  ['▶ API catalog check...', ['yarn check:api-catalog', 'yarn test:api-catalog']],
  ['▶ RPC coverage check...', ['yarn check:rpc', 'yarn check:serde-ts', 'yarn test:serde-ts']],
  [
    '▶ Money format check...',
    [
      'yarn check:money',
      'yarn test:money',
      'yarn test:registry-slots',
      'yarn test:registry-ratelimit',
      'yarn test:registry-calendar',
    ],
  ],
  ['▶ Design token check...', ['yarn check:tokens']],
  ['▶ Theme token reference check...', ['yarn check:theme-tokens']],
  ['▶ Font size floor check...', ['yarn check:font-size']],
  ['▶ No CJK literal check...', ['yarn check:no-cjk-literal', 'yarn test:no-cjk-literal']],
  ['▶ Orphan test wiring check...', ['node scripts/check-orphan-tests.mjs']],
  ['▶ Migration freeze check...', ['yarn check:migration-freeze']],
  [
    '▶ Go check...',
    [
      'test -z "$(gofmt -l cmd internal)"',
      'go vet ./cmd/... ./internal/...',
    ],
  ],
];

let total = 0;
for (const [title, cmds] of groups) {
  console.log(`${CYAN}${title}${RESET}`);
  for (const cmd of cmds) {
    total += 1;
    const r = spawnSync(cmd, { shell: true, stdio: 'inherit' });
    if (r.status !== 0) {
      console.error(`❌ ${cmd} 失败（exit ${r.status}）`);
      process.exit(r.status ?? 1);
    }
  }
}
console.log(`✅ ${total} 项检查全部通过`);
