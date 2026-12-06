use crate::helpers::*;
use crate::models::*;
use crate::{STATS_AGG_HOURLY_SQL, load_auto_from_map, now};
use rusqlite::{Connection, Result as SqlResult, params};
use std::collections::HashMap;

/// Migrations 20260727-12..18（原 021–052, 日期戳脱锚）。
/// 自 init_tables 拆出。编号格式 `YYYYMMDD-NN`：日期戳批次 + 库内序号（main 库独立空间）。
pub fn run_migrations_late(
    conn: &Connection,
    backfill: crate::schema::BackfillFn,
) -> SqlResult<()> {
    // Migration 20260727-12 (原 021): model_price 加模型信息列（max_tokens / context_window）。
    // 列为索引快速读取（出站裁剪、列表展示）；price_data JSON 仍存完整原始数据。
    // NULL = 未知/无限制。源自旧 008_model_info_columns（已内联为下方 ALTER）。
    let _ = conn.execute(
        "ALTER TABLE model_price ADD COLUMN max_input_tokens INTEGER",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE model_price ADD COLUMN max_output_tokens INTEGER",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE model_price ADD COLUMN context_window INTEGER",
        [],
    );
    // Migration 原编号 022–048 (platform.db 内重编为 20260727-02..16): platform / "group" / group_platform
    // 的 ALTER / 数据回填 / 045 建表 / 046 CPA 清理 / 048 quota →
    // run_migrations_platform_late（落 platform.db）。主库零 platform/group DDL。
    // Migration 20260727-13 (原 030): 「Claude Code / Codex 联动」重命名为通用「AI 编程工具」。
    // 把旧 settings key cc_codex_settings 迁到 coding_tools_settings，保留老用户两开关状态
    // （apply_to_claude_plugin / skip_claude_onboarding），避免重命名后开关回到默认关。
    // 幂等：仅当存在旧 key 时 UPDATE 改名；新库无旧 key 时空操作。
    let _ = conn.execute(
                    "UPDATE settings SET key='coding_tools_settings' WHERE scope='global' AND key='cc_codex_settings'",
                    [],
                );

    // Migration 原编号 031 ① (log.db 内重编为 20260727-12): idx_proxy_log_group_key_stats → run_migrations_proxy_log_late
    // Migration 原编号 031 ② (log.db 内重编为 20260727-19): notification 时间索引 → run_migrations_proxy_log_late（log.db）
    // Migration 原编号 032: stats_agg_hourly 建表 + 回填 → 已迁回本函数 Migration 20260727-16（落主库）
    // Migration 原编号 033 (log.db 内重编为 20260727-14): proxy_log.is_final DROP → run_migrations_proxy_log_late
    // Migration 原编号 034 (log.db 内重编为 20260727-15): proxy_log 索引精简 → run_migrations_proxy_log_late
    // Migration 20260727-14 (原 035): 删冗余索引（proxy_log/stats_agg 相关 → proxy_log_late；idx_model_price_name 留主库）。
    let _ = conn.execute("DROP INDEX IF EXISTS idx_model_price_name", []);
    tracing::info!(
        "migration 20260727-14 (原 035): dropped redundant indexes (proxy_log/stats_agg部分在proxy_log_late)"
    );

    // Migration 原编号 040–042 已移除：旧 mitm_ca / mitm_whitelist 两表数据迁 setting（scope=mitm）
    // + DROP 两表。新库不再建两表，MITM 配置复用 setting 的 get_setting/set_setting + 缓存机制。
    // 详见 migration 20260727-15（原 043）（migrate_mitm_legacy_tables_to_setting）。
    // 注意：migrate_mitm_legacy_tables_to_setting 内部 SELECT platform.base_url 提取 host
    // 入默认白名单 —— config-db-split 后 platform 表在 platform.db（主库无此表），
    // SELECT 失败被 `if let Ok` 吞，entries 仅含 37 条 Clash 默认规则，无平台 host。
    // 仅影响首启新装（无 platform 数据可提取）；老库首迁 Phase 1 时主库仍有 platform 表，host 正常。
    migrate_mitm_legacy_tables_to_setting(conn);

    // Migration 20260727-16 (原 051): stats_agg_hourly DDL 迁回主库（原落 log.db，
    // 拆库后 retention/VACUUM 误伤 + backup 归属错位 + 语义归属主库）。
    // CREATE IF NOT EXISTS 幂等：pre-split 老装用户主库已有 stats_agg_hourly
    // （原 Mig 050 不再 DROP 此表）→ 沿用；fresh install 空表。
    //
    // 回填前置：主库需有 legacy proxy_log（pre-split 升级路径，原 Mig 050 DROP 之前的
    // 存量行）。fresh install 主库从未有 proxy_log（Phase 2 log.db 才建）→ 跳过回填
    // （无存量可回填，stats_agg 留空正确）。post-split 升级（旧 Mig 050 已 DROP 主库
    // 两表）：主库空 stats_agg + 无 proxy_log → CREATE 空表 + 跳过；log.db 残留
    // stats_agg 数据由 s2 跨库搬迁恢复。
    //
    // 排序约束：必须先于 DROP legacy proxy_log 的 20260727-18（原 050）执行（050 DROP legacy proxy_log 后回填无源）。
    // 迁移编号 20260727-16 仍为 20260727-18 的前一序号（日期戳批次内源序 vs 编号分离）。
    conn.execute_batch(STATS_AGG_HOURLY_SQL)?;
    let has_legacy_proxy_log = conn
        .prepare("PRAGMA table_info(proxy_log)")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .next()
        .is_some();
    if has_legacy_proxy_log {
        let auto_map = load_auto_from_map(conn)?;
        backfill(conn, &auto_map)?;
    }

    // Migration 20260727-17 (原 052): log.db 残留 stats_agg_hourly 跨库搬迁到主库。
    // post-split 升级路径：旧版 stats_agg_hourly 落 log.db（原 032），s1 把 DDL 迁回
    // 主库 20260727-16 后，log.db 残留存量数据需搬回主库统一查询 / retention / backup。
    //
    // 幂等三守卫（全满足才执行搬迁）：
    //  ① 主库 stats_agg_hourly 已有数据 → 已搬过 / 20260727-16 已回填，跳过
    //  ② 内存库（PRAGMA database_list main file 为空 / :memory: / mode=memory）→
    //    log.db 无独立文件（同内存连接），跳过
    //  ③ log.db 无 stats_agg_hourly 表 → 新装 / 已迁 / 表已删，跳过
    //
    // 失败不阻断启动（log::warn! + 继续）：数据可后续 rebuild（stats 重算路径）。
    // 搬迁后不 DROP log.db 旧表（YAGNI，下次 log.db VACUUM 自然回收）。
    //
    // ponytail: log.db 路径从 PRAGMA database_list 推导（主库同目录 "log.db"），
    // 与 Db::new 的路径派生同源；不改 run_migrations_late 签名。
    let main_count: i64 = conn
        .query_row("SELECT COUNT(*) FROM stats_agg_hourly", [], |r| r.get(0))
        .unwrap_or(0);
    if main_count == 0 {
        let main_file: String = {
            let mut stmt = conn.prepare("PRAGMA database_list")?;
            stmt.query_map([], |r| {
                let name: String = r.get(1)?;
                let file: String = r.get(2).unwrap_or_default();
                Ok((name, file))
            })?
            .filter_map(Result::ok)
            .find(|(n, _)| n == "main")
            .map(|(_, f)| f)
            .unwrap_or_default()
        };
        let is_memory =
            main_file.is_empty() || main_file == ":memory:" || main_file.contains("mode=memory");
        if !is_memory {
            let log_path = std::path::Path::new(&main_file)
                .parent()
                .unwrap_or_else(|| std::path::Path::new("."))
                .join("log.db");
            if log_path.exists() {
                let migrate_result = (|| -> SqlResult<()> {
                    // log.db 整库加密（SQLCipher）：用带 key 的独立连接读，而非 ATTACH——
                    // ATTACH ... KEY 的 SQL 会被主连接 profile 回调以 debug 级 `sql` 目标
                    // 原文落日志（含 master key），独立连接没有 profile。
                    let src = crate::sqlcipher::open_keyed_conn(&log_path)
                        .map_err(rusqlite::Error::InvalidParameterName)?;
                    let has_table: bool = src
                        .query_row(
                            "SELECT 1 FROM sqlite_master \
                                         WHERE type='table' AND name='stats_agg_hourly'",
                            [],
                            |r| r.get::<_, i64>(0),
                        )
                        .is_ok();
                    if has_table {
                        const COLS: &str = "time_hour, model, group_key, platform_id, \
                                          request_count, success_count, error_count, \
                                          sum_input_tokens, sum_output_tokens, sum_cache_tokens, \
                                          sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at";
                        let mut sel = src.prepare(&format!("SELECT {COLS} FROM stats_agg_hourly"))?;
                        let tx = conn.unchecked_transaction()?;
                        {
                            let mut ins = tx.prepare(&format!(
                                "INSERT OR IGNORE INTO stats_agg_hourly ({COLS}) \
                                 VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15)"
                            ))?;
                            let mut rows = sel.query([])?;
                            while let Some(r) = rows.next()? {
                                let vals: Vec<rusqlite::types::Value> =
                                    (0..15).map(|i| r.get(i)).collect::<SqlResult<_>>()?;
                                ins.execute(rusqlite::params_from_iter(vals))?;
                            }
                        }
                        tx.commit()?;
                        tracing::info!(
                            "migration 20260727-17 (原 052): stats_agg_hourly 跨库搬迁 log.db → main 完成"
                        );
                    }
                    Ok(())
                })();
                if let Err(e) = migrate_result {
                    tracing::warn!(
                        "migration 20260727-17 (原 052): stats_agg 跨库搬迁失败（不阻断启动，可后续 rebuild）: {e}"
                    );
                }
            }
        }
    }

    let _ = conn.execute("DROP TABLE IF EXISTS proxy_log", []);

    // Migration 20261030-02 (请求流向 票 02): stats_agg_hourly 加 client / req_model 两列，
    // UNIQUE 升为 6 元组 (time_hour,model,group_key,platform_id,client,req_model)。SQLite 改不了
    // UNIQUE，故重建：旧表改名 → STATS_AGG_HOURLY_SQL 建新形态（含两索引）→ 显式列拷贝 → DROP 旧表，
    // 事务内完成。幂等判据 PRAGMA table_info 已有 client 列即跳过（新装直接新形态）。不回填：
    // 存量行 client='' req_model=''（=未知），手动 rebuild 时 upsert_aggregated 先删这类旧形态行防双计。
    rebuild_stats_agg_six_tuple(conn)?;

    // Migration 20261110-02 (Claude Code 请求类型): stats_agg_hourly 加 request_class 维度（请求流量 / 流向按请求类型过滤）。
    rebuild_stats_agg_request_class(conn)?;

    // Migration 20260824-02 (票 01 统一中间件引擎): middleware_rule 表迁移到统一模型。
    // 新增 conditions/actions/applies_to/failed 列；旧 8 类列按规则翻译为
    // ConditionNode/ActionStep/AppliesTo JSON（翻译不了的 → failed=1，前端引导手删）；
    // 最后 DROP 旧列 + 重建索引，并按新规格强制覆盖内置规则内容（保留用户 enabled 态）。
    // 幂等守卫：conditions 列已存在（迁移过 / 新装）→ 整块跳过。
    let has_mw_table = conn
        .query_row(
            "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'middleware_rule'",
            [],
            |_| Ok(()),
        )
        .is_ok();
    let has_mw_conditions = has_mw_table
        && conn
            .prepare("PRAGMA table_info(middleware_rule)")?
            .query_map([], |r| r.get::<_, String>(1))?
            .filter_map(Result::ok)
            .any(|c| c == "conditions");
    if has_mw_table && !has_mw_conditions {
        conn.execute_batch(
                        "ALTER TABLE middleware_rule ADD COLUMN conditions TEXT NOT NULL DEFAULT '';
                         ALTER TABLE middleware_rule ADD COLUMN actions TEXT NOT NULL DEFAULT '[]';
                         ALTER TABLE middleware_rule ADD COLUMN applies_to TEXT NOT NULL DEFAULT '{}';
                         ALTER TABLE middleware_rule ADD COLUMN failed INTEGER NOT NULL DEFAULT 0;
                         ALTER TABLE middleware_rule ADD COLUMN user_modified INTEGER NOT NULL DEFAULT 0;",
                    )?;
        let translated = translate_legacy_middleware_rules(conn)?;
        conn.execute_batch(
            "DROP INDEX IF EXISTS idx_mw_rule_lookup;
                         ALTER TABLE middleware_rule DROP COLUMN rule_type;
                         ALTER TABLE middleware_rule DROP COLUMN scope;
                         ALTER TABLE middleware_rule DROP COLUMN scope_ref;
                         ALTER TABLE middleware_rule DROP COLUMN match_type;
                         ALTER TABLE middleware_rule DROP COLUMN pattern;
                         ALTER TABLE middleware_rule DROP COLUMN action;
                         ALTER TABLE middleware_rule DROP COLUMN config;
                         CREATE INDEX idx_mw_rule_lookup ON middleware_rule(enabled, priority);",
        )?;
        tracing::info!(
            translated,
            "migration 20260824-02: middleware_rule 迁移到统一引擎模型完成"
        );
        // 内置规则按新规格强制覆盖内容（seed 幂等：按 name 覆盖，保留 enabled）。
        crate::schema::seed_builtin_middleware_rules(conn)?;
    }

    // Migration 20260826-01 (model-info 票 T2): registry 落库两表。
    //
    // model_entry —— 平台视角模型条目，主键 (platform_code, model_id)。
    // 同一模型在不同平台是各自独立的行（价格/上下文限制/官方标记逐平台不同），
    // 跨平台聚合走 canonical_model（故建索引）。
    // 价格全量留在 price_data JSON（同旧 model_price idiom）；单独提列的只有
    // 参与查询/排序/搜索的字段。**票 10 会在此表 ALTER ADD COLUMN display_name**
    // （展示名要参与排序与搜索，不塞 JSON），本 migration 不预建该列。
    //
    // platform_preset —— 一份 platform.json 整体快照，code 主键。
    // 品牌字段（name/logo_url/color/homepage/keywords/source_urls）不拆列：
    // 前端拿整份即可渲染，同步整体覆盖，失败时整份保留（票 12）。
    //
    // 旧 model_price 表本轮保留（当时 resolve_price / 导入导出 / 出站 max_tokens
    // 裁剪仍在读它），切换到 model_entry 是票 T4，DROP 见下方 20260826-03。
    // 数据不迁移——registry 是真值源，T3 同步一轮即重建。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS model_entry (
    platform_code          TEXT NOT NULL,
    model_id               TEXT NOT NULL,
    canonical_model        TEXT NOT NULL DEFAULT '',
    family                 TEXT NOT NULL DEFAULT '',
    version                TEXT NOT NULL DEFAULT '',
    predecessor            TEXT NOT NULL DEFAULT '',
    capabilities           TEXT NOT NULL DEFAULT '[]',
    builtin_tools_excluded TEXT NOT NULL DEFAULT '[]',
    max_input_tokens       INTEGER,
    max_output_tokens      INTEGER,
    context_window         INTEGER,
    official               INTEGER NOT NULL DEFAULT 0,
    price_data             TEXT NOT NULL DEFAULT '{}',
    created_at             INTEGER NOT NULL DEFAULT 0,
    updated_at             INTEGER NOT NULL DEFAULT 0,
    deleted_at             INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (platform_code, model_id)
);

-- 模型维度聚合（group by canonical_model）与「这个模型有哪些平台在卖」查询的驱动索引。
CREATE INDEX IF NOT EXISTS idx_model_entry_canonical ON model_entry(canonical_model);

CREATE TABLE IF NOT EXISTS platform_preset (
    code        TEXT NOT NULL PRIMARY KEY,
    preset_data TEXT NOT NULL DEFAULT '{}',
    created_at  INTEGER NOT NULL DEFAULT 0,
    updated_at  INTEGER NOT NULL DEFAULT 0,
    deleted_at  INTEGER NOT NULL DEFAULT 0
);"#,
    )?;

    // Migration 20260826-02 (model-info 票 T10): model_entry 加模型展示名列。
    // 单字符串全语言共用（模型名是品牌标识，不译）。独立成列而非塞 price_data JSON——
    // 它要参与列表排序与搜索，塞 JSON 会逼查询层解 JSON。
    // 列存 registry 原值（可为空串，registry 不为省事把展示名填成 model_id）；
    // 缺省/空串回落 model_id 发生在读取层（model_entry.rs::row_to_model_entry）。
    // `let _ =` 是本文件既有加列 idiom：列已存在时 ALTER 报错被吞，等价幂等。
    let _ = conn.execute(
        "ALTER TABLE model_entry ADD COLUMN display_name TEXT NOT NULL DEFAULT ''",
        [],
    );

    // Migration 20260826-03 (model-info 票 T6): DROP 旧 model_price 表。
    //
    // T2 起不再同步、T4 起计费与出站 max_tokens 裁剪全改查 model_entry，
    // 至此表已无任何读写方（读取层 model_price.rs 与 5 个查询 command 同票删除）。
    // 数据不迁移：registry 是真值源，同步一轮即由 model_entry 重建；
    // 表内仅有的用户自有数据是 source='manual' 的手工定价，该功能随旧 PricingTab
    // 一并下线（票 T5），没有承接入口，故直接丢弃。
    // 前向单线、无 down：DROP 幂等靠 IF EXISTS。
    conn.execute_batch("DROP TABLE IF EXISTS model_price;")?;

    // Migration 20260913-01 (chart-engine T4 / #34): quota_snapshot 事件式配额历史表。
    //
    // 无定时器：真实余额查询成功时（estimate::calibrate_from_quota 成功路径）顺手插一行，
    // 供 C4 仪表盘趋势与 Stats 配额 tab。retention 对齐 proxy_log retention_days
    // （run_retention_cleanup 链删整行，90d 同策略）。落主库（时序统计数据，
    // 同 stats_agg_hourly 的语义归属 + retention/VACUUM 安全结论，不放 log.db/platform.db）。
    // created_at 毫秒 Unix（与 proxy_log / now() 口径一致）。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS quota_snapshot (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    platform_id           INTEGER NOT NULL,
    est_balance_remaining REAL NOT NULL DEFAULT 0,
    created_at            INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_quota_snapshot_platform ON quota_snapshot(platform_id, created_at);"#,
    )?;

    // Migration 20261127-01 (订阅消耗曲线分档改版): quota_tier_snapshot 每档配额快照事件表。
    //
    // 真实 quota 查询成功时（estimate::calibrate_from_quota 成功路径，与 quota_snapshot 同点）
    // 每档插一行，供详情页订阅消耗曲线逐档轨迹（utilization 剩余%时间序列）。
    // 幂等：UNIQUE(platform_id, tier_name, unit, queried_at) + INSERT OR IGNORE（同 queried_at
    // 重复查询不重复落）。queried_at 毫秒 Unix（= PlatformQuota.queried_at，非写入时刻）。
    // limit/remaining 可空（仅部分平台有绝对值）。落主库（同 quota_snapshot 语义归属）。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS quota_tier_snapshot (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    platform_id  INTEGER NOT NULL,
    tier_name    TEXT NOT NULL DEFAULT '',
    unit         TEXT NOT NULL DEFAULT '',
    utilization  REAL NOT NULL DEFAULT 0,
    limit_value  REAL,
    remaining    REAL,
    resets_at    TEXT NOT NULL DEFAULT '',
    queried_at   INTEGER NOT NULL DEFAULT 0,
    UNIQUE(platform_id, tier_name, unit, queried_at)
);

CREATE INDEX IF NOT EXISTS idx_quota_tier_snapshot_platform
    ON quota_tier_snapshot(platform_id, tier_name, queried_at);"#,
    )?;

    // Migration 20261130-01 (issue #264 插件平台数据面): model_entry / platform_preset
    // 加来源列。'bundled' = 编译期内置 registry 灌种（存量行全是内置，DEFAULT 即正确归
    // 类）；插件包登记的外装行（official_catalog / sideload 等）由插件写入路径显式赋值
    // （#275 起）。值是自由 TEXT 非枚举：插件平台 code 是数据不是编译期枚举（spec 同款
    // 决策）。启动 prune 只按来源收窄，见 model_entry.rs::prune_model_entries /
    // prune_platform_presets。幂等：列已存在时 ALTER 报错被吞（本文件既有 `let _ =` 加
    // 列 idiom，同 20260826-02 display_name）。
    let _ = conn.execute(
        "ALTER TABLE model_entry ADD COLUMN source TEXT NOT NULL DEFAULT 'bundled'",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE platform_preset ADD COLUMN source TEXT NOT NULL DEFAULT 'bundled'",
        [],
    );

    // Migration 20261201-01 (issue #259 从本地安装一包多平台): 插件包登记两张表（主库）。
    // plugin_package = 已激活包（一包一行，manifest_json 存清单原文，卸载恢复与确认页
    // 都从这里读）；plugin_entry = 包内条目（platform 条目带 code 并另有镜像表行；
    // middleware 等宿主尚不执行的类型 status='registered'（已登记、未执行），type /
    // config 原样保留，类型语义归对应票）。幂等：CREATE TABLE IF NOT EXISTS。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS plugin_package (
    id            TEXT NOT NULL PRIMARY KEY,
    version       TEXT NOT NULL DEFAULT '',
    official      INTEGER NOT NULL DEFAULT 0,
    manifest_json TEXT NOT NULL DEFAULT '{}',
    installed_at  INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS plugin_entry (
    package_id  TEXT NOT NULL,
    entry_id    TEXT NOT NULL,
    kind        TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'registered',
    code        TEXT NOT NULL DEFAULT '',
    type        TEXT NOT NULL DEFAULT '',
    config_json TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (package_id, entry_id)
);"#,
    )?;

    // Migration 20261202-01 (issue #273 侧载安装·第三方作者信任): 受信作者公钥表 +
    // plugin_package 命中作者指纹列。plugin_trusted_author = 用户导入的作者公钥（指纹
    // 即主键，同钥重导覆盖别名；包内公钥不自证身份——信任只来自这里）。trusted_author_fp
    // = 安装时非官方包验签命中受信作者即记录（官方包恒空串）。幂等：CREATE TABLE
    // IF NOT EXISTS + 既有 `let _ =` 加列 idiom。
    let _ = conn.execute(
        "ALTER TABLE plugin_package ADD COLUMN trusted_author_fp TEXT NOT NULL DEFAULT ''",
        [],
    );
    // Migration 20261203-01 (issue #363 插件包启停): 包级启用维度，独立于平台 status
    // 三态（先例 = disable_during_peak「独立维度不改 status」）。缺省 1 = 启用，
    // 存量行不回填（读层缺省 true 语义由 DEFAULT 1 覆盖）。幂等：`let _ =` 加列 idiom。
    let _ = conn.execute(
        "ALTER TABLE plugin_package ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1",
        [],
    );
    let has_install_source = conn.prepare("PRAGMA table_info(plugin_package)")?
        .query_map([], |row| row.get::<_, String>(1))?
        .collect::<rusqlite::Result<Vec<_>>>()?
        .iter().any(|name| name == "install_source");
    if !has_install_source {
        conn.execute("ALTER TABLE plugin_package ADD COLUMN install_source TEXT NOT NULL DEFAULT 'unknown'", [])?;
    }
    let has_install_generation = conn.prepare("PRAGMA table_info(plugin_package)")?
        .query_map([], |row| row.get::<_, String>(1))?
        .collect::<rusqlite::Result<Vec<_>>>()?
        .iter().any(|name| name == "install_generation");
    if !has_install_generation {
        conn.execute("ALTER TABLE plugin_package ADD COLUMN install_generation TEXT NOT NULL DEFAULT ''", [])?;
    }
    // Migration 20261206-01 (插件市场): 第三方市场表 + 包的来源市场 id 列。官方市场
    // 内置不入表；market_id 仅 install_source='market' 的包有值，其余为空串。幂等：
    // CREATE TABLE IF NOT EXISTS + `let _ =` 加列 idiom。
    let _ = conn.execute(
        "ALTER TABLE plugin_package ADD COLUMN market_id TEXT NOT NULL DEFAULT ''",
        [],
    );
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS plugin_market (
    id         TEXT NOT NULL PRIMARY KEY,
    index_url  TEXT NOT NULL UNIQUE,
    pubkey_b64 TEXT,
    created_at INTEGER NOT NULL DEFAULT 0
);"#,
    )?;
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS plugin_trusted_author (
    fingerprint TEXT NOT NULL PRIMARY KEY,
    alias       TEXT NOT NULL DEFAULT '',
    pubkey_b64  TEXT NOT NULL,
    added_at    INTEGER NOT NULL DEFAULT 0
);"#,
    )?;
    // Migration 20261206-02 (插件市场缓存): 市场清单 index.json 本地缓存，按清单地址分条。
    // fetched_at 为 Unix 秒，0 = 已标记过期（强制刷新）；etag / last_modified 供条件请求。
    // 幂等：CREATE TABLE IF NOT EXISTS。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS plugin_index_cache (
    url           TEXT NOT NULL PRIMARY KEY,
    body          BLOB NOT NULL,
    etag          TEXT NOT NULL DEFAULT '',
    last_modified TEXT NOT NULL DEFAULT '',
    fetched_at    INTEGER NOT NULL DEFAULT 0
);"#,
    )?;
    // Migration 20261206-03 (插件逐包自动更新): plugin_package 加 auto_update 开关列，
    // 缺省 0 = 关；升级重装不进 ON CONFLICT UPDATE，保留用户选择，卸载随行删除。
    // 幂等：`let _ =` 加列 idiom。
    let _ = conn.execute(
        "ALTER TABLE plugin_package ADD COLUMN auto_update INTEGER NOT NULL DEFAULT 0",
        [],
    );

    // Migration 20260927-01 (cc-sub-mitm 票 07): mitm_log + oauth_usage_sample 两张新表。
    //
    // mitm_log：CONNECT 代理旁路流量观测（D7，不进 proxy_log 防 telemetry 行污染统计）。
    // body 两列空串缺省，gate 在写入层（票 10，受 log_upstream_request 开关 + 脱敏约束，
    // 语义同 proxy_log from_log）；本 migration 只建形状。decrypted 0/1 布尔（SQLite 无 bool，
    // 沿 proxy_log done 列同款 INTEGER）。created_at 毫秒 Unix（与 proxy_log / now() 口径一致）。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS mitm_log (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    group_name   TEXT NOT NULL DEFAULT '',
    host         TEXT NOT NULL DEFAULT '',
    path         TEXT NOT NULL DEFAULT '',
    status_code  INTEGER NOT NULL DEFAULT 0,
    req_bytes    INTEGER NOT NULL DEFAULT 0,
    resp_bytes   INTEGER NOT NULL DEFAULT 0,
    decrypted    INTEGER NOT NULL DEFAULT 0,
    request_body  TEXT NOT NULL DEFAULT '',
    response_body TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_mitm_log_group_created ON mitm_log(group_name, created_at);"#,
    )?;

    // oauth_usage_sample：蹭 /api/oauth/usage 自然流量采样的 5h/7d 窗口利用率（D8，
    // 绝不主动轮询）。raw 存响应 JSON 原文（趋势图之外的口径核对用），
    // sampled_at 毫秒 Unix 同上。five_hour_pct / seven_day_pct 存百分数 0-100。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS oauth_usage_sample (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    group_name    TEXT NOT NULL DEFAULT '',
    five_hour_pct REAL NOT NULL DEFAULT 0,
    seven_day_pct REAL NOT NULL DEFAULT 0,
    raw           TEXT NOT NULL DEFAULT '',
    sampled_at    INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_oauth_usage_sample_group_sampled ON oauth_usage_sample(group_name, sampled_at);"#,
    )?;

    // Migration 20260928-01 (cc-sub-mitm 增量 balance-full): cc_oauth_profile 套餐档位表。
    //
    // 蹭 GET /api/oauth/profile 自然流量 upsert（每组一行，latest-wins），绝不主动请求。
    // tier 如 "default_claude_max_20x"（research/02 #87419）；raw 存响应原文（口径核对）。
    // 落主库（mitm_log / oauth_usage_sample 同语义归属）。updated_at 毫秒 Unix。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS cc_oauth_profile (
    group_name TEXT PRIMARY KEY,
    tier       TEXT NOT NULL DEFAULT '',
    raw        TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
);"#,
    )?;

    // Migration 20261102-02 (通知-会话名 票 01，main.db): session_name_cache 会话名解析缓存。
    // 主键 (client, session_id)；value JSON；updated_at Unix 秒。每次启动顺带清 30 天前的行。
    conn.execute_batch(
        r#"CREATE TABLE IF NOT EXISTS session_name_cache (
    client     TEXT NOT NULL,
    session_id TEXT NOT NULL,
    value      TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (client, session_id)
);"#,
    )?;
    crate::session_name::purge_stale_session_names(conn)?;
    Ok(())
}

