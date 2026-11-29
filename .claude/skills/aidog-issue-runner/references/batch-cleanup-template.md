# 批次合并态门禁与清理脚本模板

批次收官（多票合并 + 关单）时不再手写临时脚本：照本模板落 `.tmp/pr-<批次>/`，只改头部参数。已三轮复制微调（pr-batch-145-147 / pr-148 / pr-309），两坑已固化进模板守卫。

## gate.sh：合并态全量门禁

```zsh
#!/bin/zsh
ROOT=/Users/luoxin/persons/lyxamour/aidog
LOG=$ROOT/.tmp/pr-<批次>/gate-merged.log   # 每批次独立目录，勿复用
: > "$LOG"
/usr/bin/git -C "$ROOT" log --oneline -3 >> "$LOG" 2>&1
{ env -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u http_proxy -u https_proxy -u all_proxy \
  CARGO_BUILD_JOBS=1 cargo test --manifest-path $ROOT/src-tauri/Cargo.toml --workspace --no-fail-fast -- --test-threads=1
  rc=$?; echo "EXIT_TEST=$rc"; } >> "$LOG" 2>&1
{ env -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u http_proxy -u https_proxy -u all_proxy \
  CARGO_BUILD_JOBS=1 cargo clippy --manifest-path $ROOT/src-tauri/Cargo.toml --workspace --all-targets -- -D warnings
  rc=$?; echo "EXIT_CLIPPY=$rc"; } >> "$LOG" 2>&1
{ make -C "$ROOT" lint
  rc=$?; echo "EXIT_LINT=$rc"; } >> "$LOG" 2>&1
{ yarn --cwd "$ROOT" check:rpc
  rc=$?; echo "EXIT_RPC=$rc"; } >> "$LOG" 2>&1
echo "GATE_CHAIN_DONE" >> "$LOG" 2>&1
```

判读：EXIT_TEST=0 / EXIT_CLIPPY=0 / EXIT_RPC=0；EXIT_LINT=2 = registry 存量基线（判据 = 与开工前基线 diff 零新增，见 registry-data-edit.md），非本批引入不作红。

## cleanup.mjs：归档 → 删 worktree → 删分支

```js
#!/usr/bin/env node
// issue-<NUM> cleanup: archive evidence -> remove worktree -> delete branch
import { execFileSync } from 'child_process';
import fs from 'fs';
const R = '/Users/luoxin/persons/lyxamour/aidog';
const G = (args, opts = {}) => execFileSync('/usr/bin/git', args, { encoding: 'utf8', ...opts });
const GH = (args) => execFileSync('gh', args, { encoding: 'utf8' });
const NUM = 0, PR = 0;   // 唯二必改参数：issue 号、PR 号

// head SHA 从 GitHub 运行时取（显示层脱敏使硬编码名不可靠）
const o = JSON.parse(GH(['pr', 'view', String(PR), '--json', 'state,headRefOid']));
if (o.state !== 'MERGED') { console.log(`ABORT: PR ${PR} state=${o.state}`); process.exit(2); }
const head = o.headRefOid;

const branches = G(['-C', R, 'for-each-ref', 'refs/heads', '--format=%(refname:short)']).trim().split('\n');
const wtLines = G(['-C', R, 'worktree', 'list', '--porcelain']).trim().split('\n');
const wts = [];
for (let i = 0; i < wtLines.length; i++) {
  if (wtLines[i].startsWith('worktree ')) {
    const path = wtLines[i].slice('worktree '.length);
    const branchLine = wtLines.slice(i).find(l => l.startsWith('branch '));
    wts.push({ path, branch: branchLine ? branchLine.replace('branch refs/heads/', '') : null });
  }
}

const branch = branches.find(b => b.startsWith(`issue-${NUM}-`));
const wt = wts.find(w => w.path.includes(`/.worktrees/issue-${NUM}-`));
if (!branch || !wt) { console.log(`SKIP ${NUM}: branch=${!!branch} wt=${!!wt}`); process.exit(3); }
const tip = G(['-C', R, 'rev-parse', branch]).trim();
if (tip !== head) { console.log(`ABORT ${NUM}: tip ${tip} != PR head ${head}`); process.exit(2); }
const dirty = G(['-C', wt.path, 'status', '--short']).split('\n').filter(l => l && !l.startsWith('??'));
if (dirty.length) { console.log(`ABORT ${NUM}: dirty tracked\n${dirty.join('\n')}`); process.exit(2); }
const evSrc = `${wt.path}/.tmp/issue-${NUM}`;
const evDst = `${R}/.tmp/pr-${PR}`;
if (fs.existsSync(evSrc)) {
  fs.mkdirSync(evDst, { recursive: true });
  fs.cpSync(evSrc, evDst, { recursive: true });
  console.log(`ARCHIVED ${NUM} -> .tmp/pr-${PR} (${fs.readdirSync(evDst).length} entries)`);
} else {
  console.log(`NO_EVIDENCE ${NUM} (skip archive)`);
}
G(['-C', R, 'worktree', 'remove', '--force', wt.path]);
console.log(`WT_REMOVED ${NUM}`);
G(['-C', R, 'branch', '-D', branch]);
console.log(`BR_DELETED ${NUM}`);
console.log('---final---');
console.log(G(['-C', R, 'worktree', 'list']));
console.log(G(['-C', R, 'rev-parse', 'origin/master', 'master']));
console.log('CLEANUP_DONE');
```

判读：SKIP=已清过 / ABORT=守卫拦下（对照 state/tip/dirty 排查）/ CLEANUP_DONE=完成；worktree list 里他线挂用的分支与 worktree 不在本脚本范围，不删。

## 两坑守卫（历史踩坑，勿删）

1. **PR↔issue 配对错**（曾发生一轮）：删分支前必须三重核对——分支只按 `issue-${NUM}-` 前缀从 `for-each-ref` 匹配（不硬编码全名）；`gh pr view <PR>` 的 state 必须 MERGED；本地 tip 必须等于 PR head SHA。任一不符 ABORT，不猜配对。
2. **gh 输出带 hint 前缀炸 JSON.parse**（曾发生一轮）：`JSON.parse` 只吃 stdout——用 `execFileSync('gh', …)` 或管道左侧**不带 `2>&1`**；gh 的 hint / 提示走 stderr，混流后再 parse 必炸。
