//! 插件包安装端到端测试（#259 验收标准逐条对应）。
//!
//! fixture 在测试内构造（tempdir）：包目录 = package.json + 可选 package.sig；
//! 测试签名用 ed25519-dalek 构造 minisign 形态（信任锚 = 测试公钥，与官方路径同码）。

use super::{install_package_from_dir, package_summaries};
use aidog_db::test_support::test_db;
use aidog_plugin::pubkey_from_b64;
use ed25519_dalek::{Signer, SigningKey};
use minisign_verify::PublicKey;
use std::path::Path;

fn b64(data: &[u8]) -> String {
    const TABLE: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::new();
    for chunk in data.chunks(3) {
        let b = [chunk[0], *chunk.get(1).unwrap_or(&0), *chunk.get(2).unwrap_or(&0)];
        let n = ((b[0] as u32) << 16) | ((b[1] as u32) << 8) | b[2] as u32;
        out.push(TABLE[(n >> 18) as usize & 63] as char);
        out.push(TABLE[(n >> 12) as usize & 63] as char);
        out.push(if chunk.len() > 1 { TABLE[(n >> 6) as usize & 63] as char } else { '=' });
        out.push(if chunk.len() > 2 { TABLE[n as usize & 63] as char } else { '=' });
    }
    out
}

fn test_pubkey() -> PublicKey {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&[0xABu8; 8]);
    blob.extend_from_slice(&signing.verifying_key().to_bytes());
    pubkey_from_b64(&b64(format!("untrusted comment: test\n{}\n", b64(&blob)).as_bytes()))
        .expect("test pubkey decodes")
}

/// minisign 签名文件文本（Ed + keynum + sig；global sig 覆盖 sig || trusted comment）。
fn sign_manifest(msg: &[u8]) -> String {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let sig = signing.sign(msg);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&[0xABu8; 8]);
    blob.extend_from_slice(&sig.to_bytes());
    // global sig 覆盖 sig || trusted comment 文本（不含 "trusted comment: " 前缀，
    // minisign-verify 校验时剥前缀）。
    let comment = "test";
    let global = signing.sign(&[&sig.to_bytes()[..], comment.as_bytes()].concat());
    format!(
        "untrusted comment: signature from ed25519 key\n{}\ntrusted comment: {comment}\n{}\n",
        b64(&blob),
        b64(&global.to_bytes())
    )
}

/// 智谱包 fixture（官方形态：codes = 内置 glm / glm_coding；glm 无限频与高峰策略
/// —— 验证「缺省策略不凭空生成」）。
fn zhipu_package(version: &str, glm_price: f64) -> serde_json::Value {
    serde_json::json!({
        "id": "zhipu",
        "name": "智谱",
        "version": version,
        "author": "zhipu",
        "description": "智谱平台包：glm + glm_coding",
        "engines": { "aidog": ">=0.1.0" },
        "permissions": [],
        "entries": [
            {
                "id": "glm", "kind": "platform", "version": "1.0.0", "code": "glm",
                "preset": {
                    "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://fixture.zhipu.example/api/paas/v4" }] },
                    "models": { "default": { "default": ["glm-4.6"] } },
                    "model_list": { "default": ["glm-4.6"] },
                    "name": { "zh-Hans": "智谱", "en-US": "Zhipu" }
                },
                "models": [
                    { "model_id": "glm-4.6", "display_name": "GLM-4.6", "canonical_model": "glm-4.6",
                      "family": "glm", "supported_protocols": ["openai"],
                      "price": { "input": glm_price, "output": 2.0 } }
                ]
            },
            {
                "id": "glm_coding", "kind": "platform", "version": "1.0.0", "code": "glm_coding",
                "preset": {
                    "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://open.bigmodel.cn/api/coding/paas/v4", "coding_plan": true }] },
                    "models": { "default": { "default": ["glm-4.6"] } },
                    "model_list": { "default": ["glm-4.6"] },
                    "name": { "zh-Hans": "智谱编码套餐", "en-US": "Zhipu Coding" },
                    "rate_limit_policies": [
                        { "id": "v0", "label": "V0", "source_url": "https://example.invalid",
                          "rules": [ { "models": ["glm-4.6"], "concurrency": 10 } ] }
                    ],
                    "peak": [ { "start_hour": 14, "end_hour": 18, "multiplier": 3, "timezone": "Asia/Shanghai" } ]
                },
                "models": [
                    { "model_id": "glm-4.6", "display_name": "GLM-4.6", "canonical_model": "glm-4.6",
                      "family": "glm", "supported_protocols": ["openai"],
                      "price": { "input": 0.5, "output": 1.0 } }
                ]
            }
        ]
    })
}

