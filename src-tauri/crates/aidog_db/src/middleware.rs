use super::*;
use rusqlite::{Result as SqlResult, params};

use crate::models::{CreateMiddlewareRule, MiddlewareRule, UpdateMiddlewareRule};

/// middleware_rule 全列序（INSERT 列子集 + SELECT 共用，与表定义列序一致）。
const MIDDLEWARE_RULE_COLUMNS: &str = "id, name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at, user_modified,
    EXISTS (SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = middleware_rule.id)";

/// 从查询行构造 MiddlewareRule。JSON 列解析失败不在此兜底（迁移后 schema 保证可解析）；
/// 若手改 DB 产生坏行，list 时 serde 失败由 unwrap_or 兜底为 failed 标记（前端引导手删）。
fn row_to_middleware_rule(row: &rusqlite::Row) -> SqlResult<MiddlewareRule> {
    let conditions_json: String = row.get(3)?;
    let actions_json: String = row.get(4)?;
    let applies_json: String = row.get(5)?;
    let (conditions, json_failed) = serde_json::from_str(&conditions_json)
        .map(|c| (c, false))
        .unwrap_or_else(|e| {
            tracing::warn!(
                "middleware rule {} bad conditions JSON: {e}",
                row.get::<_, i64>(0).unwrap_or(0)
            );
            (default_failed_conditions(), true)
        });
    Ok(MiddlewareRule {
        id: row.get(0)?,
        name: row.get(1)?,
        description: row.get(2)?,
        conditions,
        actions: serde_json::from_str(&actions_json).unwrap_or_default(),
        applies_to: serde_json::from_str(&applies_json).unwrap_or_default(),
        priority: row.get(6)?,
        enabled: row.get::<_, i64>(7)? == 1,
        is_builtin: row.get::<_, i64>(8)? == 1,
        is_plugin: row.get(13)?,
        failed: row.get::<_, i64>(9)? == 1 || json_failed,
        user_modified: row.get::<_, i64>(12)? == 1,
        created_at: row.get(10)?,
        updated_at: row.get(11)?,
    })
}

/// 坏 JSON 行兜底条件树（Failed Rule：恒不命中，前端引导手删）。
fn default_failed_conditions() -> crate::models::ConditionNode {
    crate::models::ConditionNode::Leaf(crate::models::ConditionLeaf {
        target: crate::models::Target::RequestBody,
        field: String::new(),
        match_type: crate::models::MatchType::Exact,
        pattern: "\u{0}unparseable-rule".to_string(),
        validator: String::new(),
    })
}

/// 失效判定（与 row_to_middleware_rule 的读时 failed 对齐）：
/// DB failed 列置位，或 conditions JSON 解析失败（读时兜底置 failed 的行 DB 列仍为 0）。
pub fn is_effective_failed(db_failed: i64, conditions_json: &str) -> bool {
    db_failed == 1 || serde_json::from_str::<crate::models::ConditionNode>(conditions_json).is_err()
}

/// 内置规格 JSON 串经类型化 round-trip 归一化后与输入值语义比较（同
/// norm_c/norm_a 的归一化口径：spec 存紧凑 JSON，省略 serde default 字段）。
fn spec_typed_json_eq<T: serde::de::DeserializeOwned + serde::Serialize>(
    spec_json: &str,
    input: &serde_json::Value,
) -> bool {
    serde_json::from_str::<T>(spec_json)
        .ok()
        .map(|v| serde_json::to_value(&v).unwrap_or_default())
        .as_ref()
        == Some(input)
}

/// 列出全部中间件规则（按 priority 升序，再 id 升序）。引擎 reload 与前端列表共用。
#[track_caller]
pub fn list_middleware_rules(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<MiddlewareRule>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    select_middleware_rules(db, "JOIN plugin_package p ON p.id = pm.package_id", "AND p.enabled = 0", __db_caller)
}

#[track_caller]
pub fn list_exportable_middleware_rules(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<MiddlewareRule>, String>> + '_ {
    select_middleware_rules(db, "", "", std::panic::Location::caller())
}

