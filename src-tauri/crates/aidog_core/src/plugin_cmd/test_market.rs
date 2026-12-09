//! 插件市场：清单格式、验真三级、跨来源冲突、市场增删（本地 127.0.0.1 假上游，禁外网）。

use super::super::test_plugin_cmd::{b64, non_official_package, test_pubkey, write_package};
use super::*;
use aidog_db::test_support::{three_file_db, HomeGuard};
use ed25519_dalek::{Signer, SigningKey};

fn pubkey_text(seed: u8) -> String {
    let signing = SigningKey::from_bytes(&[seed; 32]);
    let mut blob = b"Ed".to_vec();
    blob.extend_from_slice(&[0xABu8; 8]);
    blob.extend_from_slice(&signing.verifying_key().to_bytes());
    format!("untrusted comment: test\n{}\n", b64(&blob))
}

fn sign(msg: &[u8], seed: u8) -> String {
    let signing = SigningKey::from_bytes(&[seed; 32]);
    let sig = signing.sign(msg);
    let mut blob = b"Ed".to_vec();
    blob.extend_from_slice(&[0xABu8; 8]);
    blob.extend_from_slice(&sig.to_bytes());
    let global = signing.sign(&[&sig.to_bytes()[..], b"test"].concat());
    format!("untrusted comment: sig\n{}\ntrusted comment: test\n{}\n", b64(&blob), b64(&global.to_bytes()))
}

fn sha(bytes: &[u8]) -> String {
    Sha256::digest(bytes).iter().map(|b| format!("{b:02x}")).collect()
}

struct Fixture {
    base: String,
    server: tokio::task::JoinHandle<()>,
}

impl Drop for Fixture {
    fn drop(&mut self) {
        self.server.abort();
    }
}

/// 假上游：`/m/index.json`（对象清单）、`/m/package`、`/m/sig`、`/m/pub`；`/o/index.json` 作官方市场（空）。
async fn serve(id: &str, package: Vec<u8>, sig: String, entry_sig: bool, public_key_url: Option<&str>, key_seed: u8, entry_sha: String) -> Fixture {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}", listener.local_addr().unwrap());
    let mut entry = serde_json::json!({
        "id": id, "version": "1.0.0", "url": "package", "sha256": entry_sha,
        "name": "Acme", "description": {"en-US": "d"}, "author": "me"
    });
    if entry_sig {
        entry["signature_url"] = "sig".into();
    }
    let mut index = serde_json::json!({ "name": "Test Market", "plugins": [entry] });
    if let Some(u) = public_key_url {
        index["public_key_url"] = u.into();
    }
    let pubkey = pubkey_text(key_seed);
    let app = axum::Router::new()
        .route("/m/index.json", axum::routing::get(move || async move { axum::Json(index) }))
        .route("/m/package", axum::routing::get(move || async move { package }))
        .route("/m/sig", axum::routing::get(move || async move { sig }))
        .route("/m/pub", axum::routing::get(move || async move { pubkey }))
        .route("/o/index.json", axum::routing::get(|| async { "[]" }));
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    Fixture { base, server }
}

fn set_official(base: &str) {
    *super::super::CATALOG_TEST_CONFIG.lock().unwrap() = Some((format!("{base}/o/index.json"), b64(pubkey_text(7).as_bytes())));
}

async fn add_market(db: &aidog_db::Db, fx: &Fixture, user_seed: Option<u8>) -> Result<PluginMarket, String> {
    market_add(db, format!("{}/m/index.json", fx.base), user_seed.map(|s| b64(pubkey_text(s).as_bytes()))).await
}

