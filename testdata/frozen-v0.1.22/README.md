# 冻结版 v0.1.22 数据样本

用冻结版 Rust 内核（commit 8937fa64a 构建，与 v0.1.22 的 Rust 代码只差版本号）生成的真实加密库，供 Go 打开、迁移、退回测试使用（spec「测试接缝 3」）。

## 目录

| 目录 | db-cipher.json | 用途 |
|---|---|---|
| `default/` | `{"page_size":16384,"hmac_off":true}`（内核缺省） | 老用户的常规库 |
| `page4096-hmac/` | `{"page_size":4096,"hmac_off":false}` | 用户改过加密参数的变体 |

每个目录含：`aidog.db`、`platform.db`、`log.db`、`client_usage.db`、`redaction.db`、`master-key.bin`（32 字节，即内核的 master.key；改名因为仓库 .gitignore 忽略 `*.key`）、`db-cipher.json`。

- `redaction.db` 永远是 SQLCipher 默认参数（页 4096、HMAC 开）：Rust 只对它执行 `PRAGMA key`，不读 `db-cipher.json`。
- 内核收到 SIGTERM 时不关库，`-wal` 里还有数据；生成工具停进程后用 `internal/db.Open` 对每个库执行 `PRAGMA wal_checkpoint(TRUNCATE)`，样本因此是单文件。页布局与加密仍是 Rust 写的。
- `master-key.bin` 是隔离环境里内核自动生成的**测试用假密钥**，与任何真实 `~/.aidog`、系统钥匙串无关。库内所有 API key、环境变量值也是假值（`sk-fixture-fake-*`、`fake-token-123` 等）。

## 里面灌了什么

经 `/api/rpc` 灌入：

- 3 个平台：`fx-openai`、`fx-anthropic`、`fx-openai-backup`（各带假 api_key，上游指向本地假上游）。
- 3 个分组：`fx-conv`（anthropic 入、openai 上游，协议转换，带模型映射 `claude-fx`→`mock-gpt-mapped`）、`fx-pass`（anthropic 透传）、`fx-multi`（两平台 failover）。
- 1 条用户中间件规则 `fx-rule`（正则脱敏 `FIXTURE-SECRET-\d+`），内置规则由内核迁移自带。
- 2 个 MCP 服务器：`fx-mcp`（stdio，带 env `FIXTURE_TOKEN`）、`fx-mcp-http`（带 Authorization 头）。
- proxy_log 设置：用户请求与上游请求原始信息全开。
- 11 条 proxy_log 行：`testdata/blackbox/requests/` 的 12 个请求经假上游真实转发（非流式 / 流式 / 透传 / 协议转换 / 模型映射 / failover / 工具 / 未知分组 404 / 模型列表）。其中两个约 24KB 请求体（含会被中间件脱敏的内容）超过 4096 字节，写入时被 zstd 压缩（测试断言 `request_body` 里有 `28 B5 2F FD` 帧头）。
- redaction.db 有脱敏占位符记录。

## 重新生成

生成工具已随 Rust 冻结版一起删除，样本不再重新生成；需要时从 git 历史取回 `tools/parity/fixturegen`。