async fn select_middleware_rules(
    db: &Db,
    package_join: &'static str,
    package_filter: &'static str,
    caller: &'static std::panic::Location<'static>,
) -> Result<Vec<MiddlewareRule>, String> {
    let sql = format!(
        "SELECT {MIDDLEWARE_RULE_COLUMNS} FROM middleware_rule
         WHERE NOT EXISTS (SELECT 1 FROM plugin_middleware_rule pm {package_join}
                           WHERE pm.middleware_rule_id = middleware_rule.id {package_filter})
         ORDER BY priority ASC, id ASC"
    );
    db.call_read_traced(None, caller, move |conn| {
        let mut stmt = conn.prepare(&sql)?;
        let rows = stmt.query_map([], row_to_middleware_rule)?;
        rows.collect::<SqlResult<Vec<_>>>()
    })
    .await
    .map_err(|error| error.to_string())
}

#[track_caller]
pub fn create_middleware_rule(
    db: &Db,
    input: CreateMiddlewareRule,
) -> impl std::future::Future<Output = Result<MiddlewareRule, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        crate::models::validate_rule_phases(&input.conditions)?;
        crate::models::validate_rule_actions(&input.actions)?;
        let ts = now();
        let conditions = serde_json::to_string(&input.conditions).map_err(|e| e.to_string())?;
        let actions = serde_json::to_string(&input.actions).map_err(|e| e.to_string())?;
        let applies_to = serde_json::to_string(&input.applies_to).map_err(|e| e.to_string())?;
        db
        .call_traced(None, __db_caller, move |conn| {
            conn.execute(
                "INSERT INTO middleware_rule
                   (name, description, conditions, actions, applies_to, priority, enabled, is_builtin, failed, created_at, updated_at)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, 0, ?9, ?9)",
                params![
                    input.name,
                    input.description,
                    conditions,
                    actions,
                    applies_to,
                    input.priority,
                    if input.enabled { 1 } else { 0 },
                    if input.is_builtin { 1 } else { 0 },
                    ts,
                ],
            )?;
            let id = conn.last_insert_rowid();
            let mut stmt = conn.prepare(&format!(
                "SELECT {MIDDLEWARE_RULE_COLUMNS} FROM middleware_rule WHERE id = ?1"
            ))?;
            stmt.query_row(params![id], row_to_middleware_rule)
                
        })
        .await
        .map_err(|e| format!("create middleware rule: {e}"))
    }
}