/// Migration 20261110-02 本体：stats_agg_hourly 加 request_class 并把 UNIQUE 升为 7 元组。
/// 做法同 `rebuild_stats_agg_six_tuple`（改名 → 新 DDL → 显式列拷贝 → DROP，事务内）；
/// 幂等判据 PRAGMA table_info 已有 request_class 列。存量行 request_class=''（=未知），不回填。
pub(crate) fn rebuild_stats_agg_request_class(conn: &Connection) -> SqlResult<()> {
    let has_col = conn
        .prepare("PRAGMA table_info(stats_agg_hourly)")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == "request_class");
    if !has_col {
        let tx = conn.unchecked_transaction()?;
        tx.execute_batch(
            "ALTER TABLE stats_agg_hourly RENAME TO stats_agg_hourly_old;
             DROP INDEX IF EXISTS idx_stats_agg_time;
             DROP INDEX IF EXISTS idx_stats_agg_platform;",
        )?;
        tx.execute_batch(STATS_AGG_HOURLY_SQL)?;
        tx.execute_batch(
            "INSERT INTO stats_agg_hourly \
             (time_hour, model, group_key, platform_id, client, req_model, \
              request_count, success_count, error_count, \
              sum_input_tokens, sum_output_tokens, sum_cache_tokens, \
              sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at) \
             SELECT time_hour, model, group_key, platform_id, client, req_model, \
              request_count, success_count, error_count, \
              sum_input_tokens, sum_output_tokens, sum_cache_tokens, \
              sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at \
             FROM stats_agg_hourly_old;
             DROP TABLE stats_agg_hourly_old;",
        )?;
        tx.commit()?;
        tracing::info!("migration 20261110-02: stats_agg_hourly 重建为 7 元组 UNIQUE + request_class");
    }
    Ok(())
}

/// Migration 20261030-02 本体（抽出以便测试直调）：幂等，已有 client 列即跳过。
pub(crate) fn rebuild_stats_agg_six_tuple(conn: &Connection) -> SqlResult<()> {
    let has_client = conn
        .prepare("PRAGMA table_info(stats_agg_hourly)")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == "client");
    if !has_client {
        let tx = conn.unchecked_transaction()?;
        tx.execute_batch(
            "ALTER TABLE stats_agg_hourly RENAME TO stats_agg_hourly_old;
             DROP INDEX IF EXISTS idx_stats_agg_time;
             DROP INDEX IF EXISTS idx_stats_agg_platform;",
        )?;
        tx.execute_batch(STATS_AGG_HOURLY_SQL)?;
        tx.execute_batch(
            "INSERT INTO stats_agg_hourly \
             (time_hour, model, group_key, platform_id, \
              request_count, success_count, error_count, \
              sum_input_tokens, sum_output_tokens, sum_cache_tokens, \
              sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at) \
             SELECT time_hour, model, group_key, platform_id, \
              request_count, success_count, error_count, \
              sum_input_tokens, sum_output_tokens, sum_cache_tokens, \
              sum_est_cost, sum_duration_ms, created_at, updated_at, deleted_at \
             FROM stats_agg_hourly_old;
             DROP TABLE stats_agg_hourly_old;",
        )?;
        tx.commit()?;
        tracing::info!("migration 20261030-02: stats_agg_hourly 重建为 6 元组 UNIQUE + client/req_model");
    }
    Ok(())
}

/// 20260824-02 核心：把旧 8 类模型行翻译为统一模型 JSON 列，逐行 UPDATE。
/// 返回成功翻译行数；翻译不了的行置 failed=1（Failed Rule，引擎跳过 + 前端引导手删）。
fn translate_legacy_middleware_rules(conn: &Connection) -> SqlResult<usize> {
    use serde_json::json;
    /// 旧行原样读出：(id, rule_type, scope, scope_ref, match_type, pattern, action, config)。
    type LegacyRow = (i64, String, String, String, String, String, String, String);
    let rows: Vec<LegacyRow> = {
        let mut stmt = conn.prepare(
            "SELECT id, rule_type, scope, scope_ref, match_type, pattern, action, config
             FROM middleware_rule",
        )?;
        let mapped = stmt.query_map([], |r| {
            Ok((
                r.get::<_, i64>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, String>(3)?,
                r.get::<_, String>(4)?,
                r.get::<_, String>(5)?,
                r.get::<_, String>(6)?,
                r.get::<_, String>(7)?,
            ))
        })?;
        mapped.collect::<SqlResult<Vec<_>>>()?
    };
    let mut translated = 0;
    for (id, rule_type, scope, scope_ref, match_type, pattern, action, config) in rows {
        // 旧 rule_type → 新 target（error_rule 按旧语义匹配 status+body 文本 → response_body）。
        let target: Option<&str> = match rule_type.as_str() {
            "request_filter" | "sensitive_word" | "redaction" | "content_filter"
            | "dynamic_injection" => Some("request_body"),
            "response_override" | "rectifier" | "error_rule" => Some("response_body"),
            _ => None,
        };
        // 旧 scope → applies_to（global 空 / group:[ref] / platform:[ref i64]）。
        let applies = match scope.as_str() {
            "global" => json!({}),
            "group" if !scope_ref.is_empty() => json!({ "groups": [scope_ref] }),
            "platform" if !scope_ref.is_empty() => match scope_ref.parse::<i64>() {
                Ok(pid) => json!({ "platforms": [pid] }),
                Err(_) => json!({}),
            },
            _ => json!({}),
        };
        // 空 pattern 的 content_filter/redaction 旧行为 = 引擎内置密钥/邮箱检测器
        // → 翻译为显式 regex any 组（不保留隐藏兜底，ADR 0003）。
        let effective_pattern =
            if pattern.is_empty() && matches!(rule_type.as_str(), "content_filter" | "redaction") {
                None
            } else {
                Some(pattern.clone())
            };
        let leaf = |target: &str, pat: &str| json!({ "kind": "leaf", "target": target, "field": "", "match_type": match_type, "pattern": pat });
        let conditions: Option<serde_json::Value> = match (&target, &effective_pattern) {
            (Some(_t), Some(p)) if p.is_empty() && rule_type == "error_rule" => {
                // 旧 error_rule 空 pattern = 任意非 2xx 命中 → 翻译为 status 数字叶子
                //（classify_error 仅在非 2xx 路径调用，语义等价）。
                Some(
                    json!({ "kind": "leaf", "target": "status", "field": "", "match_type": "regex", "pattern": "[0-9]+" }),
                )
            }
            (Some(t), Some(p)) => Some(json!({ "kind": "all", "children": [leaf(t, p)] })),
            (Some(_), None) => Some(json!({
                "kind": "any",
                "children": [
                    // 检测器 pattern 是 regex；强制 match_type=regex，不复用旧行值（防 contains 语义错位）。
                    json!({ "kind": "leaf", "target": "request_body", "field": "", "match_type": "regex", "pattern": crate::schema::BUILTIN_SECRET_PATTERN }),
                    json!({ "kind": "leaf", "target": "request_body", "field": "", "match_type": "regex", "pattern": crate::schema::BUILTIN_EMAIL_PATTERN }),
                ],
            })),
            (None, _) => None,
        };
        // 旧 config → ActionParams（按 action 取相关字段）。
        let cfg: serde_json::Value = serde_json::from_str(&config).unwrap_or(json!({}));
        let params = match action.as_str() {
            "mask" | "override" => json!({
                "replacement": cfg.get("replacement").cloned().unwrap_or(json!("****")),
                "fields": cfg.get("fields").cloned().unwrap_or(json!([])),
            }),
            "inject" => json!({
                "inject_mode": cfg.get("inject_mode").cloned().unwrap_or(json!("")),
                "target": cfg.get("target").cloned().unwrap_or(json!("")),
                "value": cfg.get("value").cloned().unwrap_or(json!("")),
            }),
            "classify" => json!({
                "category": cfg.get("category").cloned().unwrap_or(json!("")),
                "retryable": cfg.get("retryable").cloned().unwrap_or(json!(true)),
                "override_status": cfg.get("override_status").cloned().unwrap_or(serde_json::Value::Null),
                "override_body": cfg.get("override_body").cloned().unwrap_or(serde_json::Value::Null),
            }),
            // block/warn 无参数。
            _ => json!({}),
        };
        let step = json!({ "kind": action, "params": params });
        let Some(conditions) = conditions else {
            conn.execute(
                "UPDATE middleware_rule SET failed = 1 WHERE id = ?1",
                params![id],
            )?;
            continue;
        };
        conn.execute(
            "UPDATE middleware_rule SET conditions = ?2, actions = ?3, applies_to = ?4 WHERE id = ?1",
            params![
                id,
                conditions.to_string(),
                json!([step]).to_string(),
                applies.to_string(),
            ],
        )?;
        translated += 1;
    }
    Ok(translated)
}

/// Migration 20261109-01 (代理日志-MITM隧道 票 01) 实体：删 proxy_log 中非 AI 隧道行
/// （source_protocol='http-connect' 且 platform_id=0；此后这类隧道只写 mitm_log）。
/// 不可逆；mitm_log 不动；幂等（新版不再写此类行）。
fn purge_non_ai_connect_rows(conn: &Connection) {
    // 一次性：该 DELETE 的谓词用不上 deleted_at=0 偏索引，每次启动全表扫描（GB 级库数秒）。
    run_once(conn, "20261109-01-purge", |c| {
        let n = c.execute(
            "DELETE FROM proxy_log WHERE source_protocol = 'http-connect' AND platform_id = 0",
            [],
        )?;
        if n > 0 {
            tracing::info!(deleted = n, "migration 20261109-01: 非 AI 隧道行已清出 proxy_log");
        }
        Ok(())
    });
}

/// Migration 20261114-01: 请求记录（测试 / 余额 / 拉模型）独立建表 `request_log`（log.db），
/// 不含 model / actual_model / token / cost 列；并把 proxy_log 里 source_protocol 属这三类的存量行
/// 搬进新表后从 proxy_log 删除（不可逆；单事务；INSERT OR IGNORE + 删后无源行 → 重跑幂等）。
pub fn migrate_request_log(conn: &Connection) -> SqlResult<()> {
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS request_log (
            id TEXT PRIMARY KEY,
            kind TEXT NOT NULL DEFAULT '',
            group_key TEXT NOT NULL DEFAULT '',
            platform_id INTEGER NOT NULL DEFAULT 0,
            target_protocol TEXT NOT NULL DEFAULT '',
            status_code INTEGER NOT NULL DEFAULT 0,
            upstream_status_code INTEGER NOT NULL DEFAULT 0,
            duration_ms INTEGER NOT NULL DEFAULT 0,
            user_agent TEXT NOT NULL DEFAULT '',
            request_url TEXT NOT NULL DEFAULT '',
            request_headers TEXT NOT NULL DEFAULT '',
            request_body TEXT NOT NULL DEFAULT '',
            user_response_headers TEXT NOT NULL DEFAULT '',
            user_response_body TEXT NOT NULL DEFAULT '',
            upstream_request_url TEXT NOT NULL DEFAULT '',
            upstream_request_headers TEXT NOT NULL DEFAULT '',
            upstream_request_body TEXT NOT NULL DEFAULT '',
            upstream_response_headers TEXT NOT NULL DEFAULT '',
            response_body TEXT NOT NULL DEFAULT '',
            created_at INTEGER NOT NULL DEFAULT 0
        );
        CREATE INDEX IF NOT EXISTS idx_request_log_created ON request_log(created_at);
        CREATE INDEX IF NOT EXISTS idx_request_log_platform_kind ON request_log(platform_id, kind, created_at);",
    )?;
    // 源表缺任一要搬的列（极早期 schema / 单测里的最小表）时无可搬之物，干净跳过；
    // 列齐全后的任何错误一律向上传播（迁移失败不得被吞）。
    const SRC_COLS: [&str; 19] = [
        "id", "source_protocol", "group_key", "platform_id", "target_protocol", "status_code",
        "upstream_status_code", "duration_ms", "user_agent", "request_url", "request_headers",
        "request_body", "user_response_headers", "user_response_body", "upstream_request_url",
        "upstream_request_headers", "upstream_request_body", "upstream_response_headers", "response_body",
    ];
    let have: Vec<String> = conn
        .prepare("PRAGMA table_info(proxy_log)")?
        .query_map([], |r| r.get::<_, String>(1))?
        .collect::<SqlResult<_>>()?;
    let complete = SRC_COLS.iter().all(|c| have.iter().any(|h| h == c)) && have.iter().any(|h| h == "created_at");
    if !complete {
        return Ok(());
    }
    // 一次性：INSERT..SELECT / DELETE 谓词同样走全表扫描，标记与搬迁同事务提交。
    const ID: &str = "20261114-01-move";
    conn.execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])?;
    if conn
        .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [ID], |_| Ok(()))
        .is_ok()
    {
        return Ok(());
    }
    let tx = conn.unchecked_transaction()?;
    let moved = tx.execute(
        "INSERT OR IGNORE INTO request_log (id, kind, group_key, platform_id, target_protocol, status_code, \
            upstream_status_code, duration_ms, user_agent, request_url, request_headers, request_body, \
            user_response_headers, user_response_body, upstream_request_url, upstream_request_headers, \
            upstream_request_body, upstream_response_headers, response_body, created_at) \
         SELECT id, source_protocol, group_key, platform_id, target_protocol, status_code, \
            upstream_status_code, duration_ms, user_agent, request_url, request_headers, request_body, \
            user_response_headers, user_response_body, upstream_request_url, upstream_request_headers, \
            upstream_request_body, upstream_response_headers, response_body, created_at \
         FROM proxy_log WHERE source_protocol IN ('test', 'quota', 'fetch-models')",
        [],
    )?;
    tx.execute(
        "DELETE FROM proxy_log WHERE source_protocol IN ('test', 'quota', 'fetch-models')",
        [],
    )?;
    tx.execute("INSERT OR IGNORE INTO migration_done (id) VALUES (?1)", [ID])?;
    tx.commit()?;
    if moved > 0 {
        tracing::info!(moved, "migration 20261114-01: 请求记录已从 proxy_log 搬入 request_log");
    }
    Ok(())
}

/// 以 `migration_done` 标记行门控的一次性迁移：f 成功才打标，失败下次启动重试。
fn run_once(conn: &Connection, id: &str, f: impl FnOnce(&Connection) -> SqlResult<()>) {
    if conn
        .execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])
        .is_err()
        || conn
            .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [id], |_| Ok(()))
            .is_ok()
    {
        return;
    }
    match f(conn) {
        Ok(()) => {
            let _ = conn.execute("INSERT OR IGNORE INTO migration_done (id) VALUES (?1)", [id]);
        }
        Err(e) => tracing::warn!(error = %e, id, "一次性迁移失败，下次启动重试"),
    }
}

fn clear_legacy_group_env_vars(conn: &Connection) -> SqlResult<()> {
    conn.execute("UPDATE \"group\" SET env_vars = '[]' WHERE env_vars != '[]'", [])?;
    Ok(())
}

/// ADD COLUMN 幂等辅助（issue #56 票 06）：true=新加，false=列已存在，Err=真错误。
/// 真错误由调用点 `tracing::warn!` 记录、不中断迁移。先查 `PRAGMA table_info` 判存在，
/// 不依赖错误消息文本（SQLCipher 库同样可用）。
fn ensure_column(conn: &Connection, table: &str, column: &str, ddl: &str) -> SqlResult<bool> {
    let exists = conn
        .prepare(&format!("PRAGMA table_info({table})"))?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == column);
    if exists {
        return Ok(false);
    }
    conn.execute(ddl, [])?;
    Ok(true)
}

