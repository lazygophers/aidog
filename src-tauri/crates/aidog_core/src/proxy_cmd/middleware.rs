use crate::gateway;
use gateway::models::*;

use gateway::models::{
    CreateMiddlewareRule, MiddlewareRule, MiddlewareSettings, UpdateMiddlewareRule,
};

crate::tauri_command! {
/// 中间件页读数：本月（本地时区）固定遮罩命中数、被拦截请求数、未过期可还原占位符数。
pub async fn middleware_stats() -> Result<aidog_db::models::MiddlewareStats, String> {
    let db = aidog_ctx::db();
    let now_ms = aidog_db::now();
    let month_start = aidog_db::local_month_start_ms(now_ms);
    let hits = aidog_db::redaction_month_hits(db, aidog_db::local_month_key(now_ms)).await?;
    Ok(aidog_db::models::MiddlewareStats {
        month_hits: hits.iter().map(|h| h.hits).sum(),
        month_blocked: aidog_db::count_middleware_blocked_since(db, month_start).await?,
        active_placeholders: aidog_db::redaction_active_count(db, now_ms / 1000).await?,
    })
}
}

crate::tauri_command! {
/// 各规则本月固定遮罩命中数（命中数降序）；本月没命中过的规则不在列表里，前端按 0 展示。
pub async fn middleware_rule_hits() -> Result<Vec<aidog_db::models::MiddlewareRuleHit>, String> {
    let db = aidog_ctx::db();
    aidog_db::redaction_month_hits(db, aidog_db::local_month_key(aidog_db::now())).await
}
}

crate::tauri_command! {
pub async fn middleware_list_rules() -> Result<Vec<MiddlewareRule>, String> {
    let db = aidog_ctx::db();
    aidog_db::list_middleware_rules(db).await
}
}

crate::tauri_command! {
pub async fn middleware_create_rule(
    input: CreateMiddlewareRule) -> Result<MiddlewareRule, String> {
    let db = aidog_ctx::db();
    let engine = aidog_ctx::ctx().middleware();
    let rule = aidog_db::create_middleware_rule(db, input).await?;
    if let Err(e) = engine.reload(db).await {
        tracing::warn!(command = "middleware_create_rule", error = %e, "engine reload failed");
    }
    Ok(rule)
}
}

crate::tauri_command! {
pub async fn middleware_update_rule(
    input: UpdateMiddlewareRule) -> Result<MiddlewareRule, String> {
    let db = aidog_ctx::db();
    let engine = aidog_ctx::ctx().middleware();
    let rule = aidog_db::update_middleware_rule(db, input).await?;
    if let Err(e) = engine.reload(db).await {
        tracing::warn!(command = "middleware_update_rule", error = %e, "engine reload failed");
    }
    Ok(rule)
}
}

crate::tauri_command! {
pub async fn middleware_delete_rule(
    id: i64) -> Result<(), String> {
    let db = aidog_ctx::db();
    let engine = aidog_ctx::ctx().middleware();
    tracing::debug!(command = "middleware_delete_rule", id, "command invoked");
    aidog_db::delete_middleware_rule(db, id).await?;
    if let Err(e) = engine.reload(db).await {
        tracing::warn!(command = "middleware_delete_rule", error = %e, "engine reload failed");
    }
    Ok(())
}
}

crate::tauri_command! {
/// 「还原默认」（内置规则）：内容与启停回内置规格值、清除修改标记，此后 seed
/// 恢复随版本升级覆盖默认；写库后自动 reload 引擎缓存。
pub async fn middleware_reset_rule(
    id: i64) -> Result<MiddlewareRule, String> {
    let db = aidog_ctx::db();
    let engine = aidog_ctx::ctx().middleware();
    let rule = aidog_db::reset_middleware_rule_to_builtin(db, id).await?;
    if let Err(e) = engine.reload(db).await {
        tracing::warn!(command = "middleware_reset_rule", error = %e, "engine reload failed");
    }
    Ok(rule)
}
}

crate::tauri_command! {
/// 票 06：全部预算闸门规则的当前自然月窗口状态（已用 / 剩余，前端规则行展示）。
pub async fn middleware_budget_status() -> Result<Vec<MiddlewareBudgetStatus>, String> {
    let db = aidog_ctx::db();
    let engine = aidog_ctx::ctx().middleware();
    Ok(engine
        .budget_states(db)
        .await
        .into_iter()
        .map(|s| MiddlewareBudgetStatus {
            remaining_usd: s.remaining_usd(),
            rule_id: s.rule_id,
            rule_name: s.rule_name,
            budget_usd: s.budget_usd,
            spent_usd: s.spent_usd,
        })
        .collect())
}
}

crate::tauri_command! {
/// 「试一试」：样例文本按当前启用的全部请求侧规则依次执行（与转发同一引擎函数），只读不落库。
pub async fn middleware_try(text: String) -> Result<MiddlewareTryResult, String> {
    let db = aidog_ctx::db();
    let rules = aidog_db::list_middleware_rules(db).await?;
    let settings: MiddlewareSettings = aidog_db::get_setting(db, "middleware", "settings").await
        .ok()
        .flatten()
        .and_then(|v| serde_json::from_value(v).ok())
        .unwrap_or_default();
    crate::gateway::proxy::middleware_try::try_run(rules, &settings, &text)
}
}

crate::tauri_command! {
pub async fn middleware_settings_get() -> Result<MiddlewareSettings, String> {
    let db = aidog_ctx::db();
    Ok(aidog_db::get_setting(db, "middleware", "settings").await
        .ok()
        .flatten()
        .and_then(|v| serde_json::from_value(v).ok())
        .unwrap_or_default())
}
}

crate::tauri_command! {
pub async fn middleware_settings_set(
    settings: MiddlewareSettings) -> Result<(), String> {
    let db = aidog_ctx::db();
    aidog_db::set_setting(db, SetSettingInput {
        scope: "middleware".to_string(),
        key: "settings".to_string(),
        value: serde_json::to_value(&settings).map_err(|e| format!("serialize middleware settings: {e}"))?,
    }).await
        .map_err(|e| { tracing::error!(command = "middleware_settings_set", error = %e, "persist middleware settings failed"); e })?;
    // 同 proxy_log_settings_set：请求路径读 settings_cache 快照，不刷则新设置要重启代理才生效。
    crate::gateway::proxy::refresh_proxy_settings_cache(db).await;
    Ok(())
}
}

#[cfg(test)]
#[path = "test_middleware.rs"]
mod test_middleware;
