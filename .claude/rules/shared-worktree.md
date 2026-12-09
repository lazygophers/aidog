# 多会话共用一个工作区：提交纪律

多个 Claude 会话同时在**同一个 checkout** 上改代码时，提交必须逐 hunk 认领。

## 默认：主 checkout 当前分支开发，implementer 串行

- 写代码的 agent 默认直接在主 checkout 当前分支改，一次一个，前一个回报后再派下一个。
- **commit / 单文件小改动直接在主 checkout 当前分支提交，不为此建 worktree 或分支**：全局 CLAUDE.md「开发用 git worktree」不覆盖本默认（优先级：项目规则 > 全局其余规则）；worktree 只为上文「有必要」的开发情形（先例：单文件预设 JSON 提交误建 worktree + 分支，2026-11-27 用户纠正「直接 git commit 就可以了」）。
- **「有必要」只有三种**：① 两个写码 agent 必须同时跑，文件集不相交，**且不在同一 cargo workspace crate**（同 crate 不同模块的文件集不相交也会互相覆盖；cargo 一次锁整个 workspace，crate 层面没有「不相交」可用）；② 构建旧版本 / 基线二进制（perf-testing.md §6/§7 的 detach worktree）；③ 主 checkout 正被别的会话占用（脏文件与本任务相交，无法并存）。其余理由（「隔离更干净」「怕改坏」）不算；改坏用 `git diff` 按行号还原。第四种：GitHub issue 开发（一 issue 一 worktree 一 PR，见文末「issue 开发：独立 worktree + PR」节）。
- 用了 worktree 就写明是哪一种，验收标准全部满足后当场合回并删除；未满足时保留 worktree；下文各节是「用了 worktree 时」的卫生规则。
- **主 checkout 带他线在途脏文件时，产出用户日常应用的构建（`make install` / release 包）从 detach worktree 构建**：`/usr/bin/git worktree add --detach .worktrees/build-<sha> <sha>` 里跑；Makefile 硬编码 `src-tauri/target` 时在 worktree 内用 symlink 把该路径桥接到 worktree 自己的 target（如 `CARGO_TARGET_DIR=.worktrees/.target`）。**build 通过 ≠ 装上了**：install 步 `test -d "$(APP_BUNDLE)"`（Makefile `install` 目标，`APP_BUNDLE := $(TAURI_DIR)/target/release/bundle/...`）查写死路径，未桥接 symlink 时 build 成功、install 步必报「build 产物缺失」EXIT=2——先例 2026-11-30 智能识别修复轮。桥接缺失时补 symlink，或直接 `cp -R` worktree target 下的 .app 产物到 `$(INSTALL_DIR)` 手动补装。写 agent 在途期间用户说「编译不过 / 装不上」时，主会话先核在途写 agent 及其改动文件；要装机时给出 detach worktree 构建命令或等 agent 收工，不把半截改动当成缺陷报给用户。

## 减少磁盘残留

原则是源头少留，不靠事后阈值（否掉了「df < 20G 即停」的阈值规则）。

- agent 收工当场清掉自己建的东西：临时日志、补丁、截图、临时 json、临时目录（位置见下条）。
- **临时产物收回仓库目录**：临时日志 / 补丁 / 脚本 / 截图放仓库 `.tmp/<任务名>/`（已在 `.gitignore`），收工删该目录（先失败 / 检查日志除外，留到 review 与合并后删——见 parallel-implement.md §18）；`/tmp/<任务>-*.log` 写法作废（旧文中出现的 `/tmp/x.log` 一律读作 `.tmp/<任务名>/x.log`）。cargo / 前端构建目录见下「构建目录」节。例外：跨会话互斥锁 `/tmp/aidog-cargo.lock` 留在 /tmp。
- 只留报告里引用到的文件，且留到主会话读完为止。
- **读文件与删文件分两条命令，先确认读成功再删**：唯一副本类文件（表单答案、取证输出）不与 `rm` 同链；确要同链用 `&&` 或 `set -e` 脚本。
- 删共享缓存或任何 `rm -rf` 都要用户授权。

## 硬规则

