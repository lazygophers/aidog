//! 插件包登记（#259）：包 + 条目落库（主库），平台条目写镜像表（`source='sideload'`）。
//!
//! 写入语义：
//! - 整包激活原子化：包行、条目行、镜像表 upsert、旧版本残留清理在**同一事务**内完成；
//!   校验（合法性 / 冲突 / 前缀归属）在调用方安装层完成后再进来，进来即全写。
//! - 镜像行显式赋 `source='sideload'`（#264 注释的插件写入路径约定）；内置灌种
//!   （`gateway/price_sync.rs`）的 diff / prune 只碰 `source='bundled'` 行，
//!   两不相扰。内置 code 被官方包覆盖时，行所有权随 ON CONFLICT 转为 sideload，
//!   卸载恢复（#275）负责写回。
//! - 升级（同包 id 再装）：先读旧条目行得旧 code 集，事务内删掉新清单没有的
//!   sideload 镜像行；用户 `platform` 表行零接触（用户覆盖天然保留）。
//! - middleware 的 rules 条目同步规则表；不认识的 type 仅登记，不执行。

use rusqlite::{params, OptionalExtension};
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{now, Db};

/// 一条已登记包。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginPackageRow {
    pub id: String,
    pub version: String,
    /// minisign 验签通过（官方）。
    pub official: bool,
    /// 非官方包命中受信作者公钥时记录其指纹；官方包为空串（#273）。
    pub trusted_author_fp: String,
    /// 包级启用维度（#363）：停用后该包平台从添加平台入口消失；独立于平台 status 三态。
    pub enabled: bool,
    /// 包清单原文（确认页 / 管理界面与卸载恢复都从这里读）。
    pub manifest_json: String,
    pub installed_at: i64,
    pub updated_at: i64,
    /// 安装来源：builtin / sideload / official_catalog / unknown（旧记录）。
    /// 写入以 `install_plugin_package_with_source` 的 source 参数为准，此字段仅读出。
    pub install_source: String,
}

/// 一条已登记条目。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginEntryRow {
    pub package_id: String,
    pub entry_id: String,
    /// platform / middleware。
    pub kind: String,
    /// `active` = 平台条目（声明式配置已生效）；`registered` = 已登记、未执行
    /// （宿主尚不执行的条目类型，如未知 middleware）。
    pub status: String,
    /// platform 条目的平台 code；middleware 为空串。
    pub code: String,
    /// middleware 条目的类型名；platform 为空串。
    pub r#type: String,
    /// middleware 类型专属声明块 JSON；platform 为 "{}"。
    pub config_json: String,
}

/// 安装入参（安装层已校验合法）。
pub struct PluginPackageInstall {
    pub package: PluginPackageRow,
    pub entries: Vec<PluginEntryRow>,
    /// platform 条目：code → platform.json 形状 preset 文本。
    pub presets: Vec<(String, String)>,
    /// platform 条目的模型镜像行（platform_code 已填）。
    pub models: Vec<crate::models::ModelEntry>,
}

/// 同版本内容冲突判定（声明式 ↔ WASM 共用）：任一侧清单带 WASM 且清单原文不一致
/// 即冲突。发布层与安装事务用同一份判据——内容类拒装发生在任何文件落盘之前。
pub fn same_version_conflict(previous: &str, current: &str) -> bool {
    let previous: serde_json::Value = serde_json::from_str(previous).unwrap_or_default();
    let current: serde_json::Value = serde_json::from_str(current).unwrap_or_default();
    let has_wasm = |value: &serde_json::Value| value["entries"].as_array().is_some_and(|entries| entries.iter().any(|entry| entry.get("wasm").is_some_and(|wasm| !wasm.is_null())));
    (has_wasm(&previous) || has_wasm(&current)) && previous != current
}

/// 按 id 读单条已登记包（发布前置检查用）。
#[track_caller]
pub fn get_plugin_package(
    db: &Db,
    id: String,
) -> impl std::future::Future<Output = Result<Option<PluginPackageRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            conn.query_row(
                "SELECT id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp, enabled, install_source
                 FROM plugin_package WHERE id = ?1",
                params![id],
                |r| Ok(PluginPackageRow {
                    id: r.get(0)?,
                    version: r.get(1)?,
                    official: r.get::<_, i64>(2)? != 0,
                    manifest_json: r.get(3)?,
                    installed_at: r.get(4)?,
                    updated_at: r.get(5)?,
                    trusted_author_fp: r.get(6)?,
                    enabled: r.get::<_, i64>(7)? != 0,
                    install_source: r.get(8)?,
                }),
            ).optional()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 读取已安装版本的来源；旧记录的来源为 unknown。
#[track_caller]
pub fn plugin_package_install_source(
    db: &Db,
    id: String,
) -> impl std::future::Future<Output = Result<Option<String>, String>> + '_ {
    let caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, caller, move |conn| {
            conn.query_row("SELECT install_source FROM plugin_package WHERE id = ?1", params![id], |row| row.get(0)).optional()
        }).await.map_err(|error| error.to_string())
    }
}

/// 原子读取更新前的版本、来源和安装代次。
#[track_caller]
pub fn plugin_package_install_identity(
    db: &Db,
    id: String,
) -> impl std::future::Future<Output = Result<Option<(String, String, String)>, String>> + '_ {
    let caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, caller, move |conn| {
            conn.query_row("SELECT version, install_source, install_generation FROM plugin_package WHERE id = ?1", params![id], |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?))).optional()
        }).await.map_err(|error| error.to_string())
    }
}

/// 仅当旧记录及其清单保持不变时，确认接入目录。
#[track_caller]
pub fn adopt_catalog_package<'a>(db: &'a Db, id: String, version: String, generation: String, manifest: String)
    -> impl std::future::Future<Output = Result<(), String>> + 'a {
    let caller = std::panic::Location::caller();
    async move {
        let changed = db.call_traced(None, caller, move |conn| {
            conn.execute("UPDATE plugin_package SET install_source = 'official_catalog', install_generation = ?1 WHERE id = ?2 AND version = ?3 AND install_source = 'unknown' AND install_generation = ?4 AND manifest_json = ?5",
                params![uuid::Uuid::new_v4().to_string(), id, version, generation, manifest])
        }).await.map_err(|e| e.to_string())?;
        if changed != 1 { return Err("package changed or source is not unknown".into()); }
        Ok(())
    }
}