/// proxy_log 表的 late migrations（log.db 库内序 20260727-10..20，原 021–047 范围内的 proxy_log 部分）。
///
/// 拆库后这些 DDL 跑在 log.db 写连接。`cpa_pids` 为原 046 需清理的 CPA 平台 ID
/// 列表（主库预查，跨库不能子查询 JOIN platform）。
///
/// `_auto_map` stats-agg-to-main-db 后已无使用方（原为 032 stats_agg 回填用，已迁主库
/// 20260727-16）。参数保留避免改签名波及 init_tables 调用点（s3/s4 层合并时一并清理）。
pub fn run_migrations_proxy_log_late(
    conn: &Connection,
    _auto_map: &HashMap<String, i64>,
    cpa_pids: &[i64],
    notif_rows: &[(String, String, String, i64)],
) -> SqlResult<()> {
    // ADD COLUMN 幂等加列 + 真错误告警（issue #56 票 06）：重复列静默跳过，
    // 真错误（磁盘满 / 库锁 / SQL 错）warn 记录但不中断迁移（保持既有「不中断」语义，
    // 只补可观测性）。
    let ensure = |column: &str, ddl: &str| {
        if let Err(e) = ensure_column(conn, "proxy_log", column, ddl) {
            tracing::warn!(error = %e, column, "proxy_log late migration: ADD COLUMN 失败");
        }
    };
    // Migration 20260727-10 (原 024, proxy_log): group_name → group_key（幂等：探测列存在性）。
    let has_log_group_key = conn
        .prepare("PRAGMA table_info(proxy_log)")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == "group_key");
    if !has_log_group_key {
        let _ = conn.execute(
            "ALTER TABLE proxy_log RENAME COLUMN group_name TO group_key",
            [],
        );
    }
    // Migration 20260727-11 (原 028): idx_proxy_log_platform_id / idx_proxy_log_group_key 偏索引。
    // 20260727-14 又把它们 DROP，故不再创建：否则每次启动先全表建两条索引再删（GB 级库数秒）。
    // Migration 20260727-12 (原 031 ①): idx_proxy_log_group_key_stats 覆盖索引。
    let _ = conn.execute(
                    "CREATE INDEX IF NOT EXISTS idx_proxy_log_group_key_stats \
                     ON proxy_log(group_key, est_cost, input_tokens, output_tokens, cache_tokens, status_code) \
                     WHERE deleted_at = 0",
                    [],
                );
    // Migration 原编号 032: stats_agg_hourly 建表 + 存量回填 → 已迁回主库 run_migrations_late
    // （20260727-16，落 main DB）。proxy_log 仍留 log.db，跨库数据搬迁由 s2 负责。
    // Migration 20260727-13 (原 033): 删 proxy_log.is_final 列。
    let _ = conn.execute("ALTER TABLE proxy_log DROP COLUMN is_final", []);
    // Migration 20260727-14 (原 034): proxy_log 索引精简 + 复合化 + ANALYZE。
    let _ = conn.execute("DROP INDEX IF EXISTS idx_proxy_log_group", []);
    let _ = conn.execute("DROP INDEX IF EXISTS idx_proxy_log_platform", []);
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_status_created \
                     ON proxy_log(status_code, created_at) WHERE deleted_at = 0",
        [],
    );
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_platform_created \
                     ON proxy_log(platform_id, created_at) WHERE deleted_at = 0",
        [],
    );
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_group_created \
                     ON proxy_log(group_key, created_at) WHERE deleted_at = 0",
        [],
    );
    let _ = conn.execute("DROP INDEX IF EXISTS idx_proxy_log_status", []);
    let _ = conn.execute("DROP INDEX IF EXISTS idx_proxy_log_platform_id", []);
    let _ = conn.execute("DROP INDEX IF EXISTS idx_proxy_log_group_key", []);
    // 一次性：ANALYZE 扫全部索引，大库（GB 级）每次启动重跑会拖慢冷启动。
    run_once(conn, "20260727-14-analyze", |c| {
        c.execute("ANALYZE proxy_log", []).map(|_| ())
    });
    // Migration 20260727-15 (原 035, proxy_log/stats_agg 部分): 删冗余索引。
    // 注：stats-agg-to-main-db s1 后 stats_agg 索引建在主库 20260727-16（idx_stats_agg_time /
    // idx_stats_agg_platform）；此处对 idx_stats_agg_model/group 走 log.db DROP IF EXISTS
    // 是 cosmetic no-op（log.db 此前若建过则删，无则空转，幂等）。
    let _ = conn.execute("DROP INDEX IF EXISTS idx_stats_agg_model", []);
    let _ = conn.execute("DROP INDEX IF EXISTS idx_stats_agg_group", []);
    let _ = conn.execute("DROP INDEX IF EXISTS idx_proxy_log_created", []);
    // Migration 20260727-16 (原 046, proxy_log 部分): CPA 数据清理。cpa_pids 由主库预查传入。
    // 注：`DELETE FROM stats_agg_hourly` 在 stats-agg-to-main-db s1 后 log.db 不再有
    // 此表 → execute 报 no such table，被 `let _ =` 吞掉（cosmetic no-op）。
    // CPA stats_agg 行清理由 schema.rs Phase 1 `cleanup_cpa_stats_agg` 在主库补做（s5）。
    for pid in cpa_pids {
        let _ = conn.execute("DELETE FROM proxy_log WHERE platform_id = ?1", params![pid]);
        let _ = conn.execute(
            "DELETE FROM stats_agg_hourly WHERE platform_id = ?1",
            params![pid],
        );
    }
    // Migration 20260727-17 (原 047) 已废：proxy_log.cli_proxy_provider_id 随 CLI 代理功能
    // 移除，ADD 语句删除，存量库由下方 20260910-02 DROP COLUMN 清理。
    // Migration 20260824-01 (票 06 stream-full-log): proxy_log 加 done 终态列，取代
    // `response_body == "[stream]"` 哨兵的终态判定（log.rs 背压/聚合 gate/快照移除）。
    ensure(
        "done",
        "ALTER TABLE proxy_log ADD COLUMN done INTEGER NOT NULL DEFAULT 0",
    );
    // 回填 ①：历史真实终态行（status!=0 且非哨兵）标 done=1。
    // 关日志正文的非流式行 response_body='' 也算终态（哨兵只在流式路径写入）。
    // 一次性：下面两条无索引可用，每次启动都会全表扫描 / 重写整张 proxy_log（GB 级库启动慢的根因）。
    run_once(conn, "20260824-01-done-backfill", |c| {
        c.execute(
            "UPDATE proxy_log SET done = 1 WHERE status_code != 0 AND response_body != '[stream]' AND done = 0",
            [],
        )?;
        c.execute(
            "UPDATE proxy_log SET done = 1, response_body = '' WHERE response_body = '[stream]'",
            [],
        )?;
        Ok(())
    });
    // Migration 20260827-01 (票 10 field-trace): proxy_log 加 field_trace 列，
    // 承载出站 body 构造中被丢弃 / 被改写的字段名留痕（只记名不记值）。
    // 存量行按 DEFAULT '' 补齐 = 「无留痕」，语义正确，无需回填。
    ensure(
        "field_trace",
        "ALTER TABLE proxy_log ADD COLUMN field_trace TEXT NOT NULL DEFAULT ''",
    );
    // Migration 20260727-19 (原 031 ②): notification 时间索引（从主库迁入 log.db）。
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_notification_created ON notification(created_at)",
        [],
    );
    // Migration 20260727-20 (原 049): notification 表归属 log.db —— 接收主库迁出的历史行。
    // 行由 init_tables Phase 1 从主库残留 notification 表读出（同批 DROP 主库表）；
    // 本处回填 log.db.notification（DDL 由 run_migrations_proxy_log_early 017 建好）。
    // 幂等：主库表已 DROP 后续启动 notif_rows 空 → for 空转，不重复写入。
    for (t, title, body, ts) in notif_rows {
        let _ = conn.execute(
            "INSERT INTO notification (notif_type, title, body, created_at) \
                         VALUES (?1, ?2, ?3, ?4)",
            params![t, title, body, ts],
        );
    }
    // Migration 20260910-02 (cli-proxy-removal): proxy_log 去 cli_proxy_provider_id 列
    // （20260727-17 加入，随 CLI 代理功能移除）。该列无索引、非主键，SQLite 3.35+ 可直接
    // DROP COLUMN，无需整表重建。幂等：列已不存在 → 语句报错被 `let _ =` 吞。
    let _ = conn.execute("ALTER TABLE proxy_log DROP COLUMN cli_proxy_provider_id", []);
    // Migration 20260928-03 (cache-write 记账): proxy_log 加 cache_write_tokens 列——
    // Anthropic `cache_creation_input_tokens` 此前全链路未采集（input_tokens 不含缓存写入，
    // cache_tokens 只记读），重度 prompt caching 工作负载 token/est_cost 双少计。
    // 存量行 DEFAULT 0 补齐 = 历史无采集，语义正确，无需回填。
    ensure(
        "cache_write_tokens",
        "ALTER TABLE proxy_log ADD COLUMN cache_write_tokens INTEGER NOT NULL DEFAULT 0",
    );
    // Migration 20261028-01 (B3 cache 5m/1h 拆价): proxy_log 加 cache_write_1h_tokens 列——
    // Anthropic `cache_creation.ephemeral_1h_input_tokens` 独立落库，计价走 `price.cache_write_1h`
    // 档（2× input 价）。存量行 DEFAULT 0 补齐 = 历史无采集，语义正确，无需回填。
    ensure(
        "cache_write_1h_tokens",
        "ALTER TABLE proxy_log ADD COLUMN cache_write_1h_tokens INTEGER NOT NULL DEFAULT 0",
    );
    // Migration 20261001-01 (perf-backend O5): proxy_log 三个读侧窄索引，堵界面查询随
    // 行数线性变慢（票 03 实测 scaled 20.5 万行：L3 计数 56ms / L8 最近测试 57ms /
    // L11 mitm 未计入 39ms，加索引后 0.96 / 0.00 / 0.01ms）。索引列（source_protocol /
    // platform_id / blocked_reason）在请求生命周期内不变，proxy_log 整行重写不触发
    // 索引维护，写入代价极小（spec V5 复测量）。blocked_reason 无 deleted_at 过滤
    //（count_mitm_opaque 不筛 deleted_at），故不带 WHERE。
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_source_protocol_created \
         ON proxy_log(source_protocol, created_at) WHERE deleted_at = 0",
        [],
    );
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_platform_protocol_created \
         ON proxy_log(platform_id, source_protocol, created_at) WHERE deleted_at = 0",
        [],
    );
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_blocked_reason_created \
         ON proxy_log(blocked_reason, created_at)",
        [],
    );
    // Migration 20261001-02 (perf-backend O6): proxy_log 加 body_omitted 布尔列——日志写入
    // 队列字节预算超限、消息降级为「只含元数据」时置位（写侧 aidog_core log.rs），日志详情
    // 页据此显示「正文已省略」标记。正文列保持空串、不写占位文字（CLAUDE.md「Proxy 日志」段：
    // body 列不承载控制语义）。存量行 DEFAULT 0 补齐 = 历史无降级，语义正确，无需回填。
    ensure(
        "body_omitted",
        "ALTER TABLE proxy_log ADD COLUMN body_omitted INTEGER NOT NULL DEFAULT 0",
    );
    // Migration 20261024-01 (代理日志-路由决策直观化 票 01): proxy_log 加 routing 列——
    // 路由决策快照 JSON（评估过的候选平台 + 排除原因标签 + 位置标签 + 路由模式），
    // 与 attempts 列同模式。元数据：不受 log_user_request / log_upstream_request
    // 开关控制，恒落库（不进两侧「原始信息」列集）。存量行 DEFAULT '' 补齐 =
    // 无快照（旧版行），语义正确，无需回填。
    ensure(
        "routing",
        "ALTER TABLE proxy_log ADD COLUMN routing TEXT NOT NULL DEFAULT ''",
    );
    // Migration 20261030-01 (请求流向 票 02): proxy_log 加 client 列——请求进入时按 UA 归类的
    // 客户端代码（claude_code/codex/pi/cursor/windsurf/gemini_cli/other）。存量行 '' = 未知，不回填。
    ensure(
        "client",
        "ALTER TABLE proxy_log ADD COLUMN client TEXT NOT NULL DEFAULT ''",
    );
    // Migration 20261030-03: proxy_log 加 user_agent 列——入站原始 UA（截断 256 字符），日志页展示用。
    // 存量行 '' = 未知，不回填；不进 stats_agg_hourly（聚合只用 client 代码）。
    ensure(
        "user_agent",
        "ALTER TABLE proxy_log ADD COLUMN user_agent TEXT NOT NULL DEFAULT ''",
    );
    // Migration 20261107-01 (magpie 票 08 会话归组): proxy_log 加 session_key 列——入站请求
    // 派生的会话归组键（anthropic metadata.user_id 的 session UUID / openai 系 session_id /
    // header x-session-id，派生在 aidog_core gateway::proxy::derive_session_key）。元数据：
    // 不受 log_user_request / log_upstream_request 开关控制。存量行 '' = 未归组（spec D4a
    // 不回填，空键不参与聚合），语义正确，无需回填。附 (session_key, created_at) 读侧窄索引
    // 供会话聚合查询（同 20261001-01 idiom）。
    ensure(
        "session_key",
        "ALTER TABLE proxy_log ADD COLUMN session_key TEXT NOT NULL DEFAULT ''",
    );
    let _ = conn.execute(
        "CREATE INDEX IF NOT EXISTS idx_proxy_log_session_created \
         ON proxy_log(session_key, created_at) WHERE deleted_at = 0",
        [],
    );
    purge_non_ai_connect_rows(conn);
    // Migration 20261109-02 (代理日志-MITM隧道 票 02): proxy_log 加隧道上/下行字节数两列，
    // 仅 http-connect（AI 隧道）行写值，存量行 0 无需回填。
    for col in ["up_bytes", "down_bytes"] {
        ensure(col, &format!("ALTER TABLE proxy_log ADD COLUMN {col} INTEGER NOT NULL DEFAULT 0"));
    }
    // Migration 20261110-01: proxy_log 加 request_class / agent_type 两列——Claude Code 网关提示头
    // `x-claude-code-request-class` / `x-claude-code-agent-type`（入口解析，元数据恒记录）。
    // 存量行 '' = 无，不回填。
    for col in ["request_class", "agent_type"] {
        ensure(col, &format!("ALTER TABLE proxy_log ADD COLUMN {col} TEXT NOT NULL DEFAULT ''"));
    }
    // Migration 20261110-03: proxy_log 再加 7 列——Claude Code 网关提示头 prompt-id / session-id /
    // agent-id / parent-agent-id / compaction / context-compacted / prev-tool-durations（入口解析，
    // 元数据恒记录）。存量行 '' = 无，不回填。prompt_id / session_id 附窄索引供日志列表按它们筛选。
    for col in ["prompt_id", "session_id", "agent_id", "parent_agent_id", "compaction", "context_compacted", "prev_tool_durations"] {
        ensure(col, &format!("ALTER TABLE proxy_log ADD COLUMN {col} TEXT NOT NULL DEFAULT ''"));
    }
    // Migration 20261124-01 (生图 fee_state 展示): proxy_log 加 fee_state 列——生图请求终态
    // 费用状态（known / estimated / unknown / incomplete，票 03 口径），元数据恒落库，不受
    // log_user_request / log_upstream_request 开关控制。存量行 '' = 生图功能前的历史行，
    // 不回填不臆造（展示层空值不显示该条目）。
    ensure(
        "fee_state",
        "ALTER TABLE proxy_log ADD COLUMN fee_state TEXT NOT NULL DEFAULT ''",
    );
    for col in ["prompt_id", "session_id"] {
        let _ = conn.execute(
            &format!("CREATE INDEX IF NOT EXISTS idx_proxy_log_{col} ON proxy_log({col}) WHERE deleted_at = 0"),
            [],
        );
    }
    migrate_request_log(conn)?;
    Ok(())
}

/// platform.db 的 late migrations（platform.db 库内序 20260727-01..16 + 20260729-01，原 `run_migrations_late`
/// 内所有操作 platform / "group" / group_platform 的迁移: 原 022 auto_group /
/// 023–024 group 重建 / 025 GLM coding_plan 回填 / 026 breaker backfill + 列裁剪 / 027 is_default /
/// 029 level_priority / 036 expires_at / 037 last_error / 038 env_vars / 039 last_error 重提 /
/// 044 extra / 046 CPA 清理 / 20260729-01 清 W2 peak_hours 副本 /
/// 20260829-01 extra 键 time_models→time_windows / 20260829-02 extra 键 peak_hours→peak）。
///
/// 由 `Db::init_tables` Phase 3 在 `call_platform_traced` 闭包内、紧随
/// `run_migrations_platform_early` 之后调用。fresh install：platform_early 已建现代 schema，
/// 本函数各 ALTER 因 duplicate column 被 `let _ =` 吞 / 各 PRAGMA 探测分支跳过 → 全幂等空转。
/// 存量库（经 Phase 3 INSERT OR IGNORE 回填行）：列补齐 + 历史 data 回填逐条重放，幂等。
pub fn run_migrations_platform_late(conn: &Connection) -> SqlResult<()> {
    // Migration 20260727-01 (原 012): Kimi Code Plan endpoint client_type 修正（codex_tui→claude_code）。
    // 根因：Platforms.tsx 预设曾把 kimi coding openai endpoint 配为 codex_tui，
    // 但 Kimi coding 上游拒绝 Codex（只接 Kimi CLI/Claude Code/Roo Code/Kilo Code）。
    // 扫描已有 kimi 平台 endpoints JSON，修正该 endpoint 身份。幂等：仅改 codex_tui，已 claude_code 不动。
    if let Ok(mut stmt) =
        conn.prepare("SELECT id, endpoints FROM platform WHERE platform_type = 'kimi'")
    {
        let rows: Vec<(i64, String)> = stmt
            .query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))
            .ok()
            .map(|iter| iter.filter_map(Result::ok).collect())
            .unwrap_or_default();
        for (id, endpoints_json) in rows {
            let mut eps = parse_endpoints(&endpoints_json);
            let mut changed = false;
            for ep in &mut eps {
                if ep.protocol == Protocol::OpenAI
                    && ep.coding_plan
                    && ep.client_type == "codex_tui"
                {
                    ep.client_type = "claude_code".to_string();
                    changed = true;
                }
            }
            if changed {
                let new_json = serialize_endpoints(&eps);
                let _ = conn.execute(
                    "UPDATE platform SET endpoints = ?1 WHERE id = ?2",
                    params![new_json, id],
                );
                tracing::info!(
                    platform_id = id,
                    "migration 20260727-01 (原 012): kimi coding endpoint client_type codex_tui→claude_code"
                );
            }
        }
    }
    // Migration 20260727-02 (原 022): platform auto_group（已在 platform_early 建表时含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN auto_group INTEGER NOT NULL DEFAULT 1",
        [],
    );

    // Migration 20260727-03 (原 023): 移除 group.path（路由纯按 apikey=group_key）+ name 加 UNIQUE。
    // 门控：仅老库（仍有 path 列）重建。已迁移库无 path 列 → 跳过 → group_key 稳定。
    let has_group_path = conn
        .prepare("PRAGMA table_info(\"group\")")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == "path");
    if has_group_path {
        conn.execute_batch(
            r#"CREATE TABLE IF NOT EXISTS "group_new" (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    name                 TEXT NOT NULL DEFAULT '',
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
    UNIQUE(name)
);
INSERT INTO "group_new"
    (id, name, routing_mode, auto_from_platform, source_protocol, model_mappings,
     request_timeout_secs, connect_timeout_secs, created_at, updated_at, deleted_at,
     sort_order, max_retries)
SELECT
    id, name, routing_mode, auto_from_platform, source_protocol, model_mappings,
    request_timeout_secs, connect_timeout_secs, created_at, updated_at, deleted_at,
    sort_order, max_retries
FROM "group";
DROP TABLE "group";
ALTER TABLE "group_new" RENAME TO "group";
"#,
        )?;
    }
    // Migration 20260727-04 (原 024): group 拆 group_key（密钥/路由/日志归属键）+ name（显示名）。
    let has_group_key = conn
        .prepare("PRAGMA table_info(\"group\")")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == "group_key");
    if !has_group_key {
        conn.execute_batch(
            r#"CREATE TABLE IF NOT EXISTS "group_new" (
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
    UNIQUE(name),
    UNIQUE(group_key)
);
INSERT INTO "group_new"
    (id, name, group_key, routing_mode, auto_from_platform, source_protocol, model_mappings,
     request_timeout_secs, connect_timeout_secs, created_at, updated_at, deleted_at,
     sort_order, max_retries)
SELECT
    id, name, name, routing_mode, auto_from_platform, source_protocol, model_mappings,
    request_timeout_secs, connect_timeout_secs, created_at, updated_at, deleted_at,
    sort_order, max_retries
FROM "group";
DROP TABLE "group";
ALTER TABLE "group_new" RENAME TO "group";
"#,
        )?;
    }

    // Migration 20260727-05 (原 025): GLM Coding Plan anthropic 端点补标 coding_plan=true。
    if let Ok(mut stmt) =
        conn.prepare("SELECT id, endpoints FROM platform WHERE platform_type = 'glm'")
    {
        let rows: Vec<(i64, String)> = stmt
            .query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))
            .ok()
            .map(|iter| iter.filter_map(Result::ok).collect())
            .unwrap_or_default();
        for (id, endpoints_json) in rows {
            let mut eps = parse_endpoints(&endpoints_json);
            let is_coding_plan = eps
                .iter()
                .any(|ep| ep.coding_plan && ep.protocol == Protocol::OpenAI);
            if !is_coding_plan {
                continue;
            }
            let mut changed = false;
            for ep in &mut eps {
                if ep.protocol == Protocol::Anthropic && !ep.coding_plan {
                    ep.coding_plan = true;
                    changed = true;
                }
            }
            if changed {
                let new_json = serialize_endpoints(&eps);
                let _ = conn.execute(
                    "UPDATE platform SET endpoints = ?1 WHERE id = ?2",
                    params![new_json, id],
                );
                tracing::info!(
                    platform_id = id,
                    "migration 20260727-05 (原 025): glm coding-plan anthropic endpoint coding_plan→true"
                );
            }
        }
    }

    // Migration 20260727-06 (原 026): platform 表精简 —— 删 auto_group(原 022) + 3 breaker 列(原 016)，
    // backfill 进 extra JSON 后 DROP 4 列。已迁移库跳过（PRAGMA 探测）。
    let has_breaker_col = conn
        .prepare("PRAGMA table_info(platform)")?
        .query_map([], |r| r.get::<_, String>(1))?
        .filter_map(Result::ok)
        .any(|c| c == "breaker_failure_threshold");
    if has_breaker_col {
        let rows: Vec<(i64, String, i64, i64, i64)> = {
            let mut stmt = conn.prepare(
                            "SELECT id, extra, breaker_failure_threshold, breaker_open_secs, breaker_half_open_max FROM platform",
                        )?;
            let mapped = stmt.query_map([], |r| {
                Ok((
                    r.get::<_, i64>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, i64>(2)?,
                    r.get::<_, i64>(3)?,
                    r.get::<_, i64>(4)?,
                ))
            })?;
            mapped.filter_map(Result::ok).collect()
        };
        for (id, extra, ft, _os, hom) in rows {
            if ft == 0 && hom == 0 {
                continue;
            }
            let breaker = crate::models::PlatformBreaker {
                failure_threshold: ft.max(0) as u32,
                half_open_max: hom.max(0) as u32,
            };
            let new_extra = crate::models::merge_breaker_into_extra(&extra, &breaker);
            conn.execute(
                "UPDATE platform SET extra = ?1 WHERE id = ?2",
                params![new_extra, id],
            )?;
        }
        let _ = conn.execute(
            "ALTER TABLE platform DROP COLUMN breaker_failure_threshold",
            [],
        );
        let _ = conn.execute("ALTER TABLE platform DROP COLUMN breaker_open_secs", []);
        let _ = conn.execute("ALTER TABLE platform DROP COLUMN breaker_half_open_max", []);
        let _ = conn.execute("ALTER TABLE platform DROP COLUMN auto_group", []);
        tracing::info!(
            "migration 20260727-06 (原 026): backfilled breaker into extra + dropped auto_group/breaker_* columns"
        );
    }

    // Migration 20260727-07 (原 027): 默认分组标记（已在 platform_early 建表含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE \"group\" ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0",
        [],
    );

    // Migration 20260727-08 (原 029): group_platform level_priority（已在 platform_early 建表含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE group_platform ADD COLUMN level_priority INTEGER NOT NULL DEFAULT 5",
        [],
    );

    // Migration 20260727-09 (原 036): platform 过期时间（已在 platform_early 建表含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0",
        [],
    );

    // Migration 20260727-10 (原 037): 平台最近一次错误信息（已在 platform_early 建表含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN last_error TEXT NOT NULL DEFAULT ''",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN last_error_at INTEGER NOT NULL DEFAULT 0",
        [],
    );

    // Migration 20260727-11 (原 038): group 自定义环境变量（已在 platform_early 建表含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE \"group\" ADD COLUMN env_vars TEXT NOT NULL DEFAULT '[]'",
        [],
    );
    run_once(
        conn,
        "20261116-01-clear-group-env-vars",
        clear_legacy_group_env_vars,
    );

    // Migration 20260727-12 (原 039): 重写历史 last_error 残留完整 JSON body 为提取后 message。
    reextract_legacy_last_error(conn);

    // Migration 20260727-13 (原 044): group.extra JSON 列（已在 platform_early 建表含此列，ALTER 幂等）。
    let _ = conn.execute(
        "ALTER TABLE \"group\" ADD COLUMN extra TEXT NOT NULL DEFAULT ''",
        [],
    );

    // Migration 20260727-14 (原 045) 已废：cli_proxy_provider 建表随 CLI 代理功能移除，
    // 建表语句删除，存量库的该表由下方 20260910-01 DROP。

    // Migration 20260727-15 (原 046): 清理旧 CPA(CLIProxyAPI) 平台数据 —— platform.db 部分。
    // proxy_log 删除归 run_migrations_proxy_log_late（log.db，cpa_pids 预查传入）；
    // stats_agg_hourly 删除归 schema.rs Phase 1 cleanup_cpa_stats_agg（主库，s5）。
    // 幂等：无 cpa 行时 DELETE 0 行不报错；每次启动重跑无副作用。
    let _ = conn.execute(
        "DELETE FROM group_platform WHERE platform_id IN \
                     (SELECT id FROM platform WHERE platform_type LIKE '\"cpa-%')",
        [],
    );
    let _ = conn.execute(
        "DELETE FROM platform WHERE platform_type LIKE '\"cpa-%'",
        [],
    );

    // Migration 20260727-16 (原 048) 已废：cli_proxy_provider.quota 列随建表一并移除。

    // Migration 20260729-01: 清 platform.extra.peak_hours 里「导入默认配置」历史遗留的
    // W2 副本（preset 已改 bundled 值，用户点过导入按钮复制进 extra 的旧窗口删不掉，
    // model-price-time-tiers design.md §7）。幂等：命中窗口已删/无 peak_hours 键 → 空转。
    strip_w2_peak_hours_copies(conn);

    // Migration 20260829-01 (peak-rename 票 03): platform.extra 键 time_models → time_windows
    // （词汇统一，行为零变）。幂等：无旧键 → 空转；新旧键并存取新键并 warn（异常态）。
    rename_extra_time_models_to_windows(conn);

    // Migration 20260829-02 (peak-rename 票 04): platform.extra 键 peak_hours → peak
    // （词汇统一，行为零变）。幂等：无旧键 → 空转；新旧键并存取新键并 warn（异常态）。
    rename_extra_peak_hours_to_peak(conn);

    // Migration 20261102-01 (平台-模型多选 票 01): platform.models 与 extra.time_windows[].models
    // 的单值槽位 → 单元素数组（单向，旧版程序读数组会回落空配置）。幂等：已是数组 → 原样。
    listify_platform_models(conn);

    // Migration 20261110-11 (时段档-模型配置对齐 票 02): 已有时段档补齐平台默认 embedding / rerank（一次性，标记门控）。
    // 须在 listify 之后：槽位值此时已统一为数组。
    backfill_time_rule_dedicated_models(conn);

    // Migration 20261110-13 (时段档-模型配置对齐 票 03): 已有时段档补本档内置槽开关（取平台级开关，排除自定义槽名）。
    backfill_time_rule_slot_switches(conn);

    // Migration 20261110-14 (限频规则-合并 票 01): extra.rate_limits 旧 models / windows → rules。
    migrate_rate_limits_to_rules(conn);

    // Migration 20261110-12 (请求尝试-逐次重算 票 01): 全部分组 max_retries 置 10（一次性，标记门控）。
    reset_group_max_attempts(conn);

    // Migration 20260901-01 (quota-scripts T4): platform.quota_script 物化列。
    // 用户保存平台 / 选变体时从 registry 选中变体写入选中脚本正文；空 = 未物化，
    // 执行时回落 registry 首条变体（零配置开箱即用）。已在 platform_early 建表
    // 含此列，ALTER 幂等（同 036 expires_at 先例）。
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN quota_script TEXT NOT NULL DEFAULT ''",
        [],
    );

    // Migration 20260910-01 (cli-proxy-removal): CLI 代理功能整体移除。
    // 存量 cli-proxy 平台行删除（协议变体已从 Protocol 枚举移除，留着会回落 anthropic
    // 且 base_url 为空 → 永远请求失败的坏行）；关联 group_platform 一并清理；provider 表 DROP。
    // platform_type 由 serde_json::to_string 写入，值带引号，两种形态都匹配。
    let _ = conn.execute(
        "DELETE FROM group_platform WHERE platform_id IN \
         (SELECT id FROM platform WHERE platform_type IN ('\"cli-proxy\"', 'cli-proxy'))",
        [],
    );
    let _ = conn.execute(
        "DELETE FROM platform WHERE platform_type IN ('\"cli-proxy\"', 'cli-proxy')",
        [],
    );
    let _ = conn.execute("DROP TABLE IF EXISTS cli_proxy_provider", []);

    // Migration 20260916-01 (response_inline 票 02): platform.rate_limit 物化列。
    // 上游响应头自带的**速率限制**余量（每分钟能发多少），与 est_coding_plan 承载的
    // **套餐额度**（周期内还剩多少）是两个维度，故独立成列不复用。
    // 空串 = 该平台从未返回过可识别的速率限制头。ALTER 幂等（同 quota_script 先例）。
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN rate_limit TEXT NOT NULL DEFAULT ''",
        [],
    );

    // Migration 20260926-01 (quota-ia 票 08): platform.quota_source 配额方式互斥开关。
    // ''（存量未标）读侧一律当 auto；manual = 手动预算（脚本侧不生效，has_quota_script 短路）。
    // 幂等：ALTER 重复报错吞掉；三条 UPDATE 按数据存在性判定，二次执行空转。
    // both 并存（脚本配置 + 预算同在）= 脚本赢清预算（票 02）。
    let _ = conn.execute(
        "ALTER TABLE platform ADD COLUMN quota_source TEXT NOT NULL DEFAULT ''",
        [],
    );
    let _ = conn.execute(
        "UPDATE platform SET quota_source = 'auto' \
         WHERE quota_script != '' OR extra LIKE '%\"quota_custom_script\"%' OR extra LIKE '%\"quota_script_id\"%'",
        [],
    );
    let _ = conn.execute(
        "UPDATE platform SET quota_source = 'manual' \
         WHERE quota_source = '' AND manual_budgets NOT IN ('', '[]')",
        [],
    );
    let _ = conn.execute(
        "UPDATE platform SET manual_budgets = '[]' \
         WHERE quota_source = 'auto' AND manual_budgets NOT IN ('', '[]')",
        [],
    );
    // Migration 20260928-02: platform.name 存量去重（platform-name-unique spec）。
    // 保留每组重名中最小 id 的原名，其余加 `-{8 位随机}` 后缀；幂等（二次执行无重名组可扫）。
    // 新写入路径（create/update/import）同批已加唯一性检查，本迁移只清历史存量。
    // 守卫：老库 fixture 可能尚无 platform 表 / deleted_at 列（platform_early 才补），此时跳过。
    let platform_col = |col: &str| -> bool {
        table_exists(conn, "platform")
            && conn
                .prepare("PRAGMA table_info(platform)")
                .map(|mut s| {
                    s.query_map([], |r| r.get::<_, String>(1))
                        .map(|it| it.filter_map(Result::ok).any(|c| c == col))
                        .unwrap_or(false)
                })
                .unwrap_or(false)
    };
    if platform_col("deleted_at") && platform_col("name") {
        let dup_names: Vec<String> = conn
            .prepare(
                "SELECT name FROM platform WHERE deleted_at = 0 GROUP BY name HAVING COUNT(*) > 1",
            )?
            .query_map([], |r| r.get(0))?
            .filter_map(Result::ok)
            .collect();
        for n in dup_names {
            let ids: Vec<i64> = conn
                .prepare("SELECT id FROM platform WHERE deleted_at = 0 AND name = ?1 ORDER BY id")?
                .query_map(params![n], |r| r.get(0))?
                .filter_map(Result::ok)
                .collect();
            for id in ids.iter().skip(1) {
                let new_name = crate::platform::unique_platform_name(conn, &n, Some(*id));
                let _ = conn.execute(
                    "UPDATE platform SET name = ?1, updated_at = ?2 WHERE id = ?3",
                    params![new_name, crate::now(), id],
                );
            }
            tracing::info!(
                name = %n,
                renamed = ids.len() - 1,
                "migration 20260928-02: 重名平台加随机后缀（保留最小 id 原名）"
            );
        }
    }
    // Migration 20260928-04: 移除 least_latency 路由模式（用户拍板 2026-09-28）。
    // 存量分组改用 load_balance（from_str_or_default 同口径兜底；serde 枚举已删该变体，
    // 不迁移则旧行反序列化报错）。幂等：二次执行无 least_latency 行可改。
    let n = conn.execute(
        "UPDATE \"group\" SET routing_mode = 'load_balance' WHERE routing_mode = 'least_latency'",
        [],
    );
    if let Ok(changed) = n
        && changed > 0
    {
        tracing::info!(
            changed,
            "migration 20260928-04: least_latency 分组迁移至 load_balance"
        );
    }
    // Migration 20260928-01: platform_health_state 持久化表（routing-health-optim R4）。
    // 熔断 Open / quota / auth 冷却截止 / connect 失败标记写穿落盘，代理重启时恢复
    // （过期即弃——重启后死站不再回满血候选，第一波请求不重撞）。幂等：IF NOT EXISTS。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS platform_health_state (
            platform_id INTEGER PRIMARY KEY,
            breaker_state TEXT NOT NULL DEFAULT 'closed',
            breaker_until_ms INTEGER NOT NULL DEFAULT 0,
            quota_cooldown_until_ms INTEGER NOT NULL DEFAULT 0,
            auth_cooldown_until_ms INTEGER NOT NULL DEFAULT 0,
            balance_cooldown_until_ms INTEGER NOT NULL DEFAULT 0,
            last_connect_fail_ms INTEGER NOT NULL DEFAULT 0,
            updated_at INTEGER NOT NULL DEFAULT 0
        );",
    )?;
    // Migration 20261004-01（plat-select-status）：402 余额冷却拆独立列。存量库 ALTER 补列
    // （幂等：已存在时报错忽略，与上方各 `let _ =` ALTER 同 idiom）。
    let _ = conn.execute(
        "ALTER TABLE platform_health_state ADD COLUMN balance_cooldown_until_ms INTEGER NOT NULL DEFAULT 0",
        [],
    );
    // Migration 20261110-14（路由-尝试轮与熔断退避 票 03）：熔断按时间翻倍所需的连续失败次数与
    // 最近失败时刻（准入按请求分组模式现算；原 breaker_until_ms 退为仅展示）。幂等同上。
    let _ = conn.execute(
        "ALTER TABLE platform_health_state ADD COLUMN breaker_fails INTEGER NOT NULL DEFAULT 0",
        [],
    );
    let _ = conn.execute(
        "ALTER TABLE platform_health_state ADD COLUMN breaker_last_fail_ms INTEGER NOT NULL DEFAULT 0",
        [],
    );
    // Migration 20261105-02（额度用完排除）：真查判定冷却拆独立列，与 429 冷却分开记。
    let _ = conn.execute(
        "ALTER TABLE platform_health_state ADD COLUMN quota_verdict_until_ms INTEGER NOT NULL DEFAULT 0",
        [],
    );
    // Migration 20261116-01（额度窗口执行）：`quota_window_usage` 用量表（platform.db）。
    // extra.quota_windows 从纯展示升级为真执行：用量持久化落 DB，重启不清零。
    // consumed 随请求累加；window_key 由窗口配置稳定派生（改配置 = 新窗口）；重跑幂等。
    conn.execute_batch(
        "CREATE TABLE IF NOT EXISTS quota_window_usage (
            platform_id INTEGER NOT NULL,
            window_key TEXT NOT NULL,
            window_start_at INTEGER NOT NULL DEFAULT 0,
            consumed REAL NOT NULL DEFAULT 0,
            PRIMARY KEY (platform_id, window_key)
        )",
    )?;
    Ok(())
}

