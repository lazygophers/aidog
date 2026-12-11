//! 内置工作台插件的持久开关。未设置时保留既有功能。
use aidog_db::{Db, SetSettingInput};
use serde_json::Value;

const SCOPE: &str = "global";
const KEY: &str = "workbench_enabled";
static CHANGE: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

pub(crate) const DISABLED: &str = "The built-in workbench plugin is disabled";

pub(crate) async fn check_setting(db: &Db, scope: &str, key: &str, write: bool) -> Result<(), String> {
    if write && (scope, key) == (SCOPE, KEY) {
        return Err("Use workbench_enabled_set to change the built-in workbench plugin setting".into());
    }
    let owned = matches!(scope, "mcp_tools" | "client_usage" | "tool_log" | "subagents" | "claude_plugins")
        || (scope == "global"
            && matches!(
                key,
                "extension_variables" | "variables_history" | "variables_claude_applied" | "variables_codex_applied"
            ));
    if owned && !read_enabled(db).await? {
        return Err(DISABLED.into());
    }
    Ok(())
}

async fn read_enabled(db: &Db) -> Result<bool, String> {
    match aidog_db::get_setting(db, SCOPE, KEY).await? {
        None => Ok(true),
        Some(Value::Bool(enabled)) => Ok(enabled),
        Some(_) => Err("Invalid built-in workbench plugin setting".into()),
    }
}

pub(crate) async fn enabled(db: &Db) -> bool {
    read_enabled(db).await.unwrap_or_else(|error| {
        tracing::warn!(%error, "cannot read built-in workbench plugin setting");
        false
    })
}

fn owns_command(name: &str) -> bool {
    [
        "tool_log_", "search_", "plugins_", "variables_", "subagents_", "mcp_", "skill_",
        "skills_", "session_", "client_usage_", "platform_share_",
    ]
    .iter()
    .any(|prefix| name.starts_with(prefix))
}

/// 第三方内容（用户自己安装的 Skills / Codex 插件 / MCP）保持可卸载：
/// 停用只锁内置工作台模块本身，不锁用户数据删除入口。
fn owns_uninstall(name: &str) -> bool {
    matches!(
        name,
        "skills_uninstall" | "skills_uninstall_batch" | "skills_uninstall_all" | "plugins_codex_remove"
    )
}

#[doc(hidden)]
pub async fn check_command(name: &str) -> Result<(), String> {
    if owns_command(name) && !owns_uninstall(name)
        && let Some(db) = aidog_ctx::try_db()
        && !read_enabled(db).await?
    {
        return Err(DISABLED.into());
    }
    Ok(())
}

crate::tauri_command! {
    pub async fn workbench_enabled_get() -> Result<bool, String> {
        read_enabled(aidog_ctx::db()).await
    }
}

crate::tauri_command! {
    pub async fn workbench_enabled_set(enabled: bool) -> Result<(), String> {
        let _change = CHANGE.lock().await;
        let db = aidog_ctx::db();
        aidog_db::set_setting(db, SetSettingInput {
            scope: SCOPE.into(),
            key: KEY.into(),
            value: Value::Bool(enabled),
        }).await?;
        if !enabled {
            crate::ai_tools_cmd::plugin_watch::stop_plugins_watcher();
        }
        crate::client_usage_cmd::invalidate_consent_cache().await;
        crate::client_usage_cmd::watch::sync_watchers(db).await;
        aidog_ctx::emit("workbench-enabled-changed", Value::Bool(enabled));
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn workbench_setting_defaults_on_and_blocks_owned_settings_when_disabled() {
        let (db, _dir) = aidog_db::test_support::three_file_db().await;
        assert!(read_enabled(&db).await.unwrap());
        aidog_db::set_setting(&db, SetSettingInput {
            scope: SCOPE.into(),
            key: KEY.into(),
            value: Value::Bool(false),
        }).await.unwrap();
        assert!(!enabled(&db).await);
        assert_eq!(check_setting(&db, "global", "extension_variables", false).await, Err(DISABLED.into()));
        assert_eq!(check_setting(&db, "mcp_tools", "settings", true).await, Err(DISABLED.into()));
        assert!(check_setting(&db, "app", "locale", true).await.is_ok());
        assert!(check_setting(&db, SCOPE, KEY, true).await.is_err());
    }

    #[test]
    fn workbench_commands_exclude_platform_plugins_and_switch() {
        for name in ["search_sources", "plugins_bundle_list", "variables_save", "subagents_list", "mcp_self_install", "skills_search", "session_resume", "client_usage_summary", "tool_log_list", "platform_share_export", "platform_share_parse"] {
            assert!(owns_command(name), "{name}");
        }
        for name in ["plugin_uninstall", "plugin_market_plugins", "workbench_enabled_get", "workbench_enabled_set"] {
            assert!(!owns_command(name), "{name}");
        }
        // 用户自装的第三方内容保持可卸载（停用只锁内置模块，不锁删除入口）。
        for name in ["skills_uninstall", "skills_uninstall_batch", "skills_uninstall_all", "plugins_codex_remove"] {
            assert!(owns_uninstall(name), "{name}");
        }
    }
}