#[track_caller]
pub fn update_middleware_rule(
    db: &Db,
    input: UpdateMiddlewareRule,
) -> impl std::future::Future<Output = Result<MiddlewareRule, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        crate::models::validate_rule_phases(&input.conditions)?;
        crate::models::validate_rule_actions(&input.actions)?;
        let ts = now();
        let conditions = serde_json::to_string(&input.conditions).map_err(|e| e.to_string())?;
        let actions = serde_json::to_string(&input.actions).map_err(|e| e.to_string())?;
        let applies_to = serde_json::to_string(&input.applies_to).map_err(|e| e.to_string())?;
        db
        .call_traced(None, __db_caller, move |conn| {
            // 内置规则内容可编辑（20261111-01 用户可配置内置规则）：内容有实质变化
            // → 置 user_modified=1（seed 不再覆盖）；纯启停不置标记。
            let (is_builtin, old_name, old_desc, old_priority, old_conditions, old_actions, old_applies, old_user_modified): (i64, String, String, i64, String, String, String, i64) = conn.query_row(
                "SELECT is_builtin, name, description, priority, conditions, actions, applies_to, user_modified FROM middleware_rule WHERE id = ?1",
                params![input.id],
                |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?, r.get(6)?, r.get(7)?)),
            )?;
            let plugin_rule: bool = conn.query_row("SELECT EXISTS(SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = ?1)", params![input.id], |r| r.get(0))?;
            if plugin_rule {
                let unchanged = old_name == input.name && old_desc == input.description && old_priority == input.priority
                    && spec_typed_json_eq::<crate::models::ConditionNode>(&old_conditions, &serde_json::to_value(&input.conditions).unwrap_or_default())
                    && spec_typed_json_eq::<Vec<crate::models::ActionStep>>(&old_actions, &serde_json::to_value(&input.actions).unwrap_or_default())
                    && spec_typed_json_eq::<crate::models::AppliesTo>(&old_applies, &serde_json::to_value(&input.applies_to).unwrap_or_default());
                if !unchanged {
                    return Err(rusqlite::Error::InvalidParameterName("plugin middleware rule is read-only".into()));
                }
                conn.execute("UPDATE middleware_rule SET enabled = ?2, updated_at = ?3 WHERE id = ?1", params![input.id, input.enabled as i64, ts])?;
                return conn.query_row(&format!("SELECT {MIDDLEWARE_RULE_COLUMNS} FROM middleware_rule WHERE id = ?1"), params![input.id], row_to_middleware_rule);
            }
            if is_builtin == 1 {
                // 内置规则禁改名（seed 按 name 幂等判定、还原默认按 name 定位规格；
                // 改名会让 seed 重复 INSERT / 还原找不到规格）。内容编辑放开。
                if input.name != old_name {
                    return Err(rusqlite::Error::SqliteFailure(
                        rusqlite::ffi::Error::new(rusqlite::ffi::SQLITE_MISUSE),
                        Some("builtin middleware rule cannot be renamed".to_string()),
                    ));
                }
                // JSON 列按语义比较：旧值经类型化 round-trip 归一化（seed 存的紧凑 JSON
                // 省略 serde default 字段，直接比字符串/裸 Value 会假判「改过」）。
                // 旧值解析失败（failed 行）→ 视为已改。
                let norm_c = serde_json::from_str::<crate::models::ConditionNode>(&old_conditions)
                    .ok()
                    .map(|v| serde_json::to_value(&v).unwrap_or_default());
                let norm_a = serde_json::from_str::<Vec<crate::models::ActionStep>>(&old_actions)
                    .ok()
                    .map(|v| serde_json::to_value(&v).unwrap_or_default());
                let norm_p = serde_json::from_str::<crate::models::AppliesTo>(&old_applies)
                    .ok()
                    .map(|v| serde_json::to_value(&v).unwrap_or_default());
                let input_c = serde_json::to_value(&input.conditions).unwrap_or_default();
                let input_a = serde_json::to_value(&input.actions).unwrap_or_default();
                let input_p = serde_json::to_value(&input.applies_to).unwrap_or_default();
                let content_changed = old_desc != input.description
                    || old_priority != input.priority
                    || norm_c.as_ref() != Some(&input_c)
                    || norm_a.as_ref() != Some(&input_a)
                    || norm_p.as_ref() != Some(&input_p);
                // 内容改回与内置规格完全一致 → 清 user_modified（恢复随升级被默认覆盖）。
                // applies_to 也须回默认（还原路径落 '{}'）。
                let matches_spec = crate::schema::builtin_rule_spec_by_name(&old_name)
                    .is_some_and(|s| {
                        s.description == input.description
                            && s.priority == input.priority
                            && spec_typed_json_eq::<crate::models::ConditionNode>(s.conditions, &input_c)
                            && spec_typed_json_eq::<Vec<crate::models::ActionStep>>(s.actions, &input_a)
                            && input_p
                                == serde_json::to_value(crate::models::AppliesTo::default())
                                    .unwrap_or_default()
                    });
                let user_modified = if matches_spec {
                    0
                } else if content_changed {
                    1
                } else {
                    old_user_modified
                };
                let affected = conn.execute(
                    "UPDATE middleware_rule SET
                       name = ?2, description = ?3, conditions = ?4, actions = ?5, applies_to = ?6,
                       priority = ?7, enabled = ?8, user_modified = ?9, updated_at = ?10
                     WHERE id = ?1",
                    params![
                        input.id,
                        input.name,
                        input.description,
                        conditions,
                        actions,
                        applies_to,
                        input.priority,
                        if input.enabled { 1 } else { 0 },
                        user_modified,
                        ts,
                    ],
                )?;
                if affected == 0 {
                    return Err(rusqlite::Error::SqliteFailure(
                        rusqlite::ffi::Error::new(rusqlite::ffi::SQLITE_MISUSE),
                        Some(format!("middleware rule {} not found", input.id)),
                    ));
                }
                let mut stmt = conn.prepare(&format!(
                    "SELECT {MIDDLEWARE_RULE_COLUMNS} FROM middleware_rule WHERE id = ?1"
                ))?;
                return stmt
                    .query_row(params![input.id], row_to_middleware_rule)
                    ;
            }
            let affected = conn.execute(
                "UPDATE middleware_rule SET
                   name = ?2, description = ?3, conditions = ?4, actions = ?5, applies_to = ?6,
                   priority = ?7, enabled = ?8, updated_at = ?9
                 WHERE id = ?1",
                params![
                    input.id,
                    input.name,
                    input.description,
                    conditions,
                    actions,
                    applies_to,
                    input.priority,
                    if input.enabled { 1 } else { 0 },
                    ts,
                ],
            )?;
            if affected == 0 {
                return Err(rusqlite::Error::SqliteFailure(
                    rusqlite::ffi::Error::new(rusqlite::ffi::SQLITE_MISUSE),
                    Some(format!("middleware rule {} not found", input.id)),
                ));
            }
            let mut stmt = conn.prepare(&format!(
                "SELECT {MIDDLEWARE_RULE_COLUMNS} FROM middleware_rule WHERE id = ?1"
            ))?;
            stmt.query_row(params![input.id], row_to_middleware_rule)
                
        })
        .await
        .map_err(|e| format!("update middleware rule: {e}"))
    }
}

