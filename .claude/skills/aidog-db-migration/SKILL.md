---
name: aidog-db-migration
description: |
  给 aidog SQLite 数据库加 migration（schema 变更：加表/加列/数据回填）。固化项目范式：internal/db/migrate_*.go 里前向幂等、无 down/rollback、加列必带 DEFAULT、表结构只加不删不改名、一次性数据迁移用 migration_done 记账。触发词：加 migration、数据库迁移、加列、加表、改约束、UNIQUE 冲突、schema 变更。
when_to_use: 需要改 aidog SQLite schema（加表/加列）或做一次性数据回填时
---

# aidog DB Migration

代码位置以**文件与符号名**为准。

## 0. 认知纠偏（动手前必读）

1. **迁移是 Go 代码，不是 SQL 文件。** 按库分文件：`internal/db/migrate_main.go`（aidog.db）、`migrate_platform.go`（platform.db）、`migrate_log.go`（log.db）、`migrate_client.go`（client_usage.db），redaction.db 的建表语句在 `migrate.go` 的 `redactionSchema`。入口 `migrate.go::DB.Migrate`。
2. **每次启动都全部重跑。** 所有语句必须幂等；只有改数据的迁移用 `migration_done` 记账挡重复。
3. **前向单线，无 down/rollback。**
4. **表结构只加不删、不改名、不改已有列含义**（ADR 0018：保证可退回冻结版 v0.1.22）。需要突破时先定案。
5. **加列必带 `DEFAULT`。** 现有表加 `NOT NULL` 列不给缺省值，老行插不进。

## 1. 写法

- 加表：`CREATE TABLE IF NOT EXISTS` + `CREATE INDEX IF NOT EXISTS`，列全带 DEFAULT。
- 加列：`mconn.ensureColumn("<表>", "<列>", "<类型与缺省>")`。
- 一次性数据迁移：`mconn.runOnce` / `mconn.runOnceTx`，键取「日期-序号-名」，已发布的键禁改名、禁改内容，要修就加新迁移。
- GB 级表（如 proxy_log）的全表 UPDATE/DELETE 必须放进 `runOnce`，否则每次启动全表扫描。
- 给现存表加 UNIQUE 前，先处理会撞约束的软删行（`deleted_at` 非 0）。
- 迁移失败必须报错。只在前置列确实不存在时显式跳过，并补测试夹具；禁为让缺列的夹具通过而改成吞错。

## 2. 代码层同步

加列后同步：读写该表的 SQL 列清单、Go 结构体 JSON tag、生成的前端类型（`go run ./tools/tsgen -write`）、前端表单。handle 按表选（`.claude/rules/db-pool-routing.md`）。整库复制路径（备份、导出）核对新表是否应进入。

## 3. 验证

```bash
env -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u http_proxy -u https_proxy -u all_proxy go test -count=1 ./internal/db/
go vet ./cmd/... ./internal/... ./tools/...
```

- `internal/db/migrate_test.go` 覆盖空库建表（`TestMigrateFreshMatchesFrozenSchema` 与冻结版结构对照，新增表或列时同步调整对照）、冻结版样本库保数据、拒绝更早版本、首次启动备份。
- 新增迁移配测试：存量数据上执行两次，结果一致。
- 禁在用户的 `~/.aidog` 上试迁移；用 `t.TempDir()` 或隔离 `HOME`。

## 反例黑名单

1. 写 down/rollback。
2. 删列、改名、改已有列含义。
3. 加 `NOT NULL` 列不带 DEFAULT。
4. 用 `sed` 批量改 SQL 里的列名（同名字符串会被误伤）。
5. 改已发布的 `migration_done` 键或其内容。
6. 启动路径上无记账门控的大表 UPDATE/DELETE。
7. 只改迁移不改读写 SQL 与结构体。
