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
async fn wasm_install_persists_verified_module() {
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let source = tmp.path().join("source");
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut pkg = non_official_package("sample", &["sample/demo"]);
    pkg["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    pkg["entries"][0]["exports"] = serde_json::json!(["run"]);
    let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
        let supported = *operation == "convert_request" && *format == "default";
        serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("run")} else {None}})
    })).collect();
    pkg["entries"][0]["contract"] = serde_json::json!(contract);
    write_package(&source, &pkg, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    assert_eq!(std::fs::read(root.join("platform/sample/1.0.0/adapter.wasm")).unwrap(), module);
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap().len(), 1);
    let limits = aidog_plugin::RuntimeLimits { memory_bytes: 65536, timeout: std::time::Duration::from_secs(1) };
    let input = serde_json::json!({"message":"hello"});
    assert_eq!(super::adapt_installed_at((&db, &root), "sample/demo", "default/0", "convert_request", "default", &input, limits).await.unwrap(), Some(input.clone()));
    let tight = aidog_plugin::RuntimeLimits { memory_bytes: 32768, ..limits };
    assert_eq!(super::adapt_installed_at((&db, &root), "sample/demo", "default/0", "convert_request", "default", &input, tight).await.unwrap_err(), super::AdapterCallError::Adapt(aidog_plugin::AdaptError::ResourceLimit));
    assert!(matches!(super::adapt_installed_at((&db, &root), "sample/demo", "default/0", "convert_response", "default", &input, limits).await, Err(super::AdapterCallError::Adapt(aidog_plugin::AdaptError::Unsupported(_)))));
    pkg["version"] = serde_json::json!("2.0.0");
    pkg["entries"][0]["wasm"]["interface_version"] = serde_json::json!("2");
    write_package(&source, &pkg, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
    pkg["entries"][0]["wasm"]["interface_version"] = serde_json::json!("1");
    pkg["entries"][0]["exports"] = serde_json::json!(["missing"]);
    let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
        let supported = *operation == "convert_request" && *format == "default";
        serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("missing")} else {None}})
    })).collect();
    pkg["entries"][0]["contract"] = serde_json::json!(contract);
    write_package(&source, &pkg, false);
    let error = super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap_err();
    assert!(error.contains("missing function export"), "{error}");
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
}

#[tokio::test]
async fn same_version_cannot_change_between_wasm_and_declarative() {
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let source = tmp.path().join("source");
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut plain = non_official_package("sample", &["sample/demo"]);
    let mut wasm = plain.clone();
    wasm["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    write_package(&source, &plain, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    write_package(&source, &wasm, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    plain["version"] = serde_json::json!("2.0.0");
    wasm["version"] = serde_json::json!("2.0.0");
    write_package(&source, &wasm, false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    write_package(&source, &plain, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
}

#[tokio::test]
async fn wasm_db_failure_preserves_prior_version_and_retry_succeeds() {
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let source = tmp.path().join("source");
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut pkg = non_official_package("sample", &["sample/demo"]);
    pkg["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    write_package(&source, &pkg, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    pkg["version"] = serde_json::json!("2.0.0");
    write_package(&source, &pkg, false);
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute_batch("CREATE TRIGGER fail_plugin BEFORE UPDATE ON plugin_package BEGIN SELECT RAISE(ABORT, 'test failure'); END;")) .await.unwrap();
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute_batch("DROP TRIGGER fail_plugin;")) .await.unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "2.0.0");
}

#[test]
fn publish_wasm_version_is_idempotent_for_same_content() {
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().to_path_buf();
    let module = std::collections::BTreeMap::from([("adapter.wasm".to_string(), vec![0,97,115,109,1,0,0,0])]);
    std::thread::scope(|scope| {
        let a = scope.spawn(|| super::publish_wasm_version(&root, "sample", "1.0.0", b"{}", None, &module));
        let b = scope.spawn(|| super::publish_wasm_version(&root, "sample", "1.0.0", b"{}", None, &module));
        a.join().unwrap().unwrap();
        b.join().unwrap().unwrap();
    });
    assert!(super::publish_wasm_version(&root, "sample", "1.0.0", b"different", None, &module).is_err());
    assert_eq!(std::fs::read(root.join("platform/sample/1.0.0/package.json")).unwrap(), b"{}");
}

#[tokio::test]
async fn signed_wasm_digest_rejects_changed_module() {
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let source = tmp.path().join("source");
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut pkg = non_official_package("sample", &["sample/demo"]);
    pkg["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    write_package(&source, &pkg, true);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    pkg["version"] = serde_json::json!("2.0.0");
    write_package(&source, &pkg, true);
    std::fs::write(source.join("adapter.wasm"), [0u8; 8]).unwrap();
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap_err().contains("SHA-256"));
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
    assert!(!root.join("platform/sample/2.0.0").exists());
}

// ── 验收 1：智谱 fixture 安装 + 各配置分别归属 ──

#[tokio::test]
async fn zhipu_fixture_installs_and_separates_per_platform_config() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("zhipu"), &zhipu_package("1.0.0", 1.0), true);

    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &["glm".to_string(), "glm_coding".to_string()])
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
    install_package_from_dir(&db, &dir, &test_pubkey(), &[]).await.expect("install");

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
    install_package_from_dir(&db, &dir2, &test_pubkey(), &[]).await.expect("install pk");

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
    let err = install_package_from_dir(&db, &dir, &test_pubkey(), &[])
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
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[]).await.expect("install");
    assert!(!report.official);
    assert_eq!(report.platforms, vec!["acme/models"]);
}