/// 写包目录：package.json（+ 可选签名）。
fn write_package(dir: &Path, pkg: &serde_json::Value, sign: bool) -> std::path::PathBuf {
    let text = serde_json::to_string_pretty(pkg).expect("pkg json");
    std::fs::create_dir_all(dir).expect("mkdir");
    std::fs::write(dir.join(aidog_plugin::PACKAGE_FILE), &text).expect("write pkg");
    if sign {
        std::fs::write(dir.join(aidog_plugin::PACKAGE_SIG_FILE), sign_manifest(text.as_bytes()))
            .expect("write sig");
    }
    dir.to_path_buf()
}

fn non_official_package(id: &str, codes: &[&str]) -> serde_json::Value {
    let entries: Vec<serde_json::Value> = codes
        .iter()
        .map(|code| {
            serde_json::json!({
                "id": code.replace('/', "_"), "kind": "platform", "version": "1.0.0", "code": code,
                "preset": {
                    "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://acme.example/v1" }] },
                    "name": { "zh-Hans": code }
                },
                "models": [
                    { "model_id": "glm-4.6", "canonical_model": "glm-4.6", "family": "glm",
                      "supported_protocols": ["openai"], "price": { "input": 1.0, "output": 2.0 } }
                ]
            })
        })
        .collect();
    serde_json::json!({
        "id": id, "name": id, "version": "1.0.0", "author": "acme", "description": "acme 包",
        "engines": { "aidog": ">=0.1.0" }, "permissions": [], "entries": entries
    })
}

#[tokio::test]
async fn catalog_local_source_checks_integrity_signature_and_version() {
    use sha2::{Digest, Sha256};
    let db = test_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let signature = sign_manifest(&body);
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}", listener.local_addr().unwrap());
    let entry = serde_json::json!({"id":"acme", "version":"1.0.0", "url":"package",
        "signature_url":"signature", "sha256":Sha256::digest(&body).iter().map(|byte| format!("{byte:02x}")).collect::<String>()});
    let catalog = serde_json::to_string(&vec![entry]).unwrap();
    let requests = std::sync::Arc::new(std::sync::atomic::AtomicUsize::new(0));
    let package_requests = requests.clone();
    let router = axum::Router::new()
        .route("/catalog", axum::routing::get(move || async move { catalog }))
        .route("/package", axum::routing::get(move || async move { package_requests.fetch_add(1, std::sync::atomic::Ordering::SeqCst); body }))
        .route("/redirect", axum::routing::get(|| async { axum::response::Redirect::temporary("/package") }))
        .route("/signature", axum::routing::get(move || async move { signature }))
        .route("/bad-signature", axum::routing::get(|| async { "bad" }));
    let server = tokio::spawn(async move { axum::serve(listener, router).await.unwrap() });
    let mut entries = super::catalog::list(&db, &format!("{base}/catalog")).await.unwrap();
    assert_eq!(entries.len(), 1);
    let entry = entries.pop().unwrap();
    assert!(super::catalog::preview(&db, &format!("{base}/catalog"), &entry, &test_pubkey()).await.unwrap().is_empty());
    assert!(package_summaries(&db).await.unwrap().is_empty());
    let before = requests.load(std::sync::atomic::Ordering::SeqCst);
    for invalid in ["../outside", "/outside", "https://example.invalid/package", "%2e%2e/package", "folder//package"] {
        let mut rejected = entry.clone();
        rejected.signature_url = invalid.into();
        assert!(super::catalog::preview(&db, &format!("{base}/catalog"), &rejected, &test_pubkey()).await.is_err());
    }
    let mut redirected = entry.clone();
    redirected.url = "redirect".into();
    assert!(super::catalog::preview(&db, &format!("{base}/catalog"), &redirected, &test_pubkey()).await.is_err());
    assert_eq!(requests.load(std::sync::atomic::Ordering::SeqCst), before);
    let result = super::catalog::install(&db, &format!("{base}/catalog"), &entry, &test_pubkey(), &[]).await.unwrap();
    assert!(result.official);
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "1.0.0");
    let mut bad = entry.clone();
    bad.sha256 = "0".into();
    assert!(super::catalog::install(&db, &format!("{base}/catalog"), &bad, &test_pubkey(), &[]).await.unwrap_err().contains("SHA-256"));
    bad = entry.clone();
    bad.signature_url = "bad-signature".into();
    assert!(super::catalog::install(&db, &format!("{base}/catalog"), &bad, &test_pubkey(), &[]).await.unwrap_err().contains("validation"));
    bad = entry.clone();
    bad.version = "2.0.0".into();
    assert!(super::catalog::install(&db, &format!("{base}/catalog"), &bad, &test_pubkey(), &[]).await.unwrap_err().contains("version"));
    bad.url = "missing".into();
    assert!(super::catalog::install(&db, &format!("{base}/catalog"), &bad, &test_pubkey(), &[]).await.unwrap_err().contains("download"));
    assert!(super::catalog::list(&db, &format!("{base}/missing")).await.unwrap_err().contains("catalog"));
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "1.0.0");
    server.abort();
}