1. **禁止 `git commit -a` / `git commit` 不带路径。** 一律 `git commit -- <路径> [<路径>…]`；pathspec 精确到文件，禁目录级（例外见规则 6 的已核对暂存面提交）。
2. **提交前逐 hunk 认领**：`git diff -- <文件>` 扫一遍，确认每一段改动都是自己写的。不是自己的就 `git add -p` 只挑自己的那几段，再 `git commit`（不带 `-a`）。
3. `git status` 只认到**文件**这一层，**防不住同文件内跨 hunk 的误扫**——文件是自己的活，里面可能还有别人的几段。`git commit -- <路径>` 提交整文件，规则 2 只靠事后扫 diff 拦不住：**开工前**对将要改的文件跑 `git status --short`，已脏的文件记下，提交时对这些文件必须 `git add -p` / `git apply --cached` 只暂存自己的 hunk，再 `git diff --cached --stat` 核对；干净起步的文件才可整文件提交。**locale 文件（`src-tauri/crates/aidog_i18n/locales/*.json`）一律按脏文件处理、走下文 patch 过滤**，不论开工时是否干净。派发含文案改动的票时，prompt 照贴这句。
4. 发现自己扫走了别人的改动：**不回滚、不重写历史**（代价大于收益），立刻告诉对方「你的那部分已经在 `<commit>` 里了」，让对方撤掉本地副本，否则会重复改一遍。
5. **共享 checkout 上 `git pull --rebase --autostash` 会把工作区里所有人（含别人的 dirty 文件）一起 stash 再 pop**。用前先确认远端新提交不碰 dirty 文件集：`git fetch && git diff HEAD...@{u} --name-only` 对照 `git status --short`，无交集才可用；有交集就停，改手动处理——前置检查才是安全条件，autostash 本身不安全。
6. **`git commit -- <pathspec>` 提交的是工作区整文件，不是暂存面**（pathspec 提交忽略索引、直接取匹配文件的工作区内容）。先 `git add -p` 挑完自己的 hunk、再用 `git commit -- <目录>` 收尾，别人的 hunk 照样被带走——pathspec 越宽扫走越多。共改文件的选择性提交唯一安全流程：`git add -p` 只暂存自己的 hunk → `git diff --cached --stat` 与 `git diff -- <文件>` 核对暂存面 == 想提交的内容 → **不带 pathspec 的 `git commit`**（此时提交的就是暂存面，规则 1 的例外；索引里有不明来源文件时按「开工前核对索引」节处理，不并入提交）。agent 驱动不了交互式 `git add -p`，非交互等价手法见下「非交互选择性暂存」节。
7. **rename + pathspec commit 会漏掉旧路径的删除半边**。rename 类提交的 pathspec 必须**两端都写**：`git commit -- <旧路径> <新路径>`；提交后跑 `git status --short` 确认 rename 两端都已落，无残留。amend 合并属改历史，未授权不用。
8. **改写历史或整树重置的命令禁在共享主 checkout 上跑**。命令包括 `filter-repo` / `filter-branch`、对共享分支 rebase、`reset --hard`、`checkout -- .`、`clean -fd`、`gc --prune=now`：
   - 用户已授权改历史时，也只在镜像或独立克隆（`git clone --mirror`）里改，结果经 push 或 fetch 回传；派发 prompt 写死镜像绝对路径，并让 agent 每条破坏性命令前先跑 `git rev-parse --absolute-git-dir` 断言路径，不符即停。
   - 必须动主 checkout 时（如重写后对齐 master），先快照全部在途改动：`git diff HEAD > .tmp/<任务>/dirty.patch`，未跟踪文件 `tar` 进同目录，`git status --short` 列清单；通知 peer 会话等它们收工；执行后 `git apply --3way dirty.patch` 还原，并告知各会话核对。
   - 不跑 `gc --prune=now`：保留 reflog 和悬空对象，误操作后才有救。
   - **重写后对齐主 checkout 优先零接触法**：mixed reset（`git reset` 不带 `--hard`/`--soft`）只挪分支指针、不动工作区，再 `git checkout -- <指定路径>` 恢复个别路径，全程不动在途脏文件；用重写前后对脏文件路径的 patch diff 证明未动。快照-还原（上条）是重写命令必须进主仓时的补充检查，不再是首选。
   - **重写后本地旧分支 / refs 缓存的「已合并」判据失效**（`merge-base --is-ancestor` 对全部旧分支报 0，祖先关系已被切断）：改用 GitHub PR 官方状态——`gh pr view <N> --json state,headRefName` 要求 `state == "MERGED"` 且 headRefName 与本地分支名一致；PR 标题里的 `(#N)` 可能是 issue 号，不能直接当 PR 号，分支名→PR 号 fallback `gh pr list --head <分支> --state all`。`fetch` 过的 `refs/remotes/origin/*`、`refs/pull/*` 缓存引用同批清理。
   - **mirror 克隆本地路径时 origin 指回本地仓库**：`git clone --mirror /local/path mirror.git` 的 origin 是本地路径，push 前先 `git -C mirror.git remote -v` 核对，改指真实远端（`git remote set-url origin <URL>`）或 push 时写显式 URL；不核对时强推只会送到本地盘，不会到达远端。
   - **分支保护与历史重写的相互作用**：secret-scan CI 设为 master 必需检查、`strict=true`、`allow_force_pushes=false` 后 master 禁强推。未来历史重写需临时 `gh api` 开 allow_force_pushes，推完立即关回；CI 检查口径是 PR/push **区间扫描**（新增提交范围），不是全历史——全历史扫描命中 108 处测试假密钥/文档占位符属基线失败，禁改成全量扫描当检查。

### 非交互选择性暂存：patch 过滤

agent 的 Bash 驱动不了交互式 `git add -p`；用 patch 过滤等价替代：

1. `git diff -U1 -- <文件> > .tmp/<任务名>/sel.patch`；默认 `-U3` 的 hunk 合并把他人相邻改动卷进同一 hunk，超长行文件（一行即一整段，如本项目 AGENTS.md）无法分离——`-U1` 缩小合并半径；
2. 过滤脚本（python / node，**写入成文件再跑**）按 hunk 头 `@@` 只保留自己的 hunk；
3. patch 文件必须以换行结尾——缺结尾换行 `git apply` 报 `corrupt patch`（过滤脚本补结尾换行）；
4. `git apply --cached --check` → `git apply --cached` → `git diff --cached` 逐行核对暂存面 == 想提交的内容 → 不带 pathspec 的 `git commit`；
5. 整文件 `git add` 后发现混入他人 hunk：`git restore --staged <文件>` 撤回全部再按本节流程重做，不留半截暂存面。

## 文件所有权

