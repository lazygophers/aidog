# 在 sandbox-exec 中运行 Go 检查

并发参数和超时处理见 `perf-testing.md` §0。

## 验证沙箱配置

先用脚本验证四件事，全部通过再运行 `go test` 或 `go vet`：能连接回环地址，外网连接返回 `EPERM`，写入真实 `HOME` 返回 `EPERM`，能写入隔离的 `HOME` 和临时目录。修改沙箱配置后复查。回环与外网两项验证齐全前，使用完全禁网的配置。

## 可写目录

- 允许写入 `go env GOCACHE` 指向的目录、`.tmp/<任务名>/`、`src/services/api/types/generated`（`go run ./tools/tsgen -write`）、`/dev/null`、`/private/var/folders`（编译中间文件与测试临时文件）。
- 显式拒绝写真实的 `~/.aidog` 整个目录。对真实 `HOME` 下的其余路径使用 `deny default`。

## PATH 与工具链

- 沙箱或离线运行时，`PATH` 用 `$(go env GOROOT)/bin:/usr/bin:/bin:/usr/sbin:/sbin`，并设置 `MISE_EXEC_AUTO_INSTALL=0`、`GOTOOLCHAIN=local`、`GOPROXY=off`。测试工具和脚本用绝对路径调用外部命令，例如 `/usr/bin/python3`，避免命中 mise 的命令转发程序并触发联网安装。
- 将 Go 检查命令写入脚本再执行。直接调用可能被钩子改写成 `mise exec`，在沙箱内返回 `EPERM`。

## 沙箱限制

- `/bin/ps` 和 `osascript` 等 Apple 受限程序在沙箱内执行会返回 `EPERM`。把依赖它们的超时监控放在沙箱外，按监控程序、`taskpolicy`、`sandbox-exec`、go 的顺序启动。
- 配置须含 `(allow mach-lookup)`，供 FSEvents 监听与 TLS 握手使用。外网仍由 `deny network*` 阻断。
- 全量检查首次非零退出时，先按写入路径、受限程序、系统服务或断言语义核对。缺沙箱权限时修配置再运行。记录由沙箱本身引起的失败。
