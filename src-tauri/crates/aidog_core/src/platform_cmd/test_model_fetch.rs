//! #279 插件平台刷新模型清单：假上游覆盖 成功 / 格式异常 / 空·重复 ID / 鉴权失败 /
//! 超时 / 未安装平台拒绝；失败后已保存模型原样保留；刷新结果重开库后仍在。
//! 测试纪律：全部本地假上游（127.0.0.1 随机端口），零真实外呼。

use super::{approved_endpoint, fetch_model_ids, validate_refresh_ids, FetchModelsError};
use aidog_db::test_support::{raw_count, raw_execute, three_file_db};
use aidog_db::Db;
use axum::http::StatusCode;
use std::time::Duration;

/// 起本地假上游，返回 base_url（随机端口）。
async fn spawn_upstream(status: u16, body: &'static str, delay: Duration) -> String {
    let app = axum::Router::new().route(
        "/models",
        axum::routing::get(move || async move {
            tokio::time::sleep(delay).await;
            (
                StatusCode::from_u16(status).unwrap(),
                body.to_string(),
            )
        }),
    );
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    tokio::spawn(async move {
        axum::serve(listener, app).await.unwrap();
    });
    format!("http://{addr}")
}

/// 已安装插件平台的最小落库：包行 + active 平台条目 + sideload preset。
async fn install_plugin_platform(db: &Db, package_id: &str, code: &str, base_url: &str) {
    let preset = format!(
        r#"{{"endpoints":{{"default":[{{"protocol":"openai","base_url":"{base_url}"}}]}},"name":{{"en":"Test"}}}}"#
    );
    raw_execute(
        db,
        &format!(
            "INSERT INTO plugin_package (id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp, enabled)
             VALUES ('{package_id}', '1.0.0', 0, '{{}}', 1, 1, '', 1)"
        ),
    )
    .await;
    raw_execute(
        db,
        &format!(
            "INSERT INTO plugin_entry (package_id, entry_id, kind, status, code, type, config_json)
             VALUES ('{package_id}', 'e1', 'platform', 'active', '{code}', '', '{{}}')"
        ),
    )
    .await;
    raw_execute(
        db,
        &format!(
            "INSERT INTO platform_preset (code, preset_data, source) VALUES ('{code}', '{preset_json}', 'sideload')",
            preset_json = preset.replace('\'', "''"),
        ),
    )
    .await;
}

#[tokio::test]
async fn fetch_model_ids_parses_sorted_data_ids() {
    let (db, _dir) = three_file_db().await;
    let base = spawn_upstream(
        200,
        r#"{"data":[{"id":"zeta"},{"id":"alpha"}]}"#,
        Duration::ZERO,
    )
    .await;
    let models = fetch_model_ids(&db, reqwest::Client::new(), &super::Protocol::OpenAI, &base, "")
        .await
        .unwrap();
    assert_eq!(models, vec!["alpha".to_string(), "zeta".to_string()]);
}

#[tokio::test]
async fn fetch_model_ids_non_json_body_is_error() {
    let (db, _dir) = three_file_db().await;
    let base = spawn_upstream(200, "not json", Duration::ZERO).await;
    let err = fetch_model_ids(&db, reqwest::Client::new(), &super::Protocol::OpenAI, &base, "")
        .await
        .unwrap_err();
    assert!(matches!(err, FetchModelsError::Other { .. }), "{err:?}");
}