冲突高发的共用文件要有主：

其余文件按「谁在做那块活谁临时持有」，做完明确交还。

## 跨会话消息必须回应

跨会话消息（要求回传结论、询问进度）到达后本会话当轮回应：结论级摘要可回传（做了什么、停在哪、commit 号）；未授权的具体值（他线未提交细节、用户数据）不回传，并写明缺哪条授权。不静默搁置——对方会话会重发或误判本线状态（先例：两次要求回传会话结论的消息均未转交，对方空等）。

## 后台 agent 的提交边界

- **取证型 agent 只产报告，不写数据文件、不 commit。** 项目 AGENTS.md 的自动 commit 授权属于主会话**已复核**的改动，不随任务派生继承给 agent。
- 派 agent 时主会话写明边界：只读取证 → 报告回传；需要落库的值由主会话采信后自己写。
- agent 报告里标「存疑 / 需定案 / 非官方源」的值不得出现在任何 commit 里——commit message 自己写着 `architectural limit` 的值，就是没被采信的值。
- agent 填入数据的任何外部 slug / URL（registry `logo_url` 的 simpleicons slug、`source_urls` 等），主会话采信前 curl 一次可达（`known_simpleicons_slugs_are_valid` 白名单测试补充检查）。

## implementer 挂掉后的半成品采信

- **取证型 agent 产物是值**：机器验不了真假，必须主会话复核采信后才落库。报告里标「存疑 / 需定案 / 非官方源」的值不进任何 commit。
- **实现型 agent 产物是代码**：检查可机器验证。挂掉后主会话可采信半成品，三条前提全满足才采：① `git diff` 逐 hunk 看过、每段能归到票面任务；② 全部检查补运行通过（不是只跑改动相关子集）；③ commit message 注明来源（如 `fix: ... (adopted from crashed agent, gates re-run)`）。

**agent 基础设施故障（502 / 断连 / 超时 / API 403「Please run /login」——上游返回网页非 API 响应，会话凭据失效）恢复路径**：核对现场（`git status` + `git diff`）后二选一——改动完整或差最后一步、检查可跑 → 主会话按上面三条接管收尾；改动半截不可判定（编译不过、检查失败了修不动、线索只剩半份报告）→ 回滚该 worktree 重派，不硬续。判据只看「主会话能否独立验证到通过」，不看「已经写了多少」。

## 判据

提交前问自己一句：**这次 `git diff --cached` 里的每一段，我都能说出它属于哪条任务吗？**说不出的那段就是别人的。

## rtk 包装的 `git worktree add` 静默失败

PreToolUse hook 把 `git worktree add` 改写经 rtk 执行时，可能输出 "ok" 但 worktree 实际没建（`rev-parse --show-toplevel` 指回主仓库），后续 `git add` 全部加进主仓库。

- **worktree 的建/删/查一律 `/usr/bin/git` 直跑**，绕开 rtk 包装。建完当场 `rev-parse --show-toplevel` 验一次 toplevel 指向新目录——「命令输出 ok」不等于「worktree 存在」（registry-data-edit.md「判脚本干了什么以输出数字为准」同模式）。
- **判断工作区状态也走 `/usr/bin/git status --short`**：rtk 包装的 `git status --short` 输出可能被截断、只列部分已改文件。rtk 版只当摘要，数文件数以 `/usr/bin/git` 为准。
- **`/usr/bin` 前缀只适用于 git**：本机 `/usr/bin` 下无 `rm` 等其它命令（`rm` 在 `/bin/rm`）。rtk 不只包装 git，`grep` / `ls` / `wc` 也会被改写成 `rtk …`；`/usr/bin/git` 不被改写。**`git status --porcelain` 输出同样会被 rtk / sqz 钩子截断**（2026-12-07 按截断清单做 pathspec 提交，漏 30 个文件）：要按文件清单提交或核对，先 `/usr/bin/git status --porcelain > .tmp/<任务名>/st.txt`，再读文件、数行数；提交后 `git status --short` 复核无残留。派发 prompt 与脚本里的删改类命令照常规路径写，不照抄 `/usr/bin` 前缀。
- **rtk 改写触发自动模式分类器 no verdict**：hook 改写命令后，分类器报 `a hook changed this call's input`。这不是拒绝。处置：按报错原样重发一次 hook 给出的改写后命令。只读查询改用 Read 工具，或直接写 `rtk grep …` / `/usr/bin/git …` 等不会再被改写的形式，从源头省掉这一轮重发。同一调用重发后仍无裁决，就停手改用 Read，不换写法硬绕。

## 构建目录：主仓默认 target，worktree 才用独立 target

构建产物限在仓库内，便于统一清理。

**锁级别改版（优先于本节下文与全文的共享锁各条）**：锁只是 worktree 级的锁，不是项目级的锁。issue worktree 开发（一 issue 一 worktree 一 PR）不再共用 `.worktrees/.target`、不再取 `/tmp/aidog-cargo.lock`：每个 worktree 用自己目录内的 target（`CARGO_TARGET_DIR=<worktree>/target`），worktree 隔离即互斥，不存在与他线争锁；禁因他线持有的锁等待或排队。本文件下文涉及 `/tmp/aidog-cargo.lock` 与 `.worktrees/.target` 串行的各条（锁轮询、等锁活性判据、删 target 持锁）不适用于 issue worktree 场景；worktree 收工时连同自己的 target 一起删。`df -h .` 余量判据照跑（多 worktree 各建 target 加重磁盘占用）。