#[tokio::test]
async fn catalog_http_commands_install_signed_fixture() {
    use sha2::{Digest, Sha256};
    let _lock = crate::test_app_ctx::ctx_tests_lock().await;
    let _db = crate::test_app_ctx::test_db().await;
    let body = serde_json::to_vec(&non_official_package("catalog-test", &["catalog-test/a"])).unwrap();
    let signature = sign_manifest(&body);
    let source = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}", source.local_addr().unwrap());
    let hash: String = Sha256::digest(&body).iter().map(|byte| format!("{byte:02x}")).collect();
    let entry = serde_json::json!({"id":"catalog-test", "version":"1.0.0", "url":"package", "signature_url":"signature", "sha256":hash});
    let source_app = axum::Router::new()
        .route("/catalog", axum::routing::get(move || async move { axum::Json(vec![entry]) }))
        .route("/package", axum::routing::get(move || async move { body }))
        .route("/signature", axum::routing::get(move || async move { signature }));
    let source_task = tokio::spawn(async move { axum::serve(source, source_app).await.unwrap() });
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let mut key = Vec::new();
    key.extend_from_slice(b"Ed");
    key.extend_from_slice(&[0xABu8; 8]);
    key.extend_from_slice(&signing.verifying_key().to_bytes());
    let key = b64(format!("untrusted comment: test\n{}\n", b64(&key)).as_bytes());
    *super::CATALOG_TEST_CONFIG.lock().unwrap() = Some((format!("{base}/catalog"), key));
    let management = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let endpoint = format!("http://{}", management.local_addr().unwrap());
    let app = axum::Router::new()
        .route("/plugin_catalog_list", axum::routing::post(super::plugin_catalog_list::http))
        .route("/plugin_catalog_preview", axum::routing::post(super::plugin_catalog_preview::http))
        .route("/plugin_catalog_install", axum::routing::post(super::plugin_catalog_install::http))
        .route("/plugin_package_list", axum::routing::post(super::plugin_package_list::http));
    let management_task = tokio::spawn(async move { axum::serve(management, app).await.unwrap() });
    let client = reqwest::Client::builder().no_proxy().build().unwrap();
    let call = |name: &str, payload: serde_json::Value| client.post(format!("{endpoint}/{name}")).json(&payload).send();
    let list: serde_json::Value = call("plugin_catalog_list", serde_json::json!({})).await.unwrap().json().await.unwrap();
    assert_eq!(list[0]["id"], "catalog-test");
    let selected = serde_json::json!({"id":"catalog-test", "version":"1.0.0", "sha256":hash});
    let preview: serde_json::Value = call("plugin_catalog_preview", selected.clone()).await.unwrap().json().await.unwrap();
    assert_eq!(preview, serde_json::json!([]));
    let before: serde_json::Value = call("plugin_package_list", serde_json::json!({})).await.unwrap().json().await.unwrap();
    assert!(!before.as_array().unwrap().iter().any(|p| p["id"] == "catalog-test"));
    let mut install = selected;
    install["confirmOverrideCodes"] = serde_json::json!([]);
    assert!(call("plugin_catalog_install", install).await.unwrap().status().is_success());
    let after: serde_json::Value = call("plugin_package_list", serde_json::json!({})).await.unwrap().json().await.unwrap();
    assert!(after.as_array().unwrap().iter().any(|p| p["id"] == "catalog-test" && p["version"] == "1.0.0"));
    *super::CATALOG_TEST_CONFIG.lock().unwrap() = None;
    source_task.abort();
    management_task.abort();
}

// ── 验收 1：智谱 fixture 安装 + 各配置分别归属 ──