#[derive(Deserialize)]
struct PluginRuleConfig {
    rules: Vec<PluginRule>,
}

#[derive(Deserialize)]
struct PluginRule {
    id: String,
    #[serde(flatten)]
    rule: crate::models::CreateMiddlewareRule,
}

fn parse_plugin_rule_config(config_json: &str) -> Result<PluginRuleConfig, String> {
    let config: PluginRuleConfig = serde_json::from_str(config_json).map_err(|e| e.to_string())?;
    let mut ids = std::collections::HashSet::new();
    for item in &config.rules {
        if item.id.trim().is_empty() || !ids.insert(&item.id) {
            return Err("empty or duplicate plugin rule id".into());
        }
        crate::models::validate_rule_phases(&item.rule.conditions)?;
        crate::models::validate_rule_actions(&item.rule.actions)?;
        validate_plugin_matchers(&item.rule.conditions)?;
        for action in &item.rule.actions {
            if action.kind == crate::models::ActionKind::Classify
                && !matches!(action.params.category.as_str(),
                    "prompt_limit" | "content_filter" | "pdf_limit" | "thinking_error"
                    | "parameter_error" | "invalid_request" | "cache_limit")
            {
                return Err("unknown plugin error classification category".into());
            }
        }
    }
    Ok(config)
}

fn validate_plugin_matchers(node: &crate::models::ConditionNode) -> Result<(), String> {
    use crate::models::{ConditionNode, MatchType};

    match node {
        ConditionNode::All { children } | ConditionNode::Any { children } => {
            for child in children {
                validate_plugin_matchers(child)?;
            }
        }
        ConditionNode::Not { child } => validate_plugin_matchers(child)?,
        ConditionNode::Leaf(leaf) => {
            if !matches!(leaf.validator.as_str(), "" | "luhn" | "iban" | "cn_id") {
                return Err("unknown plugin rule validator".into());
            }
            if leaf.match_type == MatchType::Regex {
                aidog_middleware_sdk::matcher(&leaf.pattern)
                    .map_err(|_| "invalid or oversized plugin rule regex".to_owned())?;
            }
        }
    }
    Ok(())
}

/// 校验 middleware / rules 条目的 config JSON；安装事务使用同一套校验。
pub fn validate_plugin_middleware_rules_config(config_json: &str) -> Result<(), String> {
    parse_plugin_rule_config(config_json).map(|_| ())
}

/// 按 middleware_rule.id 判断规则是否来自插件。
pub async fn is_plugin_middleware_rule(db: &Db, id: i64) -> Result<bool, String> {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row("SELECT EXISTS(SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = ?1)", params![id], |r| r.get(0))
    }).await.map_err(|e| e.to_string())
}

fn sync_plugin_rules(
    tx: &rusqlite::Transaction<'_>,
    package_id: &str,
    entries: &[PluginEntryRow],
    ts: i64,
    builtin: bool,
) -> rusqlite::Result<()> {
    let mut keep = std::collections::HashSet::new();
    for entry in entries.iter().filter(|e| e.kind == "middleware" && e.r#type == "rules") {
        let config = parse_plugin_rule_config(&entry.config_json)
            .map_err(rusqlite::Error::InvalidParameterName)?;
        for item in config.rules {
            if item.id.trim().is_empty() || !keep.insert((entry.entry_id.clone(), item.id.clone())) {
                return Err(rusqlite::Error::InvalidParameterName("empty or duplicate plugin rule id".into()));
            }
            let conditions = serde_json::to_string(&item.rule.conditions).map_err(|e| rusqlite::Error::InvalidParameterName(e.to_string()))?;
            let actions = serde_json::to_string(&item.rule.actions).map_err(|e| rusqlite::Error::InvalidParameterName(e.to_string()))?;
            let applies = serde_json::to_string(&item.rule.applies_to).map_err(|e| rusqlite::Error::InvalidParameterName(e.to_string()))?;
            let old: Option<i64> = tx.query_row(
                "SELECT middleware_rule_id FROM plugin_middleware_rule WHERE package_id=?1 AND entry_id=?2 AND rule_key=?3",
                params![package_id, entry.entry_id, item.id], |r| r.get(0),
            ).optional()?;
            let mut enabled = item.rule.enabled;
            let legacy = if old.is_none() && builtin {
                tx.query_row(
                    "SELECT id, user_modified FROM middleware_rule r
                     WHERE name = ?1 AND is_builtin = 1
                       AND NOT EXISTS (SELECT 1 FROM plugin_middleware_rule pm WHERE pm.middleware_rule_id = r.id)
                     ORDER BY id LIMIT 1",
                    [&item.rule.name],
                    |row| Ok((row.get::<_, i64>(0)?, row.get::<_, bool>(1)?)),
                ).optional()?
            } else {
                None
            };
            let adopt_id = match legacy {
                Some((id, true)) => {
                    // Keep the user's edited rule and its enabled flag. The new default
                    // starts disabled to avoid executing both copies on the same request.
                    tx.execute("UPDATE middleware_rule SET is_builtin = 0, user_modified = 0 WHERE id = ?1", [id])?;
                    enabled = false;
                    None
                }
                Some((id, false)) => Some(id),
                None => None,
            };
            let rule_id = if let Some(id) = old.or(adopt_id) {
                tx.execute(
                    "UPDATE middleware_rule SET name=?2, description=?3, conditions=?4, actions=?5,
                     applies_to=?6, priority=?7, updated_at=?8, failed=0 WHERE id=?1",
                    params![id, item.rule.name, item.rule.description, conditions, actions, applies, item.rule.priority, ts],
                )?;
                id
            } else {
                tx.execute(
                    "INSERT INTO middleware_rule (name, description, conditions, actions, applies_to, priority,
                     enabled, is_builtin, failed, created_at, updated_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, 0, ?9, ?9)",
                    params![item.rule.name, item.rule.description, conditions, actions, applies, item.rule.priority, enabled, builtin, ts],
                )?;
                tx.last_insert_rowid()
            };
            if old.is_none() {
                tx.execute(
                    "INSERT INTO plugin_middleware_rule (package_id, entry_id, rule_key, middleware_rule_id) VALUES (?1, ?2, ?3, ?4)",
                    params![package_id, entry.entry_id, item.id, rule_id],
                )?;
            }
        }
    }
    let old: Vec<(String, String, i64)> = {
        let mut stmt = tx.prepare("SELECT entry_id, rule_key, middleware_rule_id FROM plugin_middleware_rule WHERE package_id=?1")?;
        let rows = stmt.query_map(params![package_id], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))?;
        rows.collect::<rusqlite::Result<_>>()?
    };
    for (entry, key, id) in old {
        if !keep.contains(&(entry, key)) {
            tx.execute("DELETE FROM plugin_middleware_rule WHERE middleware_rule_id=?1", params![id])?;
            tx.execute("DELETE FROM middleware_rule WHERE id=?1", params![id])?;
        }
    }
    Ok(())
}

