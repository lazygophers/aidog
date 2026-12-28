# 五库拆分：handle 路由与测试

## 路由表（真值源 `internal/db/db.go::DB`）

| 表 | handle |
|---|---|
| platform / group（platform.db） | `d.Platform` |
| proxy_log（log.db） | `d.Log` |
| 客户端统计 client_call / client_file_progress / client_session（client_usage.db） | `d.ClientUsage` |
| 脱敏记录（redaction.db） | `d.Redaction`（读写同一连接），见 `internal/db/redaction.go` |
| 其余（aidog.db 主库） | `d.Main` |

每个 handle 分 `Write`（单连接）与 `Read`（只读连接池），`Redaction` 除外。

## 规则

1. 改任何 SQL 的调用点，先按表对照上表选 handle。「函数在哪个文件」不构成依据：一个文件可能混用多个 handle。
2. 新增或改动拆分表（platform / group / proxy_log）的调用点，测试用 `db.OpenAll(t.TempDir())` 加 `Migrate` 建五个独立库文件（错路由当场 `no such table`），或真机跑通该路径。
3. 审计命令（列全部主库 handle 调用点，逐个人工核对查的表）：

   ```
   grep -rnE '\.Main\.(Read|Write)' internal --include='*.go'
   ```

## 错路由可以零报错

拆分表调用路由错误时，调用方可能吞掉错误，导致「UI 态永不持久化」等静默失效。因此新增或修改这类调用时，测试断言写入后重新打开库能读回数据，不能只断言不 panic。

## 脱敏记录的边界

`redaction.db` 含原文，保持独立加密库且不记录 SQL。调整备份、导出或数据库迁移时，检查整库复制路径，验证脱敏记录不会进入备份或导出；仅检查表级导出不足以覆盖整库复制。

占位符跨请求复用不等于代理可跨请求还原：还原前只取本次请求实际脱敏的映射，并在数据库事务中检查有效期和续期。修改还原或清理时，覆盖过期、并发清理和迟到续期，避免过期映射恢复有效。现有实现见 `internal/db/redaction.go`。

## 测试不得弹系统 GUI 窗

- **测试弹 GUI 窗 = 测试缺陷**，不是环境噪声：阻塞 CI/无头环境、并发测试在授权窗上排队、还可能把测试凭据写进用户真 keychain。涉及 keychain / 主密钥 / 系统凭据的新测试，必须走 env 注入或 TMPDIR key 文件，不触真系统服务。
- 主密钥读取顺序见 `internal/db/crypt.go::resolveMasterKey`：`go test` 下自动使用 TMPDIR 测试 key 文件；测试替换 `keychainGet`，不触真 keychain。管理员验证窗经 `internal/desktop/commands.go` 的 `adminVerify` 变量替换。给共享初始化路径加系统资源依赖时，先数一遍未替换的既有测试路径。