/// W2 峰值窗口指纹：`start_at==1790784000 && multiplier==2.0 && start_hour==0 && end_hour==24`
/// 三条件全中才判定为历史遗留副本（宁漏勿误删用户自建窗口）。
fn is_w2_peak_window(w: &serde_json::Value) -> bool {
    w.get("start_at").and_then(|v| v.as_i64()) == Some(1790784000)
        && w.get("multiplier").and_then(|v| v.as_f64()) == Some(2.0)
        && w.get("start_hour").and_then(|v| v.as_i64()) == Some(0)
        && w.get("end_hour").and_then(|v| v.as_i64()) == Some(24)
}

/// Migration 20260729-01 实体：遍历 `platform.extra` JSON，命中 [`is_w2_peak_window`] 的窗口
/// 从 `peak_hours` 数组移除；数组清空则整个删掉 `peak_hours` 键。其余字段原样保留。
fn strip_w2_peak_hours_copies(conn: &Connection) {
    let rows: Vec<(i64, String)> =
        match conn.prepare("SELECT id, extra FROM platform WHERE extra LIKE '%peak_hours%'") {
            Ok(mut stmt) => stmt
                .query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))
                .ok()
                .map(|iter| iter.filter_map(Result::ok).collect())
                .unwrap_or_default(),
            Err(_) => return,
        };
    let mut cleaned = 0u64;
    for (id, extra) in rows {
        let Ok(mut root) = serde_json::from_str::<serde_json::Value>(&extra) else {
            continue;
        };
        let Some(obj) = root.as_object_mut() else {
            continue;
        };
        let Some(arr) = obj.get("peak_hours").and_then(|v| v.as_array()) else {
            continue;
        };
        if !arr.iter().any(is_w2_peak_window) {
            continue;
        }
        let kept: Vec<serde_json::Value> = arr
            .iter()
            .filter(|w| !is_w2_peak_window(w))
            .cloned()
            .collect();
        if kept.is_empty() {
            obj.remove("peak_hours");
        } else {
            obj.insert("peak_hours".to_string(), serde_json::Value::Array(kept));
        }
        let new_extra = serde_json::to_string(&root).unwrap_or(extra);
        let _ = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            params![new_extra, id],
        );
        cleaned += 1;
    }
    if cleaned > 0 {
        tracing::info!(
            cleaned,
            "migration 20260729-01: 清理 platform.extra 里的 W2 peak_hours 历史副本"
        );
    }
}

/// Migration 20260829-01 实体：遍历 `platform.extra` JSON，`time_models` 键改名 `time_windows`。
/// 新旧键并存（异常态，正常只跑一次）→ **新键优先**，旧键丢弃并 warn；无旧键 → 空转；
/// 其余键原样保留。幂等：跑过一次后旧键不存在 → 再跑全空转。
/// 行筛选按 JSON 键字面量（带引号 `"time_models"`）LIKE 匹配：值里出现裸词不误命中。
fn rename_extra_time_models_to_windows(conn: &Connection) {
    let rows: Vec<(i64, String)> =
        match conn.prepare("SELECT id, extra FROM platform WHERE extra LIKE '%\"time_models\"%'") {
            Ok(mut stmt) => stmt
                .query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))
                .ok()
                .map(|iter| iter.filter_map(Result::ok).collect())
                .unwrap_or_default(),
            Err(_) => return,
        };
    // 单事务包行循环：中途 crash 整批回滚，杜绝半迁移（逐行状态不一致）。外层调用无事务
    //（schema.rs Phase 3 裸跑）→ BEGIN IMMEDIATE 不会嵌套；万一失败（异常态）则裸跑，
    // 退化为旧行为，幂等重跑仍兜底。
    let in_txn = conn.execute_batch("BEGIN IMMEDIATE").is_ok();
    let mut renamed = 0u64;
    for (id, extra) in rows {
        let Ok(mut root) = serde_json::from_str::<serde_json::Value>(&extra) else {
            continue;
        };
        let Some(obj) = root.as_object_mut() else {
            continue;
        };
        let Some(old) = obj.remove("time_models") else {
            continue;
        };
        if obj.contains_key("time_windows") {
            tracing::warn!(
                platform_id = id,
                "migration 20260829-01: extra 同时含 time_models 与 time_windows，保留新键 time_windows（旧键丢弃）"
            );
        } else {
            obj.insert("time_windows".to_string(), old);
        }
        let new_extra = serde_json::to_string(&root).unwrap_or(extra);
        let _ = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            params![new_extra, id],
        );
        renamed += 1;
    }
    // in_txn 门控：BEGIN 失败时连接已在（外层）事务中，裸 COMMIT 会提前提交外层事务。
    if in_txn {
        let _ = conn.execute_batch("COMMIT");
    }
    if renamed > 0 {
        tracing::info!(
            renamed,
            "migration 20260829-01: platform.extra.time_models → time_windows 改名完成"
        );
    }
}

/// Migration 20260829-02 实体：遍历 `platform.extra` JSON，`peak_hours` 键改名 `peak`。
/// 新旧键并存（异常态，正常只跑一次）→ **新键优先**，旧键丢弃并 warn；无旧键 → 空转；
/// 其余键原样保留。幂等：跑过一次后旧键不存在 → 再跑全空转。
/// 行筛选按 JSON 键字面量（带引号 `"peak_hours"`）LIKE 匹配：值里出现裸词不误命中。
fn rename_extra_peak_hours_to_peak(conn: &Connection) {
    let rows: Vec<(i64, String)> =
        match conn.prepare("SELECT id, extra FROM platform WHERE extra LIKE '%\"peak_hours\"%'") {
            Ok(mut stmt) => stmt
                .query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))
                .ok()
                .map(|iter| iter.filter_map(Result::ok).collect())
                .unwrap_or_default(),
            Err(_) => return,
        };
    // 单事务包行循环：中途 crash 整批回滚，杜绝半迁移（逐行状态不一致）。外层调用无事务
    //（schema.rs Phase 3 裸跑）→ BEGIN IMMEDIATE 不会嵌套；万一失败（异常态）则裸跑，
    // 退化为旧行为，幂等重跑仍兜底。
    let in_txn = conn.execute_batch("BEGIN IMMEDIATE").is_ok();
    let mut renamed = 0u64;
    for (id, extra) in rows {
        let Ok(mut root) = serde_json::from_str::<serde_json::Value>(&extra) else {
            continue;
        };
        let Some(obj) = root.as_object_mut() else {
            continue;
        };
        let Some(old) = obj.remove("peak_hours") else {
            continue;
        };
        if obj.contains_key("peak") {
            tracing::warn!(
                platform_id = id,
                "migration 20260829-02: extra 同时含 peak_hours 与 peak，保留新键 peak（旧键丢弃）"
            );
        } else {
            obj.insert("peak".to_string(), old);
        }
        let new_extra = serde_json::to_string(&root).unwrap_or(extra);
        let _ = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            params![new_extra, id],
        );
        renamed += 1;
    }
    // in_txn 门控：BEGIN 失败时连接已在（外层）事务中，裸 COMMIT 会提前提交外层事务。
    if in_txn {
        let _ = conn.execute_batch("COMMIT");
    }
    if renamed > 0 {
        tracing::info!(
            renamed,
            "migration 20260829-02: platform.extra.peak_hours → peak 改名完成"
        );
    }
}

/// Migration 20261102-01 实体：8 槽位字符串 → 单元素数组；空白串 / null 槽位丢弃；数组原样。
/// 返回是否改动。仅处理 JSON 对象，其余形状不动。
fn listify_models_obj(v: &mut serde_json::Value) -> bool {
    let Some(obj) = v.as_object_mut() else {
        return false;
    };
    let mut changed = false;
    for key in ["default", "sonnet", "opus", "haiku", "gpt", "jev", "embedding", "rerank"] {
        match obj.get(key) {
            Some(serde_json::Value::String(s)) => {
                let s = s.trim().to_string();
                if s.is_empty() {
                    obj.remove(key);
                } else {
                    obj.insert(key.to_string(), serde_json::json!([s]));
                }
                changed = true;
            }
            Some(serde_json::Value::Null) => {
                obj.remove(key);
                changed = true;
            }
            _ => {}
        }
    }
    changed
}

/// Migration 20261102-01 实体。单事务（同 20260829-02：BEGIN IMMEDIATE，in_txn 门控 COMMIT）；
/// 损坏 JSON 行跳过并 warn，不中断。
pub(crate) fn listify_platform_models(conn: &Connection) -> u64 {
    let rows: Vec<(i64, String, String)> =
        match conn.prepare("SELECT id, models, extra FROM platform") {
            Ok(mut stmt) => stmt
                .query_map([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
                .ok()
                .map(|iter| iter.filter_map(Result::ok).collect())
                .unwrap_or_default(),
            Err(_) => return 0,
        };
    let in_txn = conn.execute_batch("BEGIN IMMEDIATE").is_ok();
    let mut updated = 0u64;
    for (id, models, extra) in rows {
        let mut new_models = None;
        if !models.trim().is_empty() {
            match serde_json::from_str::<serde_json::Value>(&models) {
                Ok(mut v) => {
                    if listify_models_obj(&mut v) {
                        new_models = serde_json::to_string(&v).ok();
                    }
                }
                Err(_) => tracing::warn!(platform_id = id, "migration 20261102-01: models 非法 JSON，跳过"),
            }
        }
        let mut new_extra = None;
        if extra.contains("\"time_windows\"") {
            match serde_json::from_str::<serde_json::Value>(&extra) {
                Ok(mut root) => {
                    let mut changed = false;
                    if let Some(rules) = root.get_mut("time_windows").and_then(|t| t.as_array_mut()) {
                        for rule in rules {
                            if let Some(m) = rule.get_mut("models") {
                                changed |= listify_models_obj(m);
                            }
                        }
                    }
                    if changed {
                        new_extra = serde_json::to_string(&root).ok();
                    }
                }
                Err(_) => tracing::warn!(platform_id = id, "migration 20261102-01: extra 非法 JSON，跳过"),
            }
        }
        if new_models.is_some() || new_extra.is_some() {
            match conn.execute(
                "UPDATE platform SET models = ?1, extra = ?2 WHERE id = ?3",
                params![new_models.unwrap_or(models), new_extra.unwrap_or(extra), id],
            ) {
                Ok(_) => updated += 1,
                Err(e) => tracing::warn!(platform_id = id, error = %e, "migration 20261102-01: UPDATE 失败，跳过"),
            }
        }
    }
    if in_txn {
        let _ = conn.execute_batch("COMMIT");
    }
    if updated > 0 {
        tracing::info!(updated, "migration 20261102-01: platform.models 单值 → 数组 完成");
    }
    updated
}

/// Migration 20261110-13（时段档-模型配置对齐 票 03）：每条时段档有自己的内置槽开关集合 `disabled_slots`。
/// 对缺该键的已有档写入平台级内置槽开关（`disabled_slots` ∪ 旧键 `soft_disabled_slots`，排除自定义槽名），
/// 升级前后时段内行为不变。幂等：已有该键（含空数组）的档不覆盖，二次运行零变化。损坏 JSON 跳过并 warn。
pub(crate) fn backfill_time_rule_slot_switches(conn: &Connection) -> u64 {
    const BUILTIN: [&str; 8] = ["default", "opus", "sonnet", "haiku", "gpt", "jev", "embedding", "rerank"];
    let rows: Vec<(i64, String)> = match conn.prepare("SELECT id, extra FROM platform") {
        Ok(mut stmt) => stmt
            .query_map([], |r| Ok((r.get(0)?, r.get(1)?)))
            .ok()
            .map(|iter| iter.filter_map(Result::ok).collect())
            .unwrap_or_default(),
        Err(_) => return 0,
    };
    if conn.execute_batch("BEGIN IMMEDIATE").is_err() {
        return 0;
    }
    let mut updated = 0u64;
    for (id, extra) in rows {
        if !extra.contains("\"time_windows\"") {
            continue;
        }
        let Ok(mut root) = serde_json::from_str::<serde_json::Value>(&extra) else {
            tracing::warn!(platform_id = id, "migration 20261110-13: extra 非法 JSON，跳过");
            continue;
        };
        let mut switches: Vec<serde_json::Value> = Vec::new();
        for key in ["disabled_slots", "soft_disabled_slots"] {
            for s in root.get(key).and_then(|v| v.as_array()).into_iter().flatten().filter_map(|x| x.as_str()) {
                let v = serde_json::Value::from(s);
                if BUILTIN.contains(&s) && !switches.contains(&v) {
                    switches.push(v);
                }
            }
        }
        let mut changed = false;
        for rule in root
            .get_mut("time_windows")
            .and_then(|t| t.as_array_mut())
            .into_iter()
            .flatten()
        {
            if let Some(o) = rule.as_object_mut()
                && !o.contains_key("disabled_slots")
            {
                o.insert("disabled_slots".into(), switches.clone().into());
                changed = true;
            }
        }
        if !changed {
            continue;
        }
        let Ok(new_extra) = serde_json::to_string(&root) else {
            continue;
        };
        if let Err(e) = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            params![new_extra, id],
        ) {
            tracing::warn!(platform_id = id, error = %e, "migration 20261110-13: UPDATE 失败，整体回滚待下次重试");
            let _ = conn.execute_batch("ROLLBACK");
            return 0;
        }
        updated += 1;
    }
    if conn.execute_batch("COMMIT").is_err() {
        let _ = conn.execute_batch("ROLLBACK");
        return 0;
    }
    if updated > 0 {
        tracing::info!(updated, "migration 20261110-13: 时段档补本档内置槽开关完成");
    }
    updated
}

/// Migration 20261110-14（限频规则-合并 票 01）：`extra.rate_limits` 旧 `models`（对象）/ `windows`（数组）→ `rules`。
/// - 无模型筛选的窗口 → 「只选时段」规则，未填的并发 / RPM / TPM 从平台级抄入（保持旧「没填沿用平台级」效果）；
/// - 带 `models` 的窗口 → 「模型 + 时段」规则，模型名原样搬、不抄平台级，并 warn（请求名与上游名可能不同）；
/// - 旧 `models.<m>` → 每模型一条「只选模型」规则；顺序：窗口在前、模型级在后、已有 `rules` 垫底。
///
/// 幂等：旧键删除，没有旧键即跳过。单事务；损坏 JSON 跳过并 warn。
pub(crate) fn migrate_rate_limits_to_rules(conn: &Connection) -> u64 {
    use serde_json::{Map, Value};
    let rows: Vec<(i64, String)> = match conn.prepare("SELECT id, extra FROM platform") {
        Ok(mut stmt) => stmt
            .query_map([], |r| Ok((r.get(0)?, r.get(1)?)))
            .ok()
            .map(|iter| iter.filter_map(Result::ok).collect())
            .unwrap_or_default(),
        Err(_) => return 0,
    };
    if conn.execute_batch("BEGIN IMMEDIATE").is_err() {
        return 0;
    }
    let pos = |v: &Value, k: &str| {
        v.get(k).and_then(|x| x.as_i64().or_else(|| x.as_f64().map(|f| f as i64))).filter(|n| *n > 0)
    };
    let mut updated = 0u64;
    for (id, extra) in rows {
        if !extra.contains("rate_limits") {
            continue;
        }
        let Ok(mut root) = serde_json::from_str::<Value>(&extra) else {
            tracing::warn!(platform_id = id, "migration 20261110-14: extra 非法 JSON，跳过");
            continue;
        };
        let Some(rl) = root.get_mut("rate_limits").and_then(Value::as_object_mut) else {
            continue;
        };
        let old_models = rl.remove("models");
        let old_windows = rl.remove("windows");
        if old_models.is_none() && old_windows.is_none() {
            continue;
        }
        let base = Value::Object(rl.clone());
        let mut rules: Vec<Value> = Vec::new();
        for w in old_windows.as_ref().and_then(Value::as_array).into_iter().flatten() {
            let Some(mut o) = w.as_object().cloned() else { continue };
            // 旧窗口缺 start_hour / end_hour 反序列化失败，从未生效，不转。
            if !o.get("start_hour").is_some_and(Value::is_number) || !o.get("end_hour").is_some_and(Value::is_number) {
                continue;
            }
            o.remove("multiplier");
            let models: Vec<Value> = o
                .remove("models")
                .and_then(|m| m.as_array().cloned())
                .map(|a| a.into_iter().filter(|m| m.as_str().is_some_and(|s| !s.trim().is_empty())).collect())
                .unwrap_or_default();
            if models.is_empty() {
                let w_val = Value::Object(o.clone());
                for k in ["concurrency", "rpm", "tpm"] {
                    if pos(&w_val, k).is_none()
                        && let Some(b) = pos(&base, k)
                    {
                        o.insert(k.into(), b.into());
                    }
                }
            } else {
                for m in &models {
                    tracing::warn!(platform_id = id, model = %m,
                        "migration 20261110-14: 窗口的请求模型筛选已转为「模型 + 时段」规则，规则按上游模型名匹配，请核对模型名");
                }
                o.insert("models".into(), Value::Array(models));
            }
            rules.push(Value::Object(o));
        }
        for (m, lim) in old_models.as_ref().and_then(Value::as_object).into_iter().flatten() {
            let mut o = Map::new();
            o.insert("models".into(), Value::Array(vec![Value::String(m.clone())]));
            for k in ["concurrency", "rpm", "tpm"] {
                if let Some(n) = pos(lim, k) {
                    o.insert(k.into(), n.into());
                }
            }
            if o.len() > 1 {
                rules.push(Value::Object(o));
            }
        }
        if let Some(existing) = rl.get("rules").and_then(Value::as_array) {
            rules.extend(existing.iter().cloned());
        }
        rl.insert("rules".into(), Value::Array(rules));
        let Ok(new_extra) = serde_json::to_string(&root) else {
            continue;
        };
        if let Err(e) = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            params![new_extra, id],
        ) {
            tracing::warn!(platform_id = id, error = %e, "migration 20261110-14: UPDATE 失败，整体回滚待下次重试");
            let _ = conn.execute_batch("ROLLBACK");
            return 0;
        }
        updated += 1;
    }
    if conn.execute_batch("COMMIT").is_err() {
        let _ = conn.execute_batch("ROLLBACK");
        return 0;
    }
    if updated > 0 {
        tracing::info!(updated, "migration 20261110-14: 限频 models / windows → rules 完成");
    }
    updated
}