#[tokio::test]
async fn zhipu_fixture_installs_and_separates_per_platform_config() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("zhipu"), &zhipu_package("1.0.0", 1.0), true);

    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["glm".to_string(), "glm_coding".to_string()], None)
        .await
        .expect("official zhipu package installs");
    assert!(report.official);
    assert_eq!(report.platforms, vec!["glm", "glm_coding"]);
    assert_eq!(report.version, "1.0.0");

    // 添加平台入口数据源 = presets doc：两个 code 都可选中，配置分别归属。
    let doc: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    let protocols = doc.get("protocols").expect("protocols");
    let glm = protocols.get("glm").expect("glm preset present");
    let coding = protocols.get("glm_coding").expect("glm_coding preset present");
    assert!(glm.get("rate_limit_policies").is_none(), "glm 无限频策略 → 不凭空生成");
    assert!(glm.get("peak").is_none(), "glm 无高峰窗口 → 不凭空生成");
    assert!(coding.get("rate_limit_policies").is_some(), "glm_coding 带限频策略");
    assert!(coding.get("peak").is_some(), "glm_coding 带高峰窗口");
    assert_eq!(
        coding.get("peak").and_then(|p| p.get(0)).and_then(|w| w.get("multiplier")).and_then(|m| m.as_f64()),
        Some(3.0)
    );
    assert!(glm.get("endpoints").and_then(|e| e.get("default")).and_then(|d| d.get(0)).is_some(), "glm 端点归属 glm");

    // 模型价格分别归属：glm 1.0 vs glm_coding 0.5（各自 resolve 走各自条目）。
    let r1 = aidog_db::resolve_price(&db, "glm", "glm-4.6", 3.0, 7.5, 1_000_000, 0, false).await.expect("resolve glm");
    let r2 = aidog_db::resolve_price(&db, "glm_coding", "glm-4.6", 3.0, 7.5, 1_000_000, 0, false).await.expect("resolve coding");
    assert_eq!(r1.price.input_cost_per_token, 1.0, "glm 条目价 1.0，非 fallback");
    assert_eq!(r2.price.input_cost_per_token, 0.5, "glm_coding 条目价 0.5，各自归属");
}

// ── 验收 2：真实宿主消费者（计价链 / 限频 / 高峰）──

#[tokio::test]
async fn declarative_config_flows_through_host_consumers() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &non_official_package("acme", &["acme/glm"]), false);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");

    // 计价链：resolve_price 命中条目价（1.0 $/M in），不是 fallback（3.0）。
    let res = aidog_db::resolve_price(&db, "acme/glm", "glm-4.6", 3.0, 7.5, 1_000_000, 0, false)
        .await
        .expect("resolve");
    assert_eq!(res.price.input_cost_per_token, 1.0, "entry price used, got {}", res.price.input_cost_per_token);

    // 高峰窗口：preset peak 走既有 default_peak（effective preset 缓存刷新后）。
    aidog_db::refresh_presets_cache(&db).await.unwrap();
    // 限频策略：rate_limit_policies_in 走同一篇 effective doc。
    let pkg = serde_json::json!({
        "id": "acmepk", "name": "acmepk", "version": "1.0.0", "author": "acme", "description": "x",
        "engines": { "aidog": ">=0.1.0" }, "permissions": [],
        "entries": [ {
            "id": "pk", "kind": "platform", "version": "1.0.0", "code": "acmepk/pk",
            "preset": {
                "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://acme.example/v1" }] },
                "name": { "zh-Hans": "pk" },
                "rate_limit_policies": [ { "id": "d", "label": "d", "source_url": "https://example.invalid/pk", "rules": [ { "concurrency": 5 } ] } ],
                "peak": [ { "start_hour": 14, "end_hour": 18, "multiplier": 3.0 } ]
            },
            "models": []
        } ]
    });
    let tmp2 = tempfile::tempdir().expect("tmp2");
    let dir2 = write_package(&tmp2.path().join("acmepk"), &pkg, false);
    install_package_from_dir(&db, &dir2, &test_pubkey(), &[], &[], None).await.expect("install pk");

    let doc: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    let peak = crate::gateway::peak::peak_in(&doc, "acmepk/pk");
    assert_eq!(peak.len(), 1, "peak window flows through host path");
    assert_eq!(peak[0].multiplier, 3.0);
    let policies = aidog_db::registry::rate_limit_policies_in(&doc, "acmepk/pk");
    assert!(
        matches!(policies, aidog_db::registry::RegistryLookup::Found(ref v) if !v.is_empty()),
        "rate limit policies flow through host path: {policies:?}"
    );
    // 缺省策略平台：不凭空生成。
    let doc2: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    assert!(matches!(
        aidog_db::registry::rate_limit_policies_in(&doc2, "acme/glm"),
        aidog_db::registry::RegistryLookup::Absent
    ));
}

// ── 验收 3：非官方前缀规则 ──

#[tokio::test]
async fn non_official_package_without_prefix_rejected() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &non_official_package("acme", &["bare"]), false);
    let err = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None)
        .await
        .expect_err("missing prefix must fail");
    assert!(err.contains("缺少命名空间前缀"), "{err}");
    // 原列表不变。
    assert!(package_summaries(&db).await.expect("list").is_empty());
}