#[test]
fn index_parses_old_array_and_new_object() {
    let old = br#"[{"id":"a","version":"1.0.0","url":"p","signature_url":"s","sha256":"00"}]"#;
    let i = catalog::parse_index(old).unwrap();
    assert_eq!(i.plugins.len(), 1);
    assert!(i.plugins[0].name.is_none() && i.name.is_none() && i.public_key_url.is_none());
    let new = br#"{"name":{"en-US":"M"},"description":"d","public_key_url":"pub","plugins":[
        {"id":"a","version":"1.0.0","url":"p","sha256":"00","name":"A","description":{"en-US":"x"},"author":"me"}]}"#;
    let i = catalog::parse_index(new).unwrap();
    assert_eq!(i.public_key_url.as_deref(), Some("pub"));
    assert!(i.name.is_some() && i.description.is_some());
    let e = &i.plugins[0];
    assert!(e.entry.signature_url.is_empty());
    assert!(e.name.is_some() && e.description.is_some() && e.author.is_some());
    assert!(catalog::parse_index(b"{}").is_err());
}

#[tokio::test]
async fn market_add_remove_list_order_and_builtin_protected() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let fx = serve("acme", body.clone(), String::new(), false, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let added = add_market(&db, &fx, None).await.unwrap();
    assert!(!added.builtin && added.key_source == "none" && added.plugin_count == Some(1) && added.error.is_none());
    assert_eq!(add_market(&db, &fx, None).await.unwrap_err(), "market_already_exists");
    assert!(market_add(&db, "http://example.invalid/x.json".into(), None).await.is_err());
    assert!(market_add(&db, format!("{}/m/missing.json", fx.base), None).await.is_err());
    let list = market_list(&db).await.unwrap();
    assert_eq!(list.len(), 2);
    assert!(list[0].builtin && list[0].id == "official" && list[0].key_source == "official");
    assert_eq!(list[1].id, added.id);
    assert_eq!(market_remove(&db, "official".into()).await.unwrap_err(), "builtin_market_not_removable");
    market_remove(&db, added.id.clone()).await.unwrap();
    assert_eq!(market_remove(&db, added.id).await.unwrap_err(), "market_not_found");
    assert_eq!(market_list(&db).await.unwrap().len(), 1);
}

#[tokio::test]
async fn user_key_signed_install_records_market() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let fx = serve("acme", body.clone(), sign(&body, 21), true, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, Some(21)).await.unwrap();
    assert_eq!(m.key_source, "user");
    let rows = market_plugins(&db, m.id.clone()).await.unwrap();
    assert_eq!((rows[0].verify.as_str(), rows[0].installed_version.as_deref()), ("signed", None));
    let report = market_install(&db, m.id.clone(), "acme".into(), &[]).await.unwrap();
    assert!(!report.official);
    let origin = aidog_db::plugin_package_origin(&db, "acme".into()).await.unwrap().unwrap();
    assert_eq!((origin.1.as_str(), origin.2.as_str()), ("market", m.id.as_str()));
    let rows = market_plugins(&db, m.id.clone()).await.unwrap();
    assert_eq!(rows[0].installed_market_id.as_deref(), Some(m.id.as_str()));
    let all = catalog_all(&db).await.unwrap();
    assert_eq!(all.rows.len(), 1);
    assert!(all.errors.is_empty());
}

#[tokio::test]
async fn wrong_key_signature_and_sha_mismatch_rejected() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    // 用另一把钥匙签名，用户公钥是 21
    let fx = serve("acme", body.clone(), sign(&body, 22), true, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, Some(21)).await.unwrap();
    let err = market_install(&db, m.id, "acme".into(), &[]).await.unwrap_err();
    assert!(err.contains("validation"), "{err}");
    assert!(aidog_db::plugin_package_origin(&db, "acme".into()).await.unwrap().is_none());
    drop(fx);
    // sha256 不符（无公钥档）
    let fx = serve("acme", body.clone(), String::new(), false, None, 7, "0".repeat(64)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, None).await.unwrap();
    let err = market_install(&db, m.id, "acme".into(), &[]).await.unwrap_err();
    assert!(err.contains("SHA-256"), "{err}");
    assert!(aidog_db::plugin_package_origin(&db, "acme".into()).await.unwrap().is_none());
}

