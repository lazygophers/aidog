# Go 版 vs 冻结版 Rust 转发性能复测

用途：票「转发整块性能复测」（ADR 0018 决策 5）。构建 Rust `v0.1.22` 与 Go `16a3d170c` 两个内核，各自隔离实例经本地假上游走真实转发路径，输出逐条比较。只出数字，不做停/不停裁决。

## 命令

```bash
bash /Users/luoxin/persons/lyxamour/aidog/scripts/perf/go-vs-rust/run.sh          # 完整复测（占满本机）
bash /Users/luoxin/persons/lyxamour/aidog/scripts/perf/go-vs-rust/run.sh --smoke  # 冒烟：不做 release 构建，每边 20 个请求
```

冒烟要求 `.worktrees/.target/debug/aidog-kernel` 已存在。

## 产物（`.tmp/go-24/`，冒烟在 `.tmp/go-24/smoke/`）

- `results.md` 逐条比较；`raw.jsonl` 每轮原始数据
- `run.log` 阶段时间戳与结尾 `RUN_DONE EXIT=n`；`logs/` 构建与内核日志
- `rust-src/`、`go-src/`、`gocache/`、`bin/` 导出源码与二进制

## 资源

预计约 55 分钟（Rust 单任务 release 构建参考 899 秒，实测段约 32 分钟），墙钟上限 3 小时（环境变量 `GO24_DEADLINE_S` 可改）。整机内存峰值估计不超过 6 GiB（未实测）。磁盘余量低于 10G 拒跑。

端口 19894 / 18904；内核在 `sandbox-exec` 里只能连回环；主密钥走 `AIDOG_DB_MASTER_KEY_FILE`，不碰系统钥匙串；隔离 HOME 在 `/tmp/aidog-perf-go24-*`，结束即删。依赖须已在本机缓存（`cargo --offline`、`GOPROXY=off`）。