- **cargo**：agent 一律用主仓默认 target，不设 `CARGO_TARGET_DIR`，产物落 `src-tauri/target`。
- **仅** 文首「有必要」三种 worktree 情形（并行写码、基线二进制、主 checkout 被占）才用独立 target：`CARGO_TARGET_DIR=<项目根>/.worktrees/.target`（`.worktrees/` 已是 worktree 约定目录，仍在仓库内）。与主仓 target 分开的原因不变：同名 workspace crate 产物互相覆盖。issue worktree 按上文锁级别改版用各自 target，不共用本目录。
- **前端构建**：用仓库默认输出目录，不再 `--outDir /tmp/aidog-agent-dist`。
- 下文「已废止」段落里的 `/tmp/aidog-agent-target`、`/tmp/aidog-agent-dist` 写法同样作废，其中的互斥锁、`cargo clean -p aidog_db`、`touch build.rs`、互相覆盖核对手法仍有效，目录按本节替换。
- **取锁排队超约 30 分钟，改用隔离构建**：每个构建一个 detach worktree（`/usr/bin/git worktree add --detach`），`CARGO_TARGET_DIR=<该 worktree>/target-iso` + `CARGO_PROFILE_DEV_DEBUG=0`，不取锁、多个构建串行排队；开跑前 `df -h` 余量 ≥15G（余量不够三份并行全量编译）；改动从主 checkout 用精确路径提交；检查通过后 `rm -rf` 该 target-iso 并 `worktree remove --force`。代价：每次全量编译，无增量缓存。持锁的 agent 改走此路径后，主会话释放其持有的锁（先确认无 cargo 进程）。
- **锁等待者侧的残留接管判据**：等锁超过约 10 分钟，等待方核一次持锁活性——`pgrep -fl 'cargo|rustc'` 全机无任何进程且锁 mtime 超约 30 分钟 → 判残留死锁，`rmdir` 删锁后照常重新取锁，回报记「删锁 1 次 + mtime」（对齐 `.git/index.lock` 的判据与记法）。有 cargo/rustc 进程或 mtime 新 → 继续等；两判据缺一禁删。任一等待方都可执行，先删先得。
- **`.worktrees/.target` 同一时刻只允许一个 cargo**：并行会话同时在该目录跑 `cargo test --workspace` 会互相冲掉产物——`ident_case` extern 丢失、doctest `E0463`、二进制被删，各会话各自持 `/tmp/aidog-cargo.lock` 独占重跑才拿到通过（锁手法见下节，仍有效）。**假失败判据**：extern 丢失 / doctest E0463 / 二进制消失这类「不该失败的失败」，先怀疑并发重建，取锁独占重跑再归因，不在假失败上改代码。
- **删 target 目录也要持 `/tmp/aidog-cargo.lock`**：删 target 与跑 clippy 并发会报 `extern location ... does not exist`，等删除结束从零重编才通过。删 `src-tauri/target` / `.worktrees/.target` 及其子目录（已获授权的前提下）一律先取锁、删完 `rmdir` 锁；看到 extern 丢失时先 `ls <target>` + `df -h` 看目录是否正在消失，是就等删除方结束再重跑，不改代码。**取锁+删除的多步危险链写成 `set -e` 脚本文件跑，禁分号串联**：分号链里锁 `mkdir` 失败（被他会话拿走）后后续 rm 照跑，会未持锁删 target 或误删别人的锁。写入成文件：开头 `set -e`，锁 `mkdir` 失败即整链中止；`rmdir` 只删自己这条链成功创建的锁。凡「取锁 → cargo」两步以上的链同样写 `set -e` 脚本文件；派 cargo 类票时 prompt 直接贴脚本全文（取锁用 node 轮询，见下「已废止」节的互斥手法），不贴分号写法。
- **锁只约束守约的会话，磁盘保护押容量不押锁**：他会话不经 `/tmp/aidog-cargo.lock` 直接跑 cargo 时锁协议拦不住；`.worktrees/.target` 全程靠「开跑前 `df -h <target>`，余量 <10G 不开跑 + 编译期间挂磁盘监控程序」挡住写满盘（<3G 自动停自己的构建进程并回报）。监控程序只停自己 pid 记录的进程，禁宽泛 pkill / 删共享缓存（perf-testing.md §1、本文件「减少磁盘残留」节）。
- **全量 test 与 clippy 同轮跑时按双份工件预算磁盘**：clippy check 工件与 test build 工件不共享指纹，各占一整份 target 体积——预算 = `target` 现体积 × 2 + 5G 缓冲；起步余量低于预算不开跑，先压缩旧日志 / 申请清理，或把 test 与 clippy 拆两轮、轮间压缩。固定 10G floor 对已有数 G target 的仓库不够。
- **检查被磁盘满挡停时先回收仓库内残留再补跑**：`du -sh .worktrees/* .tmp/*` 盘点占用，逐 worktree 核对 `git -C <worktree> status --short` 干净且对应 PR 已合并（`gh pr view <N> --json state` 要求 `MERGED`）；「干净 + 已合并」的 worktree（连同其 target 与本地分支）和旧任务 `.tmp/<任务>/` 日志列入同一张 ask-me 清单授权删除；在用 worktree、未合并分支、PR 仍开着的 worktree 不删。删完重跑被挡的检查。
- **`pgrep` 活性判据两坑**：`pgrep -f` 按整条命令行匹配，PATH 环境串里含进程名（如 chrome-devtools-mcp 的 PATH 串）会把「无进程」误判成「有进程」——活性判据改 `pgrep -x <进程名>` 精确匹配进程名；`pgrep -x` 零匹配退出码 1，`set -e` 脚本里接 `|| true`，否则在预期分支上整链中断。
- **磁盘吃紧先压产物体积再编**：监控程序拦下的是带调试信息的构建撑满盘——大盘重编（依赖升级全量重验）先用瘦身 profile（如 `CARGO_PROFILE_DEV_DEBUG=0`）验，产物小一个量级，通过了再按需重出完整产物；复用已有 target 缓存能大幅减少新增写入。**瘦身 profile 只用在新建的空 target**（如 target-iso）：在已有完整缓存的 target 上加 `CARGO_PROFILE_DEV_DEBUG=0`，profile 变了缓存全部失效，cargo 另写一整份产物。已有缓存的 target 就用原 profile，复用缓存。