/// 安装 / 升级：单事务完成包行 + 条目行 + 镜像行 + 旧版本残留清理。
#[track_caller]
pub fn install_plugin_package(
    db: &Db,
    input: PluginPackageInstall,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    install_plugin_package_with_source(db, input, "sideload")
}

#[track_caller]
pub fn install_plugin_package_with_source<'a>(
    db: &'a Db,
    input: PluginPackageInstall,
    source: &'static str,
) -> impl std::future::Future<Output = Result<(), String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    // 镜像行来源随安装来源：内置包写 'builtin'（灌种与 prune 都跳过非 bundled 行），其余写 'sideload'。
    let mirror = if source == "builtin" { "builtin" } else { "sideload" };
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            let tx = conn.transaction()?;
            let existing: Option<(String, String)> = tx.query_row(
                "SELECT version, manifest_json FROM plugin_package WHERE id = ?1",
                params![input.package.id], |row| Ok((row.get(0)?, row.get(1)?)),
            ).optional()?;
            if let Some((version, old)) = existing
                && version == input.package.version
                && same_version_conflict(&old, &input.package.manifest_json)
            {
                return Err(rusqlite::Error::InvalidParameterName("same version has different WASM package content".into()));
            }
            let ts = now();
            tx.execute(
                // enabled / auto_update 不进 ON CONFLICT UPDATE：升级/重装保留用户选择（#363）。
                // auto_update 缺省开（侧载没有市场来源，写 0）。
                "INSERT INTO plugin_package (id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp, enabled, install_source, install_generation, auto_update)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, 1, ?8, ?9, ?10)
                 ON CONFLICT(id) DO UPDATE SET
                   version = ?2, official = ?3, manifest_json = ?4, updated_at = ?6, trusted_author_fp = ?7, install_source = ?8, install_generation = ?9, market_id = ''",
                params![
                    input.package.id,
                    input.package.version,
                    input.package.official as i64,
                    input.package.manifest_json,
                    input.package.installed_at,
                    ts,
                    input.package.trusted_author_fp,
                    source,
                    uuid::Uuid::new_v4().to_string(),
                    if source == "sideload" { 0 } else { 1 },
                ],
            )?;

            // 与镜像写入同事务校验，避免并发安装绕过外层检查。
            for entry in input.entries.iter().filter(|e| e.kind == "platform") {
                let conflict: bool = tx.query_row(
                    "SELECT EXISTS(SELECT 1 FROM plugin_entry WHERE kind = 'platform' AND code = ?1 AND package_id != ?2)",
                    params![entry.code, input.package.id], |r| r.get(0),
                )?;
                if conflict {
                    return Err(rusqlite::Error::InvalidQuery);
                }
            }

            // 旧版本条目的平台 code 集：新清单不再携带的，事务内清掉其 sideload 镜像行。
            let old_codes: Vec<String> = {
                let mut stmt = tx.prepare(
                    "SELECT DISTINCT code FROM plugin_entry WHERE package_id = ?1 AND code != ''",
                )?;
                stmt
                    .query_map(params![input.package.id], |r| r.get::<_, String>(0))?
                    .collect::<std::result::Result<Vec<_>, _>>()?
            };
            let new_codes: std::collections::HashSet<String> = input
                .entries
                .iter()
                .filter(|e| e.kind == "platform")
                .map(|e| e.code.clone())
                .collect();
            for code in &old_codes {
                if new_codes.contains(code) {
                    continue;
                }
                tx.execute(
                    "DELETE FROM platform_preset WHERE code = ?1 AND source = ?2",
                    params![code, mirror],
                )?;
                tx.execute(
                    "DELETE FROM model_entry WHERE platform_code = ?1 AND source = ?2",
                    params![code, mirror],
                )?;
            }

            tx.execute(
                "DELETE FROM plugin_entry WHERE package_id = ?1",
                params![input.package.id],
            )?;
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO plugin_entry (package_id, entry_id, kind, status, code, type, config_json)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
                )?;
                for e in &input.entries {
                    stmt.execute(params![
                        e.package_id,
                        e.entry_id,
                        e.kind,
                        e.status,
                        e.code,
                        e.r#type,
                        e.config_json
                    ])?;
                }
            }

            // 镜像表 upsert：显式 source='sideload'（含 ON CONFLICT 分支——内置 code 被
            // 官方包覆盖时行所有权随之转移，灌种不再触碰，#275 卸载时写回）。
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO platform_preset (code, preset_data, created_at, updated_at, deleted_at, source)
                     VALUES (?1, ?2, ?3, ?3, 0, ?4)
                     ON CONFLICT(code) DO UPDATE SET
                       preset_data = ?2, updated_at = ?3, deleted_at = 0, source = ?4",
                )?;
                for (code, preset) in &input.presets {
                    stmt.execute(params![code, preset, ts, mirror])?;
                }
            }
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
                        capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window,
                        official, price_data, created_at, updated_at, deleted_at, display_name, source)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15, ?16)
                     ON CONFLICT(platform_code, model_id) DO UPDATE SET
                       canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
                       capabilities = ?7, builtin_tools_excluded = ?8,
                       max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
                       official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15,
                       deleted_at = 0, source = ?16",
                )?;
                for e in &input.models {
                    stmt.execute(params![
                        e.platform_code,
                        e.model_id,
                        e.canonical_model,
                        e.family,
                        e.version,
                        e.predecessor,
                        serde_json::to_string(&e.capabilities).unwrap_or_else(|_| "[]".into()),
                        serde_json::to_string(&e.builtin_tools_excluded).unwrap_or_else(|_| "[]".into()),
                        e.max_input_tokens,
                        e.max_output_tokens,
                        e.context_window,
                        e.official as i64,
                        e.price_data,
                        ts,
                        e.display_name,
                        mirror
                    ])?;
                }
            }
            sync_plugin_rules(&tx, &input.package.id, &input.entries, ts, source == "builtin")?;
            tx.commit()?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
        // 写成功才失效计费缓存（镜像行被改写，同 upsert_model_entries 的钩子位置）；
        // 包 / 条目行同事务写入，停用 code 集缓存同点失效。
        .inspect(|_| {
            db.invalidate_model_entry_cache();
            db.invalidate_disabled_package_codes_cache();
        })
    }
}