#[tokio::test]
async fn fetch_model_ids_401_maps_to_auth_variant() {
    let (db, _dir) = three_file_db().await;
    let base = spawn_upstream(401, r#"{"error":"bad key"}"#, Duration::ZERO).await;
    let err = fetch_model_ids(&db, reqwest::Client::new(), &super::Protocol::OpenAI, &base, "")
        .await
        .unwrap_err();
    assert!(matches!(err, FetchModelsError::Auth { code: 401, .. }), "{err:?}");
}

#[tokio::test]
async fn fetch_model_ids_timeout_maps_to_other_variant() {
    let (db, _dir) = three_file_db().await;
    let base = spawn_upstream(200, "{}", Duration::from_secs(5)).await;
    let client = reqwest::Client::builder()
        .timeout(Duration::from_millis(200))
        .build()
        .unwrap();
    let err = fetch_model_ids(&db, client, &super::Protocol::OpenAI, &base, "")
        .await
        .unwrap_err();
    assert!(matches!(err, FetchModelsError::Other { .. }), "{err:?}");
}

#[test]
fn validate_refresh_ids_rejects_empty_blank_and_duplicate() {
    assert!(validate_refresh_ids(&[]).is_err(), "空清单必须失败");
    let blank = vec!["m1".to_string(), "  ".to_string()];
    assert!(validate_refresh_ids(&blank).is_err(), "空 ID 必须失败");
    let dup = vec!["m1".to_string(), "m1".to_string()];
    assert!(validate_refresh_ids(&dup).is_err(), "重复 ID 必须失败");
    let ok = vec!["m1".to_string(), "m2".to_string()];
    assert_eq!(validate_refresh_ids(&ok).unwrap(), ok);
}

#[test]
fn approved_endpoint_parses_first_default_and_rejects_unsupported() {
    let good = r#"{"endpoints":{"default":[{"protocol":"openai","base_url":"http://x.test/v1"}]}}"#;
    let (protocol, base) = approved_endpoint(good).unwrap();
    assert!(matches!(protocol, super::Protocol::OpenAI));
    assert_eq!(base, "http://x.test/v1");
    for bad in [
        "not json",
        r#"{"endpoints":{}}"#,
        r#"{"endpoints":{"default":[{"protocol":"openai"}]}}"#,
        r#"{"endpoints":{"default":[{"protocol":"pkg/custom","base_url":"http://x"}]}}"#,
        r#"{"endpoints":{"default":[{"protocol":"mock","base_url":"http://x"}]}}"#,
    ] {
        assert!(approved_endpoint(bad).is_err(), "应拒绝: {bad}");
    }
}

#[tokio::test]
async fn plugin_refresh_rejects_uninstalled_platform() {
    let (db, _dir) = three_file_db().await;
    let err = super::plugin_refresh_models_inner(&db, "pkg-a/uninstalled".into())
        .await
        .unwrap_err();
    assert!(
        matches!(err, FetchModelsError::NotFound { .. }),
        "未安装平台必须拒绝: {err:?}"
    );
}

#[tokio::test]
async fn plugin_refresh_saves_models_and_survives_reopen() {
    let (db, dir) = three_file_db().await;
    let base = spawn_upstream(
        200,
        r#"{"data":[{"id":"m-new"},{"id":"m-keep"}]}"#,
        Duration::ZERO,
    )
    .await;
    install_plugin_platform(&db, "pkg-a", "pkg-a/one", &base).await;
    // 既有 sideload 行：m-keep 的计价在刷新后保留，m-old 消失。
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data, display_name)
         VALUES ('pkg-a/one', 'm-keep', 'sideload', '{\"price\":1}', 'Keep'),
                ('pkg-a/one', 'm-old', 'sideload', '{}', 'Old')",
    )
    .await;

    let models = super::plugin_refresh_models_inner(&db, "pkg-a/one".into())
        .await
        .unwrap();
    assert_eq!(models, vec!["m-keep".to_string(), "m-new".to_string()]);

    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'pkg-a/one' AND source = 'sideload'"
        )
        .await,
        2,
        "刷新后恰为新清单两行"
    );
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'pkg-a/one'
             AND model_id = 'm-keep' AND price_data = '{\"price\":1}' AND display_name = 'Keep'"
        )
        .await,
        1,
        "存活模型的计价与展示名保留"
    );
    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'pkg-a/one' AND model_id = 'm-old'"
        )
        .await,
        0,
        "上游已不存在的模型被移除"
    );

    // 「重启」语义：重开同一库文件，插件来源行仍在。
    drop(db);
    let db2 = Db::new(dir.path().join("aidog.db").to_str().unwrap())
        .await
        .unwrap();
    assert_eq!(
        raw_count(
            &db2,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'pkg-a/one' AND source = 'sideload'"
        )
        .await,
        2,
        "重开库后插件来源模型仍在"
    );
}

