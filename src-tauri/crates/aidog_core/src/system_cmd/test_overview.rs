use super::*;
use aidog_db::test_support::{insert_test_platform, test_db};
use serde_json::json;

#[test]
fn deviation_counts_changed_and_one_sided_keys() {
    let preset = json!({"a": 1, "b": 2, "c": 3});
    assert_eq!(claude_deviation_count(&json!({}), &preset), 0, "空配置 = 未自定义");
    assert_eq!(claude_deviation_count(&Value::Null, &preset), 0);
    assert_eq!(claude_deviation_count(&preset, &preset), 0);
    // b 改值、c 缺失、d 新增 = 3。
    assert_eq!(claude_deviation_count(&json!({"a": 1, "b": 9, "d": 4}), &preset), 3);
}

#[tokio::test]
async fn update_settings_reads_toggle_and_check_state() {
    let db = test_db().await;
    let s = build_update_settings(&db).await;
    assert!(s.auto_update_enabled, "缺省开");
    assert_eq!(s.app_version, env!("CARGO_PKG_VERSION"));
    assert_eq!(s.last_check_at, None);
    assert_eq!(s.pending_version, None);
    for (k, v) in [
        ("auto_update_enabled", json!(false)),
        (crate::update_check::LAST_CHECK_KEY, json!(1234)),
        ("pending_update_version", json!("9.9.9")),
    ] {
        aidog_db::set_setting(&db, SetSettingInput { scope: "app".into(), key: k.into(), value: v }).await.unwrap();
    }
    let s = build_update_settings(&db).await;
    assert!(!s.auto_update_enabled);
    assert_eq!(s.last_check_at, Some(1234));
    assert_eq!(s.pending_version.as_deref(), Some("9.9.9"));
}

#[tokio::test]
async fn overview_aggregates_counts_budget_and_backup() {
    let db = test_db().await;
    let empty = build_settings_overview(&db, false).await.unwrap();
    assert_eq!((empty.platform_count, empty.mcp_server_count, empty.unread_notifications), (0, 0, 0));
    assert!(!empty.proxy.running);
    assert_eq!(empty.daily_budget, None);
    assert_eq!(empty.claude_deviation_count, 0);

    insert_test_platform(&db, "p1").await;
    crate::proxy_cmd::ui_data::write_daily_budget(&db, Some(12.5)).await.unwrap();
    aidog_db::set_setting(
        &db,
        SetSettingInput {
            scope: "backup".into(),
            key: "settings".into(),
            value: json!({"enabled": true, "last_backup_at": 777, "last_backup_error": "disk full"}),
        },
    )
    .await
    .unwrap();
    aidog_db::set_setting(&db, SetSettingInput { scope: "global".into(), key: "claude_code".into(), value: json!({"zzz_only_here": 1}) })
        .await
        .unwrap();
    let o = build_settings_overview(&db, false).await.unwrap();
    assert_eq!(o.platform_count, 1);
    assert_eq!(o.daily_budget, Some(12.5));
    assert_eq!(o.backup, BackupOverview { enabled: true, last_backup_at: 777, last_backup_error: "disk full".into() });
    assert!(o.claude_deviation_count >= 1, "自定义键至少算 1");
}