/// 插件平台种子行（#267 审查 B2）：安装后即建 platform 行，用户安装完即可选用。
pub struct PluginPlatformSeed {
    /// 带前缀的平台 code，platform_type 列原文直写（不经 Protocol 枚举往返）。
    pub code: String,
    /// 平台名（manifest 条目无显示名 → 用 code）。
    pub name: String,
    /// PlatformEndpoint[] JSON（PlatformRow 既有形状，取自条目 preset 的 default 端点分支）。
    pub endpoints_json: String,
    /// 条目带 quota 合同（#280）：缺省来源走 auto（真查经插件合同），否则 manual。
    pub quota_contract: bool,
}

/// 安装后建平台行（split 表，platform.db，走 call_platform_traced 路由）。
/// 幂等：同 code（裸串 / JSON 串两种存量形态）已有未删行 → 跳过，不覆盖用户改过的配置。
/// 不自动进任何分组；status 走列默认 enabled。失败即整包安装报错（包已入库，重装幂等补行）。
#[track_caller]
pub fn create_plugin_platform_row(
    db: &Db,
    seed: PluginPlatformSeed,
) -> impl std::future::Future<Output = Result<bool, String>> + '_ {
    let caller = std::panic::Location::caller();
    async move {
        db.call_platform_traced(None, caller, move |conn| {
        let quoted = serde_json::to_string(&seed.code).unwrap_or_else(|_| seed.code.clone());
        let existing: Option<i64> = conn
            .query_row(
                "SELECT id FROM platform WHERE deleted_at = 0 AND platform_type IN (?1, ?2) LIMIT 1",
                params![seed.code, quoted],
                |r| r.get(0),
            )
            .optional()?;
        if existing.is_some() {
            return Ok(false);
        }
        let ts = now();
        // #280：带 quota 合同的条目缺省来源 auto（真查经插件合同，分派见
        // platform_cmd::quota.rs 的来源判定）；无合同条目照旧 manual（无脚本侧）。
        let quota_source = if seed.quota_contract { "auto" } else { "manual" };
        conn.execute(
            "INSERT INTO platform (name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, quota_script, quota_source) VALUES (?1, ?2, '', '', '{}', '{}', '[]', ?3, 1, ?4, ?5, '', ?6)",
            params![seed.name, seed.code, seed.endpoints_json, ts, ts, quota_source],
        )?;
        Ok(true)
    })
        .await
        .map_err(|e| format!("create plugin platform row: {e}"))
    }
}

/// 在同一查询快照中读取活动平台条目与包清单。
#[track_caller]
pub fn active_plugin_manifest(db: &Db, code: String) -> impl std::future::Future<Output = Result<Option<(String, String)>, String>> + '_ {
    let caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT e.entry_id, p.manifest_json FROM plugin_entry e JOIN plugin_package p ON p.id = e.package_id WHERE e.kind = 'platform' AND e.status = 'active' AND p.enabled = 1 AND e.code = ?1",
                params![code],
                |row| Ok((row.get(0)?, row.get(1)?)),
            ).optional()
        }).await.map_err(|error| error.to_string())
    }
}

/// 内置包不可卸载的错误串（前端按子串识别）。
pub const BUILTIN_NOT_REMOVABLE: &str = "builtin_not_removable: built-in plugin cannot be uninstalled";

/// 卸载预览：按原始平台 code 查询分组引用。
pub async fn plugin_uninstall_impact(db: &Db, package_id: String) -> Result<Vec<(String, Vec<String>)>, String> {
    let packages = list_plugin_packages(db).await?;
    let Some(pkg) = packages.iter().find(|p| p.id == package_id) else {
        return Err("plugin package not found".into());
    };
    if pkg.install_source == "builtin" {
        return Err(BUILTIN_NOT_REMOVABLE.into());
    }
    let codes: Vec<String> = plugin_entries_of(db, package_id).await?.into_iter()
        .filter(|e| e.kind == "platform" && !e.code.is_empty()).map(|e| e.code).collect();
    db.call_read_platform_traced(None, std::panic::Location::caller(), move |conn| {
        let mut stmt = conn.prepare("SELECT DISTINCT g.name FROM platform p JOIN group_platform gp ON gp.platform_id = p.id JOIN \"group\" g ON g.id = gp.group_id WHERE p.platform_type IN (?1, ?2) AND p.deleted_at = 0 AND gp.deleted_at = 0 AND g.deleted_at = 0 ORDER BY g.name")?;
        let mut result = Vec::new();
        for code in codes {
            let encoded = serde_json::to_string(&code).map_err(|_| rusqlite::Error::InvalidQuery)?;
            let groups = stmt.query_map(params![code, encoded], |row| row.get(0))?.collect::<rusqlite::Result<Vec<String>>>()?;
            result.push((code, groups));
        }
        Ok(result)
    }).await.map_err(|e| e.to_string())
}

