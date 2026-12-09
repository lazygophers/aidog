use crate::schema::*;
use rusqlite::{Connection, Result as SqlResult};

/// Migrations 20260727-01..11（原 001–020）。日期戳批次 + 库内序号,
/// 三个库 (main/proxy_log/platform) 各自独立编号空间。自 init_tables 拆出（纯结构搬移）。
pub fn run_migrations_early(conn: &Connection) -> SqlResult<()> {
    // Migration 20260727-01 (原 001): 基础 schema（setting）。
    // platform / "group" / group_platform CREATE 迁出 → run_migrations_platform_early（落 platform.db）。
    // proxy_log 建表迁出 → run_migrations_proxy_log_early（落 log.db）。
    conn.execute_batch(
                    r#"-- AiDog Schema (v2 — singular table names, uint64 PKs, ms timestamps, soft delete, no NULL)
-- config-db-split: platform / "group" / group_platform CREATE 迁出 → run_migrations_platform_early（落 platform.db）。
-- 主库仅留 setting（+ middleware_rule 20260727-05 / mcp_server 20260727-11 /
-- model_entry + platform_preset 20260826-01，见后续 migration）。

PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS setting (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    scope      TEXT NOT NULL DEFAULT '',
    key        TEXT NOT NULL DEFAULT '',
    value      TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    deleted_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE(scope, key)
);
"#,
                )?;
    // Migration 20260727-02 (原 002): proxy_log 索引已迁至 run_migrations_proxy_log_early（落 log.db）。
    // Migration 20260727-03 (原 003): 模型价格表 model_price —— **建表语句随票 T6 移除**。
    // 该表已被 model_entry 取代（20260826-01 建表，20260826-03 DROP 旧表）。
    // 新库直接不建，老库照旧走 20260826-03 的 DROP；建了再删纯属空转。
    // 后续针对 model_price 的 ALTER（20260727-12）/ DROP INDEX（20260727-14）
    // 是 `let _ =` / `IF EXISTS`，新库无表也不报错。
    // Migration 20260727-04 (原 004–012): platform / "group" 的 ALTER 与 012 kimi endpoint 修正
    // → run_migrations_platform_early / run_migrations_platform_late（落 platform.db）。
    // Migration 20260727-05 (原 013): 中间件规则表基座。20260824-02（票 01 统一引擎）
    // 重写为新模型：conditions/actions/applies_to JSON 列 + failed 标记；
    // 存量旧 8 类列由 run_migrations_late 20260824-02 翻译迁移。
    conn.execute_batch(
                    "CREATE TABLE IF NOT EXISTS middleware_rule (
                       id           INTEGER PRIMARY KEY AUTOINCREMENT,
                       name         TEXT NOT NULL,
                       description  TEXT NOT NULL DEFAULT '',
                       conditions   TEXT NOT NULL DEFAULT '',
                       actions      TEXT NOT NULL DEFAULT '[]',
                       applies_to   TEXT NOT NULL DEFAULT '{}',
                       priority     INTEGER NOT NULL DEFAULT 0,
                       enabled      INTEGER NOT NULL DEFAULT 1,
                       is_builtin   INTEGER NOT NULL DEFAULT 0,
                       failed       INTEGER NOT NULL DEFAULT 0,
                       user_modified INTEGER NOT NULL DEFAULT 0,
                       created_at   INTEGER NOT NULL,
                       updated_at   INTEGER NOT NULL
                     );
                     CREATE INDEX IF NOT EXISTS idx_mw_rule_lookup ON middleware_rule(enabled, priority);",
                )?;
    // Migration 20260727-06 (原 014): proxy_log blocked_by/blocked_reason → run_migrations_proxy_log_early
    // Migration 20260727-07 (原 015): 内置预设中间件规则 seed（C4）。
    // is_builtin=1 默认 enabled；幂等——按 (name, is_builtin=1) 唯一判定，已存在跳过（尊重用户禁用状态，不重新启用）。
    // user_modified 列（20261111-01，内置规则用户可配置）：存量库先补列再 seed，
    // 新库 CREATE 已含（ALTER 报错忽略，let _ idiom）。
    let _ = conn.execute(
        "ALTER TABLE middleware_rule ADD COLUMN user_modified INTEGER NOT NULL DEFAULT 0",
        [],
    );
    seed_builtin_middleware_rules(conn)?;
    // Migration 20260727-08 (原 016): Platform 级熔断配置列 → run_migrations_platform_late（platform 表已迁 platform.db）
    // Migration 20260727-09 (原 017/018): notification 表 → run_migrations_proxy_log_early（落 log.db）
    // Migration 20260727-10 (原 019): idx_proxy_log_stats → run_migrations_proxy_log_early
    // Migration 20260727-11 (原 020): MCP 管理模块。集中存 MCP server 配置 + per-agent 启用态。
    // enabled_agents = 逗号分隔 agent slug（claude-code/codex）。
    // env_json/headers_json 含敏感值（token/key/secret），前端展示经 mcp.rs::mask_env 脱敏。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS mcp_server (
                       id             INTEGER PRIMARY KEY AUTOINCREMENT,
                       name           TEXT NOT NULL UNIQUE,
                       transport      TEXT NOT NULL DEFAULT 'stdio',
                       command        TEXT NOT NULL DEFAULT '',
                       args_json      TEXT NOT NULL DEFAULT '[]',
                       env_json       TEXT NOT NULL DEFAULT '{}',
                       url            TEXT NOT NULL DEFAULT '',
                       headers_json   TEXT NOT NULL DEFAULT '{}',
                       enabled_agents TEXT NOT NULL DEFAULT '',
                       created_at     INTEGER NOT NULL,
                       updated_at     INTEGER NOT NULL
                     );",
    )?;
    // Migration 20261128-01（UI 数据源 T0c）：mcp_server 加 description（服务器描述，缺省空串）。
    // ALTER 重复执行报 duplicate column 被吞，幂等。
    let _ = conn.execute(
        "ALTER TABLE mcp_server ADD COLUMN description TEXT NOT NULL DEFAULT ''",
        [],
    );
    Ok(())
}

