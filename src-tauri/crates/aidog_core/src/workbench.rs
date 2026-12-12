//! 内置工作台功能的持久开关。未设置时保留既有功能。
use aidog_db::{Db, SetSettingInput};
use serde_json::Value;

const SCOPE: &str = "global";
const KEY: &str = "workbench_enabled";
const FEATURES: &[&str] = &[
    "sessions",
    "client_usage",
    "skills",
    "mcp",
    "subagents",
    "context_compress",
    "variables",
    "plugins",
    "tools",
];
static CHANGE: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

pub(crate) const DISABLED: &str = "The built-in workbench plugin is disabled";

fn feature_key(feature: &str) -> Result<String, String> {
    if !FEATURES.contains(&feature) {
        return Err(format!("Unknown workbench feature: {feature}"));
    }
    Ok(format!("workbench_enabled_{feature}"))
}

pub(crate) async fn check_setting(
    db: &Db,
    scope: &str,
    key: &str,
    write: bool,
) -> Result<(), String> {
    if write && scope == SCOPE && (key == KEY || key.starts_with("workbench_enabled_")) {
        return Err(
            "Use workbench_enabled_set to change the built-in workbench plugin setting".into(),
        );
    }
    let feature = match scope {
        "client_usage" => Some("client_usage"),
        "mcp_tools" => Some("tools"),
        "tool_log" => Some("tools"),
        "subagents" => Some("subagents"),
        "claude_plugins" => Some("plugins"),
        "global"
            if matches!(
                key,
                "extension_variables"
                    | "variables_history"
                    | "variables_claude_applied"
                    | "variables_codex_applied"
            ) =>
        {
            Some("variables")
        }
        _ => None,
    };
    if let Some(feature) = feature
        && !read_enabled(db, Some(feature)).await?
    {
        return Err(DISABLED.into());
    }
    Ok(())
}

async fn read_enabled(db: &Db, feature: Option<&str>) -> Result<bool, String> {
    let value = if let Some(feature) = feature {
        aidog_db::get_setting(db, SCOPE, &feature_key(feature)?).await?
    } else {
        None
    };
    let value = match value {
        Some(value) => Some(value),
        None => aidog_db::get_setting(db, SCOPE, KEY).await?,
    };
    match value {
        None => Ok(true),
        Some(Value::Bool(enabled)) => Ok(enabled),
        Some(_) => Err("Invalid built-in workbench plugin setting".into()),
    }
}

pub(crate) async fn enabled(db: &Db, feature: &str) -> bool {
    read_enabled(db, Some(feature))
        .await
        .unwrap_or_else(|error| {
            tracing::warn!(%error, "cannot read built-in workbench plugin setting");
            false
        })
}

fn command_feature(name: &str) -> Option<&'static str> {
    if name.starts_with("session_") {
        Some("sessions")
    } else if name.starts_with("client_usage_") {
        Some("client_usage")
    } else if ["skill_", "skills_"].iter().any(|p| name.starts_with(p)) {
        Some("skills")
    } else if name.starts_with("mcp_tools_") {
        Some("tools")
    } else if name.starts_with("mcp_") {
        Some("mcp")
    } else if name.starts_with("subagents_") {
        Some("subagents")
    } else if ["context_compress_", "context_mode_"].iter().any(|p| name.starts_with(p)) {
        Some("context_compress")
    } else if name.starts_with("variables_") {
        Some("variables")
    } else if name.starts_with("plugins_") {
        Some("plugins")
    } else if ["tool_log_", "search_", "platform_share_"]
        .iter()
        .any(|p| name.starts_with(p))
    {
        Some("tools")
    } else {
        None
    }
}

/// 第三方内容（用户自己安装的 Skills / Codex 插件 / MCP）保持可卸载：
/// 停用只锁内置工作台模块本身，不锁用户数据删除入口。
fn owns_uninstall(name: &str) -> bool {
    matches!(
        name,
        "skills_uninstall"
            | "skills_uninstall_batch"
            | "skills_uninstall_all"
            | "plugins_codex_remove"
    )
}

#[doc(hidden)]
pub async fn check_command(name: &str) -> Result<(), String> {
    if !owns_uninstall(name)
        && let Some(feature) = command_feature(name)
        && let Some(db) = aidog_ctx::try_db()
        && !read_enabled(db, Some(feature)).await?
    {
        return Err(DISABLED.into());
    }
    Ok(())
}

crate::tauri_command! {
    pub async fn workbench_enabled_get(feature: Option<String>) -> Result<bool, String> {
        read_enabled(aidog_ctx::db(), feature.as_deref()).await
    }
}