/// 删除规则。内置规则不可删（只允许启停）；failed 内置行除外（失效残留，允许清走）。
#[track_caller]
pub fn delete_middleware_rule(
    db: &Db,
    id: i64,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            let (is_builtin, failed, conditions): (i64, i64, String) = conn
                .query_row(
                    "SELECT is_builtin, failed, conditions FROM middleware_rule WHERE id = ?1",
                    params![id],
                    |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
                )
                ?;
            let plugin_rule: bool = conn.query_row("SELECT EXISTS(SELECT 1 FROM plugin_middleware_rule WHERE middleware_rule_id = ?1)", params![id], |r| r.get(0))?;
            if plugin_rule {
                return Err(rusqlite::Error::InvalidParameterName("plugin middleware rule cannot be deleted".into()));
            }
            // failed 判定与 row_to_middleware_rule 对齐：DB 列或 conditions JSON 解析失败均算失效
            if is_builtin == 1 && !is_effective_failed(failed, &conditions) {
                return Err(rusqlite::Error::SqliteFailure(
                    rusqlite::ffi::Error::new(rusqlite::ffi::SQLITE_MISUSE),
                    Some("builtin middleware rule cannot be deleted (toggle enabled instead)".to_string()),
                ));
            }
            conn.execute("DELETE FROM middleware_rule WHERE id = ?1", params![id])?;
            Ok(())
        })
        .await
        .map_err(|e| format!("delete middleware rule: {e}"))
    }
}

/// 「还原默认」（内置规则）：按 name 取内置规格，内容 + applies_to + enabled 回规格值，
/// user_modified / failed 清零。此后 seed 恢复「未修改 → 随版本升级覆盖默认」。
/// 非内置行 / 规格缺失（理论不发生）→ Err。
#[track_caller]
pub fn reset_middleware_rule_to_builtin(
    db: &Db,
    id: i64,
) -> impl std::future::Future<Output = Result<MiddlewareRule, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
    let (name, is_builtin): (String, i64) = db
        .call_read_traced(None, __db_caller, move |conn| {
            conn.query_row(
                "SELECT name, is_builtin FROM middleware_rule WHERE id = ?1",
                params![id],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            
        })
        .await
        .map_err(|e| e.to_string())?;
    if is_builtin != 1 {
        return Err(format!("middleware rule {id} is not a builtin rule"));
    }
    let spec = crate::schema::builtin_rule_spec_by_name(&name)
        .ok_or_else(|| format!("no builtin spec found for rule '{name}'"))?;
    let ts = now();
    db
    .call_traced(None, __db_caller, move |conn| {
        conn.execute(
            "UPDATE middleware_rule SET
               description = ?2, conditions = ?3, actions = ?4, priority = ?5,
               applies_to = '{}', enabled = ?6, user_modified = 0, failed = 0, updated_at = ?7
             WHERE id = ?1",
            params![
                id,
                spec.description,
                spec.conditions,
                spec.actions,
                spec.priority,
                spec.default_enabled as i64,
                ts
            ],
        )?;
        let mut stmt = conn.prepare(&format!(
            "SELECT {MIDDLEWARE_RULE_COLUMNS} FROM middleware_rule WHERE id = ?1"
        ))?;
        stmt.query_row(params![id], row_to_middleware_rule)
            
    })
    .await
    .map_err(|e| format!("reset middleware rule to builtin: {e}"))
    }
}