#[tokio::test]
async fn prefixed_non_official_code_activates() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &non_official_package("acme", &["acme/models"]), false);
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");
    assert!(!report.official);
    assert_eq!(report.platforms, vec!["acme/models"]);
}

#[tokio::test]
async fn tampered_signature_installs_untrusted() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("evil"), &non_official_package("evil", &["evil/x"]), true);
    // #273 口径：改内容后签名不再匹配任何已知密钥 → 不再「验签失败」拒绝，而是
    // Unmatched 档不拒装（official=false 且 trusted=false；「摘要变化」防线由
    // digest_mismatch_rejects_install 的检查页摘要绑定闸承担）。
    let pkg_path = dir.join(aidog_plugin::PACKAGE_FILE);
    let mut pkg: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(&pkg_path).unwrap()).unwrap();
    pkg["description"] = serde_json::json!("tampered");
    std::fs::write(&pkg_path, serde_json::to_string_pretty(&pkg).unwrap()).unwrap();
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("失效签名按 Unmatched 不拒装");
    assert!(!report.official);
    assert!(!report.trusted);
}

// ── 验收 4：同包平台 + 中间件条目 ──

#[tokio::test]
async fn mixed_package_registers_middleware_as_pending() {
    let db = test_db().await;
    let mut pkg = non_official_package("acme", &["acme/models"]);
    pkg["entries"].as_array_mut().unwrap().push(serde_json::json!({
        "id": "logger", "kind": "middleware", "version": "0.2.0",
        "type": "example.http-logger", "config": { "interval": 30 }
    }));
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &pkg, false);
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");
    assert_eq!(report.middleware, vec!["example.http-logger"]);

    let summary = &package_summaries(&db).await.expect("list")[0];
    assert_eq!(summary.pending.len(), 1);
    assert_eq!(summary.pending[0].kind, "middleware");
    assert_eq!(summary.pending[0].r#type, "example.http-logger");
    // 条目行状态 = 已登记、未执行。
    let entries = aidog_db::plugin_entries_of(&db, "acme".into()).await.unwrap();
    let mw = entries.iter().find(|e| e.kind == "middleware").unwrap();
    assert_eq!(mw.status, "registered");
}

// ── 验收 5：重码 / 无效条目整包失败，原列表不变；内置覆盖需确认；升级语义 ──

#[tokio::test]
async fn duplicate_code_within_package_rejects_whole_package() {
    let db = test_db().await;
    let mut pkg = non_official_package("acme", &["acme/a", "acme/a"]);
    pkg["entries"].as_array_mut().unwrap()[1]["id"] = serde_json::json!("dup_code_entry");
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &pkg, false);
    let err = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect_err("dup code");
    assert!(err.contains("duplicate platform code"), "{err}");
    assert!(package_summaries(&db).await.expect("list").is_empty(), "原列表不变");
}

#[tokio::test]
async fn cross_package_code_conflict_rejected() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let d1 = write_package(&tmp.path().join("acme"), &non_official_package("acme", &["acme/x"]), false);
    install_package_from_dir(&db, &d1, &test_pubkey(), &[], &[], None).await.expect("first");
    // 跨包冲突走官方包（前缀规则先于冲突检查，非官方包同 code 会先被前缀规则拦）。
    let mut pkg2 = zhipu_package("1.0.0", 1.0);
    pkg2["id"] = serde_json::json!("other");
    pkg2["entries"][0]["code"] = serde_json::json!("acme/x");
    let d2 = write_package(&tmp.path().join("other"), &pkg2, true);
    let err = install_package_from_dir(&db, &d2, &test_pubkey(), &[], &["glm".to_string(), "glm_coding".to_string()], None)
        .await
        .expect_err("conflict");
    assert!(err.contains("跨包同 code 冲突"), "{err}");
    assert_eq!(package_summaries(&db).await.expect("list").len(), 1, "原列表不变");
}

#[tokio::test]
async fn builtin_override_requires_per_item_confirmation() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("zhipu"), &zhipu_package("1.0.0", 1.0), true);
    // 内置 code 未确认 → 整包失败并点名。
    let err = install_package_from_dir(&db, &dir.clone(), &test_pubkey(), &[], &[], None)
        .await
        .expect_err("unconfirmed override");
    assert!(err.contains("覆盖内置条目") && err.contains("glm"), "{err}");
    assert!(package_summaries(&db).await.expect("list").is_empty());
    // 逐项确认后激活成功。
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["glm".to_string(), "glm_coding".to_string()], None)
        .await
        .expect("confirmed override installs");
    assert_eq!(package_summaries(&db).await.expect("list").len(), 1);
}

