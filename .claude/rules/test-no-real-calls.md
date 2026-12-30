# 单元测试不调用外部服务

单元测试不调用 TTS 和任何外部服务：真实调用产生计费，网络等待拉长运行时间，外部行为变化造成偶发失败。语音与提示音播放经 `internal/notify/audio.go::runPlayer`（macOS 调系统 `say` / `afplay`），测试程序内（`testing.Testing()`）直接返回，不发声。

1. 测 TTS 只断言数据和分发，不直接调用 `runProcess`、`say` 或浏览器 SpeechSynthesis。
2. 测 HTTP 用本地假上游：
   - 配额脚本与通知 webhook：`httptest.NewServer` 起本地假上游（先例 `internal/quota/quota_test.go`、`internal/notify/notify_test.go::TestDispatchRulesAndChannels`）；
   - 内核压测假上游：`scripts/perf/mock_upstream.mjs`（见 perf-testing.md §2）；
   - 数据库：`db.OpenAll(t.TempDir())` 临时文件库。
3. `base_url` 写 `https://x.com` 等占位符时，确认代码在发送请求前直接返回。否则换成本地地址。

## 拉起外部进程

`cmd.Start()` 后直接回报成功会丢退出码和标准错误（含自动化授权被拒），不 `Wait` 还会残留僵尸进程，重复点击重复拉起。

1. 命令拉起外部进程并据此回报时，用 `cmd.Run()` / `cmd.Output()` 等它结束；非 0 退出码返回带 stderr 的错误，前端走既有错误提示。确需常驻的子进程才 `Start()`，并注明谁 `Wait` 回收。
2. 把窗口带到前台的 AppleScript 必须带 `activate`。
3. 参数构造抽成纯函数，执行器做注入点，如 `internal/rest2/session.go::osascriptArgs` 与 `Osascript` 变量。测试断言参数，非 0 退出返回错误，不真跑 osascript。触发按钮在命令返回前禁用。
4. 「点击能拉起」只能真机验证，列入人工验收。
5. 生成给用户复制粘贴的 shell 命令时，先取一条用户认可的完整样例。按样例写路径，注意 `'~'` 在单引号内不展开、`$HOME` 须在引号外。样例写进票面，单测逐字断言，并覆盖家目录内外、路径含空格或引号的情况。

## 测试隔离主目录

触碰 `HOME`、`CODEX_HOME`、配置目录的测试一律 `t.Setenv("HOME", t.TempDir())`（`CODEX_HOME`、`CLAUDE_CONFIG_DIR` 同理）。`t.Setenv` 的测试不能用 `t.Parallel`，同一包内因此串行。测试内拉子进程时给 `cmd.Env` 单独设 `HOME`。偶发失败的单跑通过不能作为修复证据，用 `go test -count=4` 多轮复跑验证。