/// 读取中间件总设置（settings scope="middleware" key="settings"）。
/// 无记录或解析失败 → Default（总开关 ON）。C2/C3 执行层调用。
pub async fn get_middleware_settings(db: &Db) -> crate::models::MiddlewareSettings {
    match get_setting(db, "middleware", "settings").await {
        Ok(Some(v)) => serde_json::from_value(v).unwrap_or_default(),
        _ => crate::models::MiddlewareSettings::default(),
    }
}

/// 全局调度 + 熔断默认设置（settings scope=`scheduling`, key=`settings`）。
/// 缺省 / 解析失败 → 默认值（5/1800/2，enabled=true，load_balance）。
pub async fn get_scheduling_settings(db: &Db) -> crate::models::SchedulingBreakerSettings {
    match get_setting(db, "scheduling", "settings").await {
        Ok(Some(v)) => serde_json::from_value(v).unwrap_or_default(),
        _ => crate::models::SchedulingBreakerSettings::default(),
    }
}

// ─── Notification（N1 — 系统通知模块）──────────────────────

/// 通知设置（settings scope=`notification`, key=`settings`）。缺省 / 解析失败 → 默认（全开 CrossPlatform）。
pub async fn get_notification_settings(db: &Db) -> crate::models::NotificationSettings {
    match get_setting(db, "notification", "settings").await {
        Ok(Some(v)) => {
            // 票 04 迁移：旧结构（对象无 rules 字段）→ 重置为默认（规则=预置 6 条），
            // 保留 channels / inbox_retention_days（票 03 中间态字段），收件箱数据不动。
            let is_old = v.as_object().is_some_and(|o| !o.contains_key("rules"));
            if is_old {
                let channels: crate::models::ExternalChannels = v
                    .get("channels")
                    .and_then(|ch| serde_json::from_value(ch.clone()).ok())
                    .unwrap_or_default();
                let retention = v
                    .get("inbox_retention_days")
                    .and_then(|x| x.as_u64())
                    .map(|r| r.min(u32::MAX as u64) as u32)
                    .unwrap_or(crate::models::NotificationSettings::default().inbox_retention_days);
                let previous: crate::models::NotificationSettings =
                    serde_json::from_value(v.clone()).unwrap_or_default();
                let migrated = crate::models::NotificationSettings {
                    tts_enabled: previous.tts_enabled,
                    tts_backend: previous.tts_backend,
                    rules: crate::models::preset_rules(),
                    channels,
                    inbox_retention_days: retention,
                    ..Default::default()
                };
                tracing::info!("notification settings: 旧结构检测 → 重置默认（规则=预置；收件箱不动）");
                let _ = set_setting(
                    db,
                    SetSettingInput {
                        scope: "notification".to_string(),
                        key: "settings".to_string(),
                        value: serde_json::to_value(&migrated).unwrap_or_default(),
                    },
                )
                .await;
                return migrated;
            }
            serde_json::from_value(v).unwrap_or_default()
        }
        _ => crate::models::NotificationSettings::default(),
    }
}

/// 插入收件箱通知，返回新行 id。
pub async fn insert_notification(
    db: &Db,
    notif_type: &str,
    title: &str,
    body: &str,
) -> Result<i64, String> {
    let empty: std::collections::HashMap<String, String> = Default::default();
    insert_notification_full(db, notif_type, title, body, "hook", "info", &empty, "").await
}