/// Migration 20261110-11（时段档-模型配置对齐 票 02）：时段档开始承载 embedding / rerank
/// （命中整套替换，档内为空 = 时段内本平台不接）。为使升级前后行为一致，对每个平台的每条已有
/// 时段档：缺 embedding / rerank（缺键或空）→ 写入平台默认 `models` 当时的值，已有值不覆盖。
///
/// **一次性**：本仓迁移每次启动都会重跑，而「缺键」会被用户有意留空（空槽序列化时省略）——
/// 若不设标记，重启就把用户清空的槽补回。故以 `migration_done` 表的标记行门控，
/// 标记与数据改动同事务提交；任一 UPDATE 失败 → 回滚且不打标，下次启动重试。
/// 损坏 JSON 行跳过并 warn，不中断。返回被改动的平台行数。
pub(crate) fn backfill_time_rule_dedicated_models(conn: &Connection) -> u64 {
    const ID: &str = "20261110-11";
    if conn
        .execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])
        .is_err()
    {
        return 0;
    }
    let done = conn
        .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [ID], |_| Ok(()))
        .is_ok();
    if done {
        return 0;
    }
    let rows: Vec<(i64, String, String)> =
        match conn.prepare("SELECT id, models, extra FROM platform") {
            Ok(mut stmt) => stmt
                .query_map([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
                .ok()
                .map(|iter| iter.filter_map(Result::ok).collect())
                .unwrap_or_default(),
            Err(_) => return 0,
        };
    if conn.execute_batch("BEGIN IMMEDIATE").is_err() {
        return 0;
    }
    let mut updated = 0u64;
    for (id, models, extra) in rows {
        if !extra.contains("\"time_windows\"") {
            continue;
        }
        let (Ok(defaults), Ok(mut root)) = (
            serde_json::from_str::<serde_json::Value>(&models),
            serde_json::from_str::<serde_json::Value>(&extra),
        ) else {
            tracing::warn!(platform_id = id, "migration 20261110-11: models / extra 非法 JSON，跳过");
            continue;
        };
        let mut changed = false;
        for rule in root
            .get_mut("time_windows")
            .and_then(|t| t.as_array_mut())
            .into_iter()
            .flatten()
        {
            let Some(rule_models) = rule.get_mut("models").and_then(|m| m.as_object_mut()) else {
                continue;
            };
            for key in ["embedding", "rerank"] {
                let missing = match rule_models.get(key) {
                    None | Some(serde_json::Value::Null) => true,
                    Some(serde_json::Value::Array(a)) => a.is_empty(),
                    Some(serde_json::Value::String(s)) => s.trim().is_empty(),
                    Some(_) => false,
                };
                let default = defaults.get(key).filter(|v| v.as_array().is_some_and(|a| !a.is_empty()));
                if let (true, Some(d)) = (missing, default) {
                    rule_models.insert(key.to_string(), d.clone());
                    changed = true;
                }
            }
        }
        if !changed {
            continue;
        }
        let Ok(new_extra) = serde_json::to_string(&root) else {
            continue;
        };
        if let Err(e) = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            params![new_extra, id],
        ) {
            tracing::warn!(platform_id = id, error = %e, "migration 20261110-11: UPDATE 失败，整体回滚待下次重试");
            let _ = conn.execute_batch("ROLLBACK");
            return 0;
        }
        updated += 1;
    }
    if conn
        .execute("INSERT INTO migration_done (id) VALUES (?1)", [ID])
        .is_err()
        || conn.execute_batch("COMMIT").is_err()
    {
        let _ = conn.execute_batch("ROLLBACK");
        return 0;
    }
    if updated > 0 {
        tracing::info!(updated, "migration 20261110-11: 时段档补齐默认 embedding / rerank 完成");
    }
    updated
}

/// Migration 20261114-01（proxy-platform-switch T01）：出站代理判定收口一次性迁移。
/// 旧总开关 `enabled` 语义删除（issue #64）：
/// - setting(scope=proxy,key=proxy_client) 旧 JSON 的 `enabled` → 新字段 `others_enabled`，
///   主机保留条件 = 旧 enabled=true 或 主机≠旧出厂默认 127.0.0.1，否则清空；
/// - 平台 `extra.proxy_enabled` 缺键的行写入旧 enabled 值；旧 enabled=false 时显式 true
///   覆写为 false（spec 第 4 步：旧语义下全局关时它不生效，保持升级后走向不变）。
///
/// 只读预检（migration 20261114-01）：仅当主库标记不存在且旧 `enabled` 键存在时返回
/// `Ok(Some(enabled))`。三态区分（评论必改 1）：
/// - `Ok(None)` = 无旧值（标记已立 / 无旧行 / 新格式无 `enabled` 键）→ 平台段仅立标记不回填；
/// - `Err` = 失败（建表 / 建表后查询失败 / 损坏 JSON）→ caller 跳过平台段且不立平台标记，
///   下次启动重试（不再把主库段失败混同「无旧值」导致平台回填被永久跳过）。
pub(crate) fn read_proxy_client_legacy(conn: &Connection) -> Result<Option<bool>, ()> {
    use rusqlite::OptionalExtension;
    const ID: &str = "20261114-01";
    if conn
        .execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])
        .is_err()
    {
        return Err(());
    }
    // 查询失败（锁冲突等）≠ 「标记不存在」：一律 Err，禁混同无旧值（评论必改 1 同类）。
    let marker = conn
        .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [ID], |_| Ok(()))
        .optional()
        .map_err(|_| ())?;
    if marker.is_some() {
        return Ok(None);
    }
    let raw: Option<String> = conn
        .query_row("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client' AND deleted_at = 0", [], |r| r.get(0))
        .optional()
        .map_err(|_| ())?;
    let Some(raw) = raw else {
        return Ok(None);
    };
    let v: serde_json::Value = serde_json::from_str(&raw).map_err(|_| ())?;
    match v.get("enabled").and_then(|f| f.as_bool()) {
        Some(b) => Ok(Some(b)),
        None => Ok(None),
    }
}

/// 主段（最后执行）：重写 setting JSON（enabled → others_enabled + 主机保留规则）+
/// 主库标记，同一事务。损坏 JSON / 事务失败 → 不立标记，下次启动重试。
/// 由 caller 在 `read_proxy_client_legacy` 成功后调用；标记已立时 no-op。
pub(crate) fn migrate_proxy_client_setting_main(conn: &Connection) {
    const ID: &str = "20261114-01";
    if conn
        .execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])
        .is_err()
        || conn.execute_batch("BEGIN IMMEDIATE").is_err()
    {
        return;
    }
    let result: Result<(), ()> = (|| {
        if conn
            .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [ID], |_| Ok(()))
            .is_ok()
        {
            return Ok(()); // 已迁移，no-op（评审指出的多余分支随重构消失）。
        }
        let raw: Option<String> = conn
            .query_row("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client' AND deleted_at = 0", [], |r| r.get(0))
            .ok();
        let Some(raw) = raw else {
            // 无旧行 → 仅立标记（无迁移面）。
            conn.execute("INSERT INTO migration_done (id) VALUES (?1)", [ID]).map_err(|_| ())?;
            return Ok(());
        };
        let Ok(mut v) = serde_json::from_str::<serde_json::Value>(&raw) else {
            tracing::warn!("migration 20261114-01: proxy_client 设置非合法 JSON，不迁移不立标记（下次启动重试）");
            return Err(());
        };
        let Some(legacy_enabled) = v.get("enabled").and_then(|f| f.as_bool()) else {
            // 无旧 enabled 字段表示新格式；只立标记，保留用户已保存的值。
            conn.execute("INSERT INTO migration_done (id) VALUES (?1)", [ID]).map_err(|_| ())?;
            return Ok(());
        };
        let obj = v.as_object_mut().ok_or(())?;
        let host = obj.get("host").and_then(|f| f.as_str()).unwrap_or("").to_string();
        let keep_host = legacy_enabled || host.trim() != "127.0.0.1";
        obj.insert("others_enabled".into(), serde_json::Value::Bool(legacy_enabled));
        obj.insert("host".into(), serde_json::Value::String(if keep_host { host } else { String::new() }));
        obj.remove("enabled");
        conn.execute(
            "UPDATE setting SET value = ?1 WHERE scope='proxy' AND key='proxy_client' AND deleted_at = 0",
            [serde_json::to_string(&v).map_err(|_| ())?],
        )
        .map_err(|_| ())?;
        conn.execute("INSERT INTO migration_done (id) VALUES (?1)", [ID]).map_err(|_| ())?;
        Ok(())
    })();
    match result {
        Ok(()) => {
            let _ = conn.execute_batch("COMMIT");
        }
        Err(()) => {
            let _ = conn.execute_batch("ROLLBACK");
        }
    }
}

/// 平台段：extra 缺 `proxy_enabled` 键的行写入 legacy 值；legacy=false 时显式 true 覆写 false。
/// `legacy=None` = 无旧值（无旧行 / 新格式）→ 仅立标记不回填，平台缺省键保持缺键（缺省直连）。
/// 在主段之前执行（caller 顺序：read_proxy_client_legacy → 平台段 → 主段）：平台标记与回填
/// 同一事务（SELECT 移入事务内，评论硬问题 1），主段失败时平台段已先行完成，下次启动只重试主段。
/// 损坏 JSON 跳过并 warn（caller 层预检失败时不进入本函数）。返回被改动的平台行数。
pub(crate) fn migrate_proxy_client_setting_platform(conn: &Connection, legacy: Option<bool>) -> u64 {
    const ID: &str = "20261114-01";
    if conn
        .execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])
        .is_err()
        || conn.execute_batch("BEGIN IMMEDIATE").is_err()
    {
        return 0;
    }
    let done = conn
        .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [ID], |_| Ok(()))
        .is_ok();
    if done {
        let _ = conn.execute_batch("COMMIT");
        return 0;
    }
    if legacy.is_none() {
        // 仅立标记：无迁移面，平台缺省键保持缺键（缺省直连语义）。
        let _ = conn.execute("INSERT INTO migration_done (id) VALUES (?1)", [ID]);
        let _ = conn.execute_batch("COMMIT");
        return 0;
    }
    let rows: Vec<(i64, String)> = match conn.prepare("SELECT id, extra FROM platform") {
        Ok(mut stmt) => stmt
            .query_map([], |r| Ok((r.get(0)?, r.get(1)?)))
            .ok()
            .map(|iter| iter.filter_map(Result::ok).collect())
            .unwrap_or_default(),
        Err(_) => {
            let _ = conn.execute_batch("ROLLBACK");
            return 0;
        }
    };
    let mut updated = 0u64;
    for (id, extra) in rows {
        let Ok(mut root) = serde_json::from_str::<serde_json::Value>(&extra) else {
            tracing::warn!(platform_id = id, "migration 20261114-01: extra 非法 JSON，跳过");
            continue;
        };
        let Some(obj) = root.as_object_mut() else {
            continue;
        };
        // spec 第 3 步：显式值保留（legacy=true 全保留；legacy=false 显式 false 不动）。
        // spec 第 4 步：legacy=false 且显式 true → 覆写 false（旧语义下全局关时它不生效）。
        match obj.get("proxy_enabled") {
            Some(serde_json::Value::Bool(false)) => continue,
            Some(_) if legacy == Some(true) => continue,
            _ => {}
        }
        obj.insert("proxy_enabled".into(), serde_json::Value::Bool(legacy.unwrap_or(false)));
        let Ok(new_extra) = serde_json::to_string(&root) else {
            continue;
        };
        if let Err(e) = conn.execute(
            "UPDATE platform SET extra = ?1 WHERE id = ?2",
            rusqlite::params![new_extra, id],
        ) {
            tracing::warn!(platform_id = id, error = %e, "migration 20261114-01: UPDATE 失败，整体回滚待下次重试");
            let _ = conn.execute_batch("ROLLBACK");
            return 0;
        }
        updated += 1;
    }
    if conn
        .execute("INSERT INTO migration_done (id) VALUES (?1)", [ID])
        .is_err()
        || conn.execute_batch("COMMIT").is_err()
    {
        let _ = conn.execute_batch("ROLLBACK");
        return 0;
    }
    if updated > 0 {
        tracing::info!(updated, "migration 20261114-01: 平台 extra.proxy_enabled 回填完成");
    }
    updated
}

/// Migration 20261110-12（请求尝试-逐次重算 票 01）：「最大重试」改义为「最大尝试次数」（总调用数 1–10），
/// 旧值（默认 2）按旧语义偏小，一次性把所有分组置 10（用户决策「全部改成 10」）。
/// 本仓迁移每次启动都重跑，故以 `migration_done` 标记行门控（同 20261110-11），否则重启会覆盖用户之后的设置；
/// 标记与数据改动同事务提交。返回被改动的分组数。
pub(crate) fn reset_group_max_attempts(conn: &Connection) -> u64 {
    const ID: &str = "20261110-12";
    if conn
        .execute("CREATE TABLE IF NOT EXISTS migration_done (id TEXT PRIMARY KEY)", [])
        .is_err()
    {
        return 0;
    }
    if conn
        .query_row("SELECT 1 FROM migration_done WHERE id = ?1", [ID], |_| Ok(()))
        .is_ok()
    {
        return 0;
    }
    if conn.execute_batch("BEGIN IMMEDIATE").is_err() {
        return 0;
    }
    let updated = match conn.execute("UPDATE \"group\" SET max_retries = 10", []) {
        Ok(n) => n as u64,
        Err(e) => {
            tracing::warn!(error = %e, "migration 20261110-12: UPDATE 失败，回滚待下次重试");
            let _ = conn.execute_batch("ROLLBACK");
            return 0;
        }
    };
    if conn
        .execute("INSERT INTO migration_done (id) VALUES (?1)", [ID])
        .is_err()
        || conn.execute_batch("COMMIT").is_err()
    {
        let _ = conn.execute_batch("ROLLBACK");
        return 0;
    }
    if updated > 0 {
        tracing::info!(updated, "migration 20261110-12: 全部分组最大尝试次数置 10");
    }
    updated
}

/// Migration 20260727-12 (原 039): 把原 037 引入但未走 extract_error_message 的历史 last_error 行重提为 message。
fn reextract_legacy_last_error(conn: &Connection) {
    // ponytail: SELECT 后逐行 UPDATE，避免 SQLite 无 JSON 函数；行数有限（仅失败过的平台）。
    let Ok(mut stmt) = conn.prepare("SELECT id, last_error FROM platform WHERE last_error != ''")
    else {
        return;
    };
    let entries: Vec<(i64, String)> = stmt
        .query_map([], |r| Ok((r.get::<_, i64>(0)?, r.get::<_, String>(1)?)))
        .ok()
        .map(|rows| rows.filter_map(Result::ok).collect())
        .unwrap_or_default();
    for (id, stored) in entries {
        // stored = `HTTP {code}: {body}`；只切首个 `: `，保留 message 内可能出现的 `: `。
        let Some((prefix, body)) = stored.split_once(": ") else {
            continue; // 无 `: ` 分隔 → 非标准格式（如纯 "HTTP 429"），不动
        };
        let Some(msg) = crate::extract_error_message(body) else {
            continue; // body 非 JSON / 无 error.message → 保留原值（纯文本限流/连接错）
        };
        let new_val = format!("{prefix}: {msg}");
        if new_val != stored {
            let _ = conn.execute(
                "UPDATE platform SET last_error = ?1 WHERE id = ?2",
                params![new_val, id],
            );
        }
    }
}

/// Migration 20260727-15 (原 043): MITM 配置从专属表（mitm_ca / mitm_whitelist）迁到通用 setting 表
///（scope=mitm，2 key：ca 对象 + whitelist 数组），并 DROP 两旧表。
///
/// 三种库状态全覆盖：
///  1. 旧库（有 mitm_ca / mitm_whitelist 表 + 数据）：读旧表 → 构造 JSON → INSERT OR IGNORE setting
///     → DROP 两表。数据不丢。
///  2. 旧库已迁（无两表，setting 已有 mitm 行）：INSERT OR IGNORE 幂等跳过，DROP IF EXISTS 空操作。
///  3. 新库（从未建两表）：跳过数据迁移，仅 seed 默认白名单到 setting（若 setting 无 mitm:whitelist）。
///
/// seed 并入 migration（单源，避免 seed 函数与新表脱节）：新库或旧库无白名单数据时，
/// 填 38 条 DEFAULT_RULES + 已配平台 base_url host 到 setting (mitm, whitelist)。
/// 幂等：INSERT OR IGNORE setting + DROP TABLE IF EXISTS。
fn migrate_mitm_legacy_tables_to_setting(conn: &Connection) {
    let now = now();
    let scope = "mitm";

    // ── 1. mitm_ca → setting (mitm, ca) ──
    let has_mitm_ca = table_exists(conn, "mitm_ca");
    if has_mitm_ca {
        if let Ok(ca_json) = conn.query_row(
            "SELECT private_key_pem, cert_pem, fingerprint, created_at, enabled, ca_installed \
             FROM mitm_ca WHERE id = 1",
            [],
            |r| {
                let private_key_pem: String = r.get(0)?;
                let cert_pem: String = r.get(1)?;
                let fingerprint: String = r.get(2)?;
                let created_at: i64 = r.get(3)?;
                let enabled: bool = r.get::<_, i64>(4)? != 0;
                let ca_installed: bool = r.get::<_, i64>(5)? != 0;
                Ok(serde_json::json!({
                    "private_key_pem": private_key_pem,
                    "cert_pem": cert_pem,
                    "fingerprint": fingerprint,
                    "created_at": created_at,
                    "enabled": enabled,
                    "ca_installed": ca_installed,
                }))
            },
        ) {
            let _ = conn.execute(
                "INSERT OR IGNORE INTO setting (scope, key, value, created_at, updated_at, deleted_at) \
                 VALUES (?1, 'ca', ?2, ?3, ?3, 0)",
                params![scope, ca_json.to_string(), now],
            );
        }
        let _ = conn.execute("DROP TABLE IF EXISTS mitm_ca", []);
    }

    // ── 2. mitm_whitelist → setting (mitm, whitelist) ──
    let has_mitm_whitelist = table_exists(conn, "mitm_whitelist");
    if has_mitm_whitelist {
        // 读全表 ORDER BY created_at ASC（数组顺序 = created_at 升序，保旧行为）。
        let Ok(mut stmt) = conn.prepare(
            "SELECT host_pattern, rule_type, enabled, source FROM mitm_whitelist \
             ORDER BY created_at ASC",
        ) else {
            let _ = conn.execute("DROP TABLE IF EXISTS mitm_whitelist", []);
            return;
        };
        let entries: Vec<serde_json::Value> = stmt
            .query_map([], |r| {
                let host_pattern: String = r.get(0)?;
                let rule_type: String = r.get(1)?;
                let enabled: bool = r.get::<_, i64>(2)? != 0;
                let source: String = r.get(3)?;
                Ok(serde_json::json!({
                    "host_pattern": host_pattern,
                    "rule_type": rule_type,
                    "enabled": enabled,
                    "source": source,
                }))
            })
            .ok()
            .map(|rows| rows.filter_map(Result::ok).collect())
            .unwrap_or_default();
        let whitelist_json = serde_json::Value::Array(entries);
        let _ = conn.execute(
            "INSERT OR IGNORE INTO setting (scope, key, value, created_at, updated_at, deleted_at) \
             VALUES (?1, 'whitelist', ?2, ?3, ?3, 0)",
            params![scope, whitelist_json.to_string(), now],
        );
        let _ = conn.execute("DROP TABLE IF EXISTS mitm_whitelist", []);
    }

    // ── 3. seed 默认白名单（新库 / setting 无 mitm:whitelist）──
    // 仅 setting (mitm, whitelist) 不存在或空数组时填默认。已迁过的库（whitelist 有数据）跳过。
    let need_seed: bool = conn
        .query_row(
            "SELECT value FROM setting WHERE scope = ?1 AND key = 'whitelist' AND deleted_at = 0",
            params![scope],
            |r| {
                let v: String = r.get(0)?;
                // 空数组 `[]` 或无行 → 需 seed；非空数组 → 跳过。
                let parsed: serde_json::Value =
                    serde_json::from_str(&v).unwrap_or(serde_json::Value::Null);
                Ok(parsed.as_array().map(|a| a.is_empty()).unwrap_or(true))
            },
        )
        .unwrap_or(true); // 无行 → 需 seed
    if !need_seed {
        return;
    }

    let mut entries: Vec<serde_json::Value> = Vec::new();
    // Clash 规则集 37 条（Claude 3 + OpenAI 34）— 单源常量在 whitelist.rs。
    for (rule_type, pattern) in crate::DEFAULT_RULES {
        entries.push(serde_json::json!({
            "host_pattern": pattern,
            "rule_type": rule_type,
            "enabled": true,
            "source": "default",
        }));
    }
    // 已配平台 base_url host（domain 精确 host）。仅未删除平台。
    if let Ok(mut stmt) =
        conn.prepare("SELECT base_url FROM platform WHERE deleted_at = 0 AND base_url != ''")
    {
        let hosts: Vec<String> = stmt
            .query_map([], |r| r.get::<_, String>(0))
            .ok()
            .map(|rows| rows.filter_map(Result::ok).collect())
            .unwrap_or_default();
        for base_url in hosts {
            if let Some(host) = crate::endpoint_host(&base_url) {
                // 去重：不与 DEFAULT_RULES / 已加平台 host 重复。
                let dup = entries
                    .iter()
                    .any(|e| e.get("host_pattern").and_then(|v| v.as_str()) == Some(host.as_str()));
                if !dup {
                    entries.push(serde_json::json!({
                        "host_pattern": host,
                        "rule_type": "domain",
                        "enabled": true,
                        "source": "default",
                    }));
                }
            }
        }
    }
    let whitelist_json = serde_json::Value::Array(entries);
    // upsert（INSERT OR IGNORE 已迁过的会跳过，但本路径已判 need_seed，这里用 INSERT OR REPLACE
    // 确保空数组被覆盖为 seed）。幂等：再跑 need_seed=false 跳过。
    let _ = conn.execute(
        "INSERT INTO setting (scope, key, value, created_at, updated_at, deleted_at) \
         VALUES (?1, 'whitelist', ?2, ?3, ?3, 0) \
         ON CONFLICT(scope, key) DO UPDATE SET value = ?2, updated_at = ?3, deleted_at = 0",
        params![scope, whitelist_json.to_string(), now],
    );
}

/// 检查表是否存在（PRAGMA table_info 返 0 行 = 表不存在）。
fn table_exists(conn: &Connection, table: &str) -> bool {
    conn.prepare(&format!("PRAGMA table_info({table})"))
        .and_then(|mut stmt| stmt.query_map([], |_| Ok(())).map(|i| i.count()))
        .map(|n| n > 0)
        .unwrap_or(false)
}

