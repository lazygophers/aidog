#![cfg(test)]
use super::test_support::*;
use super::*;
use crate::update_extra_key;

/// 空 extra → 写 _ui_collapsed=true → 读回应为合法 JSON 含该键。
#[tokio::test]
async fn ui_extra_empty_to_json_with_key() {
    let db = test_db().await;
    let p = create_platform(&db, sample_platform("ui-empty"))
        .await
        .unwrap();
    update_extra_key(
        &db,
        "platform",
        p.id,
        "_ui_collapsed",
        serde_json::json!(true),
    )
    .await
    .unwrap();
    let got = get_platform(&db, p.id).await.unwrap().unwrap();
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert_eq!(v["_ui_collapsed"], serde_json::json!(true));
}

/// 已有业务键（breaker / peak）→ 写 _ui_* 不破坏其它键。
#[tokio::test]
async fn ui_extra_preserves_existing_business_keys() {
    let db = test_db().await;
    let mut input = sample_platform("ui-mix");
    input.extra =
        r#"{"breaker":{"failure_threshold":3,"open_secs":30,"half_open_max":1,"recovery_secs":5}}"#
            .to_string();
    let p = create_platform(&db, input).await.unwrap();
    update_extra_key(
        &db,
        "platform",
        p.id,
        "_ui_expand_plat",
        serde_json::json!(false),
    )
    .await
    .unwrap();
    let got = get_platform(&db, p.id).await.unwrap().unwrap();
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert_eq!(v["_ui_expand_plat"], serde_json::json!(false));
    // 业务键完整保留（peak_for 等解析仍能正常工作）
    assert_eq!(v["breaker"]["failure_threshold"], 3);
    assert_eq!(v["breaker"]["open_secs"], 30);
}

/// 覆盖同键值（_ui_* 二次写）：后值替换前值。
#[tokio::test]
async fn ui_extra_overwrite_same_key() {
    let db = test_db().await;
    let p = create_platform(&db, sample_platform("ui-ow"))
        .await
        .unwrap();
    update_extra_key(
        &db,
        "platform",
        p.id,
        "_ui_collapsed",
        serde_json::json!(true),
    )
    .await
    .unwrap();
    update_extra_key(
        &db,
        "platform",
        p.id,
        "_ui_collapsed",
        serde_json::json!(false),
    )
    .await
    .unwrap();
    let got = get_platform(&db, p.id).await.unwrap().unwrap();
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert_eq!(v["_ui_collapsed"], serde_json::json!(false));
}

/// 表名白名单：非法表 → Err，禁注入。
#[tokio::test]
async fn ui_extra_rejects_unknown_table() {
    let db = test_db().await;
    let err = update_extra_key(
        &db,
        "group; DROP TABLE--",
        1,
        "_ui_x",
        serde_json::json!(true),
    )
    .await
    .unwrap_err();
    assert!(err.contains("unsupported table"), "got: {err}");
}

/// group.extra 读改写 round-trip：写 _ui_* → 读 Group.extra 应含该键（schema_late migration 20260727-13（原 044）起 group 带 extra 列）。
#[tokio::test]
async fn ui_extra_group_round_trip() {
    let db = test_db().await;
    let g = create_group(&db, sample_group("ui-group", vec![]))
        .await
        .unwrap();
    update_extra_key(&db, "group", g.id, "_ui_collapsed", serde_json::json!(true))
        .await
        .unwrap();
    let got = get_group(&db, g.id).await.unwrap().unwrap();
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert_eq!(v["_ui_collapsed"], serde_json::json!(true));
}

/// 文件库（三库分离）下的写路由回归：修复前 update_extra_key 走主库 handle，
/// 文件库主库无 platform 表 → no such table，UI 态永不持久化（审计发现 3）。
#[tokio::test]
async fn ui_extra_platform_routes_to_platform_db() {
    let (db, _dir) = three_file_db().await;
    let p = create_platform(&db, sample_platform("p1"))
        .await
        .unwrap();
    update_extra_key(&db, "platform", p.id, "_ui_collapsed", serde_json::json!(true))
        .await
        .unwrap();
    let got = get_platform(&db, p.id).await.unwrap().expect("platform exists");
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert_eq!(v["_ui_collapsed"], serde_json::json!(true));
}

/// 同上，group 侧
#[tokio::test]
async fn ui_extra_group_routes_to_platform_db() {
    let (db, _dir) = three_file_db().await;
    let g = create_group(&db, sample_group("ug", vec![]))
        .await
        .unwrap();
    update_extra_key(&db, "group", g.id, "_ui_collapsed", serde_json::json!(false))
        .await
        .unwrap();
    let got = get_group(&db, g.id).await.unwrap().unwrap();
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert_eq!(v["_ui_collapsed"], serde_json::json!(false));
}

/// 迁移 20261128-01（UI 数据源 T0c）：mcp_server 旧表（无 description）升级后列存在、旧行默认空串；重复执行幂等；重开读回。
#[tokio::test]
async fn mcp_server_description_migration_upgrades_old_table_idempotently() {
    let (db, dir) = three_file_db().await;
    raw_execute(
        &db,
        "INSERT INTO mcp_server (name, created_at, updated_at, description) VALUES ('old', 1, 1, '')",
    )
    .await;
    raw_execute(&db, "ALTER TABLE mcp_server DROP COLUMN description").await;
    for _ in 0..2 {
        db.call_traced(None, std::panic::Location::caller(), |c| {
            crate::schema_early::run_migrations_early(c)
        })
        .await
        .unwrap();
    }
    assert_eq!(raw_count(&db, "SELECT COUNT(*) FROM mcp_server WHERE name='old' AND description=''").await, 1);
    raw_execute(&db, "UPDATE mcp_server SET description='keep' WHERE name='old'").await;
    drop(db);
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    assert_eq!(raw_count(&db, "SELECT COUNT(*) FROM mcp_server WHERE description='keep'").await, 1, "重开后读回");
}