/// 完整插入（票 04）：带 source/severity/vars 快照（收件箱筛选 + 来源跳转）与 action_key。
#[allow(clippy::too_many_arguments)]
#[track_caller]
pub fn insert_notification_full<'a>(
    db: &'a Db,
    notif_type: &'a str,
    title: &'a str,
    body: &'a str,
    source: &'a str,
    severity: &'a str,
    vars: &'a std::collections::HashMap<String, String>,
    action_key: &'a str,
) -> impl std::future::Future<Output = Result<i64, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let notif_type = notif_type.to_string();
        let title = title.to_string();
        let body = body.to_string();
        let source = source.to_string();
        let severity = severity.to_string();
        let vars_json = serde_json::to_string(vars).unwrap_or_else(|_| "{}".to_string());
        let action_key = action_key.to_string();
        let ts = now();
        db
        .call_proxy_log_traced(None, __db_caller, move |conn| {
            conn.execute(
                "INSERT INTO notification (notif_type, title, body, source, severity, vars_json, action_key, created_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)",
                params![notif_type, title, body, source, severity, vars_json, action_key, ts],
            )?;
            Ok(conn.last_insert_rowid())
        })
        .await
        .map_err(|e| format!("insert notification: {e}"))
    }
}

/// 列收件箱（按 created_at 倒序），limit 上限。
#[track_caller]
pub fn list_notifications(
    db: &Db,
    limit: i64,
) -> impl std::future::Future<Output = Result<Vec<crate::models::Notification>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db
        .call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT id, notif_type, title, body, source, severity, vars_json, action_key, created_at, read_at FROM notification ORDER BY created_at DESC, id DESC LIMIT ?1",
            )?;
            let rows = stmt.query_map(params![limit], map_notification)?;
            rows.collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 收件箱筛选（票 04）：source / 类型 / 级别 / 起始时间任选，created_at 倒序。
#[allow(clippy::type_complexity)]
pub fn list_notifications_filtered<'a>(
    db: &'a Db,
    source: Option<&str>,
    notif_type: Option<&str>,
    severity: Option<&str>,
    since_ms: Option<i64>,
    limit: i64,
) -> impl std::future::Future<Output = Result<Vec<crate::models::Notification>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    let source = source.filter(|s| !s.is_empty()).map(str::to_string);
    let notif_type = notif_type.filter(|s| !s.is_empty()).map(str::to_string);
    let severity = severity.filter(|s| !s.is_empty()).map(str::to_string);
    async move {
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let mut conds: Vec<String> = Vec::new();
            let mut vals: Vec<String> = Vec::new();
            if let Some(x) = &source {
                vals.push(x.clone());
                conds.push(format!("source = ?{}", vals.len()));
            }
            if let Some(x) = &notif_type {
                vals.push(x.clone());
                conds.push(format!("notif_type = ?{}", vals.len()));
            }
            if let Some(x) = &severity {
                vals.push(x.clone());
                conds.push(format!("severity = ?{}", vals.len()));
            }
            if let Some(since) = since_ms {
                vals.push(since.to_string());
                conds.push(format!("created_at >= ?{}", vals.len()));
            }
            let mut sql = String::from(
                "SELECT id, notif_type, title, body, source, severity, vars_json, action_key, created_at, read_at FROM notification WHERE 1=1",
            );
            for c in &conds {
                sql.push_str(&format!(" AND {c}"));
            }
            vals.push(limit.to_string());
            sql.push_str(&format!(" ORDER BY created_at DESC, id DESC LIMIT ?{}", vals.len()));
            let mut stmt = conn.prepare(&sql)?;
            let bind: Vec<&dyn rusqlite::ToSql> =
                vals.iter().map(|v| v as &dyn rusqlite::ToSql).collect();
            let rows = stmt.query_map(bind.as_slice(), map_notification)?;
            rows.collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// notification 行映射（列序与 SELECT 一致；旧行 source/severity 缺列由 unwrap_or_default 回落）。
fn map_notification(row: &rusqlite::Row<'_>) -> rusqlite::Result<crate::models::Notification> {
    let vars_json: String = row.get(6).unwrap_or_default();
    Ok(crate::models::Notification {
        id: row.get(0)?,
        notif_type: row.get(1)?,
        title: row.get(2)?,
        body: row.get(3)?,
        source: row.get(4).unwrap_or_default(),
        severity: row.get(5).unwrap_or_default(),
        vars: serde_json::from_str(&vars_json).unwrap_or_default(),
        action_key: row.get(7).unwrap_or_default(),
        created_at: row.get(8)?,
        read_at: row.get(9).unwrap_or_default(),
    })
}

/// 标已读（`ids` = None → 全部未读；Some → 只这些）。已读行的 read_at 不被覆盖；返回本次新标记条数。
#[track_caller]
pub fn mark_notifications_read<'a>(
    db: &'a Db,
    ids: Option<&'a [i64]>,
) -> impl std::future::Future<Output = Result<u32, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let ts = now();
        let ids: Option<Vec<i64>> = ids.map(<[i64]>::to_vec);
        db.call_proxy_log_traced(None, __db_caller, move |conn| {
            let n = match &ids {
                None => conn.execute("UPDATE notification SET read_at = ?1 WHERE read_at IS NULL", params![ts])?,
                Some(ids) if ids.is_empty() => 0,
                Some(ids) => {
                    let marks = vec!["?"; ids.len()].join(",");
                    let mut args: Vec<i64> = vec![ts];
                    args.extend(ids.iter().copied());
                    conn.execute(
                        &format!("UPDATE notification SET read_at = ?1 WHERE read_at IS NULL AND id IN ({})", marks),
                        rusqlite::params_from_iter(args.iter()),
                    )?
                }
            };
            Ok(n as u32)
        })
        .await
        .map_err(|e| format!("mark notifications read: {e}"))
    }
}