/// db-obs-encryption 票 01：oauth_usage_sample / cc_oauth_profile 存量明文 raw 列迁移
/// （init_tables_raw Phase 1 主库 conn 内调用，每次启动跑）。模式照抄
/// migrate_mcp_server_json：幂等（密文行不再命中）、单行失败 warn 后继续明文保留
/// 下次启动重试、主密钥不可得整体跳过（读侧无 raw 消费者，明文兼容兜底不适用，
/// 但保留下次启动重迁语义）。
pub fn migrate_oauth_raw_columns(conn: &Connection) {
    let Ok(key) = crate::crypt::master_key() else {
        tracing::warn!("oauth raw migration skipped: master key unavailable");
        return;
    };
    // 两表 raw 列语义相同，仅主键形态不同（id INTEGER / group_name TEXT），
    // 统一以 rusqlite::Value 传递。
    for (table, key_col) in [("oauth_usage_sample", "id"), ("cc_oauth_profile", "group_name")] {
        let keys: Vec<rusqlite::types::Value> = match conn
            .prepare(&format!(
                "SELECT {key_col} FROM {table} WHERE raw NOT LIKE '{p}%' AND raw != ''",
                p = crate::crypt::ENC_PREFIX
            ))
            .and_then(|mut s| {
                s.query_map([], |r| r.get::<_, rusqlite::types::Value>(0))?
                    .collect()
            })
        {
            Ok(v) => v,
            Err(e) => {
                tracing::warn!(table, error = %e, "oauth raw migration: select failed");
                return;
            }
        };
        for k in keys {
            let row: Result<(), String> = (|| {
                let raw: String = conn
                    .query_row(
                        &format!("SELECT raw FROM {table} WHERE {key_col} = ?1"),
                        params![k],
                        |r| r.get(0),
                    )
                    .map_err(|e| e.to_string())?;
                let enc = crate::crypt::encrypt_with(key, &raw)?;
                conn.execute(
                    &format!("UPDATE {table} SET raw = ?1 WHERE {key_col} = ?2"),
                    params![enc, k],
                )
                .map_err(|e| e.to_string())?;
                Ok(())
            })();

            if let Err(e) = row {
                tracing::warn!(table, key = ?k, error = %e, "oauth raw migration row failed, plaintext kept for next startup");
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use rusqlite::Connection;

    #[test]
    fn clears_legacy_group_environment_variables_once() {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch(
            r#"CREATE TABLE "group" (env_vars TEXT NOT NULL); INSERT INTO "group" VALUES ('[{"key":"OLD","value":"secret"}]');"#,
        )
        .unwrap();
        run_once(&conn, "20261116-01-clear-group-env-vars", clear_legacy_group_env_vars);
        let value: String = conn
            .query_row(r#"SELECT env_vars FROM "group""#, [], |r| r.get(0))
            .unwrap();
        assert_eq!(value, "[]");
    }

    fn no_op_backfill() -> crate::schema::BackfillFn {
        std::sync::Arc::new(|_c: &Connection, _m: &std::collections::HashMap<String, i64>| Ok(()))
    }

    /// Helper: creates a minimal in-memory schema matching what run_migrations_late expects.
    /// Includes the tables referenced in the migration but with old/legacy schema
    /// (e.g., group without group_key, group with path).
    fn make_legacy_conn_with_group_path() -> Connection {
        let conn = Connection::open_in_memory().unwrap();
        // Legacy group table WITH path column and WITHOUT group_key column.
        // Note: stats_agg_hourly is intentionally omitted — migration creates it via CREATE IF NOT EXISTS.
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL DEFAULT '',
                path TEXT NOT NULL DEFAULT '',
                routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '',
                source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]',
                request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
                created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0,
                max_retries INTEGER NOT NULL DEFAULT 2
            );
            INSERT INTO "group" (name, path, created_at, updated_at) VALUES ('test-group', '/test', 0, 0);
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '', endpoints TEXT NOT NULL DEFAULT '[]', extra TEXT NOT NULL DEFAULT '{}', auto_group INTEGER NOT NULL DEFAULT 1);
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_name TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS settings (scope TEXT, key TEXT, value TEXT, PRIMARY KEY (scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();
        conn
    }

    /// run_migrations_platform_late on a legacy DB that has group.path → exercises has_group_path=true branch.
    #[test]
    fn migrations_late_group_path_migration_executed() {
        let conn = make_legacy_conn_with_group_path();
        // The legacy DB has group.path but no group.group_key.
        // run_migrations_platform_late should:
        //   1. Detect has_group_path=true → rebuild group table (removes path, adds UNIQUE(name))
        //   2. Detect !has_group_key=true → rebuild group table again (adds group_key)
        let result = run_migrations_platform_late(&conn);
        assert!(
            result.is_ok(),
            "run_migrations_platform_late failed: {:?}",
            result
        );
        // After migration, group_key column should exist.
        let has_gk = conn
            .prepare("PRAGMA table_info(\"group\")")
            .unwrap()
            .query_map([], |r| r.get::<_, String>(1))
            .unwrap()
            .filter_map(Result::ok)
            .any(|c| c == "group_key");
        assert!(has_gk, "group_key column should exist after migration");
        // path column should be gone.
        let has_path = conn
            .prepare("PRAGMA table_info(\"group\")")
            .unwrap()
            .query_map([], |r| r.get::<_, String>(1))
            .unwrap()
            .filter_map(Result::ok)
            .any(|c| c == "path");
        assert!(!has_path, "path column should be removed after migration");
    }

    /// Helper: minimal "fully modern" schema — all conditional migrations skip (idempotent path).
    /// Uses modern table definitions with group_key, group_key in proxy_log, no breaker columns,
    /// and includes notification table.
    fn make_modern_conn() -> Connection {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL DEFAULT '',
                group_key TEXT NOT NULL DEFAULT '',
                routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '',
                source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]',
                request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
                created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0,
                max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name),
                UNIQUE(group_key)
            );
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '', endpoints TEXT NOT NULL DEFAULT '[]', extra TEXT NOT NULL DEFAULT '{}');
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_key TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS settings (scope TEXT, key TEXT, value TEXT, PRIMARY KEY (scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();
        conn
    }

    /// Migration 20260824-02（票 01 统一引擎）：旧 8 类 middleware_rule 行翻译为统一模型；
    /// 未知 rule_type → failed=1；旧列 DROP；内置规则按新规格 seed（覆盖内容保留 enabled）。
    #[test]
    fn migrations_middleware_rule_unified_model_20260824() {
        let conn = make_modern_conn();
        conn.execute_batch(r#"
            CREATE TABLE middleware_rule (
               id INTEGER PRIMARY KEY AUTOINCREMENT,
               name TEXT NOT NULL,
               description TEXT NOT NULL DEFAULT '',
               rule_type TEXT NOT NULL,
               scope TEXT NOT NULL DEFAULT 'global',
               scope_ref TEXT NOT NULL DEFAULT '',
               match_type TEXT NOT NULL DEFAULT 'contains',
               pattern TEXT NOT NULL DEFAULT '',
               action TEXT NOT NULL DEFAULT 'warn',
               config TEXT NOT NULL DEFAULT '{}',
               priority INTEGER NOT NULL DEFAULT 0,
               enabled INTEGER NOT NULL DEFAULT 1,
               is_builtin INTEGER NOT NULL DEFAULT 0,
               created_at INTEGER NOT NULL,
               updated_at INTEGER NOT NULL
            );
            INSERT INTO middleware_rule (name, rule_type, scope, scope_ref, match_type, pattern, action, config, priority, enabled, is_builtin, created_at, updated_at) VALUES
              ('user-block', 'request_filter', 'group', 'gk1', 'contains', 'badword', 'block', '{}', 5, 1, 0, 0, 0),
              ('user-mask', 'redaction', 'platform', '7', 'regex', 'sk-abc', 'mask', '{"replacement":"[x]","fields":["messages"]}', 6, 1, 0, 0, 0),
              ('user-detector', 'content_filter', 'global', '', 'contains', '', 'mask', '{}', 7, 0, 0, 0, 0),
              ('user-unknown', 'weird_type', 'global', '', 'contains', 'p', 'warn', '{}', 8, 1, 0, 0, 0),
              ('user-ghost-builtin', 'weird_type', 'global', '', 'contains', 'p', 'warn', '{}', 9, 1, 1, 0, 0),
              ('内置·密钥脱敏', 'content_filter', 'global', '', 'contains', '', 'mask', '{}', 10, 0, 1, 0, 0);
        "#).unwrap();
        let r = run_migrations_late(&conn, no_op_backfill());
        assert!(r.is_ok(), "migration 20260824-02 should succeed: {:?}", r);

        let cols: Vec<String> = conn
            .prepare("PRAGMA table_info(middleware_rule)")
            .unwrap()
            .query_map([], |r| r.get::<_, String>(1))
            .unwrap()
            .filter_map(Result::ok)
            .collect();
        assert!(cols.contains(&"conditions".to_string()));
        assert!(
            !cols.contains(&"rule_type".to_string()),
            "old columns dropped"
        );

        // ① request_filter block 翻译：request_body contains 叶子 + block 步骤 + applies_to.groups
        let (cond, acts, appl): (String, String, String) = conn.query_row(
            "SELECT conditions, actions, applies_to FROM middleware_rule WHERE name='user-block'", [],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?))).unwrap();
        assert!(
            cond.contains("\"kind\":\"all\"")
                && cond.contains("\"target\":\"request_body\"")
                && cond.contains("\"match_type\":\"contains\"")
        );
        assert!(acts.contains("\"kind\":\"block\""));
        assert!(appl.contains("\"groups\":[\"gk1\"]"));

        // ② redaction mask 平台作用域 + config 参数迁移
        let (cond, acts, appl): (String, String, String) = conn.query_row(
            "SELECT conditions, actions, applies_to FROM middleware_rule WHERE name='user-mask'", [],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?))).unwrap();
        assert!(cond.contains("\"match_type\":\"regex\""));
        assert!(
            acts.contains("\"replacement\":\"[x]\"") && acts.contains("\"fields\":[\"messages\"]")
        );
        assert!(appl.contains("\"platforms\":[7]"));

        // ③ 空 pattern 检测器行 → 显式 secret/email any 组；enabled=0 保留
        let (cond, enabled): (String, i64) = conn
            .query_row(
                "SELECT conditions, enabled FROM middleware_rule WHERE name='user-detector'",
                [],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .unwrap();
        // JSON 转义后反斜杠翻倍，用无反斜杠子串断言。
        assert!(cond.contains("sk-[A-Za-z0-9._") && cond.contains("@[a-zA-Z0-9."));
        assert_eq!(enabled, 0);

        // ④ 未知 rule_type → failed=1
        let failed: i64 = conn
            .query_row(
                "SELECT failed FROM middleware_rule WHERE name='user-unknown'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(failed, 1);

        // ④b failed 内置残留（未知类型翻译失败）→ seed 自动清除，不留给用户
        let ghost: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM middleware_rule WHERE name='user-ghost-builtin'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(ghost, 0, "failed builtin row auto-removed by seed");

        // ⑤ 内置规则：按新规格覆盖内容 + failed=0 重置 + enabled=0 保留（name 覆盖路径）
        let (cond, enabled, failed): (String, i64, i64) = conn.query_row(
            "SELECT conditions, enabled, failed FROM middleware_rule WHERE name='内置·密钥脱敏'", [],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?))).unwrap();
        assert_eq!(enabled, 0, "user disabled builtin stays disabled");
        assert_eq!(failed, 0);
        assert!(
            cond.contains("\"kind\":\"leaf\""),
            "builtin content overwritten to new spec"
        );
        // 新内置规格补齐（升级新增的 DB/Redis 脱敏等）
        let n_builtin: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM middleware_rule WHERE is_builtin=1",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(
            n_builtin as usize,
            crate::schema::builtin_rule_specs().len()
        );

        // 幂等：再跑一次不炸（conditions 已存在 → 整块跳过）
        let r2 = run_migrations_late(&conn, no_op_backfill());
        assert!(r2.is_ok());
    }

    /// run_migrations_late on a fully modern schema (all conditional branches skip) → idempotent.
    #[test]
    fn migrations_late_modern_schema_idempotent() {
        let conn = make_modern_conn();
        let result = run_migrations_late(&conn, no_op_backfill());
        assert!(
            result.is_ok(),
            "modern schema migration should succeed: {:?}",
            result
        );
    }

    /// Migration 20260928-04: 已移除的 least_latency 存量值改为 load_balance，且重复执行不再变化。
    #[test]
    fn migrations_late_least_latency_to_load_balance() {
        let conn = make_modern_conn();
        conn.execute(
            "INSERT INTO \"group\" (name, group_key, routing_mode, created_at, updated_at) VALUES ('legacy-ll', 'legacy-ll', 'least_latency', 0, 0)",
            [],
        )
        .unwrap();

        run_migrations_platform_late(&conn).unwrap();
        let mode: String = conn
            .query_row(
                "SELECT routing_mode FROM \"group\" WHERE group_key = 'legacy-ll'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(mode, "load_balance");

        run_migrations_platform_late(&conn).unwrap();
        let count: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM \"group\" WHERE routing_mode = 'least_latency'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(count, 0);
    }

    /// Migration 20260727-13 (原 044): group.extra 列。两条路径：
    /// ① 无 extra 列 → ALTER ADD 成功；② 已有 extra 列 → duplicate column 错误被 `let _` 忽略，幂等。
    #[test]
    fn migrations_late_group_extra_column_044() {
        let conn = make_modern_conn(); // 现代库但 group 无 extra 列
        // 预插一行 group 验证迁移不丢数据
        conn.execute(
            "INSERT INTO \"group\" (name, group_key, created_at, updated_at) VALUES ('g044', 'gk044', 0, 0)",
            [],
        )
        .unwrap();

        // ① 首次跑：ALTER ADD extra 列
        let r1 = run_migrations_platform_late(&conn);
        assert!(
            r1.is_ok(),
            "first migration 20260727-13 should succeed: {:?}",
            r1
        );
        let has_extra = conn
            .prepare("PRAGMA table_info(\"group\")")
            .unwrap()
            .query_map([], |r| r.get::<_, String>(1))
            .unwrap()
            .filter_map(Result::ok)
            .any(|c| c == "extra");
        assert!(
            has_extra,
            "extra column must exist after migration 20260727-13"
        );
        // 行数据保留 + extra 默认 ''（空串 = "{}" 轻量表示）
        let extra: String = conn
            .query_row("SELECT extra FROM \"group\" WHERE name='g044'", [], |r| {
                r.get(0)
            })
            .unwrap();
        assert_eq!(extra, "", "extra default should be empty string");

        // ② 再跑：duplicate column 错误被忽略，幂等（不返 Err，extra 列仍存在）
        let r2 = run_migrations_platform_late(&conn);
        assert!(
            r2.is_ok(),
            "re-running migration 20260727-13 must be idempotent: {:?}",
            r2
        );
    }

    /// Migration 20260727-06 (原 026): platform with breaker columns → backfill into extra + drop columns.
    /// Uses a platform row with non-zero breaker values to exercise the backfill branch.
    #[test]
    fn migrations_late_breaker_backfill_exercises_026() {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL DEFAULT '',
                group_key TEXT NOT NULL DEFAULT '',
                routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '',
                source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]',
                request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
                created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0,
                max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name), UNIQUE(group_key)
            );
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (
                id INTEGER PRIMARY KEY,
                name TEXT,
                platform_type TEXT NOT NULL DEFAULT '',
                endpoints TEXT NOT NULL DEFAULT '[]',
                extra TEXT NOT NULL DEFAULT '{}',
                breaker_failure_threshold INTEGER NOT NULL DEFAULT 0,
                breaker_open_secs INTEGER NOT NULL DEFAULT 0,
                breaker_half_open_max INTEGER NOT NULL DEFAULT 0
            );
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_key TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS settings (scope TEXT, key TEXT, value TEXT, PRIMARY KEY (scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();
        // Insert a platform with non-zero breaker values to exercise the backfill path.
        conn.execute(
            "INSERT INTO platform (name, platform_type, endpoints, extra, breaker_failure_threshold, breaker_open_secs, breaker_half_open_max) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
            rusqlite::params!["test-plat", "openai", "[]", "{}", 5_i64, 60_i64, 2_i64],
        ).unwrap();
        // Also insert a platform with all-zero breaker values (exercises the skip branch).
        conn.execute(
            "INSERT INTO platform (name, platform_type, endpoints, extra, breaker_failure_threshold, breaker_open_secs, breaker_half_open_max) VALUES (?1, ?2, ?3, ?4, 0, 0, 0)",
            rusqlite::params!["zero-plat", "openai", "[]", "{}"],
        ).unwrap();
        let result = run_migrations_platform_late(&conn);
        assert!(
            result.is_ok(),
            "breaker backfill migration should succeed: {:?}",
            result
        );
        // After migration, breaker_failure_threshold column should be gone.
        let has_breaker = conn
            .prepare("PRAGMA table_info(platform)")
            .unwrap()
            .query_map([], |r| r.get::<_, String>(1))
            .unwrap()
            .filter_map(Result::ok)
            .any(|c| c == "breaker_failure_threshold");
        assert!(
            !has_breaker,
            "breaker_failure_threshold should be dropped after migration 20260727-06"
        );
        // The non-zero platform's extra should now contain breaker data.
        let extra: String = conn
            .query_row(
                "SELECT extra FROM platform WHERE name = 'test-plat'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert!(
            extra.contains("breaker") || extra.contains("failure_threshold"),
            "extra should contain breaker data after backfill, got: {}",
            extra
        );
    }

    /// Migration 20260727-05 (原 025): GLM platform with coding openai endpoint + anthropic endpoint not tagged coding_plan
    /// → should set anthropic endpoint's coding_plan=true.
    #[test]
    fn migrations_late_glm_coding_plan_backfill_025() {
        let conn = Connection::open_in_memory().unwrap();
        // GLM platform endpoints: openai with coding_plan=true + anthropic with coding_plan=false.
        let endpoints_json = serde_json::json!([
            {
                "protocol": "openai",
                "base_url": "",
                "coding_plan": true
            },
            {
                "protocol": "anthropic",
                "base_url": "",
                "coding_plan": false
            }
        ])
        .to_string();
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL DEFAULT '',
                group_key TEXT NOT NULL DEFAULT '',
                routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '',
                source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]',
                request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
                created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0,
                max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name), UNIQUE(group_key)
            );
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '', endpoints TEXT NOT NULL DEFAULT '[]', extra TEXT NOT NULL DEFAULT '{}');
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_key TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS settings (scope TEXT, key TEXT, value TEXT, PRIMARY KEY (scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();
        conn.execute(
            "INSERT INTO platform (name, platform_type, endpoints, extra) VALUES (?1, 'glm', ?2, '{}')",
            rusqlite::params!["GLM Test", endpoints_json],
        ).unwrap();
        let result = run_migrations_platform_late(&conn);
        assert!(
            result.is_ok(),
            "GLM coding_plan migration should succeed: {:?}",
            result
        );
        // After migration, anthropic endpoint should have coding_plan=true.
        let ep_json: String = conn
            .query_row(
                "SELECT endpoints FROM platform WHERE name = 'GLM Test'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        let eps: Vec<serde_json::Value> = serde_json::from_str(&ep_json).unwrap();
        let anthropic_ep = eps
            .iter()
            .find(|ep| ep.get("protocol").and_then(|v| v.as_str()) == Some("anthropic"))
            .unwrap();
        assert_eq!(
            anthropic_ep.get("coding_plan").and_then(|v| v.as_bool()),
            Some(true),
            "anthropic endpoint should have coding_plan=true after migration 20260727-05"
        );
    }

    /// Migration 20260824-01（票 06 stream-full-log）：proxy_log 加 done 终态列 + 回填。
    /// ① 历史真实终态行（status!=0 且非哨兵）→ done=1；② 卡死哨兵行 → done=1 + 清占位；
    /// ③ status=0 中间行 → 保持 done=0（由 sweep 兜底翻 499/done=1）。
    #[test]
    fn migrations_proxy_log_done_column_backfill_20260824() {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch(
            "CREATE TABLE proxy_log (
                id TEXT PRIMARY KEY, group_key TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
                actual_model TEXT NOT NULL DEFAULT '', source_protocol TEXT NOT NULL DEFAULT '',
                target_protocol TEXT NOT NULL DEFAULT '', platform_id INTEGER NOT NULL DEFAULT 0,
                request_headers TEXT NOT NULL DEFAULT '', request_body TEXT NOT NULL DEFAULT '',
                upstream_request_headers TEXT NOT NULL DEFAULT '', upstream_request_body TEXT NOT NULL DEFAULT '',
                response_body TEXT NOT NULL DEFAULT '', request_url TEXT NOT NULL DEFAULT '',
                upstream_request_url TEXT NOT NULL DEFAULT '', upstream_response_headers TEXT NOT NULL DEFAULT '',
                upstream_status_code INTEGER NOT NULL DEFAULT 0, user_response_headers TEXT NOT NULL DEFAULT '',
                user_response_body TEXT NOT NULL DEFAULT '', status_code INTEGER NOT NULL DEFAULT 0,
                duration_ms INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0,
                output_tokens INTEGER NOT NULL DEFAULT 0, cache_tokens INTEGER NOT NULL DEFAULT 0,
                est_cost REAL NOT NULL DEFAULT 0, is_stream INTEGER NOT NULL DEFAULT 0,
                attempts TEXT NOT NULL DEFAULT '', retry_count INTEGER NOT NULL DEFAULT 0,
                blocked_by TEXT NOT NULL DEFAULT '', blocked_reason TEXT NOT NULL DEFAULT '',
                created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0, cli_proxy_provider_id INTEGER
            );
            INSERT INTO proxy_log (id, status_code, response_body) VALUES ('term_ok', 200, '{\"ok\":1}');
            INSERT INTO proxy_log (id, status_code, response_body) VALUES ('term_err', 502, '');
            INSERT INTO proxy_log (id, status_code, response_body) VALUES ('stuck', 200, '[stream]');
            INSERT INTO proxy_log (id, status_code, response_body) VALUES ('mid', 0, '');",
        ).unwrap();
        run_migrations_proxy_log_late(&conn, &std::collections::HashMap::new(), &[], &[])
            .expect("run_migrations_proxy_log_late should succeed");
        let done: i64 = conn
            .query_row("SELECT done FROM proxy_log WHERE id='term_ok'", [], |r| {
                r.get(0)
            })
            .unwrap();
        assert_eq!(done, 1, "历史 200 终态行应回填 done=1");
        let done: i64 = conn
            .query_row("SELECT done FROM proxy_log WHERE id='term_err'", [], |r| {
                r.get(0)
            })
            .unwrap();
        assert_eq!(done, 1, "关日志正文的错误终态行（body 空）也应回填 done=1");
        let (done, body): (i64, String) = conn
            .query_row(
                "SELECT done, response_body FROM proxy_log WHERE id='stuck'",
                [],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .unwrap();
        assert_eq!(
            (done, body.as_str()),
            (1, ""),
            "卡死哨兵行应翻 done=1 且清占位"
        );
        let done: i64 = conn
            .query_row("SELECT done FROM proxy_log WHERE id='mid'", [], |r| {
                r.get(0)
            })
            .unwrap();
        assert_eq!(done, 0, "status=0 中间行保持 done=0（交 sweep 兜底）");
    }

    /// Migration 20260827-01（票 10 field-trace）：老库（无 field_trace 列）升级路径。
    /// ① 列被补上；② 存量行按 DEFAULT '' 补齐（= 无留痕）；③ 重跑幂等（duplicate column 被吞）
    /// 且不覆盖已写入的留痕值。
    #[test]
    fn migrations_proxy_log_field_trace_column_20260827() {
        let conn = Connection::open_in_memory().unwrap();
        // 老库 schema：done 之前的列集（field_trace 不存在）。
        conn.execute_batch(
            "CREATE TABLE proxy_log (
                id TEXT PRIMARY KEY, group_key TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
                actual_model TEXT NOT NULL DEFAULT '', source_protocol TEXT NOT NULL DEFAULT '',
                target_protocol TEXT NOT NULL DEFAULT '', platform_id INTEGER NOT NULL DEFAULT 0,
                request_headers TEXT NOT NULL DEFAULT '', request_body TEXT NOT NULL DEFAULT '',
                upstream_request_headers TEXT NOT NULL DEFAULT '', upstream_request_body TEXT NOT NULL DEFAULT '',
                response_body TEXT NOT NULL DEFAULT '', request_url TEXT NOT NULL DEFAULT '',
                upstream_request_url TEXT NOT NULL DEFAULT '', upstream_response_headers TEXT NOT NULL DEFAULT '',
                upstream_status_code INTEGER NOT NULL DEFAULT 0, user_response_headers TEXT NOT NULL DEFAULT '',
                user_response_body TEXT NOT NULL DEFAULT '', status_code INTEGER NOT NULL DEFAULT 0,
                duration_ms INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0,
                output_tokens INTEGER NOT NULL DEFAULT 0, cache_tokens INTEGER NOT NULL DEFAULT 0,
                est_cost REAL NOT NULL DEFAULT 0, is_stream INTEGER NOT NULL DEFAULT 0,
                attempts TEXT NOT NULL DEFAULT '', retry_count INTEGER NOT NULL DEFAULT 0,
                blocked_by TEXT NOT NULL DEFAULT '', blocked_reason TEXT NOT NULL DEFAULT '',
                created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0, cli_proxy_provider_id INTEGER
            );
            INSERT INTO proxy_log (id, status_code) VALUES ('legacy', 200);",
        ).unwrap();
        run_migrations_proxy_log_late(&conn, &std::collections::HashMap::new(), &[], &[])
            .expect("run_migrations_proxy_log_late should succeed on legacy schema");
        let ft: String = conn
            .query_row(
                "SELECT field_trace FROM proxy_log WHERE id='legacy'",
                [],
                |r| r.get(0),
            )
            .expect("field_trace column should exist after migration");
        assert_eq!(ft, "", "存量行 field_trace 应为空串（无留痕）");

        // 写入留痕后重跑迁移：幂等，不重建列、不覆盖值。
        conn.execute(
            "UPDATE proxy_log SET field_trace = 'drop:user' WHERE id='legacy'",
            [],
        )
        .unwrap();
        run_migrations_proxy_log_late(&conn, &std::collections::HashMap::new(), &[], &[])
            .expect("re-run should be idempotent");
        let ft: String = conn
            .query_row(
                "SELECT field_trace FROM proxy_log WHERE id='legacy'",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(ft, "drop:user", "重跑迁移不应覆盖已写入的留痕");
    }

    /// run_migrations_late on a DB without group.path but also without group_key → exercises !has_group_key branch.
    #[test]
    fn migrations_late_missing_group_key_migration_executed() {
        let conn = Connection::open_in_memory().unwrap();
        // Group table without path AND without group_key.
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL DEFAULT '',
                routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '',
                source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]',
                request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0,
                created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0,
                deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0,
                max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name)
            );
            INSERT INTO "group" (name, created_at, updated_at) VALUES ('my-group', 0, 0);
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '', endpoints TEXT NOT NULL DEFAULT '[]', extra TEXT NOT NULL DEFAULT '{}', auto_group INTEGER NOT NULL DEFAULT 1);
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_name TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS settings (scope TEXT, key TEXT, value TEXT, PRIMARY KEY (scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();
        let result = run_migrations_platform_late(&conn);
        assert!(
            result.is_ok(),
            "run_migrations_platform_late failed: {:?}",
            result
        );
        let has_gk = conn
            .prepare("PRAGMA table_info(\"group\")")
            .unwrap()
            .query_map([], |r| r.get::<_, String>(1))
            .unwrap()
            .filter_map(Result::ok)
            .any(|c| c == "group_key");
        assert!(has_gk, "group_key should exist after migration");
    }

    /// Migration 20260727-12 (原 039): 历史 last_error 残留完整 JSON body → 重提为 message。幂等。
    #[test]
    fn migrations_late_reextract_last_error_039() {
        let conn = Connection::open_in_memory().unwrap();
        // 建带 last_error 列的 platform（已过 037），插 3 类典型行：
        //  - stale JSON body（应被重提为 message）
        //  - 纯文本限流（非 JSON，保留）
        //  - 已提取 message（已是字符串非 JSON，保留，验证幂等）
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '',
                group_key TEXT NOT NULL DEFAULT '', routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '', source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]', request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0, max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name), UNIQUE(group_key)
            );
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (
                id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '',
                endpoints TEXT NOT NULL DEFAULT '[]', extra TEXT NOT NULL DEFAULT '{}',
                last_error TEXT NOT NULL DEFAULT '', last_error_at INTEGER NOT NULL DEFAULT 0
            );
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_key TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS settings (scope TEXT, key TEXT, value TEXT, PRIMARY KEY (scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();
        // stale: 完整 JSON body（afcd6fb 旧路径写入）
        let stale = r#"HTTP 429: {"error":{"message":"余额不足或无可用资源包,请充值。","type":"upstream_error","param":"","code":"1113"}}"#;
        // plain: 纯文本限流（非 JSON，保留）
        let plain = "HTTP 429: Too many requests";
        // already: 已提取的 message 字符串（再跑幂等，不变）
        let already = "HTTP 429: quota exhausted";
        // stale_toplevel: 顶层 message（非嵌套 error.message）—— 另一种命中分支
        let stale_toplevel = r#"HTTP 401: {"message":"身份验证失败。","type":"1000"}"#;
        conn.execute(
            "INSERT INTO platform (name, last_error) VALUES ('stale', ?1), ('plain', ?2), ('already', ?3), ('toplevel', ?4)",
            rusqlite::params![stale, plain, already, stale_toplevel],
        ).unwrap();

        let result = run_migrations_platform_late(&conn);
        assert!(
            result.is_ok(),
            "run_migrations_platform_late failed: {:?}",
            result
        );

        let get_last_error = |name: &str| -> String {
            conn.query_row(
                "SELECT last_error FROM platform WHERE name = ?1",
                [name],
                |r| r.get(0),
            )
            .unwrap()
        };
        assert_eq!(
            get_last_error("stale"),
            "HTTP 429: 余额不足或无可用资源包,请充值。"
        );
        assert_eq!(get_last_error("plain"), "HTTP 429: Too many requests");
        assert_eq!(get_last_error("already"), "HTTP 429: quota exhausted");
        assert_eq!(get_last_error("toplevel"), "HTTP 401: 身份验证失败。");

        // 幂等：再跑一次所有行不变。
        let _ = run_migrations_platform_late(&conn);
        assert_eq!(
            get_last_error("stale"),
            "HTTP 429: 余额不足或无可用资源包,请充值。"
        );
        assert_eq!(get_last_error("plain"), "HTTP 429: Too many requests");
    }

    /// Migration 20260727-15 (原 040–043): MITM 两表迁 setting + 默认白名单 seed。
    /// 验证（新库路径）：① 两表不建；② setting (mitm, whitelist) 含 37 条默认 + 平台 host；
    /// ③ setting (mitm, ca) 无行（首次启用时 ensure_root_ca 写入）；④ 幂等。
    #[test]
    fn migrations_late_mitm_seed_to_setting_043() {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '',
                group_key TEXT NOT NULL DEFAULT '', routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '', source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]', request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0, max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name), UNIQUE(group_key)
            );
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (
                id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '',
                base_url TEXT NOT NULL DEFAULT '', endpoints TEXT NOT NULL DEFAULT '[]',
                extra TEXT NOT NULL DEFAULT '{}', last_error TEXT NOT NULL DEFAULT '',
                last_error_at INTEGER NOT NULL DEFAULT 0, env_vars TEXT NOT NULL DEFAULT '[]',
                expires_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0
            );
            -- 插一个已配平台，验证 base_url host 被提取进默认白名单
            INSERT INTO platform (name, platform_type, base_url) VALUES ('test-anthropic', 'anthropic', 'https://api.anthropic.com/v1');
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_key TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS setting (id INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL DEFAULT '', key TEXT NOT NULL DEFAULT '', value TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0, UNIQUE(scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER, level_priority INTEGER NOT NULL DEFAULT 5);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
        "#).unwrap();

        let result = run_migrations_late(&conn, no_op_backfill());
        assert!(result.is_ok(), "run_migrations_late failed: {:?}", result);

        // ① 两表不再建（DROP / 新库从不建）
        let has_mitm_ca = table_exists(&conn, "mitm_ca");
        assert!(
            !has_mitm_ca,
            "mitm_ca table must NOT exist (migrated to setting)"
        );
        let has_mitm_whitelist = table_exists(&conn, "mitm_whitelist");
        assert!(
            !has_mitm_whitelist,
            "mitm_whitelist table must NOT exist (migrated to setting)"
        );

        // ② setting (mitm, whitelist) 含 37 条默认 + 已配平台 host（api.anthropic.com）
        let whitelist_json: String = conn
            .query_row(
                "SELECT value FROM setting WHERE scope='mitm' AND key='whitelist' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        let entries: serde_json::Value = serde_json::from_str(&whitelist_json).unwrap();
        let arr = entries.as_array().expect("whitelist value must be array");
        assert!(
            arr.len() >= 37,
            "default whitelist should contain 37 Clash ruleset entries, got {}",
            arr.len()
        );
        // 已配平台 host（api.anthropic.com，domain）
        let has_platform_host = arr.iter().any(|e| {
            e.get("host_pattern").and_then(|v| v.as_str()) == Some("api.anthropic.com")
                && e.get("rule_type").and_then(|v| v.as_str()) == Some("domain")
        });
        assert!(
            has_platform_host,
            "platform base_url host 'api.anthropic.com' (domain) should be seeded"
        );

        // ③ setting (mitm, ca) 无行（首次启用时 ensure_root_ca 写入）
        let ca_count: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM setting WHERE scope='mitm' AND key='ca' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(ca_count, 0, "mitm:ca should not exist until ensure_root_ca");

        // ④ 幂等：再跑一次，whitelist 行数不变
        let _ = run_migrations_late(&conn, no_op_backfill());
        let whitelist_json2: String = conn
            .query_row(
                "SELECT value FROM setting WHERE scope='mitm' AND key='whitelist' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        let entries2: serde_json::Value = serde_json::from_str(&whitelist_json2).unwrap();
        assert_eq!(
            entries2.as_array().unwrap().len(),
            arr.len(),
            "re-running migration should not duplicate whitelist entries"
        );

        // ⑤ 4 类型各有代表（domain/suffix/keyword/ipcidr）
        for (rule_type, expected) in [
            ("domain", "cdn.usefathom.com"),
            ("suffix", "openai.com"),
            ("keyword", "openai"),
            ("ipcidr", "24.199.123.28/32"),
        ] {
            let has = arr.iter().any(|e| {
                e.get("rule_type").and_then(|v| v.as_str()) == Some(rule_type)
                    && e.get("host_pattern").and_then(|v| v.as_str()) == Some(expected)
            });
            assert!(
                has,
                "default whitelist should contain rule_type={rule_type} host_pattern={expected}"
            );
        }
    }

    /// Migration 20260727-15 (原 043) 验收（旧库迁移路径）：旧 mitm_ca + mitm_whitelist 行 →
    /// setting JSON + 两表 DROP。数据不丢，旧 schema 退出。
    #[test]
    fn migrations_late_043_legacy_tables_to_setting() {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch(r#"
            CREATE TABLE "group" (
                id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '',
                group_key TEXT NOT NULL DEFAULT '', routing_mode TEXT NOT NULL DEFAULT '',
                auto_from_platform TEXT NOT NULL DEFAULT '', source_protocol TEXT NOT NULL DEFAULT 'anthropic',
                model_mappings TEXT NOT NULL DEFAULT '[]', request_timeout_secs INTEGER NOT NULL DEFAULT 0,
                connect_timeout_secs INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL DEFAULT 0,
                updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0,
                sort_order INTEGER NOT NULL DEFAULT 0, max_retries INTEGER NOT NULL DEFAULT 2,
                UNIQUE(name), UNIQUE(group_key)
            );
            CREATE TABLE model_price (id INTEGER PRIMARY KEY, model TEXT, input_price REAL, output_price REAL);
            CREATE TABLE platform (
                id INTEGER PRIMARY KEY, name TEXT, platform_type TEXT NOT NULL DEFAULT '',
                base_url TEXT NOT NULL DEFAULT '', endpoints TEXT NOT NULL DEFAULT '[]',
                extra TEXT NOT NULL DEFAULT '{}', last_error TEXT NOT NULL DEFAULT '',
                last_error_at INTEGER NOT NULL DEFAULT 0, env_vars TEXT NOT NULL DEFAULT '[]',
                expires_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0
            );
            CREATE TABLE proxy_log (id TEXT PRIMARY KEY, group_key TEXT, platform_id INTEGER, model TEXT, actual_model TEXT, source_protocol TEXT, target_protocol TEXT, status_code INTEGER, duration_ms INTEGER, input_tokens INTEGER, output_tokens INTEGER, cache_tokens INTEGER, est_cost REAL, is_stream INTEGER, retry_count INTEGER, blocked_by TEXT, blocked_reason TEXT, request_url TEXT, request_headers TEXT, request_body TEXT, upstream_request_url TEXT, upstream_request_headers TEXT, upstream_request_body TEXT, upstream_status_code INTEGER, upstream_response_headers TEXT, user_response_headers TEXT, user_response_body TEXT, response_body TEXT, created_at INTEGER, updated_at INTEGER, deleted_at INTEGER NOT NULL DEFAULT 0, attempts TEXT);
            CREATE TABLE IF NOT EXISTS setting (id INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL DEFAULT '', key TEXT NOT NULL DEFAULT '', value TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0, UNIQUE(scope, key));
            CREATE TABLE IF NOT EXISTS group_platform (id INTEGER PRIMARY KEY, group_id INTEGER, platform_id INTEGER, priority INTEGER, weight INTEGER, level_priority INTEGER NOT NULL DEFAULT 5);
            CREATE TABLE IF NOT EXISTS notification (id TEXT PRIMARY KEY, created_at INTEGER);
            -- 旧 mitm_ca 表（含已装 CA 行）
            CREATE TABLE mitm_ca (
                id INTEGER PRIMARY KEY,
                private_key_pem TEXT NOT NULL,
                cert_pem TEXT NOT NULL,
                fingerprint TEXT NOT NULL DEFAULT '',
                created_at INTEGER NOT NULL DEFAULT 0,
                enabled INTEGER NOT NULL DEFAULT 0,
                ca_installed INTEGER NOT NULL DEFAULT 0
            );
            INSERT INTO mitm_ca (id, private_key_pem, cert_pem, fingerprint, created_at, enabled, ca_installed)
                VALUES (1, 'TEST_PRIV_KEY', 'TEST_CERT_PEM', 'AB:CD', 12345, 1, 1);
            -- 旧 mitm_whitelist 表（含 rule_type 列 + 3 条数据）
            CREATE TABLE mitm_whitelist (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                host_pattern TEXT NOT NULL,
                rule_type TEXT NOT NULL DEFAULT 'suffix',
                enabled INTEGER NOT NULL DEFAULT 1,
                source TEXT NOT NULL DEFAULT 'user',
                created_at INTEGER NOT NULL DEFAULT 0,
                UNIQUE(host_pattern)
            );
            INSERT INTO mitm_whitelist (host_pattern, rule_type, enabled, source, created_at) VALUES
                ('anthropic.com', 'suffix', 1, 'default', 100),
                ('api.openai.com', 'domain', 1, 'default', 101),
                ('my-custom.example.com', 'suffix', 0, 'user', 102);
        "#).unwrap();

        let result = run_migrations_late(&conn, no_op_backfill());
        assert!(result.is_ok(), "run_migrations_late failed: {:?}", result);

        // ① 两表已 DROP
        assert!(
            !table_exists(&conn, "mitm_ca"),
            "mitm_ca must be DROPped after migration"
        );
        assert!(
            !table_exists(&conn, "mitm_whitelist"),
            "mitm_whitelist must be DROPped after migration"
        );

        // ② setting (mitm, ca) 含旧 CA 数据
        let ca_json: String = conn
            .query_row(
                "SELECT value FROM setting WHERE scope='mitm' AND key='ca' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        let ca: serde_json::Value = serde_json::from_str(&ca_json).unwrap();
        assert_eq!(
            ca.get("private_key_pem").and_then(|v| v.as_str()),
            Some("TEST_PRIV_KEY")
        );
        assert_eq!(
            ca.get("cert_pem").and_then(|v| v.as_str()),
            Some("TEST_CERT_PEM")
        );
        assert_eq!(
            ca.get("fingerprint").and_then(|v| v.as_str()),
            Some("AB:CD")
        );
        assert_eq!(ca.get("created_at").and_then(|v| v.as_i64()), Some(12345));
        assert_eq!(ca.get("enabled").and_then(|v| v.as_bool()), Some(true));
        assert_eq!(ca.get("ca_installed").and_then(|v| v.as_bool()), Some(true));

        // ③ setting (mitm, whitelist) 含旧白名单数组（非空，seed 跳过）
        let wl_json: String = conn
            .query_row(
                "SELECT value FROM setting WHERE scope='mitm' AND key='whitelist' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        let wl: serde_json::Value = serde_json::from_str(&wl_json).unwrap();
        let arr = wl.as_array().unwrap();
        // 旧表 3 条（非空 → seed 不触发，不补 37 条默认）
        assert_eq!(
            arr.len(),
            3,
            "legacy whitelist (non-empty) should migrate as-is, seed skipped"
        );
        // 验 created_at 升序：第一条 anthropic.com（created_at=100），第二条 api.openai.com（101）
        assert_eq!(
            arr[0].get("host_pattern").and_then(|v| v.as_str()),
            Some("anthropic.com")
        );
        assert_eq!(
            arr[1].get("host_pattern").and_then(|v| v.as_str()),
            Some("api.openai.com")
        );
        // 验 rule_type / enabled / source 字段迁移正确
        assert_eq!(
            arr[0].get("rule_type").and_then(|v| v.as_str()),
            Some("suffix")
        );
        assert_eq!(arr[2].get("enabled").and_then(|v| v.as_bool()), Some(false)); // disabled 用户条目
        assert_eq!(arr[2].get("source").and_then(|v| v.as_str()), Some("user"));

        // ④ 幂等：再跑一次，两表仍不存在，setting 数据不变
        let _ = run_migrations_late(&conn, no_op_backfill());
        let ca_count2: i64 = conn
            .query_row(
                "SELECT COUNT(*) FROM setting WHERE scope='mitm' AND key='ca' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(
            ca_count2, 1,
            "re-running migration must not duplicate mitm:ca"
        );
        let wl_json2: String = conn
            .query_row(
                "SELECT value FROM setting WHERE scope='mitm' AND key='whitelist' AND deleted_at=0",
                [],
                |r| r.get(0),
            )
            .unwrap();
        let wl2: serde_json::Value = serde_json::from_str(&wl_json2).unwrap();
        assert_eq!(
            wl2.as_array().unwrap().len(),
            3,
            "re-running migration must not change whitelist"
        );
    }

    /// Migration 20260829-01（peak-rename 票 03）：platform.extra 键 `time_models` → `time_windows`。
    /// 覆盖：旧键→新键 + 无关键原样、新旧并存取新键、无旧键空转、跑两遍幂等。
    #[test]
    fn migrations_platform_extra_time_models_renamed_20260829() {
        let conn = make_modern_conn();
        conn.execute_batch(r#"
            INSERT INTO platform (id, name, extra) VALUES
            (1, 'old-key', '{"time_models":[{"windows":[{"start_hour":0,"end_hour":24}],"models":{"default":"m1"}}],"breaker":{"threshold":3}}'),
            (2, 'both-keys', '{"time_models":[{"models":{"default":"old"}}],"time_windows":[{"models":{"default":"new"}}]}'),
            (3, 'new-key-only', '{"time_windows":[{"models":{"default":"kept"}}],"mock":{"v":1}}'),
            (4, 'unrelated', '{"breaker":{"threshold":5},"disable_during_peak":true}'),
            (5, 'value-substring', '{"note":"legacy time_models mentioned in a value"}');
        "#).unwrap();
        let r1 = run_migrations_platform_late(&conn);
        assert!(r1.is_ok(), "run_migrations_platform_late failed: {:?}", r1);

        let extra_of = |id: i64| -> serde_json::Value {
            let raw: String = conn
                .query_row(
                    "SELECT extra FROM platform WHERE id = ?1",
                    params![id],
                    |r| r.get(0),
                )
                .unwrap();
            serde_json::from_str(&raw).unwrap()
        };
        // ① 旧键 → 新键（值原样搬），无关键 breaker 保留，旧键消失
        let e1 = extra_of(1);
        assert_eq!(
            e1["time_windows"][0]["models"]["default"], "m1",
            "old-key row: value moved to time_windows"
        );
        assert!(
            e1.get("time_models").is_none(),
            "old-key row: time_models must be removed"
        );
        assert_eq!(
            e1["breaker"]["threshold"], 3,
            "unrelated key breaker preserved"
        );
        // ② 新旧并存 → 新键优先，旧键丢弃
        let e2 = extra_of(2);
        assert_eq!(
            e2["time_windows"][0]["models"]["default"], "new",
            "both-keys row: new key wins"
        );
        assert!(
            e2.get("time_models").is_none(),
            "both-keys row: old key dropped"
        );
        // ③ 本就只有新键 → 原样（空转路径）
        let e3 = extra_of(3);
        assert_eq!(
            e3["time_windows"][0]["models"]["default"], "kept",
            "new-key-only row untouched"
        );
        assert_eq!(e3["mock"]["v"], 1, "unrelated key mock preserved");
        // ④ 无任一键 → 完全不动
        let e4 = extra_of(4);
        assert!(
            e4.get("time_windows").is_none() && e4.get("time_models").is_none(),
            "unrelated row gains no key"
        );
        assert_eq!(
            e4["disable_during_peak"], true,
            "unrelated row values intact"
        );
        // ④b 值里含裸词 time_models（非带引号键）→ LIKE 不误命中，行不动
        let e5 = extra_of(5);
        assert!(
            e5.get("time_windows").is_none() && e5.get("time_models").is_none(),
            "value-substring row gains no key"
        );
        assert!(
            e5["note"].as_str().unwrap().contains("time_models"),
            "value-substring row note preserved"
        );

        // ⑤ 幂等：再跑一遍，5 行 extra 全部不变
        let before: Vec<serde_json::Value> = (1..=5).map(extra_of).collect();
        let r2 = run_migrations_platform_late(&conn);
        assert!(r2.is_ok(), "second run failed: {:?}", r2);
        for (id, b) in before.iter().enumerate() {
            let after = extra_of(id as i64 + 1);
            assert_eq!(
                &after,
                b,
                "row {} extra must be identical after re-run",
                id + 1
            );
        }
    }

    /// Migration 20260926-01（quota-ia 票 08）：platform.quota_source 互斥开关列 + 存量分类。
    /// 覆盖：脚本配置→auto、仅预算→manual、both→脚本赢清预算、都无→''（读侧当 auto）、幂等。
    #[test]
    fn migrations_platform_quota_source_20260926() {
        // make_modern_conn 的 platform 是极简五列，补 quota-script 时代的两列再插行。
        let conn = make_modern_conn();
        conn.execute_batch(r#"
            ALTER TABLE platform ADD COLUMN quota_script TEXT NOT NULL DEFAULT '';
            ALTER TABLE platform ADD COLUMN manual_budgets TEXT NOT NULL DEFAULT '[]';
            INSERT INTO platform (id, name, extra, quota_script, manual_budgets) VALUES
            (1, 'script-materialized', '{}', 'function q(){}', '[{"amount":5}]'),
            (2, 'script-extra-keys', '{"quota_script_id":"default","breaker":{"threshold":3}}', '', '[]'),
            (3, 'budget-only', '{}', '', '[{"amount":10,"enabled":true}]'),
            (4, 'nothing', '{"breaker":{"threshold":5}}', '', '[]'),
            (5, 'empty-budget-json', '{}', '', '[]');
        "#).unwrap();
        let r1 = run_migrations_platform_late(&conn);
        assert!(r1.is_ok(), "run_migrations_platform_late failed: {:?}", r1);

        let row = |id: i64| -> (String, String) {
            conn.query_row(
                "SELECT quota_source, manual_budgets FROM platform WHERE id = ?1",
                params![id],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .unwrap()
        };
        // ① 物化脚本 + 预算并存（both）→ 脚本赢：auto + 预算清空
        let (s1, b1) = row(1);
        assert_eq!(s1, "auto", "both row: script side wins");
        assert_eq!(b1, "[]", "both row: budgets cleared");
        // ② extra 两键（无物化列）→ auto
        let (s2, _) = row(2);
        assert_eq!(s2, "auto", "extra-keys row: auto");
        // ③ 仅预算 → manual
        let (s3, b3) = row(3);
        assert_eq!(s3, "manual", "budget-only row: manual");
        assert_eq!(b3, "[{\"amount\":10,\"enabled\":true}]", "budget-only row: budgets kept");
        // ④ 都无 → ''（读侧当 auto）
        let (s4, _) = row(4);
        assert_eq!(s4, "", "nothing row: empty string, read as auto");
        // ⑤ 空数组预算 = 无预算 → '' 非 manual
        let (s5, _) = row(5);
        assert_eq!(s5, "", "empty budget array row: not manual");

        // 幂等：再跑一遍，5 行 (source, budgets) 全不变
        let before: Vec<(i64, String, String)> = (1..=5)
            .map(|id| {
                let (s, b) = row(id);
                (id, s, b)
            })
            .collect();
        let r2 = run_migrations_platform_late(&conn);
        assert!(r2.is_ok(), "second run failed: {:?}", r2);
        for (id, s, b) in &before {
            let (s2, b2) = row(*id);
            assert_eq!(&s2, s, "id {id}: source changed on rerun");
            assert_eq!(&b2, b, "id {id}: budgets changed on rerun");
        }
    }

    /// Migration 20260927-01（cc-sub-mitm 票 07）：mitm_log + oauth_usage_sample 两表
    /// 从无到有 + 索引 + 幂等重跑。列形状/默认值由写入层（票 10）消费，这里只验形状。
    #[test]
    fn migrations_mitm_log_and_oauth_usage_sample_20260927() {
        let conn = make_modern_conn();
        let r1 = run_migrations_late(&conn, no_op_backfill());
        assert!(r1.is_ok(), "run_migrations_late failed: {:?}", r1);

        conn.execute_batch(r#"
            INSERT INTO mitm_log (group_name, host, path, status_code, req_bytes, resp_bytes,
                                  decrypted, request_body, response_body, created_at)
            VALUES ('dev', 'stats.anthropic.com', '/v1/telemetry', 200, 512, 0, 1, '{"a":1}', '', 1790000000000);
            INSERT INTO oauth_usage_sample (group_name, five_hour_pct, seven_day_pct, raw, sampled_at)
            VALUES ('dev', 42.5, 17.25, '{"five_hour":{"pct":42.5}}', 1790000000001);
        "#).unwrap();

        // 形状抽查：一行往返 + 两索引存在
        let (host, body): (String, String) = conn
            .query_row(
                "SELECT host, request_body FROM mitm_log WHERE group_name='dev'",
                [],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .unwrap();
        assert_eq!(host, "stats.anthropic.com");
        assert_eq!(body, r#"{"a":1}"#);
        let (fh, sd): (f64, f64) = conn
            .query_row(
                "SELECT five_hour_pct, seven_day_pct FROM oauth_usage_sample",
                [],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .unwrap();
        assert_eq!((fh, sd), (42.5, 17.25));
        for (table, idx) in [
            ("mitm_log", "idx_mitm_log_group_created"),
            ("oauth_usage_sample", "idx_oauth_usage_sample_group_sampled"),
        ] {
            let n: i64 = conn
                .query_row(
                    "SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND tbl_name=?1 AND name=?2",
                    params![table, idx],
                    |r| r.get(0),
                )
                .unwrap();
            assert_eq!(n, 1, "{idx} missing");
        }

        // 幂等：重跑不改数据、不报错
        let r2 = run_migrations_late(&conn, no_op_backfill());
        assert!(r2.is_ok(), "second run failed: {:?}", r2);
        let n_mitm: i64 = conn
            .query_row("SELECT COUNT(*) FROM mitm_log", [], |r| r.get(0))
            .unwrap();
        let n_usage: i64 = conn
            .query_row("SELECT COUNT(*) FROM oauth_usage_sample", [], |r| r.get(0))
            .unwrap();
        assert_eq!((n_mitm, n_usage), (1, 1), "rerun must not duplicate/clear rows");
    }

    /// Migration 20260829-02（peak-rename 票 04）：platform.extra 键 `peak_hours` → `peak`。
    /// 覆盖：旧键→新键 + 无关键原样、新旧并存取新键、无旧键空转、跑两遍幂等。
    #[test]
    fn migrations_platform_extra_peak_hours_renamed_20260829() {
        let conn = make_modern_conn();
        conn.execute_batch(r#"
            INSERT INTO platform (id, name, extra) VALUES
            (1, 'old-key', '{"peak_hours":[{"start_hour":6,"end_hour":10,"multiplier":3.0}],"breaker":{"threshold":3}}'),
            (2, 'both-keys', '{"peak_hours":[{"multiplier":2.0}],"peak":[{"multiplier":1.5}]}'),
            (3, 'new-key-only', '{"peak":[{"multiplier":1.25}],"mock":{"v":1}}'),
            (4, 'unrelated', '{"breaker":{"threshold":5},"disable_during_peak":true}'),
            (5, 'value-substring', '{"note":"legacy peak_hours mentioned in a value"}');
        "#).unwrap();
        let r1 = run_migrations_platform_late(&conn);
        assert!(r1.is_ok(), "run_migrations_platform_late failed: {:?}", r1);

        let extra_of = |id: i64| -> serde_json::Value {
            let raw: String = conn
                .query_row(
                    "SELECT extra FROM platform WHERE id = ?1",
                    params![id],
                    |r| r.get(0),
                )
                .unwrap();
            serde_json::from_str(&raw).unwrap()
        };
        // ① 旧键 → 新键（值原样搬），无关键 breaker 保留，旧键消失
        let e1 = extra_of(1);
        assert_eq!(
            e1["peak"][0]["multiplier"], 3.0,
            "old-key row: value moved to peak"
        );
        assert!(
            e1.get("peak_hours").is_none(),
            "old-key row: peak_hours must be removed"
        );
        assert_eq!(
            e1["breaker"]["threshold"], 3,
            "unrelated key breaker preserved"
        );
        // ② 新旧并存 → 新键优先，旧键丢弃
        let e2 = extra_of(2);
        assert_eq!(
            e2["peak"][0]["multiplier"], 1.5,
            "both-keys row: new key wins"
        );
        assert!(
            e2.get("peak_hours").is_none(),
            "both-keys row: old key dropped"
        );
        // ③ 本就只有新键 → 原样（空转路径）
        let e3 = extra_of(3);
        assert_eq!(
            e3["peak"][0]["multiplier"], 1.25,
            "new-key-only row untouched"
        );
        assert_eq!(e3["mock"]["v"], 1, "unrelated key mock preserved");
        // ④ 无任一键 → 完全不动
        let e4 = extra_of(4);
        assert!(
            e4.get("peak").is_none() && e4.get("peak_hours").is_none(),
            "unrelated row gains no key"
        );
        assert_eq!(
            e4["disable_during_peak"], true,
            "unrelated row values intact"
        );
        // ④b 值里含裸词 peak_hours（非带引号键）→ LIKE 不误命中，行不动
        let e5 = extra_of(5);
        assert!(
            e5.get("peak").is_none() && e5.get("peak_hours").is_none(),
            "value-substring row gains no key"
        );
        assert!(
            e5["note"].as_str().unwrap().contains("peak_hours"),
            "value-substring row note preserved"
        );

        // ⑤ 幂等：再跑一遍，5 行 extra 全部不变
        let before: Vec<serde_json::Value> = (1..=5).map(extra_of).collect();
        let r2 = run_migrations_platform_late(&conn);
        assert!(r2.is_ok(), "second run failed: {:?}", r2);
        for (id, b) in before.iter().enumerate() {
            let after = extra_of(id as i64 + 1);
            assert_eq!(
                &after,
                b,
                "row {} extra must be identical after re-run",
                id + 1
            );
        }
    }

    // ── Migration 20261114-01（proxy-platform-switch T01）──

    /// 迁移矩阵（原始 conn 直测逻辑 + 幂等）：旧 enabled 开/关 × 主机默认/自定义 ×
    /// 平台字段缺省/true/false。两 conn 模拟 main / platform.db。
    fn proxy_mig_conns() -> (Connection, Connection) {
        let main = Connection::open_in_memory().unwrap();
        main.execute_batch(
            "CREATE TABLE setting (scope TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL, created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (scope, key));
             CREATE TABLE migration_done (id TEXT PRIMARY KEY);",
        )
        .unwrap();
        let plat = Connection::open_in_memory().unwrap();
        plat.execute_batch(
            "CREATE TABLE platform (id INTEGER PRIMARY KEY, extra TEXT NOT NULL DEFAULT '{}');
             CREATE TABLE migration_done (id TEXT PRIMARY KEY);",
        )
        .unwrap();
        (main, plat)
    }

    fn set_legacy_setting(main: &Connection, json: &str) {
        main.execute(
            "INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?1)",
            [json],
        )
        .unwrap();
    }

    fn proxy_extra_of(plat: &Connection, id: i64) -> serde_json::Value {
        let raw: String = plat
            .query_row("SELECT extra FROM platform WHERE id = ?1", [id], |r| r.get(0))
            .unwrap();
        serde_json::from_str(&raw).unwrap()
    }

    /// 场景 A：旧 enabled=true + 默认主机 → 主机保留、others=true、全平台回填 true（除显式行）。
    /// 必改 2：断言两库标记已写入。
    #[test]
    fn proxy_migration_a_legacy_true_backfills() {
        let (main, plat) = proxy_mig_conns();
        plat.execute_batch(
            "INSERT INTO platform (id, extra) VALUES
             (1, '{}'),
             (2, '{\"proxy_enabled\":true}'),
             (3, '{\"proxy_enabled\":false,\"k\":1}'),
             (4, 'not-json');",
        )
        .unwrap();
        set_legacy_setting(&main, r#"{"enabled":true,"host":"127.0.0.1","port":7890,"no_proxy":""}"#);
        let legacy = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy, Some(true));
        migrate_proxy_client_setting_platform(&plat, legacy);
        migrate_proxy_client_setting_main(&main);
        let v: serde_json::Value = serde_json::from_str(
            &main.query_row::<String, _, _>("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap(),
        )
        .unwrap();
        assert_eq!(v["others_enabled"], true);
        assert_eq!(v["host"], "127.0.0.1", "enabled=true → 主机保留");
        assert!(v.get("enabled").is_none(), "旧 enabled 键删除");
        assert_eq!(proxy_extra_of(&plat, 1)["proxy_enabled"], true, "缺省行回填 true");
        assert_eq!(proxy_extra_of(&plat, 2)["proxy_enabled"], true, "显式 true 保留");
        assert_eq!(proxy_extra_of(&plat, 3)["proxy_enabled"], false, "显式 false 保留");
        assert_eq!(proxy_extra_of(&plat, 3)["k"], 1, "其余键保留");
        let raw4: String = plat.query_row("SELECT extra FROM platform WHERE id = 4", [], |r| r.get(0)).unwrap();
        assert_eq!(raw4, "not-json", "损坏 JSON 行原样跳过");
        for conn in [&main, &plat] {
            let n: i64 = conn.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
            assert_eq!(n, 1, "迁移标记必须已写入");
        }
    }

    /// 场景 B：旧 enabled=false + 自定义主机 → 主机保留、others=false、平台回填 false
    /// （含显式 true：旧语义下它不生效，升级后必须归 false 保持走向不变）。
    #[test]
    fn proxy_migration_b_legacy_false_custom_host() {
        let (main, plat) = proxy_mig_conns();
        set_legacy_setting(&main, r#"{"enabled":false,"host":"10.0.0.5","port":1080}"#);
        plat.execute(
            "INSERT INTO platform (id, extra) VALUES (1, '{}'), (2, '{\"proxy_enabled\":true}')",
            [],
        )
        .unwrap();
        let legacy = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy, Some(false));
        migrate_proxy_client_setting_platform(&plat, legacy);
        migrate_proxy_client_setting_main(&main);
        let v: serde_json::Value = serde_json::from_str(
            &main.query_row::<String, _, _>("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap(),
        )
        .unwrap();
        assert_eq!(v["others_enabled"], false);
        assert_eq!(v["host"], "10.0.0.5", "自定义主机保留");
        assert_eq!(proxy_extra_of(&plat, 1)["proxy_enabled"], false);
        assert_eq!(
            proxy_extra_of(&plat, 2)["proxy_enabled"],
            false,
            "显式 true + 旧全局关 → 归 false（旧语义下不生效，保持走向不变）"
        );
    }

    /// 场景 C：旧 enabled=false + 默认主机 → 主机清空（= 未配置代理）、平台回填 false。
    #[test]
    fn proxy_migration_c_legacy_false_default_host_clears() {
        let (main, plat) = proxy_mig_conns();
        set_legacy_setting(&main, r#"{"enabled":false,"host":"127.0.0.1","port":7890}"#);
        plat.execute("INSERT INTO platform (id, extra) VALUES (1, '{}')", []).unwrap();
        let legacy = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy, Some(false));
        migrate_proxy_client_setting_platform(&plat, legacy);
        migrate_proxy_client_setting_main(&main);
        let v: serde_json::Value = serde_json::from_str(
            &main.query_row::<String, _, _>("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap(),
        ).unwrap();
        assert_eq!(v["host"], "", "默认主机 + 关 → 清空");
        assert_eq!(proxy_extra_of(&plat, 1)["proxy_enabled"], false);
    }

    /// 场景 D：非 JSON 设置 → 预检 Err（失败类：不立标记、平台段不执行，下次启动重试）。
    #[test]
    fn proxy_migration_d_corrupt_json_read_fails() {
        let (main, _plat) = proxy_mig_conns();
        set_legacy_setting(&main, "garbage");
        assert!(read_proxy_client_legacy(&main).is_err());
        migrate_proxy_client_setting_main(&main);
        let n: i64 = main.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
        assert_eq!(n, 0, "损坏 JSON 不得立主库标记（下次启动重试）");
        let raw: String = main.query_row("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap();
        assert_eq!(raw, "garbage", "损坏 JSON 原值保留");
    }

    /// 场景 E：无设置行 → 无旧值（平台段仅立标记不回填）。
    #[test]
    fn proxy_migration_e_no_row_marker_only() {
        let (main, plat) = proxy_mig_conns();
        assert_eq!(read_proxy_client_legacy(&main), Ok(None));
        assert_eq!(migrate_proxy_client_setting_platform(&plat, None), 0);
        migrate_proxy_client_setting_main(&main);
        let n_main: i64 = main.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
        let n_plat: i64 = plat.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
        assert_eq!(n_main, 1, "无旧行也必须立主库标记");
        assert_eq!(n_plat, 1, "无旧行也必须立平台标记");
    }

    /// 场景 F（评论阻塞项）：无旧行升级 → 用户保存新格式行 → 重启 → 配置不被覆盖。
    #[test]
    fn proxy_migration_f_no_legacy_then_user_save_preserved() {
        let (main, plat) = proxy_mig_conns();
        // boot1：升级启动，无旧行 → 两段各立标记、零回填。
        let legacy1 = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy1, None);
        migrate_proxy_client_setting_platform(&plat, legacy1);
        migrate_proxy_client_setting_main(&main);
        // 用户在新界面保存代理配置（新格式，默认主机，others_enabled=true）+ 平台显式开。
        main.execute(
            "INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?1)",
            [r#"{"host":"127.0.0.1","port":7890,"others_enabled":true,"no_proxy":""}"#],
        ).unwrap();
        plat.execute(
            "INSERT INTO platform (id, extra) VALUES (1, '{\"proxy_enabled\":true}')",
            [],
        ).unwrap();
        // boot2：重启迁移重跑，用户配置必须原样保留。
        let legacy2 = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy2, None, "主库标记已立，预检必须返回无旧值");
        migrate_proxy_client_setting_platform(&plat, legacy2);
        migrate_proxy_client_setting_main(&main);
        let v: serde_json::Value = serde_json::from_str(
            &main.query_row::<String, _, _>("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap(),
        ).unwrap();
        assert_eq!(v["others_enabled"], true, "others_enabled 不得被改写");
        assert_eq!(v["host"], "127.0.0.1", "默认主机 + 用户配置不得被清空");
        assert_eq!(proxy_extra_of(&plat, 1)["proxy_enabled"], true, "平台显式 true 不得被改写");
    }

    /// 场景 G（评论硬问题 3，必改 2 断言加强）：标记缺失但行已是新格式（模拟主库写入中途
    /// 失败后重跑）→ 补写标记，行原样不改。
    #[test]
    fn proxy_migration_g_marker_missing_row_untouched() {
        let (main, _plat) = proxy_mig_conns();
        main.execute(
            "INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?1)",
            [r#"{"host":"10.0.0.9","port":1080,"others_enabled":true}"#],
        ).unwrap();
        assert_eq!(read_proxy_client_legacy(&main), Ok(None));
        migrate_proxy_client_setting_main(&main);
        let n: i64 = main.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
        assert_eq!(n, 1, "标记必须已补写");
        let raw: String = main.query_row("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap();
        assert_eq!(raw, r#"{"host":"10.0.0.9","port":1080,"others_enabled":true}"#, "行原样不改");
    }

    /// 幂等：完整迁移重跑一次，所有值不变、平台段零改动。
    #[test]
    fn proxy_migration_idempotent_rerun() {
        let (main, plat) = proxy_mig_conns();
        set_legacy_setting(&main, r#"{"enabled":true,"host":"127.0.0.1"}"#);
        plat.execute("INSERT INTO platform (id, extra) VALUES (1, '{}')", []).unwrap();
        let legacy = read_proxy_client_legacy(&main).unwrap();
        migrate_proxy_client_setting_platform(&plat, legacy);
        migrate_proxy_client_setting_main(&main);
        let before_setting: String = main.query_row("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap();
        let before_extra = proxy_extra_of(&plat, 1);
        // 二次执行：预检返回无旧值（标记已立），两段零改动。
        let legacy2 = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy2, None);
        let n = migrate_proxy_client_setting_platform(&plat, legacy2);
        assert_eq!(n, 0, "标记已立，平台段零改动");
        migrate_proxy_client_setting_main(&main);
        let after_setting: String = main.query_row("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap();
        assert_eq!(after_setting, before_setting);
        assert_eq!(proxy_extra_of(&plat, 1), before_extra);
    }

    /// 主库段失败路径（必改 2）：损坏 JSON → 预检 Err → 平台标记不写；修复 JSON 后下次
    /// 启动重试成功（证明失败不是「永久跳过」）。
    #[test]
    fn proxy_migration_main_failure_retries_next_boot() {
        let (main, plat) = proxy_mig_conns();
        plat.execute("INSERT INTO platform (id, extra) VALUES (1, '{}')", []).unwrap();
        set_legacy_setting(&main, "garbage");
        // boot1：预检失败 → caller 跳过平台段与主段（两库标记都不写）。
        assert!(read_proxy_client_legacy(&main).is_err());
        let n: i64 = plat.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
        assert_eq!(n, 0, "预检失败不得立平台标记");
        // 用户修复 JSON（写回旧格式）→ boot2 正常回填。
        main.execute(
            "UPDATE setting SET value = ?1 WHERE scope='proxy' AND key='proxy_client'",
            [r#"{"enabled":true,"host":"127.0.0.1"}"#],
        )
        .unwrap();
        let legacy = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy, Some(true));
        migrate_proxy_client_setting_platform(&plat, legacy);
        migrate_proxy_client_setting_main(&main);
        assert_eq!(proxy_extra_of(&plat, 1)["proxy_enabled"], true, "修复后下次启动完成回填");
    }

    /// 真实 BEGIN 失败路径（必改 2）：另一连接持 EXCLUSIVE 锁 → 预检 Err、主段静默不写标记、
    /// 不 panic；释放锁后正常迁移（值未被锁冲突破坏）。
    #[test]
    fn proxy_migration_lock_conflict_retries() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("main.db");
        let holder = Connection::open(&path).unwrap();
        holder.execute_batch(
            "CREATE TABLE setting (scope TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL, created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0, deleted_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (scope, key));
             CREATE TABLE migration_done (id TEXT PRIMARY KEY);
             INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', '{\"enabled\":true,\"host\":\"127.0.0.1\"}');",
        ).unwrap();
        holder.execute_batch("BEGIN EXCLUSIVE").unwrap();
        let main = Connection::open(&path).unwrap();
        assert!(read_proxy_client_legacy(&main).is_err(), "持锁期间预检必须报失败而非无旧值");
        migrate_proxy_client_setting_main(&main); // 锁冲突静默返回，不得 panic
        drop(holder); // 释放锁（开事务随连接关闭回滚）
        let legacy = read_proxy_client_legacy(&main).unwrap();
        assert_eq!(legacy, Some(true), "锁释放后旧值仍可读");
        let n: i64 = main.query_row("SELECT COUNT(*) FROM migration_done WHERE id = '20261114-01'", [], |r| r.get(0)).unwrap();
        assert_eq!(n, 0, "锁冲突期间不得立标记");
    }

    /// three_file_db 端到端：真实启动路径（init_tables_raw 跨库调用）+ 重开 DB 读回 + 幂等。
    /// 内存 fallback 测不出错路由，文件库两 conn 分离（db-pool-routing.md）。
    #[tokio::test]
    async fn proxy_migration_three_file_reopen() {
        use crate::test_support::three_file_db;
        let (db, _dir) = three_file_db().await;
        // 植入旧数据（init 已跑过、迁移当时无迁移面：无设置行 → None，平台段未跑）。
        db.call_traced(None, std::panic::Location::caller(), |conn| {
            conn.execute(
                "INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?1)",
                [r#"{"enabled":true,"host":"127.0.0.1","port":7890}"#],
            )
            .unwrap();
            conn.execute("DELETE FROM migration_done WHERE id = '20261114-01'", []).ok();
            Ok(())
        })
        .await
        .unwrap();
        db.call_platform_traced(None, std::panic::Location::caller(), |conn| {
            conn.execute_batch(
                "INSERT INTO platform (id, name, extra) VALUES
                 (1, 'a', '{}'),
                 (2, 'b', '{\"proxy_enabled\":false}');",
            )
            .unwrap();
            conn.execute("DELETE FROM migration_done WHERE id = '20261114-01'", []).ok();
            Ok(())
        })
        .await
        .unwrap();

        // 重开 DB + 显式 init_tables_raw（Db::new 不跑迁移，three_file_db 同式）：
        // init_tables_raw 重跑 → 迁移在真实启动路径执行。
        let main_path = _dir.path().join("aidog.db");
        drop(db);
        let db2 = crate::Db::new(main_path.to_str().unwrap()).await.unwrap();
        let no_backfill: crate::schema::BackfillFn =
            std::sync::Arc::new(|_c: &rusqlite::Connection, _m: &std::collections::HashMap<String, i64>| Ok(()));
        crate::schema::init_tables_raw(&db2, no_backfill.clone()).await.unwrap();
        let setting: serde_json::Value = serde_json::from_str(
            &db2.call_read_traced(None, std::panic::Location::caller(), |conn| {
                Ok(conn.query_row::<String, _, _>("SELECT value FROM setting WHERE scope='proxy' AND key='proxy_client'", [], |r| r.get(0)).unwrap())
            })
            .await
            .unwrap(),
        )
        .unwrap();
        assert_eq!(setting["others_enabled"], true);
        assert_eq!(setting["host"], "127.0.0.1");
        assert!(setting.get("enabled").is_none());
        let extra1: serde_json::Value = serde_json::from_str(
            &db2.call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
                Ok(conn.query_row::<String, _, _>("SELECT extra FROM platform WHERE id = 1", [], |r| r.get(0)).unwrap())
            })
            .await
            .unwrap(),
        )
        .unwrap();
        assert_eq!(extra1["proxy_enabled"], true, "缺省行回填旧 enabled=true");
        let extra2: serde_json::Value = serde_json::from_str(
            &db2.call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
                Ok(conn.query_row::<String, _, _>("SELECT extra FROM platform WHERE id = 2", [], |r| r.get(0)).unwrap())
            })
            .await
            .unwrap(),
        )
        .unwrap();
        assert_eq!(extra2["proxy_enabled"], false, "显式 false 保留");

        // 三次重开：幂等，值不变。
        drop(db2);
        let db3 = crate::Db::new(main_path.to_str().unwrap()).await.unwrap();
        let no_backfill2: crate::schema::BackfillFn =
            std::sync::Arc::new(|_c: &rusqlite::Connection, _m: &std::collections::HashMap<String, i64>| Ok(()));
        crate::schema::init_tables_raw(&db3, no_backfill2).await.unwrap();
        let extra1_again: serde_json::Value = serde_json::from_str(
            &db3.call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
                Ok(conn.query_row::<String, _, _>("SELECT extra FROM platform WHERE id = 1", [], |r| r.get(0)).unwrap())
            })
            .await
            .unwrap(),
        )
        .unwrap();
        assert_eq!(extra1_again, extra1, "二次启动幂等");
    }

    /// three_file_db 端到端（spec 第 4 步）：旧 enabled=false + 平台显式 true，
    /// 重开 DB 后归 false，二次重开幂等。
    #[tokio::test]
    async fn proxy_migration_three_file_legacy_false_overwrite() {
        use crate::test_support::three_file_db;
        let (db, _dir) = three_file_db().await;
        db.call_traced(None, std::panic::Location::caller(), |conn| {
            conn.execute(
                "INSERT INTO setting (scope, key, value) VALUES ('proxy', 'proxy_client', ?1)",
                [r#"{"enabled":false,"host":"127.0.0.1","port":7890}"#],
            )
            .unwrap();
            conn.execute("DELETE FROM migration_done WHERE id = '20261114-01'", []).ok();
            Ok(())
        })
        .await
        .unwrap();
        db.call_platform_traced(None, std::panic::Location::caller(), |conn| {
            conn.execute_batch(
                "INSERT INTO platform (id, name, extra) VALUES (1, 'a', '{\"proxy_enabled\":true,\"k\":1}');",
            )
            .unwrap();
            conn.execute("DELETE FROM migration_done WHERE id = '20261114-01'", []).ok();
            Ok(())
        })
        .await
        .unwrap();

        let main_path = _dir.path().join("aidog.db");
        drop(db);
        let db2 = crate::Db::new(main_path.to_str().unwrap()).await.unwrap();
        let no_backfill: crate::schema::BackfillFn =
            std::sync::Arc::new(|_c: &rusqlite::Connection, _m: &std::collections::HashMap<String, i64>| Ok(()));
        crate::schema::init_tables_raw(&db2, no_backfill).await.unwrap();
        let extra: serde_json::Value = serde_json::from_str(
            &db2.call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
                Ok(conn.query_row::<String, _, _>("SELECT extra FROM platform WHERE id = 1", [], |r| r.get(0)).unwrap())
            })


            .await
            .unwrap(),
        )
        .unwrap();
        assert_eq!(extra["proxy_enabled"], false, "旧全局关 + 显式 true → 归 false");
        assert_eq!(extra["k"], 1, "extra 其余键保留");

        // 二次重开：幂等。
        drop(db2);
        let db3 = crate::Db::new(main_path.to_str().unwrap()).await.unwrap();
        let no_backfill2: crate::schema::BackfillFn =
            std::sync::Arc::new(|_c: &rusqlite::Connection, _m: &std::collections::HashMap<String, i64>| Ok(()));
        crate::schema::init_tables_raw(&db3, no_backfill2).await.unwrap();
        let extra2: serde_json::Value = serde_json::from_str(
            &db3.call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
                Ok(conn.query_row::<String, _, _>("SELECT extra FROM platform WHERE id = 1", [], |r| r.get(0)).unwrap())
            })
            .await
            .unwrap(),
        )
        .unwrap();
        assert_eq!(extra2, extra, "二次启动幂等");
    }

    // ===== issue #56 票 06: ensure_column 辅助 =====

    #[test]
    fn ensure_column_adds_once_then_reports_existing() {
        let conn = Connection::open_in_memory().unwrap();
        conn.execute_batch("CREATE TABLE t (id INTEGER);").unwrap();
        assert!(
            ensure_column(&conn, "t", "a", "ALTER TABLE t ADD COLUMN a TEXT NOT NULL DEFAULT ''")
                .unwrap(),
            "首次加列应返回 true（新加）"
        );
        assert!(
            !ensure_column(&conn, "t", "a", "ALTER TABLE t ADD COLUMN a TEXT NOT NULL DEFAULT ''")
                .unwrap(),
            "重复加同一列应返回 false（已存在）"
        );
    }

    #[test]
    fn ensure_column_errors_on_missing_table() {
        let conn = Connection::open_in_memory().unwrap();
        let r = ensure_column(
            &conn,
            "no_such_table",
            "a",
            "ALTER TABLE no_such_table ADD COLUMN a TEXT NOT NULL DEFAULT ''",
        );
        assert!(r.is_err(), "不存在的表应返回 Err，不吞错");
    }

    /// 迁移回归（票 06 验收 2/3）：three_file_db 已跑全量迁移一遍（init_tables），
    /// 再手跑 run_migrations_proxy_log_late 两遍，列集须恒等，且与改前（基点 c39031977e）
    /// 列集常量逐列相同。常量采集自改桩阶段的真实迁移输出（改前行为）。
    #[tokio::test]
    async fn proxy_log_late_migration_column_set_idempotent_and_unchanged() {
        const EXPECTED_PROXY_LOG_COLUMNS: &[&str] = &[
            "actual_model",
            "agent_id",
            "agent_type",
            "attempts",
            "blocked_by",
            "blocked_reason",
            "body_omitted",
            "cache_tokens",
            "cache_write_1h_tokens",
            "cache_write_tokens",
            "client",
            "compaction",
            "context_compacted",
            "created_at",
            "deleted_at",
            "done",
            "down_bytes",
            "duration_ms",
            "est_cost",
            "fee_state",
            "field_trace",
            "group_key",
            "id",
            "input_tokens",
            "is_stream",
            "model",
            "output_tokens",
            "parent_agent_id",
            "platform_id",
            "prev_tool_durations",
            "prompt_id",
            "request_body",
            "request_class",
            "request_headers",
            "request_url",
            "response_body",
            "retry_count",
            "routing",
            "session_id",
            "session_key",
            "source_protocol",
            "status_code",
            "target_protocol",
            "up_bytes",
            "updated_at",
            "upstream_request_body",
            "upstream_request_headers",
            "upstream_request_url",
            "upstream_response_headers",
            "upstream_status_code",
            "user_agent",
            "user_response_body",
            "user_response_headers",
        ];
        fn columns_of(conn: &Connection) -> Vec<String> {
            let mut stmt = conn.prepare("PRAGMA table_info(proxy_log)").unwrap();
            let mut cols: Vec<String> = stmt
                .query_map([], |r| r.get::<_, String>(1))
                .unwrap()
                .filter_map(Result::ok)
                .collect();
            cols.sort();
            cols
        }
        let (db, _dir) = crate::test_support::three_file_db().await;
        let cols_after_run1 = db
            .call_proxy_log_traced(None, std::panic::Location::caller(), |conn| {
                run_migrations_proxy_log_late(conn, &HashMap::new(), &[], &[])?;
                Ok(columns_of(conn))
            })
            .await
            .unwrap();
        let cols_after_run2 = db
            .call_proxy_log_traced(None, std::panic::Location::caller(), |conn| {
                run_migrations_proxy_log_late(conn, &HashMap::new(), &[], &[])?;
                Ok(columns_of(conn))
            })
            .await
            .unwrap();
        assert_eq!(cols_after_run1, cols_after_run2, "两遍迁移列集必须一致（幂等）");
        let expected: Vec<String> = EXPECTED_PROXY_LOG_COLUMNS
            .iter()
            .map(|s| s.to_string())
            .collect();
        assert_eq!(
            cols_after_run2, expected,
            "列集与改前常量不一致; actual={cols_after_run2:?}"
        );
    }
}