/// 卸载指定插件包及其镜像数据。
pub async fn uninstall_plugin_package(db: &Db, package_id: String) -> Result<(), String> {
    if plugin_package_install_source(db, package_id.clone()).await?.as_deref() == Some("builtin") {
        return Err(BUILTIN_NOT_REMOVABLE.into());
    }
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        let tx = conn.transaction()?;
        let exists: bool = tx.query_row("SELECT EXISTS(SELECT 1 FROM plugin_package WHERE id = ?1)", params![package_id], |row| row.get(0))?;
        if !exists { return Err(rusqlite::Error::QueryReturnedNoRows); }
        let codes: Vec<String> = {
            let mut stmt = tx.prepare("SELECT DISTINCT code FROM plugin_entry WHERE package_id = ?1 AND kind = 'platform' AND code != ''")?;
            let rows = stmt.query_map(params![package_id], |row| row.get(0))?;
            rows.collect::<rusqlite::Result<_>>()?
        };
        for code in &codes {
            let conflict: bool = tx.query_row(
                "SELECT EXISTS(SELECT 1 FROM plugin_entry WHERE kind = 'platform' AND code = ?1 AND package_id != ?2)",
                params![code, package_id], |row| row.get(0),
            )?;
            if conflict { return Err(rusqlite::Error::InvalidQuery); }
            let model_ids: Vec<String> = {
                let mut stmt = tx.prepare("SELECT model_id FROM model_entry WHERE platform_code = ?1 AND source = 'sideload'")?;
                let rows = stmt.query_map(params![code], |row| row.get(0))?;
                rows.collect::<rusqlite::Result<_>>()?
            };
            let removed = tx.execute("DELETE FROM platform_preset WHERE code = ?1 AND source = 'sideload'", params![code])?;
            tx.execute("DELETE FROM model_entry WHERE platform_code = ?1 AND source = 'sideload'", params![code])?;
            if removed > 0
                && let Some(preset) = crate::bundled_platform_presets().iter().find(|p| p.code == *code)
            {
                tx.execute("INSERT INTO platform_preset (code, preset_data, created_at, updated_at, deleted_at, source) VALUES (?1, ?2, ?3, ?3, 0, 'bundled')", params![code, preset.preset_data, now()])?;
            }
            for entry in crate::bundled_model_entries().iter().filter(|e| e.platform_code == *code && model_ids.contains(&e.model_id)) {
                tx.execute(
                    "INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor, capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window, official, price_data, created_at, updated_at, deleted_at, display_name, source) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15, 'bundled')",
                    params![entry.platform_code, entry.model_id, entry.canonical_model, entry.family, entry.version, entry.predecessor, serde_json::to_string(&entry.capabilities).unwrap_or_else(|_| "[]".into()), serde_json::to_string(&entry.builtin_tools_excluded).unwrap_or_else(|_| "[]".into()), entry.max_input_tokens, entry.max_output_tokens, entry.context_window, entry.official as i64, entry.price_data, now(), entry.display_name],
                )?;
            }
        }
        tx.execute("DELETE FROM middleware_rule WHERE id IN (SELECT middleware_rule_id FROM plugin_middleware_rule WHERE package_id = ?1)", params![package_id])?;
        tx.execute("DELETE FROM plugin_middleware_rule WHERE package_id = ?1", params![package_id])?;
        tx.execute("DELETE FROM plugin_entry WHERE package_id = ?1", params![package_id])?;
        tx.execute("DELETE FROM plugin_package WHERE id = ?1", params![package_id])?;
        tx.commit()
    }).await.map_err(|e| e.to_string())?;
    db.invalidate_model_entry_cache();
    db.invalidate_disabled_package_codes_cache();
    crate::registry::invalidate_presets_cache();
    crate::refresh_presets_cache(db)
        .await
        .map_err(|e| e.to_string())?;
    Ok(())
}

/// 包级启停（#363）：只翻 enabled 位，不碰平台 status 三态与镜像行。
pub async fn set_plugin_package_enabled(db: &Db, package_id: String, enabled: bool) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        let changed = conn.execute(
            "UPDATE plugin_package SET enabled = ?2, updated_at = ?3 WHERE id = ?1",
            params![package_id, enabled as i64, now()],
        )?;
        if changed == 0 {
            return Err(rusqlite::Error::QueryReturnedNoRows);
        }
        Ok(())
    })
    .await
    .map_err(|e| e.to_string())
    // 路由每请求读停用 code 集：写成功后立即失效，保证停用后下一请求不再路由。
    .inspect(|_| db.invalidate_disabled_package_codes_cache())
}

/// 逐包自动更新开关（缺省开，侧载缺省关）：只翻 auto_update 位；包不存在报错。
pub async fn set_plugin_package_auto_update(db: &Db, package_id: String, enabled: bool) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        let changed = conn.execute(
            "UPDATE plugin_package SET auto_update = ?2 WHERE id = ?1",
            params![package_id, enabled as i64],
        )?;
        if changed == 0 {
            return Err(rusqlite::Error::QueryReturnedNoRows);
        }
        Ok(())
    })
    .await
    .map_err(|e| e.to_string())
}

/// 开着自动更新的包 id 集。
pub async fn plugin_package_auto_update_ids(db: &Db) -> Result<Vec<String>, String> {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        let mut stmt = conn.prepare("SELECT id FROM plugin_package WHERE auto_update = 1 ORDER BY id")?;
        let rows = stmt.query_map([], |r| r.get::<_, String>(0))?;
        rows.collect::<rusqlite::Result<Vec<_>>>()
    })
    .await
    .map_err(|e| e.to_string())
}

