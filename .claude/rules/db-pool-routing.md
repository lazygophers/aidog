# 五库拆分：handle 路由与测试

## 路由表（真值源 `internal/db/db.go::DB`）

| 表 | handle |
|---|---|
| platform / group（platform.db） | `d.Platform` |
| proxy_log（log.db） | `d.Log` |
| 客户端统计 client_call / client_file_progress / client_session（client_usage.db） | `d.ClientUsage` |
| 脱敏记录（redaction.db） | `d.Redaction`（读写同一连接），见 `internal/db/redaction.go` |
| 其余（aidog.db 主库） | `d.Main` |

每个 handle 是 `Store`：`Writer`（单连接，写）与 `Reader`（只读连接池，读）是该库文件自己的 ent 客户端，客户端里只有该文件的表，查错文件编译不通过。`Write` / `Read` 是底层 `*sql.DB`，只给 `internal/db` 用。脱敏记录的客户端是 `d.Masks`。

## 改表结构

1. 表定义只在 `internal/db/ent/<库>/schema/schema.go`。加一列 = 加一行字段，再跑 `go generate ./internal/db/ent`，生成的代码一并提交，不手改。
2. 新列必须有默认值或可为空；启动时自动补缺少的表、列、索引。改类型、删列、改名会让启动报错，须另写升级步骤。
3. `internal/db/migrate*.go` 只升级 0.1.0 到 0.1.22 的旧结构，新结构的改动不写在这里。改动它时跑 `TestMigrateReleasedVersions`（`testdata/released-schemas/` 每个已发布版本一份表结构）。背景见 `docs/adr/0019-ent-schemas.md`。

## ent 的易错处

- `UpdateNewValues()` 会把没设的列写回定义里的默认值；冲突更新时逐列写明要更新的列。
- 自增 id 的表用 `DoNothing()` 跳过冲突行时返回 `sql.ErrNoRows`，用 `db.Inserted` 判断是否写入；自定义主键的表不报告跳过，须在事务里先查。
- 数大表的行用 `Modify(db.Rows).Int(db.Bg)`；ent 的 `Count` 数的是 id，会把每行都读一遍。
- 索引按 `Indexes()` 里的顺序创建，SQLite 在两个索引看起来一样好时用最后创建的：新索引加在末尾，不调换已有顺序。
- `Contains` 会转义 `%` 和 `_`；`All()` 读全部列，日志表的正文列很大，列表查询用 `Select` 指定列。

## 规则

1. 写操作用 `Writer`，只读查询用 `Reader`。写完马上要读到结果时，在同一事务里读。
2. 新增或改动拆分表（platform / group / proxy_log）的调用点，测试用 `db.OpenAll(t.TempDir())` 加 `Migrate` 建五个独立库文件，或真机跑通该路径。
3. `internal/db` 以外不直接用 `database/sql`，读取其他程序数据库文件的代码除外；由 `internal/db` 的测试检查。

## 写入失败可以零报错

调用方可能吞掉写入错误，导致「UI 态永不持久化」等静默失效。因此新增或修改写入时，测试断言写入后重新打开库能读回数据，不能只断言不 panic。

## 脱敏记录的边界

`redaction.db` 含原文，保持独立加密库且不记录 SQL。调整备份、导出或数据库迁移时，检查整库复制路径，验证脱敏记录不会进入备份或导出；仅检查表级导出不足以覆盖整库复制。

占位符跨请求复用不等于代理可跨请求还原：还原前只取本次请求实际脱敏的映射，并在数据库事务中检查有效期和续期。修改还原或清理时，覆盖过期、并发清理和迟到续期，避免过期映射恢复有效。现有实现见 `internal/db/redaction.go`。

## 测试不得弹系统 GUI 窗

- **测试弹 GUI 窗 = 测试缺陷**，不是环境噪声：阻塞 CI/无头环境、并发测试在授权窗上排队、还可能把测试凭据写进用户真 keychain。涉及 keychain / 主密钥 / 系统凭据的新测试，必须走 env 注入或 TMPDIR key 文件，不触真系统服务。
- 主密钥读取顺序见 `internal/db/crypt.go::resolveMasterKey`：`go test` 下自动使用 TMPDIR 测试 key 文件；测试替换 `keychainGet`，不触真 keychain。管理员验证窗经 `internal/desktop/commands.go` 的 `adminVerify` 变量替换。给共享初始化路径加系统资源依赖时，先数一遍未替换的既有测试路径。