/// proxy_log 表的 early migrations（log.db 内序 20260727-01..09，原 001/002/008/010/011/014/017-019）。
///
/// 拆库后这些 DDL 跑在 log.db 写连接（`call_proxy_log_traced`），主库不再建 proxy_log 表。
/// migration 内容与原 run_migrations_early 中的 proxy_log 语句一一对应，幂等 idiom 不变
/// （CREATE IF NOT EXISTS / `let _ =` 吞 dup）。
///
/// 注：stats_agg_hourly 原落 log.db（已迁回主库 run_migrations_late 20260727-16），
/// log.db 现仅承载 proxy_log + notification。
pub fn run_migrations_proxy_log_early(conn: &Connection) -> SqlResult<()> {
    // Migration 20260727-01 (原 001): proxy_log 建表。
    conn.execute_batch(
        r#"-- proxy_log PK 用无连字符 uuid（请求 ID），R7 uint64 主键规则的明示例外（R8）
CREATE TABLE IF NOT EXISTS proxy_log (
    id                        TEXT PRIMARY KEY,
    group_name                TEXT NOT NULL DEFAULT '',
    model                     TEXT NOT NULL DEFAULT '',
    actual_model              TEXT NOT NULL DEFAULT '',
    source_protocol           TEXT NOT NULL DEFAULT '',
    target_protocol           TEXT NOT NULL DEFAULT '',
    platform_id               INTEGER NOT NULL DEFAULT 0,
    request_headers           TEXT NOT NULL DEFAULT '{}',
    request_body              TEXT NOT NULL DEFAULT '',
    upstream_request_headers  TEXT NOT NULL DEFAULT '',
    upstream_request_body     TEXT NOT NULL DEFAULT '',
    response_body             TEXT NOT NULL DEFAULT '',
    request_url               TEXT NOT NULL DEFAULT '',
    upstream_request_url      TEXT NOT NULL DEFAULT '',
    upstream_response_headers TEXT NOT NULL DEFAULT '',
    upstream_status_code      INTEGER NOT NULL DEFAULT 0,
    user_response_headers     TEXT NOT NULL DEFAULT '',
    user_response_body        TEXT NOT NULL DEFAULT '',
    status_code               INTEGER NOT NULL DEFAULT 0,
    duration_ms               INTEGER NOT NULL DEFAULT 0,
    input_tokens              INTEGER NOT NULL DEFAULT 0,
    output_tokens             INTEGER NOT NULL DEFAULT 0,
    cache_tokens              INTEGER NOT NULL DEFAULT 0,
    created_at                INTEGER NOT NULL DEFAULT 0,
    updated_at                INTEGER NOT NULL DEFAULT 0,
    deleted_at                INTEGER NOT NULL DEFAULT 0
);
"#,
    )?;
    // Migration 20260727-02 (原 002): proxy_log model 索引。
    conn.execute_batch(
        r#"CREATE INDEX IF NOT EXISTS idx_proxy_log_model
    ON proxy_log(model) WHERE deleted_at = 0;

CREATE INDEX IF NOT EXISTS idx_proxy_log_actual_model
    ON proxy_log(actual_model) WHERE deleted_at = 0;
"#,
    )?;
    // Migration 20260727-03 (原 008): proxy_log 预估花费列。
    let _ = conn.execute(
        "ALTER TABLE proxy_log ADD COLUMN est_cost REAL NOT NULL DEFAULT 0",
        [],
    );
    // Migration 20260727-04 (原 010): proxy_log 流式标记列。
    let _ = conn.execute(
        "ALTER TABLE proxy_log ADD COLUMN is_stream INTEGER NOT NULL DEFAULT 0",
        [],
    );
    // Migration 20260727-05 (原 011): proxy_log 每次尝试快照 + 重试次数。
    let _ = conn.execute(
        "ALTER TABLE proxy_log ADD COLUMN attempts TEXT NOT NULL DEFAULT '[]'",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE proxy_log ADD COLUMN retry_count INTEGER NOT NULL DEFAULT 0",
        [],
    );
    // Migration 20260727-06 (原 014): proxy_log 中间件拦截审计列。
    let _ = conn.execute(
        "ALTER TABLE proxy_log ADD COLUMN blocked_by TEXT NOT NULL DEFAULT ''",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE proxy_log ADD COLUMN blocked_reason TEXT NOT NULL DEFAULT ''",
        [],
    );
    // Migration 20260727-07 (原 019): usage stats 覆盖索引。
    let _ = conn.execute(
                    "CREATE INDEX IF NOT EXISTS idx_proxy_log_stats \
                     ON proxy_log(created_at, est_cost, input_tokens, output_tokens, cache_tokens, status_code) \
                     WHERE deleted_at = 0",
                    [],
                );
    // Migration 20261026-01: notification_delivery 表（通知体系票 03——外部渠道投递记录，
    // 每通知每渠道 成功/失败/耗时 终态一条；与 notification 表同库 log.db）。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS notification_delivery (
                       id          INTEGER PRIMARY KEY AUTOINCREMENT,
                       action_key  TEXT NOT NULL,
                       channel     TEXT NOT NULL,
                       status      TEXT NOT NULL,
                       error       TEXT NOT NULL DEFAULT '',
                       duration_ms INTEGER NOT NULL DEFAULT 0,
                       created_at  INTEGER NOT NULL
                     );
         CREATE INDEX IF NOT EXISTS idx_notif_delivery_action
                     ON notification_delivery(action_key, created_at DESC);",
    )?;
    // Migration 20260727-08 (原 017): notification 表（从主库迁入 log.db）。
    // notify(type) → InboxOnly/PopupOnly/Full 落库一行；前端通知中心 list/clear 消费。
    // 设置（NotificationSettings）走 settings KV scope=notification（主库），不在此表。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS notification (
                       id          INTEGER PRIMARY KEY AUTOINCREMENT,
                       notif_type  TEXT NOT NULL,
                       title       TEXT NOT NULL DEFAULT '',
                       body        TEXT NOT NULL DEFAULT '',
                       created_at  INTEGER NOT NULL
                     );",
    )?;
    // Migration 20260727-09 (原 018): 去 read 列 + idx_notif_read 索引（通知完成即结束，无已读未读）。
    // 旧装库（017 建表含 read）走 DROP；新装无 read 列，DROP COLUMN 报错被吞。
    let _ = conn.execute("DROP INDEX IF EXISTS idx_notif_read", []);
    let _ = conn.execute("ALTER TABLE notification DROP COLUMN read", []);
    // Migration 20261026-02（票 04）：notification 加 source/severity/vars_json/action_key
    // （收件箱筛选 + 来源跳转 + 投递记录关联）。旧行缺列 → 读取层 unwrap_or_default 回落。
    let _ = conn.execute(
        "ALTER TABLE notification ADD COLUMN source TEXT NOT NULL DEFAULT 'hook'",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE notification ADD COLUMN severity TEXT NOT NULL DEFAULT 'info'",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE notification ADD COLUMN vars_json TEXT NOT NULL DEFAULT '{}'",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE notification ADD COLUMN action_key TEXT NOT NULL DEFAULT ''",
        [],
    );
    // Migration 20261122-02（UI 数据源 T0b）：notification 加 read_at（已读时刻，NULL = 未读）。
    // 旧行默认未读；ALTER 重复执行报 duplicate column 被吞，幂等。
    let _ = conn.execute("ALTER TABLE notification ADD COLUMN read_at INTEGER", []);
    // Migration 20261105-01（API 票 03）：api_call_log 表（管理接口调用记录，log.db）。
    // 只存元数据（命令名 / 状态 / 耗时 / UA / 来源），不存请求与响应正文；保留 7 天
    // （run_retention_cleanup 链清理）。created_at 毫秒 Unix。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS api_call_log (
                       id          INTEGER PRIMARY KEY AUTOINCREMENT,
                       created_at  INTEGER NOT NULL DEFAULT 0,
                       command     TEXT NOT NULL DEFAULT '',
                       status_code INTEGER NOT NULL DEFAULT 0,
                       success     INTEGER NOT NULL DEFAULT 0,
                       duration_ms INTEGER NOT NULL DEFAULT 0,
                       user_agent  TEXT NOT NULL DEFAULT '',
                       source      TEXT NOT NULL DEFAULT 'third_party'
                     );
         CREATE INDEX IF NOT EXISTS idx_api_call_log_created ON api_call_log(created_at);",
    )?;
    // Migration 20261110-10（网关-网页搜索 票 03）：tool_log 表（工具执行日志，log.db）。
    // 网关代执行 / HTTP MCP 每次工具调用一行；query / result 受 log_user_request 控制（关时写空串）。
    // created_at 毫秒 Unix；engines 为各引擎明细 JSON。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS tool_log (
                       id           INTEGER PRIMARY KEY AUTOINCREMENT,
                       created_at   INTEGER NOT NULL DEFAULT 0,
                       tool         TEXT NOT NULL DEFAULT '',
                       trigger      TEXT NOT NULL DEFAULT '',
                       group_name   TEXT NOT NULL DEFAULT '',
                       platform     TEXT NOT NULL DEFAULT '',
                       query        TEXT NOT NULL DEFAULT '',
                       result_count INTEGER NOT NULL DEFAULT 0,
                       engines      TEXT NOT NULL DEFAULT '[]',
                       duration_ms  INTEGER NOT NULL DEFAULT 0,
                       success      INTEGER NOT NULL DEFAULT 0,
                       error        TEXT NOT NULL DEFAULT '',
                       result       TEXT NOT NULL DEFAULT ''
                     );
         CREATE INDEX IF NOT EXISTS idx_tool_log_created ON tool_log(created_at);",
    )?;
    Ok(())
}