#[tokio::test]
async fn index_public_key_url_is_used_and_requires_signature() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let fx = serve("acme", body.clone(), sign(&body, 31), true, Some("pub"), 31, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, None).await.unwrap();
    assert_eq!(m.key_source, "index");
    market_install(&db, m.id, "acme".into(), &[]).await.unwrap();
    drop(fx);
    // 清单有公钥地址但条目缺 signature_url：拒绝，不降级
    let (db, _dir) = three_file_db().await;
    let fx = serve("acme", body.clone(), String::new(), false, Some("pub"), 31, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, None).await.unwrap();
    let err = market_install(&db, m.id, "acme".into(), &[]).await.unwrap_err();
    assert!(err.contains("signature required"), "{err}");
    drop(fx);
    // 公钥地址取不到：整个市场失败，不降级
    let fx = serve("acme", body.clone(), String::new(), false, Some("missing-key"), 31, sha(&body)).await;
    set_official(&fx.base);
    assert!(add_market(&db, &fx, None).await.is_err());
}

#[tokio::test]
async fn no_key_market_installs_with_sha256_only() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let fx = serve("acme", body.clone(), String::new(), false, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, None).await.unwrap();
    assert_eq!(market_plugins(&db, m.id.clone()).await.unwrap()[0].verify, "sha256_only");
    let report = market_install(&db, m.id, "acme".into(), &[]).await.unwrap();
    assert!(!report.official && !report.trusted);
}

#[tokio::test]
async fn market_package_cannot_use_reserved_or_unprefixed_codes() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    for (id, code) in [("acme", "glm_x"), ("zhipu", "zhipu/a"), ("acme", "unprefixed")] {
        let body = serde_json::to_vec(&non_official_package(id, &[code])).unwrap();
        let fx = serve(id, body.clone(), String::new(), false, None, 7, sha(&body)).await;
        set_official(&fx.base);
        let m = add_market(&db, &fx, None).await.unwrap();
        assert!(market_install(&db, m.id.clone(), id.into(), &[]).await.is_err(), "{id} {code}");
        market_remove(&db, m.id).await.unwrap();
        assert!(aidog_db::plugin_package_origin(&db, id.into()).await.unwrap().is_none());
    }
}

#[tokio::test]
async fn same_id_from_other_source_is_rejected() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let pkg = non_official_package("acme", &["acme/a"]);
    let dir = write_package(&tmp.path().join("p"), &pkg, true);
    super::super::install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.unwrap();
    let body = serde_json::to_vec(&pkg).unwrap();
    let fx = serve("acme", body.clone(), String::new(), false, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, None).await.unwrap();
    let err = market_install(&db, m.id.clone(), "acme".into(), &[]).await.unwrap_err();
    assert!(err.contains("installed_from_other_source"), "{err}");
    let rows = market_plugins(&db, m.id).await.unwrap();
    assert_eq!(rows[0].installed_source.as_deref(), Some("sideload"));
    assert_eq!(rows[0].installed_market_id, None);
}

/// 预览不写库、不落安装文件：包与 plugins 目录都保持原样。
fn plugins_dir_empty() -> bool {
    let dir = crate::shared::aidog_data_dir().unwrap().join("plugins");
    !dir.exists() || std::fs::read_dir(dir).unwrap().next().is_none()
}

