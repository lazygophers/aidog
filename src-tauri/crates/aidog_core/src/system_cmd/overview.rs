//! 设置总览与更新设置（T0c V1 / W1）。
use crate::proxy_cmd::ui_data::{proxy_status_view, read_daily_budget};
use aidog_db::Db;
use aidog_db::models::*;
use serde_json::Value;

/// 纯函数：全局 Claude Code 配置相对内置预设的顶层键差异数。
/// 两侧都是对象时逐键比较（值不同算 1、仅一侧有算 1）；`cfg` 不是非空对象 = 未自定义 = 0。
pub(crate) fn claude_deviation_count(cfg: &Value, preset: &Value) -> u32 {
    let (Some(c), Some(p)) = (cfg.as_object(), preset.as_object()) else { return 0 };
    if c.is_empty() {
        return 0;
    }
    let mut keys: Vec<&String> = c.keys().chain(p.keys()).collect();
    keys.sort();
    keys.dedup();
    keys.into_iter().filter(|k| c.get(*k) != p.get(*k)).count() as u32
}

async fn backup_overview(db: &Db) -> BackupOverview {
    let v = aidog_db::get_setting(db, "backup", "settings").await.ok().flatten().unwrap_or(Value::Null);
    BackupOverview {
        enabled: v.get("enabled").and_then(Value::as_bool).unwrap_or(false),
        last_backup_at: v.get("last_backup_at").and_then(Value::as_i64).unwrap_or(0),
        last_backup_error: v.get("last_backup_error").and_then(Value::as_str).unwrap_or("").to_string(),
    }
}

pub async fn build_settings_overview(db: &Db, running: bool) -> Result<SettingsOverview, String> {
    let saved = crate::shared::load_proxy_settings(db).await?.port;
    let claude = aidog_db::get_setting(db, "global", "claude_code").await.ok().flatten().unwrap_or(Value::Null);
    let rules = aidog_db::list_middleware_rules(db).await?;
    Ok(SettingsOverview {
        proxy: proxy_status_view(running, saved),
        auto_update_enabled: super::auto_update::load_auto_update_enabled(db).await,
        backup: backup_overview(db).await,
        claude_deviation_count: claude_deviation_count(&claude, &crate::sync_settings::bundled_oss_preset()),
        platform_count: aidog_db::list_platforms(db).await?.len() as u32,
        group_count: aidog_db::list_groups(db).await?.len() as u32,
        mcp_server_count: aidog_mcp::store::list_mcp_server_names(db).await?.len() as u32,
        middleware_enabled_count: rules.iter().filter(|r| r.enabled).count() as u32,
        unread_notifications: aidog_db::count_unread_notifications(db).await?.max(0) as u32,
        daily_budget: read_daily_budget(db).await?,
    })
}

crate::tauri_command! {
    /// 设置总览：代理状态、自动更新开关、备份摘要、Claude 偏离数、各类对象计数、未读通知数、日预算，一次取全。
    pub async fn settings_overview() -> Result<SettingsOverview, String> {
        build_settings_overview(aidog_ctx::db(), crate::proxy_cmd::proxy::proxy_status()?).await
    }
}

pub async fn build_update_settings(db: &Db) -> UpdateSettingsInfo {
    let get = |k: &'static str| async move { aidog_db::get_setting(db, "app", k).await.ok().flatten() };
    UpdateSettingsInfo {
        auto_update_enabled: super::auto_update::load_auto_update_enabled(db).await,
        app_version: env!("CARGO_PKG_VERSION").to_string(),
        kernel_version: env!("CARGO_PKG_VERSION").to_string(),
        last_check_at: get(crate::update_check::LAST_CHECK_KEY).await.and_then(|v| v.as_i64()),
        pending_version: get("pending_update_version").await.and_then(|v| v.as_str().map(str::to_string)),
    }
}

crate::tauri_command! {
    /// 更新设置：自动检查开关、应用 / 内核引擎版本、上次检查时刻与待处理新版本。
    pub async fn update_settings_get() -> Result<UpdateSettingsInfo, String> {
        Ok(build_update_settings(aidog_ctx::db()).await)
    }
}

#[cfg(test)]
#[path = "test_overview.rs"]
mod test_overview;
