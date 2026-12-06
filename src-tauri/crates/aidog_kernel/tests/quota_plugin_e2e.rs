//! PR 382 复审 R-P2-5：插件额度正式入口贯通回归。
//! 链路 = `quota_command_for_e2e`（来源分派正式入口）→ worker 子进程（aidog-kernel）
//! → quota_http 宿主回调 → `plugin_quota_http`（正式 HTTPS / 端点校验 + scoped 代理
//! client）→ `calibrate_from_quota` 落库。
//! 假上游 = 本地 rustls HTTPS（127.0.0.1 回环自签证书，client 侧仅测试经
//! `test-tls-insecure` feature + 环境变量双闸信任）；代理 = 本地 CONNECT 隧道。
//! 全部外呼只打 127.0.0.1（test-no-real-calls.md）。

use std::path::Path;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::Arc;

use aidog_db::{Db, PluginEntryRow, PluginPackageInstall, PluginPackageRow, PluginPlatformSeed};
use serde_json::json;
use tokio::io::{AsyncReadExt, AsyncWriteExt};

ctor::declarative::ctor! {
    #[ctor(unsafe)]
    fn install_test_crypto_provider() {
        let _ = rustls::crypto::ring::default_provider().install_default();
    }
}

fn worker_exe() -> &'static Path {
    Path::new(env!("CARGO_BIN_EXE_aidog-kernel"))
}

