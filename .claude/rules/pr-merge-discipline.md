# PR 合并前纪律：偏差有去处、人工验收可见

以下各条不阻塞合并（授权不因它们暂停），但合并当轮回报里必须可见。

## 1. 评审决定不修的项

写进 spec 偏差节和当日账本决策行，四要素齐全：为什么不修、什么情况重开（重开条件）、裁决日期、涉及哪条用户硬约束（数据不丢、精确还原、安全边界）。与硬约束有张力的「不修」，第四要素写约束出处。缺重开条件时，下一轮重审会把同一项当成新发现再报。spec 已归档或删除时，写当日 `.scratch/memory/YYYY-MM-DD.md` 并在 PR 描述留一行。直接提交（无 PR）时，记当日账本遗留段。

「不修」不是「不是问题」：后续复现时先核对重开条件是否已满足，满足就按它重开，不重新辩论。

审查在「补来源 / 移除」间二选一且被质疑的数据是 master 存量时，开跟进 issue 并链接进 PR：本 PR 内移除 master 存量属范围外改动，开票即满足审查。

## 2. 真机行为的人工验收清单

`go test`、`go vet`、`tsc`、`vitest` 覆盖不了的行为——抓包验证、图形界面交互、外部客户端实测——合并前在回报单列「人工验收 N 条未执行」，并同步账本遗留段。清单不出现在当轮回复，验收义务会静默丢失。

## 3. PR 正文按审查改写后

- 推送前对正文全文搜索 `draft`、`incomplete`、`open`、`closed`、`未完成`、`未验收`、`ready`、`Provisional`，逐行对照当前事实；改动过的段落整段替换。
- 正文状态行与最新一轮审查回复逐条互证，不留「下轮再说」。

## 4. 审查他人 PR

- 主 checkout 不动：`git fetch origin pull/<N>/head:refs/remotes/pr/<N>`，用 `git diff origin/master...refs/remotes/pr/<N>` 和 `git show refs/remotes/pr/<N>:<path>` 审查。审完删 `.tmp/<任务名>/`。
- 派写代码 agent 前先核对象：`gh pr view <N>` 确认存在；短指令（「修复重复」「修一下」）先 `git status` 看有无 `MERGE_HEAD` 和冲突文件。本地合并冲突与 PR 缺陷两种解读都成立时先问再派。
- 两条审查轴结论相反时，发评论前先 grep 调用链或读迁移代码取证。取证不到才标「两轴分歧、待作者确认」，写明缺哪条事实。
- 审查完成后直接 `gh pr comment <N> --body-file .tmp/<任务名>/body.md` 发评论，不等用户再说。正文用专业书面语，不含本地绝对路径、密钥、人设称呼与语气词。发完删 `.tmp/<任务名>/`。范围仅限审查评论，不扩展到 push / merge。
- 合并前那条评论必须含三项检查的命令原文、`EXIT` 值、测试通过数，以及故意恢复错误行为后改动的位置、失败测试名和 `EXIT` 值。`.tmp/pr-<N>/` 会被其他会话清理，评论是唯一长期证据。

## 5. push 失败后合并

`git push` SSL 偶发失败而 `gh pr merge` 照样成功时，GitHub 合进 master 的是 push 成功的旧版本，不是本地最终验证过的树。

- READY 必须绑定完整 head SHA（40 位）。READY 后 head 变更，旧结论失效：fetch 新 head，审查增量 diff，确认受影响的测试和 CI 通过，再更新 READY 与 SHA。
- 合并前比较 GitHub 当前 head 与 READY SHA：优先 `gh pr merge <PR> --match-head-commit <完整SHA>`；不支持时用 `git ls-remote origin <分支>` 比较，一致才合并，否则停止并重新审查增量。
- 已发生不等时：合并后 `git fetch && git diff <本地验证commit>..origin/master` 核对差异仅含 base 差异、无内容丢失，实际合入的 sha 写进账本交付行。
- 多个 PR 同动 `go.mod` / `go.sum` 或同一 Go 包时，合并后对合并态跑一次全量测试再清理：GitHub 文本合并零冲突不代表语义组合已验证。
- 冲突解法涉及行为两侧真值时，增量核对要独立源码比对，不以 GitHub 零冲突为准。

## 6. admin 合并与直推 master

`gh pr merge --admin` 可绕过未完成的必需检查。仅用户当轮明示时使用，授权不跨轮、不跨 PR 批次外推。

- 本地判据照 §5 READY 三件 + 检查与基线 diff 零新增、偶发失败单跑定性（parallel-implement.md §10 / §17）；合并命令绑 `--match-head-commit <完整SHA>`。
- admin 跳过 secret-scan 必需检查：当轮回报必须披露；改动含凭据敏感面时先本地跑 gitleaks 区间扫描。
- 批量合并逐 PR 核对 master 包含改动（AGENTS.md「开发完成」条），合并完当场清 worktree 与分支。
- 直推 master 同样绕过必需检查，GitHub 侧标记 bypassed。当轮回报披露「直推绕过必需检查，以本地检查 `EXIT` 补位」，同轮启动后台 `gh run watch <run-id> --exit-status` 确认该提交的 CI 结论并回报。工作流只挂 `pull_request` 触发时直推没有 run，结论写「CI 零覆盖」而非「bypassed」（本仓 `build-test.yml` 的 push 触发已移除）。
