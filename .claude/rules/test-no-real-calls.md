# 单元测试不调用外部服务

单元测试不调用 TTS 和任何外部服务：真实调用产生计费，网络等待拉长运行时间，外部行为变化造成偶发失败。TTS 后端会真实发声：`aidog_notification/src/tts.rs:38` 的 `speak()` 调系统 `say` 命令，CrossPlatform 后端调用 `tts` crate。

1. 测 TTS 只断言数据和分发，如 `test_dispatch.rs:59` 的 `assert!(r.tts)`。不调用 `speak()`、`say`、`tts` crate 或浏览器 SpeechSynthesis。
2. 测 HTTP 用本地假上游：
   - Rust 配额脚本：`aidog_adapter/src/quota/test_balance.rs:22` 的 `retarget()` 把脚本内域名换成本地地址，`spawn_capture` 起本地假上游；
   - 通知 webhook：`test_dispatch.rs:207` 的 `http://127.0.0.1:{port}/hook`；
   - 内核压测假上游：`scripts/perf/mock_upstream.mjs`（见 perf-testing.md §2）；
   - 数据库：`aidog_db::test_support::three_file_db()` 临时文件库。
3. `base_url` 写 `https://x.com` 等占位符时，确认代码在发送请求前直接返回，如 `test_special_scripts.rs:181` 的空 key 检查。否则换成本地地址。

## 拉起外部进程

`spawn()` 后直接回报成功会丢退出码和标准错误（含自动化授权被拒），每次调用残留一个僵尸进程，重复点击重复拉起。

1. 命令拉起外部进程并据此回报时，用 `output()` 等它结束；async 中放 `spawn_blocking` 或 `block_in_place`。非 0 退出码返回 `Err(stderr)`，前端走既有错误提示。确需常驻的子进程才 `spawn()`，并注明谁回收。
2. 把窗口带到前台的 AppleScript 必须带 `activate`。
3. 参数构造抽成纯函数，执行器做注入点，如 `session_resume_with` 的 `run`。测试断言参数，非 0 退出返回 `Err`，不真跑 osascript。触发按钮在命令返回前禁用。
4. 「点击能拉起」只能真机验证，列入人工验收。
5. 生成给用户复制粘贴的 shell 命令时，先取一条用户认可的完整样例。按样例写路径，注意 `'~'` 在单引号内不展开、`$HOME` 须在引号外。样例写进票面，单测逐字断言，并覆盖家目录内外、路径含空格或引号的情况。

## 测试写入真实主目录的检测

触碰 `HOME`、`CODEX_HOME`、配置目录的测试一律 `HomeGuard::new()` 隔离：临时目录作为唯一 `HOME`，通过 `ENV_LOCK` 与其它 HomeGuard 测试串行。测试内拉子进程时单独 `env("HOME", 独立 tempdir)`。共用进程级 `HOME` 的测试相互污染，表现为偶发失败，单跑不能作为修复证据，用 `--test-threads=4` 多轮复跑验证。

- 何时运行检测：改动 `test_support.rs` 或 `HomeGuard`、新增触碰文件系统的测试、怀疑有测试写真实 `HOME` 时。运行成本高，不挂在 `make lint`。
- 运行：
  ```sh
  node scripts/check-test-home-isolation.mjs                              # 全量
  node scripts/check-test-home-isolation.mjs -- -p aidog_db test_rw_pool  # 子集
  ```
  脚本把 `HOME` / `CODEX_HOME` / `CLAUDE_CONFIG_DIR` 指向临时目录，去掉代理变量后跑 cargo test；cargo 步骤取 `/tmp/aidog-cargo.lock`（node mkdir 轮询）。
- 结果判读（退出码 1 = 泄漏）：
  1. 临时 `HOME` 侧：cargo 跑完后 `.aidog`、`.codex`、`.claude`、`.pi` 出现文件即有测试漏隔离，按清单补守卫。只查点目录：工具链会往临时 `HOME` 写 `Library/Caches` 类缓存，全目录对比全是噪声。
  2. 真实 `~/.aidog` 侧：只抓硬编码绝对路径的泄漏；排除常驻进程的噪声（`logs/aidog.*.log` 整点轮转、`subagent-cap/<会话id>` 会话注册、用户新建分组的 `settings.<group>.json`，模式在脚本 `NOISE` 数组注释内）。
  退出码 2 = 无泄漏但 cargo test 失败，测试问题分开归因；0 = 通过。
- 只比新增文件不比 mtime：常驻进程持续改已有文件（db-wal/shm、日志追加），mtime 全是噪声。