#[tokio::test]
async fn preview_returns_permissions_and_platforms_without_installing() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let mut pkg = non_official_package("acme", &["acme/a", "acme/b"]);
    pkg["permissions"] = serde_json::json!(["network", "fs.read"]);
    let body = serde_json::to_vec(&pkg).unwrap();
    let fx = serve("acme", body.clone(), sign(&body, 21), true, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, Some(21)).await.unwrap();
    let p = market_preview(&db, m.id.clone(), "acme".into()).await.unwrap();
    assert_eq!((p.id.as_str(), p.version.as_str(), p.verify.as_str()), ("acme", "1.0.0", "signed"));
    assert_eq!(p.permissions, ["network", "fs.read"]);
    assert_eq!(p.platforms, ["acme/a", "acme/b"]);
    assert_eq!((p.installed_relation.as_str(), p.installed_version), ("not_installed", None));
    assert!(aidog_db::plugin_package_origin(&db, "acme".into()).await.unwrap().is_none());
    assert!(plugins_dir_empty());
    // 无公钥市场：verify 为 sha256_only
    let fx2 = serve("acme", body.clone(), String::new(), false, None, 7, sha(&body)).await;
    set_official(&fx2.base);
    let m2 = add_market(&db, &fx2, None).await.unwrap();
    assert_eq!(market_preview(&db, m2.id, "acme".into()).await.unwrap().verify, "sha256_only");
}

#[tokio::test]
async fn preview_rejects_bad_signature_and_sha_mismatch() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let fx = serve("acme", body.clone(), sign(&body, 22), true, None, 7, sha(&body)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, Some(21)).await.unwrap();
    let err = market_preview(&db, m.id, "acme".into()).await.unwrap_err();
    assert!(err.contains("validation"), "{err}");
    drop(fx);
    let fx = serve("acme", body.clone(), String::new(), false, None, 7, "0".repeat(64)).await;
    set_official(&fx.base);
    let m = add_market(&db, &fx, None).await.unwrap();
    let err = market_preview(&db, m.id, "acme".into()).await.unwrap_err();
    assert!(err.contains("SHA-256"), "{err}");
    assert!(plugins_dir_empty());
}

#[tokio::test]
async fn preview_reports_relation_to_installed_package() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let pkg = non_official_package("acme", &["acme/a"]);
    let body = serde_json::to_vec(&pkg).unwrap();
    let fx = serve("acme", body.clone(), String::new(), false, None, 7, sha(&body)).await;
    set_official(&fx.base);
    // 同市场已装：同版本
    {
        let _home = HomeGuard::new();
        let (db, _dir) = three_file_db().await;
        let m = add_market(&db, &fx, None).await.unwrap();
        market_install(&db, m.id.clone(), "acme".into(), &[]).await.unwrap();
        let p = market_preview(&db, m.id, "acme".into()).await.unwrap();
        assert_eq!((p.installed_relation.as_str(), p.installed_version.as_deref()), ("same_version", Some("1.0.0")));
    }
    // 别处（本地导入）已装
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let dir = write_package(&tmp.path().join("p"), &pkg, true);
    super::super::install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.unwrap();
    let m = add_market(&db, &fx, None).await.unwrap();
    let p = market_preview(&db, m.id, "acme".into()).await.unwrap();
    assert_eq!((p.installed_relation.as_str(), p.installed_version.as_deref()), ("installed_from_other_source", Some("1.0.0")));
}

// ── T0c：市场「刷新于」 ──

#[tokio::test]
async fn cache_refreshed_at_converts_seconds_to_ms_and_hides_expired_marker() {
    let (db, _dir) = three_file_db().await;
    let url = "http://127.0.0.1:1/index.json".to_string();
    assert_eq!(cache_refreshed_at(&db, &url).await, None, "无缓存行");
    aidog_db::put_plugin_index_cache(
        &db,
        aidog_db::PluginIndexCacheRow { url: url.clone(), body: b"{}".to_vec(), etag: String::new(), last_modified: String::new(), fetched_at: 1_700_000_000 },
    )
    .await
    .unwrap();
    assert_eq!(cache_refreshed_at(&db, &url).await, Some(1_700_000_000_000));
    aidog_db::expire_plugin_index_cache(&db).await.unwrap();
    assert_eq!(cache_refreshed_at(&db, &url).await, None, "强制刷新后 fetched_at=0 视为未知");
}