/// 未读通知数。
#[track_caller]
pub fn count_unread_notifications(db: &Db) -> impl std::future::Future<Output = Result<i64, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_proxy_log_traced(None, __db_caller, |conn| {
            conn.query_row("SELECT COUNT(*) FROM notification WHERE read_at IS NULL", [], |r| r.get(0))
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 各渠道投递概况（`created_at >= since_ms`）：渠道 / 总数 / 失败数，总数降序。
#[track_caller]
pub fn notification_delivery_stats(
    db: &Db,
    since_ms: i64,
) -> impl std::future::Future<Output = Result<Vec<crate::models::NotificationChannelStat>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT channel, COUNT(*), COALESCE(SUM(status = 'failed'), 0) FROM notification_delivery \
                 WHERE created_at >= ?1 GROUP BY channel ORDER BY COUNT(*) DESC, channel ASC",
            )?;
            let rows = stmt.query_map(params![since_ms], |r| {
                let channel: String = r.get(0)?;
                Ok(crate::models::NotificationChannelStat {
                    local: matches!(channel.as_str(), "inbox" | "popup" | "sound" | "tts"),
                    channel,
                    total: r.get(1)?,
                    failed: r.get(2)?,
                })
            })?;
            rows.collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 外部渠道投递记录落库（log.db，每通知每渠道一条终态记录）。
#[track_caller]
pub fn insert_notification_delivery<'a>(
    db: &'a Db,
    action_key: &'a str,
    channel: &'a str,
    status: &'a str,
    error: &'a str,
    duration_ms: i64,
) -> impl std::future::Future<Output = Result<i64, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    async move {
        let action_key = action_key.to_string();
        let channel = channel.to_string();
        let status = status.to_string();
        let error = error.to_string();
        let ts = now();
        db.call_proxy_log_traced(None, __db_caller, move |conn| {
            conn.execute(
                "INSERT INTO notification_delivery (action_key, channel, status, error, duration_ms, created_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6)",
                params![action_key, channel, status, error, duration_ms, ts],
            )?;
            Ok(conn.last_insert_rowid())
        })
        .await
        .map_err(|e| format!("insert notification delivery: {e}"))
    }
}