## agent / detach worktree 复用单一 CARGO_TARGET_DIR（已废止：目录改为上节）

该 `/tmp/aidog-agent-target` 单目录方案现已整体作废（见上节），下列仍有效的手法目录按上节替换：

- 跑测试前 `cargo clean --manifest-path <本 worktree>/src-tauri/Cargo.toml -p aidog_db --target-dir <target>`（或先进 `src-tauri` 目录再跑，不带 manifest-path），消除 aidog_db build.rs registry 产物陈旧（该目录是 agent 自有，清它不影响别的会话）。**必须在 `src-tauri` 下或带 `--manifest-path`**：仓库根无 Cargo.toml 时静默清不成，aidog_db build 产物仍指向已删 worktree，报 `build.rs:31 registry dir: NotFound`。
- **共享 target 下同一时刻只允许一个 agent 跑 cargo**：并发时别的 worktree 的 aidog_db 产物与 ts-rs `export_bindings` 输出会互相覆盖——向量化合并时主仓 `generated/PlatformModels.ts` 被覆盖成旧版，推荐配置 worktree 的 `make lint` 编到别的 worktree 的 test_candidates.rs。派第二个 cargo agent 前先等前一个收工。互斥手法：每个 agent 的 cargo 步骤包在目录锁里，取锁用 node 轮询（shell `until mkdir …; do sleep` 循环会被权限拒绝）：`node -e 'const fs=require("fs");const p="/tmp/aidog-cargo.lock";(function t(){try{fs.mkdirSync(p);console.log("LOCKED");process.exit(0)}catch(e){setTimeout(t,15000)}})()'`，cargo 跑完 `rmdir /tmp/aidog-cargo.lock`；`mkdir` 原子，agent 被中断后锁目录残留，续做前先 `ls -ld /tmp/aidog-cargo.lock` 并确认无 cargo 进程（`pgrep -fl cargo`）再 `rmdir`。
- 每次 `cargo test` 后立刻 `/usr/bin/git status --short` 核对 `src/services/api/types/generated/` 无意外变动；有变动先判是该提交的真更新还是互相覆盖，互相覆盖用 `git show HEAD:<path> > <path>` 恢复。
- **cargo 前 `touch src-tauri/crates/aidog_core/build.rs`**：共享 target 里 aidog_core build script 产物陈旧会出假失败——clippy 报 `CODEX_PRESETS` 未定义、doctest 报 `extern location for aidog_db does not exist` 等形态（touch 后或重运行通过）。`cargo clean -p aidog_db` 后同样会触发。首轮失败且无 panic / 报 build-script 产物缺失时，先 touch + 重跑，再谈归因。
- 票面 / 派发 prompt 不写独立 target 目录名：与「单一目录」冲突，同轮被用户指令覆盖。同一目录切 `GITHUB_ACTIONS` 等环境变量安全——`build.rs` 带 `rerun-if-env-changed`，会正确重编。

## `.git/index.lock` 残留

0 字节 `.git/index.lock` 残留、无 git 进程时：先 `pgrep -fl 'git '` 确认无进程、`ls -l` 确认 0 字节且 mtime 久远，再删，然后提交。有进程或非 0 字节就停，那是别的会话正在写。

- 合并 agent 起手固定做三步删锁再继续；派发 prompt 带上这一步，免得合并 agent 报错停下。
- 删锁的判据与动作不变，任何 implementer / 合并 agent 都按三步自行处理，回报里记「删锁 1 次 + mtime」，账本累计次数。
- 自动模式分类器可能拒绝 agent 的 `rm .git/index.lock`：agent 按判据（无 git 进程 + 0 字节）自动删、不问用户；被分类器拒删就停手回传，由主会话按同一判据直接删（同样不问用户），再重派；不绕过分类器换写法。

## agent 子会话的 Bash cwd 每次调用重置

Bash 的 cwd 本就不跨调用保留（系统行为，主会话与派生 agent 皆然），相对路径命令会静默打到主 checkout。