/// 被停用包占有的平台 code 集（#363）：presets 文档读取层据此把这些 sideload
/// 平台从添加平台入口剔除；同 code 的内置 registry 行不受影响（回落内置）。
pub async fn disabled_package_platform_codes(db: &Db) -> Result<Vec<String>, String> {
    if let Ok(g) = db.1.disabled_package_codes.read()
        && let Some(hit) = g.as_ref()
    {
        return Ok(hit.clone());
    }
    let rows = db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        let mut stmt = conn.prepare(
            "SELECT DISTINCT e.code FROM plugin_entry e
             JOIN plugin_package p ON p.id = e.package_id
             WHERE e.kind = 'platform' AND e.code != '' AND p.enabled = 0",
        )?;
        let rows = stmt
            .query_map([], |r| r.get::<_, String>(0))?
            .collect::<std::result::Result<Vec<_>, _>>()?;
        Ok(rows)
    })
    .await
    .map_err(|e| e.to_string())?;
    if let Ok(mut g) = db.1.disabled_package_codes.write() {
        *g = Some(rows.clone());
    }
    Ok(rows)
}

/// 已安装（活动条目 + enabled 包）插件平台的原始 code 集（issue #282 棒 B）。
/// 主库读（plugin_entry / plugin_package 在 main db，`call_read_traced` 照
/// disabled_package_platform_codes 同面）。
pub async fn installed_plugin_platform_codes(db: &Db) -> Result<Vec<String>, String> {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        let mut stmt = conn.prepare(
            "SELECT DISTINCT e.code FROM plugin_entry e
             JOIN plugin_package p ON p.id = e.package_id
             WHERE e.kind = 'platform' AND e.status = 'active' AND e.code != '' AND p.enabled = 1",
        )?;
        let rows = stmt
            .query_map([], |r| r.get::<_, String>(0))?
            .collect::<std::result::Result<Vec<_>, _>>()?;
        Ok(rows)
    })
    .await
    .map_err(|e| e.to_string())
}

/// 已安装插件平台关联的 platform 行 id 集（issue #282 棒 B）：前端平台可选列表据此
/// 过滤「包已卸载/停用但平台行残留」的 raw 平台（#258 未安装不可选）。跨库两段读：
/// 先 main db 取 codes，再 platform.db 按 platform_type 匹配（裸 code 与 JSON 串两种
/// 存量形态都认，create_plugin_platform_row 同口径）。
pub async fn installed_plugin_platform_ids(db: &Db) -> Result<Vec<i64>, String> {
    let codes = installed_plugin_platform_codes(db).await?;
    if codes.is_empty() {
        return Ok(Vec::new());
    }
    let mut params: Vec<String> = codes.clone();
    params.extend(codes.iter().map(|c| format!("\"{c}\"")));
    db.call_read_platform_traced(None, std::panic::Location::caller(), move |conn| {
        let placeholders = params.iter().map(|_| "?").collect::<Vec<_>>().join(", ");
        let sql = format!(
            "SELECT id FROM platform WHERE deleted_at = 0 AND platform_type IN ({placeholders})"
        );
        let mut stmt = conn.prepare(&sql)?;
        let rows = stmt
            .query_map(rusqlite::params_from_iter(params.iter()), |r| r.get::<_, i64>(0))?
            .collect::<std::result::Result<Vec<_>, _>>()?;
        Ok(rows)
    })
    .await
    .map_err(|e| e.to_string())
}

