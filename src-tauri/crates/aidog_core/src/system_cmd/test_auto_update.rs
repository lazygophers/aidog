#![cfg(test)]
use super::*;
use aidog_db as db;
use aidog_db::test_support::test_db;

/// aidog_core 不能 dev-dep aidog_test_util（后者依赖 aidog_core，会成环），
/// 故不经 tauri::State/AppHandle 走 command 包装层，直测 command 转发的 db:: 函数
/// （command 本身只是薄转发 + tracing，逻辑等价）。
#[tokio::test]
async fn defaults_true_when_unset() {
    let db = test_db().await;
    let v = load_auto_update_enabled(&db).await;
    assert!(v, "auto_update_enabled defaults true when missing");
}

#[tokio::test]
async fn roundtrip_persists() {
    let db = test_db().await;
    db::set_setting(
        &db,
        SetSettingInput {
            scope: "app".into(),
            key: "auto_update_enabled".into(),
            value: serde_json::Value::Bool(false),
        },
    )
    .await
    .unwrap();
    assert!(!load_auto_update_enabled(&db).await, "false persists");
    db::set_setting(
        &db,
        SetSettingInput {
            scope: "app".into(),
            key: "auto_update_enabled".into(),
            value: serde_json::Value::Bool(true),
        },
    )
    .await
    .unwrap();
    assert!(load_auto_update_enabled(&db).await, "true persists");
}

#[tokio::test]
async fn corrupt_value_falls_back_to_true() {
    let db = test_db().await;
    // 直接写非 bool JSON，load 路径应兜底 true
    db::set_setting(
        &db,
        SetSettingInput {
            scope: "app".into(),
            key: "auto_update_enabled".into(),
            value: serde_json::Value::String("garbage".into()),
        },
    )
    .await
    .unwrap();
    assert!(
        load_auto_update_enabled(&db).await,
        "non-bool falls back to true"
    );
}

// ═══ 合并自 aidog_core/src/system_cmd/test_about.rs（原 super = crate::system_cmd::about） ═══
#[cfg(test)]
mod merged_from_about {
use crate::system_cmd::about::*;

#[test]
fn about_info_populated() {
    let info = about_info();
    let json = serde_json::to_value(&info).unwrap();
    assert!(!json["app_version"].as_str().unwrap().is_empty());
    assert!(!json["tauri_version"].as_str().unwrap().is_empty());
    assert!(!json["os"].as_str().unwrap().is_empty());
    assert!(!json["arch"].as_str().unwrap().is_empty());
}
}

// ═══ 合并自 aidog_core/src/system_cmd/test_scheduling.rs（原 super = crate::system_cmd::scheduling） ═══
#[cfg(test)]
mod merged_from_scheduling {
use crate::*;
use aidog_db::test_support::test_db;

/// aidog_core 不能 dev-dep aidog_test_util（后者依赖 aidog_core，会成环），
/// 故不经 tauri::State/AppHandle 走 command 包装层，直测 command 转发的 db:: / gateway:: 函数
/// （command 本身只是薄转发 + tracing，逻辑等价）。
#[tokio::test]
async fn settings_roundtrip() {
    let db = test_db().await;
    let s = aidog_db::get_scheduling_settings(&db).await;
    aidog_db::set_setting(
        &db,
        SetSettingInput {
            scope: "scheduling".to_string(),
            key: "settings".to_string(),
            value: serde_json::to_value(&s).unwrap(),
        },
    )
    .await
    .unwrap();
    let s2 = aidog_db::get_scheduling_settings(&db).await;
    let _ = s2;
}
}

// ═══ 合并自 aidog_core/src/system_cmd/test_notification.rs（原 super = crate::system_cmd::notification） ═══
#[cfg(test)]
mod merged_from_notification {
use crate::*;
use aidog_db::test_support::test_db;

/// aidog_core 不能 dev-dep aidog_test_util（后者依赖 aidog_core，会成环），
/// 故不经 tauri::State/AppHandle 走 command 包装层，直测 command 转发的 db:: / gateway:: 函数
/// （command 本身只是薄转发 + tracing，逻辑等价）。
#[tokio::test]
async fn settings_inbox_clear() {
    let db = test_db().await;

    let s = aidog_db::get_notification_settings(&db).await;
    aidog_db::set_setting(
        &db,
        SetSettingInput {
            scope: "notification".to_string(),
            key: "settings".to_string(),
            value: serde_json::to_value(&s).unwrap(),
        },
    )
    .await
    .unwrap();

    assert!(
        aidog_db::list_notifications(&db, 10)
            .await
            .unwrap()
            .is_empty()
    );
    assert!(
        aidog_db::list_notifications(&db, 100)
            .await
            .unwrap()
            .is_empty()
    );
    aidog_db::clear_notifications(&db).await.unwrap();
}
}

// ═══ 合并自 aidog_core/src/system_cmd/test_app_log.rs（原 super = crate::system_cmd::app_log） ═══
#[cfg(test)]
mod merged_from_app_log {
use crate::*;
use crate::system_cmd::app_log::*;
use aidog_db as db;
use aidog_db::test_support::test_db;

/// aidog_core 不能 dev-dep aidog_test_util（后者依赖 aidog_core，会成环），
/// 故不经 tauri::State/AppHandle 走 command 包装层，直测 command 转发的 db:: 函数
/// （command 本身只是薄转发 + tracing，逻辑等价）。
#[tokio::test]
async fn app_log_settings_roundtrip() {
    let db = test_db().await;
    let s = load_app_log_settings_from_db(&db).await;
    let value = serde_json::to_value(&s).unwrap();
    db::set_setting(
        &db,
        SetSettingInput {
            scope: "app".to_string(),
            key: "logging".to_string(),
            value,
        },
    )
    .await
    .unwrap();
    let _ = load_app_log_settings_from_db(&db).await;
}

#[tokio::test]
async fn load_settings_helper() {
    let db = test_db().await;
    let _ = load_app_log_settings_from_db(&db).await;
}

// ── app_log_frontend（unified-logging 票 01）：级别分派 + 截断，命令本身无返回数据 ──
#[tokio::test]
async fn app_log_frontend_accepts_levels() {
    for (lvl, msg) in [("error", "boom"), ("warn", "careful"), ("info", "hi"), ("debug", "x")] {
        let r = app_log_frontend(lvl.to_string(), msg.to_string()).await;
        assert!(r.is_ok(), "level {lvl} should be accepted");
    }
}

#[tokio::test]
async fn app_log_frontend_truncates_huge_message() {
    let r = app_log_frontend("error".into(), "x".repeat(50_000)).await;
    assert!(r.is_ok());
}
}
