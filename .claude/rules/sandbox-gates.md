# 在 sandbox-exec 中运行 Rust 检查

构建任务数和超时处理见 `perf-testing.md` §0。

## 验证沙箱配置

先用脚本验证四件事，全部通过再运行 `cargo test` 或 `cargo clippy`：能连接回环地址，外网连接返回 `EPERM`，写入真实 `HOME` 返回 `EPERM`，能写入隔离的 `HOME` 和临时目录。修改沙箱配置后复查。回环与外网两项验证齐全前，使用完全禁网的配置。

## 可写目录

- 允许写入 `src-tauri/target`、`.tmp/<任务名>/`、`src/services/api/types/generated`（`export_bindings` 测试）、`/dev/null`（构建脚本执行 Git）、`/private/var/folders`（测试临时文件）、`~/.cargo`（依赖缓存锁）。
- 运行前执行 `mkdir -p src-tauri/target`，因为 Cargo 首次创建目录时会使用随机的同级临时目录，超出可写范围。
- 显式拒绝写真实的 `~/.aidog` 整个目录。对真实 `HOME` 下的其余路径使用 `deny default`。

## PATH 与工具链

- 沙箱或离线运行 Cargo 时，使用 `~/.rustup/toolchains/<版本>/bin:/usr/bin:/bin:/usr/sbin:/sbin` 并设置 `MISE_EXEC_AUTO_INSTALL=0`。测试工具和脚本用绝对路径调用外部命令，例如 `/usr/bin/python3`，避免命中 mise 的命令转发程序并触发联网安装。
- 如果 CMake 缓存指向 mise 的程序（如 `~/.local/share/mise/shims/gmake`），清对应包的 `target/debug/build/<pkg>` 后重新检测。构建脚本需要 CMake 时，在 `PATH` 加 `/usr/local/RemoteDevelopmentToolkit/bin`。增量设置环境变量，保留运行凭据和工具路径。
- 将 Cargo 检查命令写入脚本再执行。直接调用可能被钩子改写成 `mise exec`，导致写 `~/.rustup` 时返回 `EPERM`。

## 沙箱限制

- `/bin/ps` 和 `osascript` 等 Apple 受限程序在沙箱内执行会返回 `EPERM`。把依赖它们的超时监控放在沙箱外，按监控程序、`taskpolicy`、`sandbox-exec`、Cargo 的顺序启动。
- 配置须含 `(allow mach-lookup)`，供 FSEvents 监听与 TLS 握手使用。外网仍由 `deny network*` 阻断。
- 已知受限测试有 `proc_starts_batch_real_ps`、`ca::tests::osacompile_*`、`transport_retryable_connect_yes_timeout_no`。最后一项要求连接超时，沙箱会立即返回 `EPERM`。名单内测试在沙箱内失败属预期：沙箱外单跑一次定性（EXIT=0 即按既有受限结论收），不归因本轮改动、不为此修沙箱配置。
- 全量检查首次非零退出时，先按写入路径、受限程序、系统服务或断言语义核对。缺沙箱权限时修配置再运行。记录由沙箱本身引起的失败。
