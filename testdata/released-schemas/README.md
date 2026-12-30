# 已发布版本的数据库结构

`v0.1.X.sql` 是该版本首次启动后的表和索引，从对应 git tag 的建表与升级语句按执行顺序得到，按数据库文件分段（`-- aidog.db`）。0.1.9 之前只有 `aidog.db`。

`rows.json` 是写入这些表的示例数据，密钥都是假值；某个版本没有的表和列会跳过。

使用者：`internal/db/migrate_released_test.go::TestMigrateReleasedVersions`。结构是历史事实，不随新版本修改。