async fn install_test_package(db: &Db, code: &str, quota_endpoint: &str) {
    let manifest = json!({
        "id": format!("{code}-pkg"), "name": code, "version": "1.0.0",
        "author": "test", "description": "test package",
        "engines": { "aidog": ">=0.1.0" },
        "permissions": [],
        "entries": [{ "id": format!("{code}-entry"), "kind": "platform", "version": "1.0.0",
            "code": code,
            "preset": { "endpoints": { "default": [ { "protocol": "openai", "base_url": "https://example.com/api" } ] },
                "name": { "zh-Hans": code, "en-US": code } },
            "models": [ { "model_id": "m", "price": { "input": 1.0, "output": 2.0 } } ],
            "quota": { "script": r#"
                const balance = JSON.parse(host.call("quota_http", 0, "GET", ""));
                return { success: true, error: null, queried_at: 1,
                    balance: { remaining: balance.remaining, total: balance.total,
                        used: 58, currency: "USD", is_valid: true },
                    coding_plan: null };
            "#, "endpoints": [quota_endpoint] } }]
    }).to_string();
    aidog_db::install_plugin_package(db, PluginPackageInstall {
        package: PluginPackageRow {
            id: format!("{code}-pkg"), version: "1.0.0".into(), official: false,
            trusted_author_fp: String::new(), enabled: true,
            manifest_json: manifest,
            installed_at: aidog_db::now(), updated_at: aidog_db::now(),
            install_source: "sideload".into(),
        },
        entries: vec![PluginEntryRow {
            package_id: format!("{code}-pkg"), entry_id: format!("{code}-entry"),
            kind: "platform".into(), status: "active".into(),
            code: code.into(), r#type: String::new(), config_json: "{}".into(),
        }],
        presets: vec![], models: vec![],
    }).await.unwrap();
}

/// 本地 HTTPS 假上游：自签回环证书 + 手写 HTTP/1.1 应答。
/// `/quota` 返回余额 JSON；`fail` 置位时返回 500（脚本侧查询失败）。
async fn spawn_https_upstream(hits: Arc<AtomicUsize>, fail: Arc<AtomicBool>) -> u16 {
    let certified = rcgen::generate_simple_self_signed(vec!["127.0.0.1".to_string()]).unwrap();
    let key = rustls::pki_types::PrivateKeyDer::Pkcs8(rustls::pki_types::PrivatePkcs8KeyDer::from(
        certified.signing_key.serialize_der(),
    ));
    let config = rustls::ServerConfig::builder()
        .with_no_client_auth()
        .with_single_cert(vec![certified.cert.into()], key)
        .unwrap();
    let acceptor = Arc::new(tokio_rustls::TlsAcceptor::from(Arc::new(config)));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    tokio::spawn(async move {
        loop {
            let Ok((sock, _)) = listener.accept().await else { return };
            let acceptor = acceptor.clone();
            let hits = hits.clone();
            let fail = fail.clone();
            tokio::spawn(async move {
                let Ok(mut tls) = acceptor.accept(sock).await else { return };
                let mut buf = Vec::new();
                let mut chunk = [0u8; 1024];
                loop {
                    match tls.read(&mut chunk).await {
                        Ok(0) | Err(_) => return,
                        Ok(n) => buf.extend_from_slice(&chunk[..n]),
                    }
                    if buf.windows(4).any(|w| w == b"\r\n\r\n") { break; }
                }
                let head = String::from_utf8_lossy(&buf);
                let _path = head.split(' ').nth(1).unwrap_or("/").to_string();
                hits.fetch_add(1, Ordering::SeqCst);
                let (status, body) = if fail.load(Ordering::SeqCst) {
                    ("500 Internal Server Error", "{}")
                } else {
                    ("200 OK", r#"{"remaining":42,"total":100}"#)
                };
                let resp = format!(
                    "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
                let _ = tls.write_all(resp.as_bytes()).await;
                let _ = tls.flush().await;
            });
        }
    });
    port
}

/// 本地 HTTP CONNECT 隧道代理：记录隧道数（proxied/direct 判据）。
async fn spawn_connect_proxy(tunnels: Arc<AtomicUsize>) -> u16 {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let port = listener.local_addr().unwrap().port();
    tokio::spawn(async move {
        loop {
            let Ok((mut client, _)) = listener.accept().await else { return };
            let tunnels = tunnels.clone();
            tokio::spawn(async move {
                let mut buf = Vec::new();
                let mut chunk = [0u8; 512];
                loop {
                    match client.read(&mut chunk).await {
                        Ok(0) | Err(_) => return,
                        Ok(n) => buf.extend_from_slice(&chunk[..n]),
                    }
                    if buf.windows(4).any(|w| w == b"\r\n\r\n") { break; }
                }
                let head = String::from_utf8_lossy(&buf);
                let target = head.split_whitespace().nth(1).unwrap_or_default().to_string();
                if !target.starts_with("127.0.0.1:") { return; }
                let Ok(mut upstream) = tokio::net::TcpStream::connect(target.as_str()).await else { return };
                if client.write_all(b"HTTP/1.1 200 Connection Established\r\n\r\n").await.is_err() { return; }
                tunnels.fetch_add(1, Ordering::SeqCst);
                let _ = tokio::io::copy_bidirectional(&mut client, &mut upstream).await;
            });
        }
    });
    port
}

async fn set_proxy(db: &Db, port: u16, enabled: bool, no_proxy: &str) {
    aidog_db::set_setting(db, aidog_db::models::SetSettingInput {
        scope: "proxy".into(),
        key: "proxy_client".into(),
        value: json!({"proxy_type": "http", "host": "127.0.0.1", "port": port, "no_proxy": no_proxy}),
    }).await.unwrap();
    // 平台行 extra.proxy_enabled 决定 Platform 归属是否走代理。
    let extra = if enabled {
        json!({"proxy_enabled": true}).to_string()
    } else {
        "{}".to_string()
    };
    aidog_db::update_platform(db, aidog_db::models::UpdatePlatform {
        id: platform_id(db).await,
        extra: Some(extra),
        name: None, platform_type: None, base_url: None, api_key: None,
        models: None, available_models: None, endpoints: None,
        enabled: None, status: None, manual_budgets: None,
        join_group_ids: None, expires_at: None, quota_source: None,
    }).await.unwrap();
}

async fn platform_id(db: &Db) -> u64 {
    aidog_db::list_platforms(db).await.unwrap()
        .iter().find(|p| p.name == "plugquota").expect("plugin platform row").id
}

#[tokio::test(flavor = "multi_thread")]
async fn plugin_quota_full_chain_https_proxy_and_persist() {
    // SAFETY: 单线程测试进程启动段设置；仅测试构建（test-tls-insecure feature）生效。
    unsafe { std::env::set_var("AIDOG_TEST_TLS_INSECURE", "1") };
    let hits = Arc::new(AtomicUsize::new(0));
    let fail = Arc::new(AtomicBool::new(false));
    let upstream = spawn_https_upstream(hits.clone(), fail.clone()).await;
    let tunnels = Arc::new(AtomicUsize::new(0));
    let proxy = spawn_connect_proxy(tunnels.clone()).await;

    let db = aidog_db::test_support::test_db().await;
    install_test_package(&db, "plugquota", &format!("https://127.0.0.1:{upstream}/quota")).await;
    aidog_db::create_plugin_platform_row(&db, PluginPlatformSeed {
        code: "plugquota".into(),
        name: "plugquota".into(),
        endpoints_json: "[]".into(),
        quota_contract: true,
    }).await.unwrap();
    let id = platform_id(&db).await;

    let query = || aidog_core::platform_cmd::quota::quota_command_for_e2e(&db, "", "secret", id, worker_exe());

    // ① 平台代理开 → 走 CONNECT 隧道；成功 → est 落库。
    set_proxy(&db, proxy, true, "example.invalid").await;
    let quota = query().await.expect("plugin quota success");
    assert!(quota.success, "{quota:?}");
    assert_eq!(quota.balance.as_ref().expect("balance").remaining, 42.0);
    assert_eq!(hits.load(Ordering::SeqCst), 1, "upstream hit");
    assert_eq!(tunnels.load(Ordering::SeqCst), 1, "proxied via CONNECT tunnel");
    let platform = aidog_db::get_platform(&db, id).await.unwrap().unwrap();
    assert_eq!(platform.est_balance_remaining, 42.0, "est persisted from real query");

    // ② no_proxy 命中 127.0.0.1 → 直连（免代理名单优先于平台开关）。
    set_proxy(&db, proxy, true, "127.0.0.1").await;
    let quota = query().await.expect("plugin quota success");
    assert!(quota.success);
    assert_eq!(hits.load(Ordering::SeqCst), 2);
    assert_eq!(tunnels.load(Ordering::SeqCst), 1, "no_proxy bypasses tunnel");

    // ③ 平台代理关 → 直连。
    set_proxy(&db, proxy, false, "example.invalid").await;
    let quota = query().await.expect("plugin quota success");
    assert!(quota.success);
    assert_eq!(hits.load(Ordering::SeqCst), 3);
    assert_eq!(tunnels.load(Ordering::SeqCst), 1, "proxy disabled = direct");

    // ④ 查询失败（上游 500 → 脚本失败直返 Err）→ 旧值保留。
    fail.store(true, Ordering::SeqCst);
    assert!(query().await.is_err(), "script failure returns Err");
    let platform = aidog_db::get_platform(&db, id).await.unwrap().unwrap();
    assert_eq!(platform.est_balance_remaining, 42.0, "failure keeps old est");
}