#[tokio::test]
async fn upgrade_applies_new_defaults_and_keeps_user_rows() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let v1 = write_package(&tmp.path().join("v1"), &zhipu_package("1.0.0", 1.0), true);
    install_package_from_dir(&db, &v1, &test_pubkey(), &[], &["glm".to_string(), "glm_coding".to_string()], None)
        .await
        .expect("v1");

    // 用户覆盖：用户 platform 行引用 glm（安装路径不写 platform 表，天然保留）。
    let user_before = count_user_platform_rows(&db).await;

    let v2 = write_package(&tmp.path().join("v2"), &zhipu_package("1.1.0", 2.5), true);
    let report = install_package_from_dir(&db, &v2, &test_pubkey(), &[], &["glm".to_string(), "glm_coding".to_string()], None)
        .await
        .expect("v2");
    assert_eq!(report.version, "1.1.0");

    // 新默认价随版本生效。
    let res = aidog_db::resolve_price(&db, "glm", "glm-4.6", 3.0, 7.5, 1_000_000, 0, false)
        .await
        .expect("resolve");
    assert_eq!(res.price.input_cost_per_token, 2.5, "upgraded entry price applies");
    assert_eq!(count_user_platform_rows(&db).await, user_before, "用户 platform 行零接触");
}

#[tokio::test]
async fn invalid_contract_update_preserves_active_package() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let v1 = write_package(&tmp.path().join("v1"), &non_official_package("acme", &["acme/a", "acme/b"]), false);
    install_package_from_dir(&db, &v1, &test_pubkey(), &[], &[], None).await.unwrap();
    let before = aidog_db::plugin_entries_of(&db, "acme".into()).await.unwrap();
    let mut update = non_official_package("acme", &["acme/a", "acme/b"]);
    update["version"] = serde_json::json!("2.0.0");
    update["entries"][1]["contract"] = serde_json::json!([]);
    let v2 = write_package(&tmp.path().join("v2"), &update, false);
    let error = install_package_from_dir(&db, &v2, &test_pubkey(), &[], &[], None).await.unwrap_err();
    let after = aidog_db::plugin_entries_of(&db, "acme".into()).await.unwrap();
    let summary = package_summaries(&db).await.unwrap();
    let mut failures = Vec::new();
    for expected in ["acme", "acme/b", "default/0", "convert_request"] {
        if !error.contains(expected) { failures.push(format!("error lacks {expected}: {error}")); }
    }
    if summary.len() != 1 || summary[0].version != "1.0.0" { failures.push("old version changed".into()); }
    if before.len() != after.len() || after.iter().any(|entry| entry.status != "active") { failures.push("old entries changed".into()); }
    assert!(failures.is_empty(), "{failures:#?}");
}

#[tokio::test]
async fn contract_entries_install_and_intercept_unsupported() {
    use aidog_plugin::{ensure_supported, parse_package_manifest, CLIENT_FORMATS, OPERATIONS};
    let db = test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let mut pkg = non_official_package("acme", &["acme/a"]);
    pkg["entries"][0]["exports"] = serde_json::json!(["chat_openai"]);
    let contract: Vec<serde_json::Value> = OPERATIONS.iter().flat_map(|operation| CLIENT_FORMATS.iter().map(move |format| serde_json::json!({
        "endpoint": "default/0", "operation": operation, "client_format": format, "state": "unsupported"
    }))).collect();
    pkg["entries"][0]["contract"] = serde_json::json!(contract);
    let dir = write_package(&tmp.path().join("acme"), &pkg, false);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("contract entry installs");

    // 入库的 manifest 可回读：supported 查询按声明拦截（显式 unsupported / 未声明都拒绝）。
    let summary = &package_summaries(&db).await.unwrap()[0];
    assert_eq!(summary.platforms, vec!["acme/a"]);
    let row = aidog_db::list_plugin_packages(&db).await.unwrap().into_iter().find(|p| p.id == "acme").expect("package row");
    let manifest = parse_package_manifest(&row.manifest_json).expect("stored manifest parses");
    let contract = &manifest.entries[0].contract;
    let error = ensure_supported(contract, "default/0", "convert_request", "default").unwrap_err();
    assert!(error.contains("unsupported") && error.contains("convert_request"), "{error}");

    // supported + 悬空绑定：manifest exports 无该导出 → 整包拒绝。
    let mut bad = pkg.clone();
    bad["version"] = serde_json::json!("9.9.9");
    bad["id"] = serde_json::json!("acmebad");
    bad["entries"][0]["code"] = serde_json::json!("acmebad/a");
    bad["entries"][0]["id"] = serde_json::json!("a");
    bad["entries"][0]["contract"][0] = serde_json::json!({
        "endpoint": "default/0", "operation": "convert_request", "client_format": "default",
        "state": "supported", "binding": "chat_openai_missing"
    });
    let dir2 = write_package(&tmp.path().join("acmebad"), &bad, false);
    let error = install_package_from_dir(&db, &dir2, &test_pubkey(), &[], &[], None).await.unwrap_err();
    assert!(error.contains("missing export"), "{error}");
    assert!(package_summaries(&db).await.unwrap().iter().all(|p| p.id != "acmebad"), "坏包未入库");

    // middleware 条目声明 contract → 拒绝。
    let mut mw = non_official_package("acmemw", &["acmemw/a"]);
    mw["id"] = serde_json::json!("acmemw");
    mw["entries"].as_array_mut().unwrap().push(serde_json::json!({
        "id": "logger", "kind": "middleware", "version": "0.2.0", "type": "example.logger",
        "contract": [ { "endpoint": "default/0", "operation": "convert_request", "client_format": "default", "state": "unsupported" } ]
    }));
    let dir3 = write_package(&tmp.path().join("acmemw"), &mw, false);
    let error = install_package_from_dir(&db, &dir3, &test_pubkey(), &[], &[], None).await.unwrap_err();
    assert!(error.contains("only platform entries"), "{error}");
}