/// 全部已登记包（installed_at 升序）。
#[track_caller]
pub fn list_plugin_packages(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<PluginPackageRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp, enabled, install_source
                 FROM plugin_package ORDER BY installed_at ASC",
            )?;
            let rows = stmt
                .query_map([], |r| {
                    Ok(PluginPackageRow {
                        id: r.get(0)?,
                        version: r.get(1)?,
                        official: r.get::<_, i64>(2)? != 0,
                        manifest_json: r.get(3)?,
                        installed_at: r.get(4)?,
                        updated_at: r.get(5)?,
                        trusted_author_fp: r.get(6)?,
                        enabled: r.get::<_, i64>(7)? != 0,
                    install_source: r.get(8)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 用户导入的受信作者公钥（#273）：指纹即身份，包内公钥不自证身份。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct TrustedAuthorRow {
    /// SHA-256(ed25519 原始公钥) 前 16 hex（`aidog_plugin::fingerprint_from_b64`）。
    pub fingerprint: String,
    pub alias: String,
    /// minisign 公钥文件全文的 base64（同官方公钥存储形态）。
    pub pubkey_b64: String,
    pub added_at: i64,
}

/// 导入 / 更新受信作者（指纹同键覆盖：同钥重导改别名，异钥异指纹并存）。
#[track_caller]
pub fn upsert_trusted_author(
    db: &Db,
    row: TrustedAuthorRow,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            conn.execute(
                "INSERT INTO plugin_trusted_author (fingerprint, alias, pubkey_b64, added_at)
                 VALUES (?1, ?2, ?3, ?4)
                 ON CONFLICT(fingerprint) DO UPDATE SET alias = ?2, pubkey_b64 = ?3, added_at = ?4",
                params![row.fingerprint, row.alias, row.pubkey_b64, row.added_at],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 全部受信作者（导入时间升序）。
#[track_caller]
pub fn list_trusted_authors(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<TrustedAuthorRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT fingerprint, alias, pubkey_b64, added_at
                 FROM plugin_trusted_author ORDER BY added_at ASC",
            )?;
            let rows = stmt
                .query_map([], |r| {
                    Ok(TrustedAuthorRow {
                        fingerprint: r.get(0)?,
                        alias: r.get(1)?,
                        pubkey_b64: r.get(2)?,
                        added_at: r.get(3)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 移除受信作者（按指纹）。
#[track_caller]
pub fn remove_trusted_author(
    db: &Db,
    fingerprint: String,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            conn.execute(
                "DELETE FROM plugin_trusted_author WHERE fingerprint = ?1",
                params![fingerprint],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 某包的全部条目。
#[track_caller]
pub fn plugin_entries_of(
    db: &Db,
    package_id: String,
) -> impl std::future::Future<Output = Result<Vec<PluginEntryRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT package_id, entry_id, kind, status, code, type, config_json
                 FROM plugin_entry WHERE package_id = ?1 ORDER BY entry_id ASC",
            )?;
            let rows = stmt
                .query_map(params![package_id], |r| {
                    Ok(PluginEntryRow {
                        package_id: r.get(0)?,
                        entry_id: r.get(1)?,
                        kind: r.get(2)?,
                        status: r.get(3)?,
                        code: r.get(4)?,
                        r#type: r.get(5)?,
                        config_json: r.get(6)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 全部条目（管理界面 / 冲突检查用）。
#[track_caller]
pub fn list_plugin_entries(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<PluginEntryRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT package_id, entry_id, kind, status, code, type, config_json
                 FROM plugin_entry ORDER BY package_id ASC, entry_id ASC",
            )?;
            let rows = stmt
                .query_map([], |r| {
                    Ok(PluginEntryRow {
                        package_id: r.get(0)?,
                        entry_id: r.get(1)?,
                        kind: r.get(2)?,
                        status: r.get(3)?,
                        code: r.get(4)?,
                        r#type: r.get(5)?,
                        config_json: r.get(6)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 平台条目 code 的镜像表来源列（#264 来源列；详情页展示用）。缺行 = 不返回。
#[track_caller]
pub fn platform_preset_sources(
    db: &Db,
    codes: Vec<String>,
) -> impl std::future::Future<Output = Result<Vec<(String, String)>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        if codes.is_empty() {
            return Ok(Vec::new());
        }
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut result = Vec::new();
            for code in codes {
                let source: Option<String> = conn
                    .query_row(
                        "SELECT source FROM platform_preset WHERE deleted_at = 0 AND code = ?1",
                        params![code],
                        |r| r.get(0),
                    )
                    .ok();
                if let Some(source) = source {
                    result.push((code, source));
                }
            }
            Ok(result)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 非 bundled 来源的 preset code 集（灌种 diff 跳过与安装冲突检查共用）。
#[track_caller]
pub fn sideload_preset_codes(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<String>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT code FROM platform_preset WHERE deleted_at = 0 AND source != 'bundled'",
            )?;
            let rows = stmt
                .query_map([], |r| r.get::<_, String>(0))?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// #279 刷新取数用的用户平台凭据：按平台 code（原串与 JSON 编码两种存储形态，同
/// [`plugin_uninstall_impact`] 的 IN 匹配）读首个未删平台行的 api_key（解密）与 extra。
/// 无平台行 = 尚未创建该插件平台的用户配置，返回 None（匿名拉取）。
#[track_caller]
pub fn platform_auth_for_code(
    db: &Db,
    code: String,
) -> impl std::future::Future<Output = Result<Option<(String, String)>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let encoded = serde_json::to_string(&code).unwrap_or_else(|_| format!("\"{code}\""));
        db.call_read_platform_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT api_key, extra FROM platform
                 WHERE platform_type IN (?1, ?2) AND deleted_at = 0
                 ORDER BY sort_order, created_at LIMIT 1",
            )?;
            stmt.query_row(params![code, encoded], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))
            })
            .optional()
        })
        .await
        .map_err(|e| e.to_string())
        .map(|row| {
            row.map(|(key, extra)| {
                (
                    crate::crypt::decrypt_col_err(4, &key).unwrap_or_default(),
                    extra,
                )
            })
        })
    }
}

/// #279 刷新插件平台模型清单：事务内原子替换该平台的 sideload 模型行。
/// 存活 model_id 的 price_data / display_name 保留（刷新只同步清单，不冲掉计价）；
/// 新增行无价（price_data='{}'，计费走既有回退链）。bundled 行不碰；
/// 校验（非空且唯一）在调用方完成，失败不进事务 → 已保存模型原样保留。
#[track_caller]
pub fn replace_sideload_model_entries(
    db: &Db,
    platform_code: String,
    model_ids: Vec<String>,
) -> impl std::future::Future<Output = Result<u32, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            let tx = conn.transaction()?;
            let existing: std::collections::HashMap<String, (String, String)> = {
                let mut stmt = tx.prepare(
                    "SELECT model_id, price_data, display_name FROM model_entry
                     WHERE platform_code = ?1 AND source = 'sideload' AND deleted_at = 0",
                )?;
                let rows = stmt
                    .query_map(params![platform_code], |r| {
                        Ok((
                            r.get::<_, String>(0)?,
                            r.get::<_, String>(1)?,
                            r.get::<_, String>(2)?,
                        ))
                    })?
                    .collect::<rusqlite::Result<Vec<_>>>()?;
                rows.into_iter().map(|(m, p, d)| (m, (p, d))).collect()
            };
            let ts = now();
            tx.execute(
                "DELETE FROM model_entry WHERE platform_code = ?1 AND source = 'sideload'",
                params![platform_code],
            )?;
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO model_entry (platform_code, model_id, canonical_model, family,
                        version, predecessor, capabilities, builtin_tools_excluded,
                        max_input_tokens, max_output_tokens, context_window, official,
                        price_data, created_at, updated_at, deleted_at, display_name, source)
                     VALUES (?1, ?2, ?2, '', '', '', '[]', '[]', NULL, NULL, NULL, 0, ?3, ?4, ?4, 0, ?5, 'sideload')",
                )?;
                for id in &model_ids {
                    let (price, display) = existing
                        .get(id)
                        .cloned()
                        .unwrap_or_else(|| ("{}".to_string(), id.clone()));
                    stmt.execute(params![platform_code, id, price, ts, display])?;
                }
            }
            let n = model_ids.len() as u32;
            tx.commit()?;
            Ok(n)
        })
        .await
        .map_err(|e| e.to_string())
        // 写成功才失效计费缓存（镜像行被改写，同 install_plugin_package 的钩子位置）。
        .inspect(|_| db.invalidate_model_entry_cache())
    }
}

/// 非 bundled 来源的模型镜像键集（灌种 diff 跳过用）。
#[track_caller]
pub fn sideload_model_keys(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<(String, String)>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT platform_code, model_id FROM model_entry WHERE deleted_at = 0 AND source != 'bundled'",
            )?;
            let rows = stmt
                .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 用户添加的第三方插件市场（官方市场内置，不入表）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct PluginMarketRow {
    pub id: String,
    pub index_url: String,
    /// 用户填的 minisign 公钥（公钥文件全文 base64）；空 = 未填。
    pub pubkey_b64: Option<String>,
    pub created_at: i64,
}

fn market_row(r: &rusqlite::Row<'_>) -> rusqlite::Result<PluginMarketRow> {
    Ok(PluginMarketRow { id: r.get(0)?, index_url: r.get(1)?, pubkey_b64: r.get(2)?, created_at: r.get(3)? })
}

pub async fn list_plugin_markets(db: &Db) -> Result<Vec<PluginMarketRow>, String> {
    db.call_read_traced(None, std::panic::Location::caller(), |conn| {
        let mut stmt = conn.prepare("SELECT id, index_url, pubkey_b64, created_at FROM plugin_market ORDER BY created_at, id")?;
        stmt.query_map([], market_row)?.collect::<rusqlite::Result<Vec<_>>>()
    })
    .await
    .map_err(|e| e.to_string())
}

pub async fn get_plugin_market(db: &Db, id: String) -> Result<Option<PluginMarketRow>, String> {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row("SELECT id, index_url, pubkey_b64, created_at FROM plugin_market WHERE id = ?1", params![id], market_row).optional()
    })
    .await
    .map_err(|e| e.to_string())
}

/// 同 id 或同地址已存在 → `market_already_exists`。
pub async fn insert_plugin_market(db: &Db, row: PluginMarketRow) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT OR IGNORE INTO plugin_market (id, index_url, pubkey_b64, created_at) VALUES (?1, ?2, ?3, ?4)",
            params![row.id, row.index_url, row.pubkey_b64, row.created_at],
        )
    })
    .await
    .map_err(|e| e.to_string())
    .and_then(|n| if n == 1 { Ok(()) } else { Err("market_already_exists".into()) })
}

