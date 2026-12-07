use super::*;
use aidog_db as db;
use aidog_stats::DbInitTables;

#[tokio::test]
async fn backup_and_export_exclude_redaction_records() {
    let _home = aidog_db::test_support::HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let original = "synthetic-original-for-backup";
    let rule = "synthetic-rule-for-backup";
    let now = aidog_db::now() / 1000;
    let records = aidog_db::redaction_get_or_create_batch(&db, vec![original.into()], now).await.unwrap();
    aidog_db::redaction_record_fixed(&db, "synthetic-request".into(), 1, rule.into(), now).await.unwrap();
    let scopes = crate::ALL_SCOPES.iter().map(|s| s.to_string()).collect::<Vec<_>>();
    let mut payload = aidog_core::gateway::import_export::collect::collect(&db, &scopes).await.unwrap();
    let export = payload.serialize_with_checksum().unwrap();
    let path = crate::run_backup(&db).await.unwrap();
    let backup = aidog_core::gateway::import_export::decrypt(&std::fs::read(path).unwrap()).unwrap();
    for bytes in [export, backup] {
        for value in [original, rule, records[0].placeholder.as_str()] {
            assert!(!bytes.windows(value.len()).any(|window| window == value.as_bytes()));
        }
    }
}

#[test]
fn settings_roundtrip() {
    let s = BackupSettings {
        enabled: true,
        interval_hours: 12,
        retention_days: 14,
        last_backup_at: 1_700_000_000_000,
        last_backup_error: String::new(),
        defaults_version: CURRENT_DEFAULTS_VERSION,
    };
    let json = serde_json::to_string(&s).unwrap();
    let back: BackupSettings = serde_json::from_str(&json).unwrap();
    assert!(back.enabled);
    assert_eq!(back.interval_hours, 12);
    assert_eq!(back.retention_days, 14);
    assert_eq!(back.last_backup_at, 1_700_000_000_000);
    assert_eq!(back.defaults_version, CURRENT_DEFAULTS_VERSION);
}

#[test]
fn settings_default_when_missing_fields() {
    // 缺字段 → serde 默认填充 (defaults_version 缺省 = 0, 标记「老数据」)。
    let json = r#"{"enabled":true}"#;
    let s: BackupSettings = serde_json::from_str(json).unwrap();
    assert!(s.enabled);
    assert_eq!(s.interval_hours, 24); // default
    assert_eq!(s.retention_days, 7); // default
    assert_eq!(s.defaults_version, 0); // serde default, 未走 load 迁移
}

#[test]
fn sanitized_clamps_invalid_values() {
    let s = BackupSettings {
        enabled: true,
        interval_hours: 0,   // 非法 → 默认 24
        retention_days: 999, // 非法 → 默认 7
        last_backup_at: 0,
        last_backup_error: String::new(),
        defaults_version: CURRENT_DEFAULTS_VERSION,
    };
    let s = s.sanitized();
    assert_eq!(s.interval_hours, 24);
    assert_eq!(s.retention_days, 7);
}

#[tokio::test]
async fn backup_settings_load_save_roundtrip() {
    let db = aidog_db::Db::new(":memory:").await.unwrap();
    db.init_tables().await.unwrap();
    // 默认 → save → load 一致 (sanitized 后)。
    let s = BackupSettings {
        enabled: true,
        interval_hours: 6,
        retention_days: 30,
        last_backup_at: 0,
        last_backup_error: String::new(),
        defaults_version: CURRENT_DEFAULTS_VERSION,
    };
    s.save(&db).await.unwrap();
    let loaded = BackupSettings::load(&db).await;
    assert!(loaded.enabled);
    assert_eq!(loaded.interval_hours, 6);
    assert_eq!(loaded.retention_days, 30);
    assert_eq!(loaded.defaults_version, CURRENT_DEFAULTS_VERSION);
}

#[tokio::test]
async fn migration_flips_enabled_for_legacy_default_false() {
    let db = aidog_db::Db::new(":memory:").await.unwrap();
    db.init_tables().await.unwrap();
    // 老数据: 无 version 字段 + enabled=false (旧默认) → load 后翻 true + version=CURRENT。
    let legacy_json = serde_json::json!({
        "enabled": false,
        "interval_hours": 24,
        "retention_days": 7,
        "last_backup_at": 0,
        "last_backup_error": "",
    });
    db::set_setting(
        &db,
        SetSettingInput {
            scope: SETTING_SCOPE.to_string(),
            key: SETTING_KEY.to_string(),
            value: legacy_json,
        },
    )
    .await
    .unwrap();
    let loaded = BackupSettings::load(&db).await;
    assert!(loaded.enabled, "legacy enabled=false should flip to true");
    assert_eq!(loaded.defaults_version, CURRENT_DEFAULTS_VERSION);
    // 持久化生效: 再读一次仍为迁移后值。
    let again = BackupSettings::load(&db).await;
    assert!(again.enabled);
    assert_eq!(again.defaults_version, CURRENT_DEFAULTS_VERSION);
}

#[tokio::test]
async fn migration_respects_user_disabled_after_confirm() {
    let db = aidog_db::Db::new(":memory:").await.unwrap();
    db.init_tables().await.unwrap();
    // 用户已手动确认关闭: version=CURRENT + enabled=false → load 不翻。
    let s = BackupSettings {
        enabled: false,
        interval_hours: 24,
        retention_days: 7,
        last_backup_at: 0,
        last_backup_error: String::new(),
        defaults_version: CURRENT_DEFAULTS_VERSION,
    };
    s.save(&db).await.unwrap();
    let loaded = BackupSettings::load(&db).await;
    assert!(!loaded.enabled, "confirmed-disabled should stay false");
    assert_eq!(loaded.defaults_version, CURRENT_DEFAULTS_VERSION);
}