async fn count_user_platform_rows(db: &aidog_db::Db) -> usize {
    db.call_read_platform_traced(None, std::panic::Location::caller(), |conn| {
        conn.query_row("SELECT COUNT(*) FROM platform", [], |r| r.get::<_, i64>(0))
            .map(|n| n as usize)
    })
    .await
    .expect("count")
}

// ── 灌种互不干扰：sideload 行不被 bundled 灌种覆盖 / 清除 ──

#[tokio::test]
async fn seed_registry_leaves_sideload_rows_alone() {
    let db = test_db().await;
    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed");
    let bundled_glm = aidog_db::registry::bundled_platform_files()
        .iter()
        .find(|(c, _)| *c == "glm")
        .map(|(_, json)| json.to_string())
        .expect("bundled glm exists");

    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("zhipu"), &zhipu_package("1.0.0", 1.0), true);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["glm".to_string(), "glm_coding".to_string()], None)
        .await
        .expect("override install");

    // 再灌种：sideload 覆盖行不被内置内容冲掉。
    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed again");
    let row = aidog_db::preset_entry(&db, "glm").await.expect("q").expect("row");
    let row_text = serde_json::to_string(&row).unwrap();
    assert!(row_text.contains("fixture.zhipu.example"), "插件 preset 保留（唯一标记）：{row_text}");
    assert!(!row_text.contains(&bundled_glm), "未被灌种覆盖");
    let keys = aidog_db::sideload_model_keys(&db).await.unwrap();
    assert!(keys.contains(&("glm".to_string(), "glm-4.6".to_string())), "模型 sideload 行保留");
    let res = aidog_db::resolve_price(&db, "glm", "glm-4.6", 3.0, 7.5, 1_000_000, 0, false)
        .await
        .expect("resolve after seed");
    assert_eq!(res.price.input_cost_per_token, 1.0, "模型价未被灌种冲掉");
}


// ── #273 侧载信任：作者公钥验签链（受信 / 未受信 / 预览）──

/// 作者公钥 fixture（独立于官方测试钥 [7u8;32]，keynum [0xCD;8]）。
fn author_key() -> (SigningKey, String) {
    let signing = SigningKey::from_bytes(&[9u8; 32]);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&[0xCDu8; 8]);
    blob.extend_from_slice(&signing.verifying_key().to_bytes());
    let text = format!("untrusted comment: author\n{}\n", b64(&blob));
    (signing, b64(text.as_bytes()))
}

/// 作者签名的 minisign 签名文件文本。
fn sign_with(signing: &SigningKey, keynum: [u8; 8], msg: &[u8]) -> String {
    let sig = signing.sign(msg);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&keynum);
    blob.extend_from_slice(&sig.to_bytes());
    let comment = "author";
    let global = signing.sign(&[&sig.to_bytes()[..], comment.as_bytes()].concat());
    format!(
        "untrusted comment: signature from author key\n{}\ntrusted comment: {comment}\n{}\n",
        b64(&blob),
        b64(&global.to_bytes())
    )
}

/// 受信作者键列表（指纹 + 公钥），与命令层 trusted_keys 同构。
fn trusted_list(pubkey_b64: &str) -> Vec<(String, PublicKey)> {
    let fp = aidog_plugin::fingerprint_from_b64(pubkey_b64).expect("author fingerprint");
    let key = pubkey_from_b64(pubkey_b64).expect("author pubkey");
    vec![(fp, key)]
}

