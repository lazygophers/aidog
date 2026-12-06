//! 启动检查插件更新：只记录 / 自动安装、来源过滤、离线、设置开关（本地 127.0.0.1 假上游，禁外网）。

use super::super::test_plugin_cmd::{b64, non_official_package, test_pubkey, write_package};
use super::super::{install_package_with_root, market, CATALOG_TEST_CONFIG};
use super::*;
use aidog_db::test_support::{three_file_db, HomeGuard};
use sha2::{Digest, Sha256};
use std::sync::{Arc, Mutex};

struct Market {
    base: String,
    current: Arc<Mutex<(String, Vec<u8>)>>,
    up: Arc<std::sync::atomic::AtomicBool>,
    server: tokio::task::JoinHandle<()>,
}

impl Drop for Market {
    fn drop(&mut self) {
        self.server.abort();
    }
}

fn package_bytes(version: &str) -> Vec<u8> {
    let mut pkg = non_official_package("acme", &["acme/a"]);
    pkg["version"] = serde_json::json!(version);
    serde_json::to_vec(&pkg).unwrap()
}

async fn market_server(version: &str) -> Market {
    let current = Arc::new(Mutex::new((version.to_string(), package_bytes(version))));
    let up = Arc::new(std::sync::atomic::AtomicBool::new(true));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}", listener.local_addr().unwrap());
    let (c1, c2, u1, u2) = (current.clone(), current.clone(), up.clone(), up.clone());
    let app = axum::Router::new()
        .route(
            "/m/index.json",
            axum::routing::get(move || {
                let (c, u) = (c1.clone(), u1.clone());
                async move {
                    if !u.load(std::sync::atomic::Ordering::SeqCst) {
                        return Err(axum::http::StatusCode::INTERNAL_SERVER_ERROR);
                    }
                    let (version, bytes) = c.lock().unwrap().clone();
                    let sha: String = Sha256::digest(&bytes).iter().map(|b| format!("{b:02x}")).collect();
                    Ok(axum::Json(serde_json::json!({
                        "name": "T", "plugins": [{"id": "acme", "version": version, "url": "package", "sha256": sha}]
                    })))
                }
            }),
        )
        .route(
            "/m/package",
            axum::routing::get(move || {
                let (c, u) = (c2.clone(), u2.clone());
                async move {
                    if !u.load(std::sync::atomic::Ordering::SeqCst) {
                        return Err(axum::http::StatusCode::INTERNAL_SERVER_ERROR);
                    }
                    Ok(c.lock().unwrap().1.clone())
                }
            }),
        )
        .route("/o/index.json", axum::routing::get(|| async { "[]" }));
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    *CATALOG_TEST_CONFIG.lock().unwrap() = Some((format!("{base}/o/index.json"), b64(b"unused")));
    Market { base, current, up, server }
}

impl Market {
    fn publish(&self, version: &str) {
        *self.current.lock().unwrap() = (version.to_string(), package_bytes(version));
    }
    fn index_url(&self) -> String {
        format!("{}/m/index.json", self.base)
    }
}

async fn setup_installed_from_market() -> (aidog_db::Db, tempfile::TempDir, Market, String) {
    let db_dir = three_file_db().await;
    let (db, dir) = db_dir;
    let m = market_server("1.0.0").await;
    let added = market::market_add(&db, m.index_url(), None).await.unwrap();
    market::market_install(&db, added.id.clone(), "acme".into(), &[]).await.unwrap();
    (db, dir, m, added.id)
}

#[tokio::test]
async fn auto_update_setting_defaults_off_and_persists() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let (db, _dir) = three_file_db().await;
    assert!(!auto_update_enabled(&db).await);
    set_auto_update(&db, true).await.unwrap();
    assert!(auto_update_enabled(&db).await);
    set_auto_update(&db, false).await.unwrap();
    assert!(!auto_update_enabled(&db).await);
}

#[tokio::test]
async fn check_records_available_update_without_installing_when_auto_is_off() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir, m, market_id) = setup_installed_from_market().await;
    m.publish("2.0.0");
    let found = check_updates(&db, false).await.unwrap();
    assert_eq!(
        found,
        vec![PluginUpdateInfo {
            package_id: "acme".into(),
            installed_version: "1.0.0".into(),
            latest_version: "2.0.0".into(),
            market_id,
        }]
    );
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "1.0.0");
    assert_eq!(updates_available(&db).await.unwrap(), found);
}

#[tokio::test]
async fn check_installs_new_version_when_auto_is_on() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir, m, _) = setup_installed_from_market().await;
    m.publish("2.0.0");
    check_updates(&db, true).await.unwrap();
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "2.0.0");
    assert!(updates_available(&db).await.unwrap().is_empty(), "装完后不再列为可更新");
}

#[tokio::test]
async fn check_reports_nothing_when_already_latest() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir, _m, _) = setup_installed_from_market().await;
    assert!(check_updates(&db, true).await.unwrap().is_empty());
}

#[tokio::test]
async fn check_ignores_sideload_packages_and_removed_markets() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let m = market_server("9.0.0").await;
    let tmp = tempfile::tempdir().unwrap();
    // 侧载安装的同名包：来源不是市场，不参与。
    let dir = write_package(&tmp.path().join("src"), &serde_json::from_slice(&package_bytes("1.0.0")).unwrap(), false);
    install_package_with_root(&db, &dir, &test_pubkey(), &[], &tmp.path().join("plugins")).await.unwrap();
    assert!(check_updates(&db, true).await.unwrap().is_empty());
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "1.0.0");
    // 市场被移除后，来自它的包被跳过且不报错。
    let (db2, _dir2, m2, market_id) = setup_installed_from_market().await;
    m2.publish("2.0.0");
    market::market_remove(&db2, market_id).await.unwrap();
    assert!(check_updates(&db2, true).await.unwrap().is_empty());
    drop(m);
}

#[tokio::test]
async fn check_does_not_auto_install_from_stale_offline_index() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir, m, _) = setup_installed_from_market().await;
    m.publish("2.0.0");
    // 先让缓存里有 2.0.0，再断网。
    check_updates(&db, false).await.unwrap();
    m.up.store(false, std::sync::atomic::Ordering::SeqCst);
    let found = check_updates(&db, true).await.unwrap();
    assert_eq!(found.len(), 1, "离线旧清单仍记录可更新");
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "1.0.0");
}

#[tokio::test]
async fn startup_tasks_clean_orphans_then_auto_update_when_enabled() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir, m, _) = setup_installed_from_market().await;
    let root = crate::shared::aidog_data_dir().unwrap().join("plugins");
    std::fs::create_dir_all(root.join("platform/ghost/1.0.0")).unwrap();
    m.publish("2.0.0");
    set_auto_update(&db, true).await.unwrap();
    startup_tasks(&db).await;
    assert!(!root.join("platform/ghost").exists());
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "2.0.0");
}

#[tokio::test]
async fn startup_tasks_only_record_when_auto_update_off() {
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _home = HomeGuard::new();
    let (db, _dir, m, _) = setup_installed_from_market().await;
    m.publish("2.0.0");
    startup_tasks(&db).await;
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "1.0.0");
    assert_eq!(updates_available(&db).await.unwrap().len(), 1);
}