- **脚本 / 命令里引用文件一律绝对路径**——不止 worktree 场景。worktree 里同理：绝对路径，或单条 `(cd <worktree 绝对路径> && <cmd>)`。不能信任上一条命令切过去的目录——那条 cd 已经没了。
- **主会话与 ctx_execute 的 shell 被 `Bash(cd:*)` 拒绝策略拦截**（含 `cd x && cmd` 与 `(cd x && cmd)`，会话 4253c427 重发约 10 次）：首次写法就用 `git -C` / `cargo --manifest-path` / `yarn --cwd` / `make -C` / 绝对路径，不写 `cd`；ctx_execute 要指定目录用其 `cwd` 参数。
- 动手前后各跑一次 `git -C <主 checkout> status --short`：多出来的脏文件就是误伤，当场还原并核对内容。
- **改文档类文件（ADR / spec / md）同样走 worktree 绝对路径**。agent 回报前 `git -C <主 checkout> status --short` 必须为空；非空且 `cmp` 与 worktree 同内容 = 误写副本，撤掉主仓副本，保留 worktree 版。

## worktree 路径解析锚：commit 后刷新，push 前断言落点

脚本用先前写入的 HEAD sha 当 worktree 解析锚时，commit 产生新 sha 使锚失效：解析结果为空，`git -C ""` 落回主仓执行——2026-12-05 事故因此把本地 master 误推上 origin（快进合法，GitHub 不拦）；次日同源复发一次（无害变体，只读命令）。

- **解析锚不用过期 sha**：脚本内按 worktree 目录名或 `rev-parse --show-toplevel` 现场解析路径；commit 之后旧 HEAD 锚一律作废重取。
- **push 类写命令前断言落点**：执行前 `git -C <worktree> rev-parse --show-toplevel` 输出必须等于目标 worktree 绝对路径才允许 push；输出为空或指回主仓即停。主仓 push 照「推送只走 origin」节判据，不在断言失败的回落路径里顺手执行。

## registry 盖戳脚本无参模式会盖到别人的脏文件

`scripts/bump-registry-last-updated.mjs` 无参 = 「盖 git 变更（含 untracked）的 registry json」，共享 checkout 上 `git status` 里的脏文件可能含**别的会话未提交的改动**，无参跑会把对方全部脏文件重盖戳。盖戳内容中性（只动 last_updated 时间戳），但别人的 commit 会无声带上你的盖戳 diff。

- **无参盖戳前先 `git status --short` 核对脏文件集**：全是自己的 → 直接跑；混有他人文件 → 等对方收工，或跑完**当场告知对方**「你的脏 registry 文件被盖了戳」并把自己 commit 严格限路径（硬规则 1）。
- 判据同 registry-data-edit.md「以输出数字为准」：输出「N 个文件已盖戳」的 N 远超自己的改动集时，先 `git diff -- <他人文件>` 核对只有时间戳一行变化，再继续。

## commit -m 双引号里的 `$` 会被 shell 展开

双引号里的 `$0` 这类位置性参数展开**不报错**、静默进历史（例：`$0.10` 会被展开成 shell 可执行文件路径）——价格类 commit message 高频带 `$数字`，是重灾区。带 `$` 的 commit message 一律单引号 `'…'`，或写临时文件后 `git commit -F <file>`；commit 后看一眼 git 输出首行摘要核对 message 原样写入。

## 别的会话当天 commit 改夹具，通过检查中途变失败

共享 checkout 上另一会话当天改了夹具（如给 `src-tauri/defaults/settings.json` 加用户 hooks），依赖旧夹具语义的测试断言随之过时——检查中途变失败而本 session 的 diff 不碰它。主会话按 parallel-implement.md「基线失败只由主会话修一次」收敛断言，不删别人夹具里的用户配置。