#[tokio::test]
async fn migration_idempotent_across_loads() {
    let db = aidog_db::Db::new(":memory:").await.unwrap();
    db.init_tables().await.unwrap();
    // 写老数据 (无 version)。
    let legacy_json =
        serde_json::json!({"enabled": false, "interval_hours": 48, "retention_days": 14});
    db::set_setting(
        &db,
        SetSettingInput {
            scope: SETTING_SCOPE.to_string(),
            key: SETTING_KEY.to_string(),
            value: legacy_json,
        },
    )
    .await
    .unwrap();
    // 连续 load 两次。
    let first = BackupSettings::load(&db).await;
    let second = BackupSettings::load(&db).await;
    // 迁移结果稳定 (第二次不重复改值)。
    assert_eq!(first.enabled, second.enabled);
    assert_eq!(first.defaults_version, second.defaults_version);
    assert_eq!(first.interval_hours, second.interval_hours);
    assert_eq!(first.retention_days, second.retention_days);
    assert!(second.enabled, "should remain true after second load");
    assert_eq!(second.defaults_version, CURRENT_DEFAULTS_VERSION);
    // db 中 version 已落 CURRENT (二次 load 后仍如此)。
    let row = db::get_setting(&db, SETTING_SCOPE, SETTING_KEY)
        .await
        .unwrap()
        .unwrap();
    let stored: BackupSettings = serde_json::from_value(row).unwrap();
    assert_eq!(stored.defaults_version, CURRENT_DEFAULTS_VERSION);
    assert!(stored.enabled);
}

// ═══ 合并自 aidog_backup/src/test_cleanup.rs（原 super = crate::cleanup） ═══
#[cfg(test)]
mod merged_from_cleanup {
use crate::cleanup::*;
use std::time::{Duration, SystemTime};

#[tokio::test]
async fn cleanup_removes_expired_files() {
    // 唯一临时 dir (无 tempfile 依赖)。
    let dir = std::env::temp_dir().join(format!(
        "aidog-backup-test-{}-{}",
        std::process::id(),
        chrono::Utc::now().timestamp_millis()
    ));
    std::fs::create_dir_all(&dir).unwrap();

    // 旧文件 (10 天前 mtime) → 应删。
    let old_path = dir.join("aidog-backup-old.aidogx");
    std::fs::write(&old_path, b"x").unwrap();
    set_mtime_days_ago(&old_path, 10);

    // 新文件 (现在) → 保留。
    let new_path = dir.join("aidog-backup-new.aidogx");
    std::fs::write(&new_path, b"y").unwrap();

    // 非 .aidogx → 不动。
    let other = dir.join("notes.txt");
    std::fs::write(&other, b"z").unwrap();

    let removed = cleanup_expired_in_dir(&dir, 7).await.unwrap();
    assert_eq!(removed, 1);
    assert!(!old_path.exists());
    assert!(new_path.exists());
    assert!(other.exists());

    let _ = std::fs::remove_dir_all(&dir);
}

/// 把文件 mtime 设为 `days_ago` 天前 (std FileTimes, Rust 1.75+)。
fn set_mtime_days_ago(path: &std::path::Path, days_ago: i64) {
    use std::fs::FileTimes;
    let past = SystemTime::now() - Duration::from_secs((days_ago * 86400) as u64);
    let f = std::fs::OpenOptions::new().write(true).open(path).unwrap();
    let times = FileTimes::new().set_modified(past).set_accessed(past);
    f.set_times(times).unwrap();
}
}

// ═══ 合并自 aidog_backup/src/test_commands.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_commands {
use aidog_db::test_support::test_db;

/// aidog_core 不能 dev-dep aidog_test_util（后者依赖 aidog_core，会成环），
/// 故不经 tauri::State/AppHandle 走 command 包装层，直测 command 转发的 db:: / gateway:: 函数
/// （command 本身只是薄转发 + tracing，逻辑等价）。
#[tokio::test]
async fn backup_settings_get_default() {
    let db = test_db().await;
    let settings = crate::BackupSettings::load(&db).await.sanitized();
    // Default settings should be valid
    let _ = settings;
}

#[tokio::test]
async fn backup_settings_set_and_get_roundtrip() {
    let db = test_db().await;

    let mut settings = crate::BackupSettings::load(&db).await;
    settings.enabled = true;
    settings.interval_hours = 1;
    settings.retention_days = 7;
    settings.defaults_version = crate::CURRENT_DEFAULTS_VERSION;

    let sanitized = settings.sanitized();
    sanitized.save(&db).await.unwrap();
    assert!(sanitized.enabled);
    assert_eq!(sanitized.interval_hours, 1);
    assert_eq!(sanitized.retention_days, 7);

    let got = crate::BackupSettings::load(&db).await.sanitized();
    assert!(got.enabled);
    assert_eq!(got.interval_hours, 1);
}

#[tokio::test]
async fn db_compact_returns_sizes() {
    let db = test_db().await;
    let result = aidog_db::compact_database(&db).await.unwrap();
    // Memory DB: before_bytes may be 0 or small, but should not error
    let _ = result;
}

#[tokio::test]
async fn backup_run_now_returns_result() {
    let db = test_db().await;
    // run_backup may fail (no backup dir configured), but should return a result not panic
    let result = crate::run_backup(&db).await;
    let _ = result;
}
}