/// 返回是否真删了一行；已安装的包不受影响（只记来源市场 id）。
pub async fn delete_plugin_market(db: &Db, id: String) -> Result<bool, String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("DELETE FROM plugin_market WHERE id = ?1", params![id])
    })
    .await
    .map(|n| n == 1)
    .map_err(|e| e.to_string())
}

/// 记录包的来源市场（`install_source='market'` 的安装在入库后调用）。
pub async fn set_plugin_package_market(db: &Db, package_id: String, market_id: String) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("UPDATE plugin_package SET market_id = ?2 WHERE id = ?1", params![package_id, market_id])
    })
    .await
    .map(|_| ())
    .map_err(|e| e.to_string())
}

/// 已装包的 (版本, 安装来源, 来源市场 id)；市场 id 仅 `market` 来源有值，其余为空串。
pub async fn plugin_package_origin(db: &Db, id: String) -> Result<Option<(String, String, String)>, String> {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row(
            "SELECT version, install_source, market_id FROM plugin_package WHERE id = ?1",
            params![id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
        )
        .optional()
    })
    .await
    .map_err(|e| e.to_string())
}

/// 市场清单 index.json 的本地缓存行（按清单地址分条）。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PluginIndexCacheRow {
    pub url: String,
    pub body: Vec<u8>,
    pub etag: String,
    pub last_modified: String,
    /// 最近一次确认内容有效的时间（Unix 秒）；0 = 已标记过期。
    pub fetched_at: i64,
}

pub async fn get_plugin_index_cache(db: &Db, url: String) -> Result<Option<PluginIndexCacheRow>, String> {
    db.call_read_traced(None, std::panic::Location::caller(), move |conn| {
        conn.query_row(
            "SELECT url, body, etag, last_modified, fetched_at FROM plugin_index_cache WHERE url = ?1",
            params![url],
            |r| Ok(PluginIndexCacheRow { url: r.get(0)?, body: r.get(1)?, etag: r.get(2)?, last_modified: r.get(3)?, fetched_at: r.get(4)? }),
        )
        .optional()
    })
    .await
    .map_err(|e| e.to_string())
}

pub async fn put_plugin_index_cache(db: &Db, row: PluginIndexCacheRow) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO plugin_index_cache (url, body, etag, last_modified, fetched_at) VALUES (?1, ?2, ?3, ?4, ?5) \
             ON CONFLICT(url) DO UPDATE SET body = excluded.body, etag = excluded.etag, \
             last_modified = excluded.last_modified, fetched_at = excluded.fetched_at",
            params![row.url, row.body, row.etag, row.last_modified, row.fetched_at],
        )
    })
    .await
    .map(|_| ())
    .map_err(|e| e.to_string())
}

/// 304 复用：只刷新 `fetched_at`。
pub async fn touch_plugin_index_cache(db: &Db, url: String, fetched_at: i64) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("UPDATE plugin_index_cache SET fetched_at = ?2 WHERE url = ?1", params![url, fetched_at])
    })
    .await
    .map(|_| ())
    .map_err(|e| e.to_string())
}

/// 强制刷新：全部缓存行标记过期（保留正文与校验头，离线时仍可回落），返回受影响行数。
pub async fn expire_plugin_index_cache(db: &Db) -> Result<usize, String> {
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute("UPDATE plugin_index_cache SET fetched_at = 0", [])
    })
    .await
    .map_err(|e| e.to_string())
}

pub async fn delete_plugin_index_cache(db: &Db, url: String) -> Result<(), String> {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute("DELETE FROM plugin_index_cache WHERE url = ?1", params![url])
    })
    .await
    .map(|_| ())
    .map_err(|e| e.to_string())
}

/// 清空全部缓存行，返回 (行数, 正文字节数)。
pub async fn clear_plugin_index_cache(db: &Db) -> Result<(usize, u64), String> {
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        let bytes: i64 = conn.query_row("SELECT COALESCE(SUM(LENGTH(body)), 0) FROM plugin_index_cache", [], |r| r.get(0))?;
        let rows = conn.execute("DELETE FROM plugin_index_cache", [])?;
        Ok((rows, bytes.max(0) as u64))
    })
    .await
    .map_err(|e| e.to_string())
}