crate::tauri_command! {
    pub async fn workbench_enabled_set(enabled: bool, feature: Option<String>) -> Result<(), String> {
        let _change = CHANGE.lock().await;
        let db = aidog_ctx::db();
        let key = match feature.as_deref() {
            Some(feature) => feature_key(feature)?,
            None => KEY.to_string(),
        };
        aidog_db::set_setting(db, SetSettingInput { scope: SCOPE.into(), key, value: Value::Bool(enabled) }).await?;
        if feature.is_none() {
            for feature in FEATURES {
                aidog_db::set_setting(db, SetSettingInput {
                    scope: SCOPE.into(), key: feature_key(feature)?, value: Value::Bool(enabled),
                }).await?;
            }
        }
        if !enabled && (feature.is_none() || feature.as_deref() == Some("plugins")) {
            crate::ai_tools_cmd::plugin_watch::stop_plugins_watcher();
        }
        if feature.is_none() || feature.as_deref() == Some("client_usage") {
            crate::client_usage_cmd::invalidate_consent_cache().await;
            crate::client_usage_cmd::watch::sync_watchers(db).await;
        }
        if let Some(feature) = feature {
            aidog_ctx::emit("workbench-feature-changed", serde_json::json!({ "feature": feature, "enabled": enabled }));
        } else {
            aidog_ctx::emit("workbench-enabled-changed", Value::Bool(enabled));
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[tokio::test]
    async fn feature_settings_fallback_and_remain_independent() {
        let (db, _dir) = aidog_db::test_support::three_file_db().await;
        assert!(read_enabled(&db, Some("sessions")).await.unwrap());
        aidog_db::set_setting(
            &db,
            SetSettingInput {
                scope: SCOPE.into(),
                key: KEY.into(),
                value: Value::Bool(false),
            },
        )
        .await
        .unwrap();
        assert!(!read_enabled(&db, Some("sessions")).await.unwrap());
        aidog_db::set_setting(
            &db,
            SetSettingInput {
                scope: SCOPE.into(),
                key: feature_key("sessions").unwrap(),
                value: Value::Bool(true),
            },
        )
        .await
        .unwrap();
        assert!(read_enabled(&db, Some("sessions")).await.unwrap());
        assert!(!read_enabled(&db, Some("mcp")).await.unwrap());
        assert!(!read_enabled(&db, None).await.unwrap());
        assert!(read_enabled(&db, Some("unknown")).await.is_err());
        // client_usage 作用域归 client_usage 功能：仅功能开 → 放行；关总开关不加功能键 → 拦。
        assert_eq!(
            check_setting(&db, "client_usage", "client_usage_consent", false).await,
            Err(DISABLED.into())
        );
        aidog_db::set_setting(
            &db,
            SetSettingInput {
                scope: SCOPE.into(),
                key: feature_key("client_usage").unwrap(),
                value: Value::Bool(true),
            },
        )
        .await
        .unwrap();
        assert!(
            check_setting(&db, "client_usage", "client_usage_consent", false)
                .await
                .is_ok()
        );
        assert_eq!(
            check_setting(&db, "mcp_tools", "settings", true).await,
            Err(DISABLED.into())
        );
        assert!(
            check_setting(&db, SCOPE, "workbench_enabled_sessions", true)
                .await
                .is_err()
        );
    }

    #[test]
    fn command_features_and_uninstall_exceptions() {
        for (name, feature) in [
            ("session_resume", "sessions"),
            ("client_usage_summary", "client_usage"),
            ("skills_search", "skills"),
            ("mcp_self_install", "mcp"),
            ("subagents_list", "subagents"),
            ("context_compress_status", "context_compress"),
            ("context_mode_sessions", "context_compress"),
            ("variables_save", "variables"),
            ("plugins_bundle_list", "plugins"),
            ("search_sources", "tools"),
            ("tool_log_list", "tools"),
            ("platform_share_export", "tools"),
        ] {
            assert_eq!(command_feature(name), Some(feature), "{name}");
        }
        for name in [
            "plugin_uninstall",
            "plugin_market_plugins",
            "workbench_enabled_get",
            "workbench_enabled_set",
        ] {
            assert_eq!(command_feature(name), None, "{name}");
        }
        for name in [
            "skills_uninstall",
            "skills_uninstall_batch",
            "skills_uninstall_all",
            "plugins_codex_remove",
        ] {
            assert!(owns_uninstall(name), "{name}");
        }
        let missing: Option<String> =
            crate::http_command::extract_arg(&serde_json::json!({}), "feature").unwrap();
        assert_eq!(missing, None);
    }
}