#[tokio::test]
async fn trusted_author_signature_marks_package_trusted() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let (signing, pubkey_b64) = author_key();
    let pkg = non_official_package("acme", &["acme/glm"]);
    let dir = write_package(&tmp.path().join("acme"), &pkg, false);
    let text = std::fs::read_to_string(dir.join(aidog_plugin::PACKAGE_FILE)).unwrap();
    std::fs::write(dir.join(aidog_plugin::PACKAGE_SIG_FILE), sign_with(&signing, [0xCDu8; 8], text.as_bytes()))
        .expect("write author sig");

    let official = test_pubkey();
    let report = install_package_from_dir(&db, &dir, &official, &trusted_list(&pubkey_b64), &[], None)
        .await
        .expect("author-signed package installs");
    assert!(!report.official);
    assert!(report.trusted, "命中受信作者 → trusted");

    let sums = package_summaries(&db).await.expect("summaries");
    assert_eq!(sums.len(), 1);
    assert!(sums[0].trusted);
    assert!(!sums[0].official);
}

#[tokio::test]
async fn unknown_signature_installs_untrusted() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let (_, author_pub_b64) = author_key();
    let stranger = SigningKey::from_bytes(&[11u8; 32]);
    let pkg = non_official_package("acme", &["acme/glm"]);
    let dir = write_package(&tmp.path().join("acme"), &pkg, false);
    let text = std::fs::read_to_string(dir.join(aidog_plugin::PACKAGE_FILE)).unwrap();
    std::fs::write(dir.join(aidog_plugin::PACKAGE_SIG_FILE), sign_with(&stranger, [0x11u8; 8], text.as_bytes()))
        .expect("write stranger sig");

    let official = test_pubkey();
    let report = install_package_from_dir(&db, &dir, &official, &trusted_list(&author_pub_b64), &[], None)
        .await
        .expect("未知第三方签名不拒绝安装");
    assert!(!report.official);
    assert!(!report.trusted, "签名不属任何已知密钥 → trusted=false");
    let sums = package_summaries(&db).await.expect("summaries");
    assert!(!sums[0].trusted);
}

#[tokio::test]
async fn inspect_preview_reports_sig_state_and_sha256() {
    let tmp = tempfile::tempdir().expect("tmp");
    let (signing, pubkey_b64) = author_key();
    let pkg = non_official_package("acme", &["acme/glm"]);
    let dir = write_package(&tmp.path().join("acme"), &pkg, false);
    let bytes = std::fs::read(dir.join(aidog_plugin::PACKAGE_FILE)).unwrap();
    let sig = sign_with(&signing, [0xCDu8; 8], &bytes);
    let official = test_pubkey();

    let p = super::inspect_package_bytes(&bytes, Some(&sig), &official, &trusted_list(&pubkey_b64))
        .expect("preview");
    assert_eq!(p.sig_state, "trusted");
    assert!(p.trusted && !p.official);
    assert!(!p.author_fingerprint.is_empty());
    assert_eq!(p.sha256.len(), 64, "SHA-256 hex 全长");
    assert_eq!(p.name, "acme");
    assert_eq!(p.version, "1.0.0");
    assert_eq!(p.author, "acme");

    // 无签名预览：unsigned 档，不拒绝。
    let p = super::inspect_package_bytes(&bytes, None, &official, &[]).expect("unsigned preview");
    assert_eq!(p.sig_state, "unsigned");
    assert!(!p.trusted && !p.official);
}

#[tokio::test]
async fn digest_mismatch_rejects_install() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    // 先按包内容算「检查页展示」的摘要，再改写文件模拟检查后被替换。
    let dir = write_package(&tmp.path().join("acme"), &non_official_package("acme", &["acme/glm"]), false);
    let path = dir.join(aidog_plugin::PACKAGE_FILE);
    let original = std::fs::read(&path).unwrap();
    let preview_sha = {
        let bytes = original.clone();
        use sha2::{Digest, Sha256};
        Sha256::digest(&bytes).iter().map(|b| format!("{b:02x}")).collect::<String>()
    };
    std::fs::write(&path, r#"{"tampered":true}"#).expect("tamper");

    let official = test_pubkey();
    let err = install_package_from_dir(&db, &dir, &official, &[], &[], Some(&preview_sha))
        .await
        .expect_err("摘要变化必须拒绝安装");
    assert!(err.contains("摘要变化"), "{err}");
    // 摘要一致（含未传 = 直装路径豁免，命令层恒传）→ 正常安装。
    std::fs::write(&path, &original).expect("restore");
    install_package_from_dir(&db, &dir, &official, &[], &[], Some(&preview_sha))
        .await
        .expect("摘要一致可安装");
}