#[tokio::test]
async fn tampered_signature_rejected() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("evil"), &non_official_package("evil", &["evil/x"]), true);
    // 改内容后原签名失效 → 拒绝。
    let pkg_path = dir.join(aidog_plugin::PACKAGE_FILE);
    let mut pkg: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(&pkg_path).unwrap()).unwrap();
    pkg["description"] = serde_json::json!("tampered");
    std::fs::write(&pkg_path, serde_json::to_string_pretty(&pkg).unwrap()).unwrap();
    let err = install_package_from_dir(&db, &dir, &test_pubkey(), &[]).await.expect_err("tamper");
    assert!(err.contains("验签失败"), "{err}");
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
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[]).await.expect("install");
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
    let err = install_package_from_dir(&db, &dir, &test_pubkey(), &[]).await.expect_err("dup code");
    assert!(err.contains("duplicate platform code"), "{err}");
    assert!(package_summaries(&db).await.expect("list").is_empty(), "原列表不变");
}

#[tokio::test]
async fn cross_package_code_conflict_rejected() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let d1 = write_package(&tmp.path().join("acme"), &non_official_package("acme", &["acme/x"]), false);
    install_package_from_dir(&db, &d1, &test_pubkey(), &[]).await.expect("first");
    // 跨包冲突走官方包（前缀规则先于冲突检查，非官方包同 code 会先被前缀规则拦）。
    let mut pkg2 = zhipu_package("1.0.0", 1.0);
    pkg2["id"] = serde_json::json!("other");
    pkg2["entries"][0]["code"] = serde_json::json!("acme/x");
    let d2 = write_package(&tmp.path().join("other"), &pkg2, true);
    let err = install_package_from_dir(&db, &d2, &test_pubkey(), &["glm".to_string(), "glm_coding".to_string()])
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
    let err = install_package_from_dir(&db, &dir.clone(), &test_pubkey(), &[])
        .await
        .expect_err("unconfirmed override");
    assert!(err.contains("覆盖内置条目") && err.contains("glm"), "{err}");
    assert!(package_summaries(&db).await.expect("list").is_empty());
    // 逐项确认后激活成功。
    install_package_from_dir(&db, &dir, &test_pubkey(), &["glm".to_string(), "glm_coding".to_string()])
        .await
        .expect("confirmed override installs");
    assert_eq!(package_summaries(&db).await.expect("list").len(), 1);
}

#[tokio::test]
async fn upgrade_applies_new_defaults_and_keeps_user_rows() {
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let v1 = write_package(&tmp.path().join("v1"), &zhipu_package("1.0.0", 1.0), true);
    install_package_from_dir(&db, &v1, &test_pubkey(), &["glm".to_string(), "glm_coding".to_string()])
        .await
        .expect("v1");

    // 用户覆盖：用户 platform 行引用 glm（安装路径不写 platform 表，天然保留）。
    let user_before = count_user_platform_rows(&db).await;

    let v2 = write_package(&tmp.path().join("v2"), &zhipu_package("1.1.0", 2.5), true);
    let report = install_package_from_dir(&db, &v2, &test_pubkey(), &["glm".to_string(), "glm_coding".to_string()])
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
    install_package_from_dir(&db, &v1, &test_pubkey(), &[]).await.unwrap();
    let before = aidog_db::plugin_entries_of(&db, "acme".into()).await.unwrap();
    let mut update = non_official_package("acme", &["acme/a", "acme/b"]);
    update["version"] = serde_json::json!("2.0.0");
    update["entries"][1]["contract"] = serde_json::json!([]);
    let v2 = write_package(&tmp.path().join("v2"), &update, false);
    let error = install_package_from_dir(&db, &v2, &test_pubkey(), &[]).await.unwrap_err();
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
    install_package_from_dir(&db, &dir, &test_pubkey(), &[]).await.expect("contract entry installs");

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
    let error = install_package_from_dir(&db, &dir2, &test_pubkey(), &[]).await.unwrap_err();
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
    let error = install_package_from_dir(&db, &dir3, &test_pubkey(), &[]).await.unwrap_err();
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
    install_package_from_dir(&db, &dir, &test_pubkey(), &["glm".to_string(), "glm_coding".to_string()])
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