/// 投递记录查询（按 created_at 倒序，limit 上限；action_key 过滤可选）。
#[track_caller]
pub fn list_notification_deliveries<'a>(
    db: &'a Db,
    action_key: Option<&str>,
    limit: i64,
) -> impl std::future::Future<Output = Result<Vec<crate::models::NotificationDelivery>, String>> + 'a {
    let __db_caller = std::panic::Location::caller();
    let action_key = action_key.map(str::to_string);
    async move {
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            let sql = match action_key.as_deref().filter(|s| !s.is_empty()) {
                Some(_) => "SELECT id, action_key, channel, status, error, duration_ms, created_at FROM notification_delivery WHERE action_key = ?1 ORDER BY created_at DESC, id DESC LIMIT ?2",
                None => "SELECT id, action_key, channel, status, error, duration_ms, created_at FROM notification_delivery ORDER BY created_at DESC, id DESC LIMIT ?1",
            };
            let mut stmt = conn.prepare(sql)?;
            let rows = match action_key.as_deref().filter(|s| !s.is_empty()) {
                Some(k) => stmt.query_map(params![k, limit], map_delivery)?,
                None => stmt.query_map(params![limit], map_delivery)?,
            };
            rows.collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

fn map_delivery(row: &rusqlite::Row<'_>) -> rusqlite::Result<crate::models::NotificationDelivery> {
    Ok(crate::models::NotificationDelivery {
        id: row.get(0)?,
        action_key: row.get(1)?,
        channel: row.get(2)?,
        status: row.get(3)?,
        error: row.get(4)?,
        duration_ms: row.get(5)?,
        created_at: row.get(6)?,
    })
}

/// 清空收件箱（删全部行）。
#[track_caller]
pub fn clear_notifications(db: &Db) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_proxy_log_traced(None, __db_caller, |conn| {
            conn.execute("DELETE FROM notification", [])?;
            Ok(())
        })
        .await
        .map_err(|e| format!("clear notifications: {e}"))
    }
}

/// 删除 N 天前的收件箱通知行。`retention_days == 0` → 跳过（永不清理）。
///
/// 硬删（`DELETE FROM`），非软删：notification 表无 deleted_at / tombstone 概念，
/// 抄 proxy_log retention 模式避 SQLite 体积单调增长（见记忆 db-volume-soft-delete-no-vacuum）。
/// 硬删后 `incremental_vacuum(100)` 回收 free pages（auto_vacuum != INCREMENTAL 时 no-op）。
#[track_caller]
pub fn cleanup_notifications(
    db: &Db,
    retention_days: u32,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let Some(cutoff) = retention_cutoff(retention_days) else {
            return Ok(());
        };
        db.call_proxy_log_traced(None, __db_caller, move |conn| {
            conn.execute(
                "DELETE FROM notification WHERE created_at < ?1",
                params![cutoff],
            )?;
            incremental_vacuum_conn(conn, 100);
            Ok(())
        })
        .await
        .map_err(|e| format!("cleanup notifications: {e}"))
    }
}

// ─── ProxyLog CRUD ─────────────────────────────────────────

/// 本月被中间件拦截的请求数：proxy_log 里 blocked_by 非空且不是路由层（router）/ 上游（upstream）审计值，
/// blocked_reason 不是观察模式（observe）/ 隐私脱敏不可用（privacy_scrub_unavailable）。`since_ms` 含。
#[track_caller]
pub fn count_middleware_blocked_since(
    db: &crate::Db,
    since_ms: i64,
) -> impl std::future::Future<Output = Result<i64, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_proxy_log_traced(None, __db_caller, move |conn| {
            conn.query_row(
                "SELECT COUNT(*) FROM proxy_log WHERE deleted_at = 0 AND created_at >= ?1 \
                 AND blocked_by NOT IN ('', 'router', 'upstream') \
                 AND blocked_reason NOT IN ('observe', 'privacy_scrub_unavailable')",
                rusqlite::params![since_ms],
                |r| r.get(0),
            )
        })
        .await
        .map_err(|e| e.to_string())
    }
}