- **排查中途新失败先看夹具的近期提交**：`git log --oneline -5 -- <测试断言涉及的夹具文件>`，别的会话当天改过就先归因到它，不在自己 diff 里翻（perf-testing.md §6「按理已删的函数出现在 profile 里」同模式：先核实环境，再怀疑自己）。
- 共享 checkout 上「开工时跑过全部通过」不能保证收官时还通过——夹具、默认配置（defaults/*.json）、检查脚本本身都可能被并行会话推进。修法守基线失败纪律：主会话修一次、修断言不改别人夹具、commit 里注明夹具来源。

## 共享 $TMPDIR 固定名 fixture：格式变更后跨 worktree 并发写入冲突从无害变致命

测试把伴生库落在 `$TMPDIR` 顶层固定名时，明文时代并发并发写入冲突后写者覆盖先写者、恰好无害；格式变更（如 SQLCipher 整库加密）后该文件变成加密库，另一个 checkout 的 `Db::new` 直接打不开——并发写入冲突从「碰巧无害」变「随机测试失败」。

- **测试 fixture 的 DB / 文件路径必须进程级唯一**（`tempfile::tempdir()` 或带 pid + 随机后缀），禁 `$TMPDIR` 顶层固定名。判据：换台机器并发跑两个 checkout，你的 fixture 文件名会不会重复。
- 「无害的共享」是格式决定的，不是结构决定的：做格式/编码变更类 spec（加密、序列化格式、schema 迁移）时把 fixture 路径列进审查面——上一代认为安全的共享，在格式变更后会变致命。
- 排查这类失败的对照法：隔离 `TMPDIR`（`TMPDIR=$(mktemp -d) cargo test ...`）全部通过、真 `$TMPDIR` 偶发失败 = fixture 并发写入冲突，不是 flaky。

## harness `isolation: worktree` 的 worktree 收工清理：先 unlock 再 remove

harness 隔离建的 agent worktree 自带 lock，收工直接 `/usr/bin/git worktree remove` 被 locked 拒删。清理两步：`/usr/bin/git worktree unlock <path>` 后 `remove --force`；建/删/查照旧全走 `/usr/bin/git` 直跑（见上文 rtk 条）。

## 共享 checkout 合回 master：只挪指针，不 stash 外来脏文件

工作区带别的会话的脏文件（如 registry 盖戳）时，集成分支回 master 的 `stash → checkout master → merge → pop` 会连别人的改动一起搬动。做法：

1. 核对 master 是集成分支祖先：`/usr/bin/git merge-base --is-ancestor master <分支>` 退出码 0 才可快进。
2. 按当前分支二选一：当前不在 master → `/usr/bin/git fetch . <分支>:master`（只挪指针，不动工作区；**master 被检出的仓库里此路 fatal**——实测 `refusing to fetch into branch 'refs/heads/master' checked out`，即主仓场景不可用，仅适用于 master 未被检出的仓库）；当前就在 master → `/usr/bin/git merge --ff-only <分支>`（脏文件与合入内容不重叠才可用）。
3. **本地 master 含他线未推送提交且 origin/master 也前进时，ff-only 必失败**（两种快进互相排斥）：正解 `git fetch origin && /usr/bin/git merge origin/master -m "Merge origin/master (...)"`（no-ff 合并点使 `branch -d` 仍可删，先例见「多个 agent 同时动主 checkout 的 master」节；2026-11-29 PR #331 收官轮实测）。merge 不碰与合入无关的脏文件，无需 stash；合并后 `git log --oneline origin/master..master` 核对他线提交仍在本地、未丢失。
4. 切回 master 前确认脏文件在两边内容相同（`git diff <分支> master --stat -- <脏文件>` 为空），checkout 才不会碰它们。本步只适用于第一种（当前不在 master）。
4. 收尾 `/usr/bin/git status --short` 核对脏文件原样还在。

## 推送只走 origin

推送只走 `origin`（GitHub `lazygophers/aidog`），先 `git fetch origin && git rev-list --left-right --count origin/master...master`，左边为 0（纯快进）才 `git push origin master`；origin 是公开远端，推送前仍按全局规则向用户确认一次。默认不主动推送；issue 工作分支例外（见下节），其余分支（含 master）仍只在用户当轮明说时按上述快进检查推送。

PR 分支同此：**从 `origin/master` 开分支，不从本地 HEAD**（本地 master 领先 origin 时，从本地 HEAD 开的 PR 分支会带上未推送的他线提交，直推把它们借 PR 发上 origin）；单提交用 cherry-pick；push 前核 `git rev-list --count origin/master..<分支>`，只含本任务提交才推。全局 git-worktree.md「所有开发基于 origin/master」缺「push 前核提交数」这步，本条补齐（仅项目级）。`git fetch` DNS 失败后改基于**本地** master 建分支同样犯病——fetch 失败不是回落本地 master 的许可；未能取得 `origin/master` 时，不建分支、不开工。

## 授权推送只推到授权时的 sha

推送范围以授权当时的 sha 为界：`git push origin <授权sha>:refs/heads/<分支>`，不用裸 `git push`（会带上后来者）。推前 `git rev-list --count origin/<分支>..<授权sha>` 核对等于授权数；多出的提交留待其所属会话的授权。

## issue 开发：独立 worktree + PR

GitHub issue 的开发不受文首「尽可能不要 worktree」约束，一 issue 一 worktree 一 PR：

1. 分支从 `origin/master` 开，命名 `issue-<编号>-<短slug>`；worktree 路径 `<仓库根>/.worktrees/issue-<编号>-<短slug>`。建/删/查走 `/usr/bin/git` 直跑（见「rtk 包装」节），建完 `rev-parse --show-toplevel` 验一次。
2. push 该分支到 origin + 创建 PR 永久授权（AGENTS.md git 授权条）；push 前核 `git rev-list --count origin/master..<分支>` 只含本 issue 提交（「推送只走 origin」节的快进检查照跑）。master 与非 issue 分支不在授权内。
3. PR 仅在该 issue 验收标准全部满足后创建；PR 合并（验收满足后）无需逐次确认，合并回 master 在主仓做，照「共享 checkout 合回 master」节只挪指针、不动工作区脏文件。
4. 多 issue 并行时，每个 worktree 使用自己的 `<worktree>/target`，无需等待其他 worktree 的 cargo；构建前检查磁盘余量（见「构建目录」节）。
5. PR 合入或废弃后清理 worktree 与分支（全局 `~/.claude/rules/worktree/git-worktree.md`「分支合入或废弃后清理」）。删本地分支前核已合入：`git merge-base --is-ancestor <分支> origin/master` 退出码 0 直接删；未合入的逐分支查处置记录（issue 关闭 / 废弃定案）后再删，删前把分支 tip sha 记进账本作恢复锚。
6. 清理 worktree 前把评审与检查证据日志移出存档到主仓 `.tmp/pr-<PR号>/`，再删 worktree（gate 日志留在 worktree 内，删 worktree 即丢证据）。

## 多个 agent 同时动主 checkout 的 master：串行

多个 agent 同时操作主仓 master 会出现 `ff-only` 失败（master 被对方推进）和瞬时 `.git/index.lock`。

- 凡写主 checkout（merge / commit / 改 master 指针）的 agent 串行派；默认实现也直接在主 checkout 串行做（见文首「默认」）；确需并行的实现才留在各自 worktree，只在合并阶段排队进主仓。
- ff-only 失败且双方无冲突：改 `merge --no-ff`（使 `branch -d` 仍可删，不用 rebase 改写历史、不用 cherry-pick 后 `-D`）。

## 取「先失败」不要 stash/pop；共享 checkout 上 lint 中途失败先看失败文件归属

- 先失败用「先加桩使其编译，再跑断言失败」，或「改坏实现→失败→按行号还原」（parallel-implement.md §18）；禁在共享 checkout 上 stash。
- lint / tsc 失败先 `git status --short` 对照：失败文件在他人脏文件集里 = 等其收工再复核，回报写明「失败在他票在途文件」，不替对方修、不 stash 绕开。
- 他线在途改动让整个 crate 编译不过时，本线检查可 `cargo test --workspace --exclude <该crate>` 先验其余，回报记遗留「该 crate 收工后补跑全量」；被 exclude 的 crate 不得在本线改动面内。
- 并行 agent 共改 locale / `log.rs` 这类共用文件时，各自 `git add -p` 只暂存自己的 hunk。

## 开工前核对索引：暂存区里不明来源的文件不动

开工与提交前各跑一次 `/usr/bin/git diff --cached --stat`；不是自己暂存的文件不 `reset`、不带进提交（提交用 `git commit -- <路径>` 或先 `git apply --cached` 只暂存自己的 hunk），回报写明文件清单与「来源不明」。

## 在用 worktree 会被其他会话清理：阶段性 commit

共享环境里 worktree 不是私有保险箱：清理方按「分支已合并/已推远端」判定可删，不会知道有 agent 正在做活，未提交的全部工作会随删除丢失。

- **worktree 内工作跨轮次存在（预计多轮、要等 review / 合并）时，阶段性成果尽早 commit 到 worktree 分支**：每完成一个可验证单元（编译过 + 相关测试通过）就 commit 一次；implementer 回报「完成」前的最后一步是 commit。项目 AGENTS.md 自动 commit 授权覆盖 worktree 分支，push 禁令不变。
- **清理 worktree 前核对在途**：`git -C <worktree> status --short` 非空（有未提交改动）或分支未合入 master 就不删，回报主会话裁决；清理由 AI 执行时同样适用，禁 `worktree remove --force` 硬闯脏 worktree。
- **被删后恢复**：远端分支完好时 `git fetch origin && /usr/bin/git worktree add <路径> origin/<分支>` 重建，再重放丢失的未提交部分；本地分支还在时直接 `worktree add <路径> <分支>`。

## push 预检条件设计：禁用 `--is-ancestor origin/master <分支>`

把 push 预检写成 `merge-base --is-ancestor origin/master <分支>` 时，origin/master 一前进该条件必失败。正确的预检已有成文（「推送只走 origin」节的 `git rev-list --count origin/master..<分支>` 只含本任务提交）。

- **预检查的是「分支相对 origin/master 只含自己的提交」，不是「origin/master 是分支祖先」**：写预检条件前对照「推送只走 origin」节的既有判据，不发明新的祖先关系条件。
- 预检因 origin/master 前进失败时的正解：`git fetch origin && git merge origin/master`（进分支）解冲突后重跑预检再 push；这不是 push 禁令的例外，是预检失败的标准处置。本地 master 领先 origin 的 ff-only 同步失败属正常（见「多个 agent 同时动主 checkout 的 master」节），留待 master 管理方处理。

## 隔离构建期间 `make lint` 仍会在主 target 上不取锁跑 clippy

`make lint` 内含 `cargo clippy --workspace`（`Makefile:108`），改走隔离构建后它仍会在主仓 `src-tauri/target` 上不经锁执行。

- 改走隔离构建后，`make lint` 同样放进隔离 worktree 跑，或等锁释放后再在主仓跑；回报写明 `make lint` 跑在哪个 target、是否持锁。
- 判据：清单里任何会触发 cargo 的命令（`make lint`、`yarn test:statusline-golden` 等）都算 cargo 步骤，不只是显式写出的 `cargo …`。

## 规则与派发 prompt 引用代码写 `file::symbol`，不写行号

AGENTS.md / `.claude/rules/` / 派发 prompt 里引用代码位置一律写 `file::symbol`（如 `gateway/proxy/forward.rs::forward_attempt`），不写行号：行号随重构漂移（rules 审计轮抽查 11 处 8 处已漂移），符号稳定且改名时可 grep 全量更新。行号只在必须按行定位时写（如 `sed -i` 按行恢复）。

## commit message 里的计数取自命令输出

正文里的处数 / 文件数 / 测试数从本轮脚本输出或 `git diff --cached --stat` 抄，各分项相加核对总数后再提交（禁改历史，错了只能记遗留）。

## 清理 worktree 的候选清单以 `worktree list` 全量为准

先例（2026-12-09）：按 `git status --porcelain` / 目录列表盘点已合并 worktree，漏列 4 个（ui-data-a/b/c、ui-settings，约 64GB），用户确认表单漏项，第二张表单才补齐。

- 盘点用 `/usr/bin/git worktree list --porcelain > .tmp/<任务名>/wt.txt`，读文件并数 `^worktree ` 行数，再与 `ls .worktrees` 的条目数、`git branch --merged master` 逐项对账；三者不等先查原因再发清理表单。
- 表单里每个候选带 `merge-base --is-ancestor` 结果与工作区行数，一次问齐，不分多张。