#[tokio::test]
async fn plugin_refresh_failure_keeps_saved_models() {
    let (db, _dir) = three_file_db().await;
    // 重复 ID 上游（校验失败路径）。
    let dup_base = spawn_upstream(
        200,
        r#"{"data":[{"id":"m1"},{"id":"m1"}]}"#,
        Duration::ZERO,
    )
    .await;
    // 空清单上游。
    let empty_base = spawn_upstream(200, r#"{"data":[]}"#, Duration::ZERO).await;
    // 非 JSON 上游。
    let bad_base = spawn_upstream(200, "<html>", Duration::ZERO).await;
    // 合法+异常条目混合上游（缺 id / id 非字符串 → 严格失败，不做部分保存）。
    let mixed_base = spawn_upstream(
        200,
        r#"{"data":[{"id":"m1"},{"id":5},{}]}"#,
        Duration::ZERO,
    )
    .await;
    install_plugin_platform(&db, "pkg-a", "pkg-a/one", &dup_base).await;
    raw_execute(
        &db,
        "INSERT INTO model_entry (platform_code, model_id, source, price_data)
         VALUES ('pkg-a/one', 'saved-1', 'sideload', '{\"price\":2}')",
    )
    .await;

    // 逐次把 preset 端点替换到下一个失败形态：每个形态各走一次真实全链路
    // （审查打回项 2：原 REPLACE 锚固定首值，后面的形态没进全链路）。
    let mut current = dup_base.clone();
    for base in [&empty_base, &bad_base, &mixed_base] {
        raw_execute(
            &db,
            &format!(
                "UPDATE platform_preset SET preset_data = REPLACE(preset_data, '{old}', '{new}') WHERE code = 'pkg-a/one'",
                old = current,
                new = base
            ),
        )
        .await;
        current = base.clone();
        let err = super::plugin_refresh_models_inner(&db, "pkg-a/one".into())
            .await
            .unwrap_err();
        assert!(matches!(err, FetchModelsError::Other { .. }), "{err:?}");
    }

    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'pkg-a/one'
             AND model_id = 'saved-1' AND price_data = '{\"price\":2}'"
        )
        .await,
        1,
        "四个失败形态后已保存模型原样保留、仍可使用"
    );
}

/// 审查打回项 3：包级停用的插件平台刷新被拒。
/// 注：停用只翻 plugin_package.enabled（#363），plugin_entry.status 仍为 'active'，
/// active_plugin_manifest 拦不住——实现层补 disabled_package_platform_codes 守卫。
#[tokio::test]
async fn plugin_refresh_rejects_disabled_package() {
    let (db, _dir) = three_file_db().await;
    let base = spawn_upstream(200, r#"{"data":[{"id":"m1"}]}"#, Duration::ZERO).await;
    install_plugin_platform(&db, "pkg-a", "pkg-a/one", &base).await;
    aidog_db::set_plugin_package_enabled(&db, "pkg-a".into(), false)
        .await
        .unwrap();
    let err = super::plugin_refresh_models_inner(&db, "pkg-a/one".into())
        .await
        .unwrap_err();
    assert!(matches!(err, FetchModelsError::NotFound { .. }), "{err:?}");
}

/// 审查打回项 4（R2）：刷新保存后跑启动灌种（含 prune），插件来源行不被 prune / 误删。
#[tokio::test]
async fn plugin_refresh_models_survive_seed_prune() {
    // seed_registry_from_bundled 会刷新进程级 presets 缓存：持锁与其他读方互斥。
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let (db, _dir) = three_file_db().await;
    let base = spawn_upstream(
        200,
        r#"{"data":[{"id":"m-keep"},{"id":"m-new"}]}"#,
        Duration::ZERO,
    )
    .await;
    install_plugin_platform(&db, "pkg-a", "pkg-a/one", &base).await;
    super::plugin_refresh_models_inner(&db, "pkg-a/one".into())
        .await
        .unwrap();

    crate::gateway::price_sync::seed_registry_from_bundled(&db)
        .await
        .unwrap();

    assert_eq!(
        raw_count(
            &db,
            "SELECT COUNT(*) FROM model_entry WHERE platform_code = 'pkg-a/one' AND source = 'sideload'"
        )
        .await,
        2,
        "启动灌种（含 prune）后插件来源模型行原样保留"
    );
}