/// platform.db 的 early migrations：建 platform / "group" / group_platform 三表（platform.db 库内序 20260727-00，建库 baseline）。
///
/// config-db-split：从原 `run_migrations_early` 抽出（CREATE 语句原样搬移，幂等 idiom 不变）。
/// 由 `Db::init_tables` Phase 3 在 `call_platform_traced` 闭包内调用。内存库 fallback 下
/// platform handle = 主内存连接 clone，三表落在同一物理库，行为与拆库前一致。
///
/// 三表 schema 与原 `run_migrations_early` Migration 20260727-01（原 001）完全一致（含 enabled / sort_order /
/// status / max_retries / manual_budgets 等列 —— 对齐旧库经 004–016 ALTER 后的终态，省去
/// platform_late 的 30+ 条 `let _ = ALTER` 幂等重试）。
pub fn run_migrations_platform_early(conn: &Connection) -> SqlResult<()> {
    conn.execute_batch(
        r#"PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS platform (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    name             TEXT NOT NULL DEFAULT '',
    platform_type    TEXT NOT NULL DEFAULT '',
    base_url         TEXT NOT NULL DEFAULT '',
    api_key          TEXT NOT NULL DEFAULT '',
    extra            TEXT NOT NULL DEFAULT '',
    models           TEXT NOT NULL DEFAULT '{}',
    available_models TEXT NOT NULL DEFAULT '[]',
    endpoints        TEXT NOT NULL DEFAULT '[]',
    enabled          INTEGER NOT NULL DEFAULT 1,
    est_balance_remaining REAL NOT NULL DEFAULT 0,
    est_coding_plan       TEXT NOT NULL DEFAULT '',
    rate_limit            TEXT NOT NULL DEFAULT '',
    last_real_query_at    INTEGER NOT NULL DEFAULT 0,
    estimate_count        INTEGER NOT NULL DEFAULT 0,
    show_in_tray          INTEGER NOT NULL DEFAULT 0,
    tray_display          TEXT NOT NULL DEFAULT 'balance',
    created_at       INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL DEFAULT 0,
    deleted_at       INTEGER NOT NULL DEFAULT 0,
    sort_order       INTEGER NOT NULL DEFAULT 0,
    manual_budgets   TEXT NOT NULL DEFAULT '[]',
    status           TEXT NOT NULL DEFAULT 'enabled',
    auto_disabled_until     INTEGER NOT NULL DEFAULT 0,
    auto_disable_strikes    INTEGER NOT NULL DEFAULT 0,
    breaker_failure_threshold INTEGER NOT NULL DEFAULT 0,
    breaker_open_secs         INTEGER NOT NULL DEFAULT 0,
    breaker_half_open_max     INTEGER NOT NULL DEFAULT 0,
    auto_group       INTEGER NOT NULL DEFAULT 1,
    expires_at       INTEGER NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT '',
    last_error_at    INTEGER NOT NULL DEFAULT 0,
    quota_script     TEXT NOT NULL DEFAULT '',
    quota_source     TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS "group" (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    name                 TEXT NOT NULL DEFAULT '',
    group_key            TEXT NOT NULL DEFAULT '',
    routing_mode         TEXT NOT NULL DEFAULT '',
    auto_from_platform   TEXT NOT NULL DEFAULT '',
    source_protocol      TEXT NOT NULL DEFAULT 'anthropic',
    model_mappings       TEXT NOT NULL DEFAULT '[]',
    request_timeout_secs INTEGER NOT NULL DEFAULT 0,
    connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL DEFAULT 0,
    updated_at           INTEGER NOT NULL DEFAULT 0,
    deleted_at           INTEGER NOT NULL DEFAULT 0,
    sort_order           INTEGER NOT NULL DEFAULT 0,
    max_retries          INTEGER NOT NULL DEFAULT 10,
    is_default           INTEGER NOT NULL DEFAULT 0,
    env_vars             TEXT NOT NULL DEFAULT '[]',
    extra                TEXT NOT NULL DEFAULT '',
    UNIQUE(name),
    UNIQUE(group_key)
);

CREATE TABLE IF NOT EXISTS group_platform (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id       INTEGER NOT NULL DEFAULT 0,
    platform_id    INTEGER NOT NULL DEFAULT 0,
    priority       INTEGER NOT NULL DEFAULT 0,
    weight         INTEGER NOT NULL DEFAULT 1,
    level_priority INTEGER NOT NULL DEFAULT 5,
    created_at     INTEGER NOT NULL DEFAULT 0,
    updated_at     INTEGER NOT NULL DEFAULT 0,
    deleted_at     INTEGER NOT NULL DEFAULT 0,
    UNIQUE(group_id, platform_id)
);
"#,
    )?;
    Ok(())
}
