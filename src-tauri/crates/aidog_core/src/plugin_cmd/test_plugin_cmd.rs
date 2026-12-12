//! 插件包安装端到端测试（#259 验收标准逐条对应）。
//!
//! fixture 在测试内构造（tempdir）：包目录 = package.json + 可选 package.sig；
//! 测试签名用 ed25519-dalek 构造 minisign 形态（信任锚 = 测试公钥，与官方路径同码）。

use super::{install_package_from_dir, install_package_with_root, package_summaries};
use aidog_db::test_support::{test_db, HomeGuard};
use aidog_plugin::pubkey_from_b64;
use ed25519_dalek::{Signer, SigningKey};
use minisign_verify::PublicKey;
use std::path::Path;

pub(super) fn b64(data: &[u8]) -> String {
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

pub(super) fn test_pubkey() -> PublicKey {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&[0xABu8; 8]);
    blob.extend_from_slice(&signing.verifying_key().to_bytes());
    pubkey_from_b64(&b64(format!("untrusted comment: test\n{}\n", b64(&blob)).as_bytes()))
        .expect("test pubkey decodes")
}

/// minisign 签名文件文本（Ed + keynum + sig；global sig 覆盖 sig || trusted comment）。
pub(super) fn sign_manifest(msg: &[u8]) -> String {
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

/// CATALOG_TEST_CONFIG 用的官方公钥文本（test_pubkey 同钥的 b64 全文）。
pub(super) fn official_test_key_b64() -> String {
    let signing = SigningKey::from_bytes(&[7u8; 32]);
    let mut blob = Vec::new();
    blob.extend_from_slice(b"Ed");
    blob.extend_from_slice(&[0xABu8; 8]);
    blob.extend_from_slice(&signing.verifying_key().to_bytes());
    b64(format!("untrusted comment: test\n{}\n", b64(&blob)).as_bytes())
}

/// 官方包文案需 8 种语言齐全（D6b）。
fn all_locales(text: &str) -> serde_json::Value {
    aidog_plugin::LOCALES.iter().map(|c| (c.to_string(), serde_json::json!(text))).collect::<serde_json::Map<_, _>>().into()
}

/// 官方形态供应商包 fixture（codes 取仍在编译期 registry 的 novita / cline；novita 无限频与高峰策略
/// —— 验证「缺省策略不凭空生成」）。
fn vendor_package(version: &str, price: f64) -> serde_json::Value {
    serde_json::json!({
        "id": "acme",
        "name": all_locales("acme"),
        "version": version,
        "author": all_locales("acme"),
        "description": all_locales("vendor bundle: novita + cline"),
        "engines": { "aidog": ">=0.1.0" },
        "permissions": [],
        "entries": [
            {
                "id": "novita", "kind": "platform", "version": "1.0.0", "code": "novita",
                "preset": {
                    "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://fixture.vendor.example/api/paas/v4" }] },
                    "models": { "default": { "default": ["kimi-k3"] } },
                    "model_list": { "default": ["kimi-k3"] },
                    "name": { "zh-Hans": "供应商", "en-US": "Vendor" }
                },
                "models": [
                    { "model_id": "kimi-k3", "display_name": "GLM-4.6", "canonical_model": "kimi-k3",
                      "family": "novita", "supported_protocols": ["openai"],
                      "price": { "input": price, "output": 2.0 } }
                ]
            },
            {
                "id": "cline", "kind": "platform", "version": "1.0.0", "code": "cline",
                "preset": {
                    "endpoints": { "default": [{ "protocol": "openai", "base_url": "https://fixture.vendor.example/coding/v4", "coding_plan": true }] },
                    "models": { "default": { "default": ["kimi-k3"] } },
                    "model_list": { "default": ["kimi-k3"] },
                    "name": { "zh-Hans": "供应商编码套餐", "en-US": "Vendor Coding" },
                    "rate_limit_policies": [
                        { "id": "v0", "label": "V0", "source_url": "https://example.invalid",
                          "rules": [ { "models": ["kimi-k3"], "concurrency": 10 } ] }
                    ],
                    "peak": [ { "start_hour": 14, "end_hour": 18, "multiplier": 3, "timezone": "Asia/Shanghai" } ]
                },
                "models": [
                    { "model_id": "kimi-k3", "display_name": "GLM-4.6", "canonical_model": "kimi-k3",
                      "family": "novita", "supported_protocols": ["openai"],
                      "price": { "input": 0.5, "output": 1.0 } }
                ]
            }
        ]
    })
}

/// 写包目录：package.json（+ 可选签名）。
pub(super) fn write_package(dir: &Path, pkg: &serde_json::Value, sign: bool) -> std::path::PathBuf {
    let text = serde_json::to_string_pretty(pkg).expect("pkg json");
    std::fs::create_dir_all(dir).expect("mkdir");
    std::fs::write(dir.join(aidog_plugin::PACKAGE_FILE), &text).expect("write pkg");
    if sign {
        std::fs::write(dir.join(aidog_plugin::PACKAGE_SIG_FILE), sign_manifest(text.as_bytes()))
            .expect("write sig");
    }
    dir.to_path_buf()
}

pub(super) fn non_official_package(id: &str, codes: &[&str]) -> serde_json::Value {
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
        "id": id, "name": all_locales(id), "version": "1.0.0", "author": all_locales("acme"), "description": all_locales("acme 包"),
        "engines": { "aidog": ">=0.1.0" }, "permissions": [], "entries": entries
    })
}

#[tokio::test]
async fn catalog_wasm_download_validates_hash_before_install() {
    use sha2::{Digest, Sha256};
    let _home = HomeGuard::new();
    let db = test_db().await;
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let mut pkg = non_official_package("sample", &["sample/demo"]);
    pkg["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":Sha256::digest(module).iter().map(|byte| format!("{byte:02x}")).collect::<String>()});
    pkg["entries"][0]["exports"] = serde_json::json!(["run"]);
    let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
        let supported = *operation == "convert_request" && *format == "default";
        serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("run")} else {None}})
    })).collect();
    pkg["entries"][0]["contract"] = serde_json::json!(contract);
    let body = serde_json::to_vec(&pkg).unwrap();
    let signature = sign_manifest(&body);
    let entry = super::catalog::CatalogEntry { id: "sample".into(), version: "1.0.0".into(), url: "pkg/package.json".into(), signature_url: "pkg/package.sig".into(), sha256: Sha256::digest(&body).iter().map(|byte| format!("{byte:02x}")).collect() };
    pkg["version"] = serde_json::json!("2.0.0");
    let next_body = serde_json::to_vec(&pkg).unwrap();
    let next_signature = sign_manifest(&next_body);
    let next = super::catalog::CatalogEntry { id: "sample".into(), version: "2.0.0".into(), url: "next/package.json".into(), signature_url: "next/package.sig".into(), sha256: Sha256::digest(&next_body).iter().map(|byte| format!("{byte:02x}")).collect() };
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}/index.json", listener.local_addr().unwrap());
    let valid = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false));
    let served_valid = valid.clone();
    let next_valid = valid.clone();
    let app = axum::Router::new()
        .route("/pkg/package.json", axum::routing::get(move || async move { body }))
        .route("/pkg/package.sig", axum::routing::get(move || async move { signature }))
        .route("/pkg/adapter.wasm", axum::routing::get(move || async move {
            if served_valid.load(std::sync::atomic::Ordering::SeqCst) { module } else { b"bad" }
        }))
        .route("/next/package.json", axum::routing::get(move || async move { next_body }))
        .route("/next/package.sig", axum::routing::get(move || async move { next_signature }))
        .route("/next/adapter.wasm", axum::routing::get(move || async move {
            if next_valid.load(std::sync::atomic::Ordering::SeqCst) { module } else { b"bad" }
        }));
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    assert!(super::catalog::install(&db, &base, &entry, &test_pubkey(), &[]).await.unwrap_err().contains("WASM SHA-256"));
    assert!(aidog_db::get_plugin_package(&db, "sample".into()).await.unwrap().is_none());
    valid.store(true, std::sync::atomic::Ordering::SeqCst);
    super::catalog::install(&db, &base, &entry, &test_pubkey(), &[]).await.unwrap();
    assert_eq!(aidog_db::get_plugin_package(&db, "sample".into()).await.unwrap().unwrap().version, "1.0.0");
    valid.store(false, std::sync::atomic::Ordering::SeqCst);
    assert!(super::catalog::update(&db, &base, &next, &test_pubkey(), &[]).await.unwrap_err().contains("WASM SHA-256"));
    assert_eq!(aidog_db::get_plugin_package(&db, "sample".into()).await.unwrap().unwrap().version, "1.0.0");
    let root = crate::shared::aidog_data_dir().unwrap().join("plugins");
    assert_eq!(std::fs::read(root.join("platform/sample/1.0.0/adapter.wasm")).unwrap(), module);
    let limits = aidog_plugin::RuntimeLimits { memory_bytes: 65536, timeout: std::time::Duration::from_secs(1) };
    let input = serde_json::json!({"message":"still works"});
    assert_eq!(super::adapt_installed_at((&db, &root), "sample/demo", "default/0", "convert_request", "default", &input, limits).await.unwrap(), Some(input));
    valid.store(true, std::sync::atomic::Ordering::SeqCst);
    super::catalog::update(&db, &base, &next, &test_pubkey(), &[]).await.unwrap();
    assert_eq!(aidog_db::get_plugin_package(&db, "sample".into()).await.unwrap().unwrap().version, "2.0.0");
    assert_eq!(std::fs::read(root.join("platform/sample/2.0.0/adapter.wasm")).unwrap(), module);
    server.abort();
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
    // 拒装零残留：声明式 1.0.0 的版本目录只有清单快照，未被 WASM 安装追加文件。
    assert!(!root.join("platform/sample/1.0.0/adapter.wasm").exists());
    // 合法重试（同版同内容声明式）不受拒装影响。
    write_package(&source, &plain, false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    plain["version"] = serde_json::json!("2.0.0");
    wasm["version"] = serde_json::json!("2.0.0");
    write_package(&source, &wasm, false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    write_package(&source, &plain, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    // 历史形态保护：2.0.0 曾是 WASM 包，切回声明式拒后再次尝试声明式仍拒（记录不被覆盖）。
    write_package(&source, &wasm, false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    wasm["entries"][0]["wasm"]["sha256"] = serde_json::json!("00".repeat(32));
    write_package(&source, &wasm, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "2.0.0");
}

#[tokio::test]
async fn same_version_wasm_content_change_rejected_even_after_version_switch() {
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let source = tmp.path().join("source");
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    // 换内容用例：合法 wasm（原模块追加 custom section，导出不变），sha 随之变化。
    let mut module2 = module.to_vec();
    module2.extend_from_slice(&[0, 2, 1, 120]);
    let digest2: String = Sha256::digest(&module2).iter().map(|x| format!("{x:02x}")).collect();
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut a = non_official_package("sample", &["sample/demo"]);
    a["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    let mut exports = serde_json::Map::new();
    exports.insert("exports".into(), serde_json::json!(["run"]));
    let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
        let supported = *operation == "convert_request" && *format == "default";
        serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("run")} else {None}})
    })).collect();
    a["entries"][0]["contract"] = serde_json::json!(contract);
    a["entries"][0].as_object_mut().unwrap().extend(exports.clone());
    write_package(&source, &a, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    let in_flight = super::PinnedPluginEntry::read(&db, "sample/demo").await.unwrap().unwrap();
    // A → B：升级到 2.0.0（声明式，无 WASM）。
    let mut b = a.clone();
    b["version"] = serde_json::json!("2.0.0");
    b["entries"][0].as_object_mut().unwrap().remove("wasm");
    b["entries"][0].as_object_mut().unwrap().remove("contract");
    b["entries"][0].as_object_mut().unwrap().remove("exports");
    write_package(&source, &b, false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    let latest = super::PinnedPluginEntry::read(&db, "sample/demo").await.unwrap().unwrap();
    assert!(latest.entry().wasm.is_none());
    assert!(in_flight.entry().wasm.is_some());
    let adapter = super::InstalledAdapter::load(
        &root, &in_flight.manifest, in_flight.entry(), super::chat_limits(),
    ).unwrap().unwrap();
    assert_eq!(adapter.package_id, "sample");
    // B → A：回到同 id、同版本 1.0.0，但换模块内容 → 拒（目录记录不被绕过）。
    a["entries"][0]["wasm"]["sha256"] = serde_json::json!(digest2);
    write_package(&source, &a, false);
    std::fs::write(source.join("adapter.wasm"), &module2).unwrap();
    let error = super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap_err();
    assert!(error.contains("不一致"), "{error}");
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "2.0.0");
    // 声明式方向同受目录历史保护：1.0.0 已是 WASM 形态，声明式同版拒。
    let mut plain_a = a.clone();
    for key in ["wasm", "contract", "exports"] {
        plain_a["entries"][0].as_object_mut().unwrap().remove(key);
    }
    write_package(&source, &plain_a, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    // A → A'：同版本 1.0.0、同内容（sha 对齐原 A）→ 允许（幂等重装）。
    a["entries"][0]["wasm"]["sha256"] = serde_json::json!(digest);
    write_package(&source, &a, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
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
    // 部分失败恢复：本次新建的 2.0.0 目录随事务失败回滚，重试不被残留阻挡。
    assert!(!root.join("platform/sample/2.0.0").exists(), "failed install must roll back its newly published dir");
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute_batch("DROP TRIGGER fail_plugin;")) .await.unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "2.0.0");
    // 已提交版本目录不因事务失败被删：1.0.0 记录在触发器失败的同版重装下保留。
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute_batch("CREATE TRIGGER fail_plugin BEFORE UPDATE ON plugin_package BEGIN SELECT RAISE(ABORT, 'test failure'); END;")) .await.unwrap();
    pkg["version"] = serde_json::json!("1.0.0");
    write_package(&source, &pkg, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    assert!(root.join("platform/sample/1.0.0/adapter.wasm").exists(), "pre-existing committed version dir must survive failed install");
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute_batch("DROP TRIGGER fail_plugin;")) .await.unwrap();
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "2.0.0");
}

#[tokio::test]
async fn declarative_version_history_blocks_later_same_version_content() {
    // D→W→D 方向：声明式 1.0.0 → 升级 WASM 2.0.0 → 换内容的声明式 1.0.0 拒、
    // WASM 1.0.0 拒；原始声明式 1.0.0 幂等重装通过。
    use sha2::Digest;
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let source = tmp.path().join("source");
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let digest: String = sha2::Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut plain = non_official_package("sample", &["sample/demo"]);
    plain["version"] = serde_json::json!("1.0.0");
    write_package(&source, &plain, false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    let mut wasm = plain.clone();
    wasm["version"] = serde_json::json!("2.0.0");
    wasm["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
        let supported = *operation == "convert_request" && *format == "default";
        serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("run")} else {None}})
    })).collect();
    wasm["entries"][0]["contract"] = serde_json::json!(contract);
    wasm["entries"][0]["exports"] = serde_json::json!(["run"]);
    write_package(&source, &wasm, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    // 换内容的声明式 1.0.0 → 目录历史拒（DB 行已是 2.0.0，兜底来自目录）。
    plain["entries"][0]["models"][0]["price"]["input"] = serde_json::json!(9.0);
    write_package(&source, &plain, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    // WASM 1.0.0 → 目录历史（声明式清单，无 adapter.wasm）拒。
    let mut wasm1 = wasm.clone();
    wasm1["version"] = serde_json::json!("1.0.0");
    write_package(&source, &wasm1, false);
    assert!(super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.is_err());
    assert!(!root.join("platform/sample/1.0.0/adapter.wasm").exists());
    // 原始声明式 1.0.0 幂等重装通过。
    write_package(&source, &non_official_package("sample", &["sample/demo"]), false);
    super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root).await.unwrap();
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
}

#[tokio::test]
async fn concurrent_same_version_installs_serialize_consistently() {
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let root = tmp.path().join("plugins");
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    // 内容 B：合法 wasm（原模块追加 custom section，导出不变），字节与 A 不同。
    let mut other = module.to_vec();
    other.extend_from_slice(&[0, 2, 1, 120]);
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let make = |sha: &str, use_other: bool, dir: &Path| {
        let mut pkg = non_official_package("sample", &["sample/demo"]);
        pkg["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":sha});
        let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
            let supported = *operation == "convert_request" && *format == "default";
            serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("run")} else {None}})
        })).collect();
        pkg["entries"][0]["contract"] = serde_json::json!(contract);
        pkg["entries"][0]["exports"] = serde_json::json!(["run"]);
        std::fs::create_dir_all(dir).unwrap();
        std::fs::write(dir.join(aidog_plugin::PACKAGE_FILE), serde_json::to_string_pretty(&pkg).unwrap()).unwrap();
        std::fs::write(dir.join("adapter.wasm"), if use_other { other.as_slice() } else { module }).unwrap();
    };
    let source_a = tmp.path().join("source-a");
    let source_b = tmp.path().join("source-b");
    make(&digest, false, &source_a);
    let other_sha: String = Sha256::digest(&other).iter().map(|b| format!("{b:02x}")).collect();
    make(&other_sha, true, &source_b);
    // 并发同版不同内容：互斥串行下先者赢、后者拒，目录与 DB 一致。
    let key_a = test_pubkey();
    let key_b = test_pubkey();
    let (r1, r2) = tokio::join!(
        super::install_package_with_root(&db, &source_a, &key_a, &[], &root),
        super::install_package_with_root(&db, &source_b, &key_b, &[], &root),
    );
    let (winner_source, loser_error) = match (r1, r2) {
        (Ok(_), Err(e)) => ("a", e),
        (Err(e), Ok(_)) => ("b", e),
        _ => panic!("expected exactly one concurrent install to win"),
    };
    assert!(loser_error.contains("不一致") || loser_error.contains("same version"), "{loser_error}");
    let dir_manifest = std::fs::read(root.join("platform/sample/1.0.0/package.json")).unwrap();
    let db_row = &aidog_db::list_plugin_packages(&db).await.unwrap()[0];
    assert_eq!(dir_manifest, source_join_bytes(if winner_source == "a" { &source_a } else { &source_b }));
    assert_eq!(db_row.manifest_json.as_bytes(), source_join_bytes(if winner_source == "a" { &source_a } else { &source_b }));
    // 并发同版同内容：两者都成功（第二个幂等命中）。
    let key_c = test_pubkey();
    let key_d = test_pubkey();
    let (r1, r2) = tokio::join!(
        super::install_package_with_root(&db, &source_a, &key_c, &[], &root),
        super::install_package_with_root(&db, &source_a, &key_d, &[], &root),
    );
    r1.unwrap(); r2.unwrap();
}

fn source_join_bytes(dir: &Path) -> Vec<u8> {
    std::fs::read(dir.join(aidog_plugin::PACKAGE_FILE)).unwrap()
}

#[test]
fn publish_package_version_is_idempotent_for_same_content() {
    let tmp = tempfile::tempdir().unwrap();
    let root = tmp.path().join("platform");
    let module = std::collections::BTreeMap::from([("adapter.wasm".to_string(), vec![0,97,115,109,1,0,0,0])]);
    std::thread::scope(|scope| {
        let a = scope.spawn(|| super::publish_package_version(&root, "sample", "1.0.0", b"{}", None, &module));
        let b = scope.spawn(|| super::publish_package_version(&root, "sample", "1.0.0", b"{}", None, &module));
        a.join().unwrap().unwrap();
        b.join().unwrap().unwrap();
    });
    assert!(super::publish_package_version(&root, "sample", "1.0.0", b"different", None, &module).is_err());
    assert_eq!(std::fs::read(root.join("sample/1.0.0/package.json")).unwrap(), b"{}");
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

#[tokio::test]
async fn catalog_bytes_path_precheck_blocks_wasm_version_overwrite() {
    // catalog 安装走 bytes 入口（source_dir=None）：WASM 版本 1.0.0 已由本地管线
    // 安装后，catalog 同版声明式清单被前置检查拒（不可变历史不被 catalog 覆盖）；
    // catalog 清单自带 WASM 条目直接拒。
    use sha2::{Digest, Sha256};
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let root = tmp.path().join("plugins");
    let source = tmp.path().join("source");
    let key = test_pubkey();
    let module: &[u8] = &[0,97,115,109,1,0,0,0,1,12,2,96,1,127,1,127,96,2,127,127,1,126,3,3,2,0,1,5,3,1,0,1,7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,10,12,2,4,0,65,0,11,5,0,32,1,173,11];
    let digest: String = Sha256::digest(module).iter().map(|b| format!("{b:02x}")).collect();
    let mut pkg = non_official_package("sample", &["sample/demo"]);
    pkg["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"1", "sha256":digest});
    let contract: Vec<_> = aidog_plugin::OPERATIONS.iter().flat_map(|operation| aidog_plugin::CLIENT_FORMATS.iter().map(move |format| {
        let supported = *operation == "convert_request" && *format == "default";
        serde_json::json!({"endpoint":"default/0", "operation":operation, "client_format":format, "state":if supported {"supported"} else {"unsupported"}, "binding":if supported {Some("run")} else {None}})
    })).collect();
    pkg["entries"][0]["contract"] = serde_json::json!(contract);
    pkg["entries"][0]["exports"] = serde_json::json!(["run"]);
    write_package(&source, &pkg, false);
    std::fs::write(source.join("adapter.wasm"), module).unwrap();
    super::install_package_with_root(&db, &source, &key, &[], &root).await.unwrap();

    // catalog：同 id 同版 1.0.0 的声明式清单（无 WASM）→ 前置检查拒。
    let mut plain = non_official_package("sample", &["sample/demo"]);
    plain["entries"][0]["models"][0]["price"]["input"] = serde_json::json!(9.0);
    let plain_bytes = serde_json::to_vec(&plain).unwrap();
    let error = super::install_package_bytes(&db, &root, None, &plain_bytes, None, &key, &[], &[], None, None, "official_catalog").await.unwrap_err();
    assert!(error.contains("同版本"), "{error}");
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
    assert!(root.join("platform/sample/1.0.0/adapter.wasm").exists(), "wasm version dir untouched");

    // catalog 清单自带 WASM 条目 → 无 source_dir，拒。
    let wasm_bytes = serde_json::to_vec(&pkg).unwrap();
    let error = super::install_package_bytes(&db, &root, None, &wasm_bytes, None, &key, &[], &[], None, None, "official_catalog").await.unwrap_err();
    assert!(error.contains("WASM"), "{error}");
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "1.0.0");
}

#[tokio::test]
async fn catalog_update_requires_catalog_source_and_newer_signed_version() {
    use sha2::{Digest, Sha256};
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let first = non_official_package("acme", &["acme/a"]);
    let first_dir = write_package(&tmp.path().join("v1"), &first, true);
    install_package_from_dir(&db, &first_dir, &test_pubkey(), &[], &[], None).await.unwrap();
    let mut second = first;
    second["version"] = serde_json::json!("2.0.0");
    let body = serde_json::to_vec(&second).unwrap();
    let signature = sign_manifest(&body);
    let entry = super::catalog::CatalogEntry {
        id: "acme".into(), version: "2.0.0".into(), url: "package".into(), signature_url: "signature".into(),
        sha256: Sha256::digest(&body).iter().map(|byte| format!("{byte:02x}")).collect(),
    };
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}/catalog", listener.local_addr().unwrap());
    let app = axum::Router::new()
        .route("/package", axum::routing::get(move || async move { body }))
        .route("/signature", axum::routing::get(move || async move { signature }));
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    assert!(super::catalog::update(&db, &base, &entry, &test_pubkey(), &[]).await.unwrap_err().contains("official catalog"));
    aidog_db::uninstall_plugin_package(&db, "acme".into()).await.unwrap();
    // Reinstall through the database fixture with an explicit catalog origin.
    let original = aidog_db::PluginPackageRow {
        id: "acme".into(), version: "1.0.0".into(), official: true, trusted_author_fp: String::new(),
        enabled: true, manifest_json: serde_json::to_string(&second).unwrap(), installed_at: 0, updated_at: 0,
        install_source: "sideload".into(),
    };
    aidog_db::install_plugin_package_with_source(&db, aidog_db::PluginPackageInstall {
        package: original, entries: vec![], presets: vec![], models: vec![],
    }, "official_catalog").await.unwrap();
    let mut bad = entry.clone();
    bad.sha256 = "0".into();
    assert!(super::catalog::update(&db, &base, &bad, &test_pubkey(), &[]).await.is_err());
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "1.0.0");
    super::catalog::update(&db, &base, &entry, &test_pubkey(), &[]).await.unwrap();
    assert_eq!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap().version, "2.0.0");
    server.abort();
}

#[tokio::test]
async fn catalog_local_source_checks_integrity_signature_and_version() {
    use sha2::{Digest, Sha256};
    // catalog 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let body = serde_json::to_vec(&non_official_package("acme", &["acme/a"])).unwrap();
    let signature = sign_manifest(&body);
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let base = format!("http://{}", listener.local_addr().unwrap());
    let entry = serde_json::json!({"id":"acme", "version":"1.0.0", "url":"package",
        "signature_url":"signature", "sha256":Sha256::digest(&body).iter().map(|byte| format!("{byte:02x}")).collect::<String>()});
    let catalog = serde_json::to_string(&vec![entry]).unwrap();
    let history_body = body.clone();
    let history_signature = signature.clone();
    let history_valid = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false));
    let served_history_valid = history_valid.clone();
    let requests = std::sync::Arc::new(std::sync::atomic::AtomicUsize::new(0));
    let package_requests = requests.clone();
    let router = axum::Router::new()
        .route("/catalog", axum::routing::get(move || async move { catalog }))
        .route("/package", axum::routing::get(move || async move { package_requests.fetch_add(1, std::sync::atomic::Ordering::SeqCst); body }))
        .route("/redirect", axum::routing::get(|| async { axum::response::Redirect::temporary("/package") }))
        .route("/signature", axum::routing::get(move || async move { signature }))
        .route("/packages/acme/1.0.0/package.json", axum::routing::get(move || async move { history_body }))
        .route("/packages/acme/1.0.0/package.sig", axum::routing::get(move || async move {
            if served_history_valid.load(std::sync::atomic::Ordering::SeqCst) { history_signature } else { "bad".into() }
        }))
        .route("/bad-signature", axum::routing::get(|| async { "bad" }));
    let server = tokio::spawn(async move { axum::serve(listener, router).await.unwrap() });
    let mut entries = super::catalog::list(&db, &format!("{base}/catalog")).await.unwrap();
    assert_eq!(entries.len(), 1);
    let entry = entries.pop().unwrap();
    assert!(super::catalog::preview(&db, &format!("{base}/catalog"), &entry, &test_pubkey()).await.unwrap().is_empty());
    assert!(super::catalog::update(&db, &format!("{base}/catalog"), &entry, &test_pubkey(), &[]).await.is_err());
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
    assert_eq!(aidog_db::plugin_package_install_source(&db, entry.id.clone()).await.unwrap().as_deref(), Some("official_catalog"));
    assert!(super::catalog::update(&db, &format!("{base}/catalog"), &entry, &test_pubkey(), &[]).await.unwrap_err().contains("newer"));
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute("UPDATE plugin_package SET install_source='sideload' WHERE id='acme'", [])).await.unwrap();
    assert!(super::catalog::adopt(&db, &format!("{base}/catalog"), &entry, &test_pubkey()).await.is_err());
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute("UPDATE plugin_package SET install_source='unknown' WHERE id='acme'", [])).await.unwrap();
    let before_adopt = aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap();
    let saved_manifest = before_adopt.manifest_json.clone();
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute("UPDATE plugin_package SET manifest_json='{}' WHERE id='acme'", [])).await.unwrap();
    assert!(super::catalog::adopt(&db, &format!("{base}/catalog"), &entry, &test_pubkey()).await.is_err());
    db.call_traced(None, std::panic::Location::caller(), move |conn| conn.execute("UPDATE plugin_package SET manifest_json=?1 WHERE id='acme'", [saved_manifest])).await.unwrap();
    super::catalog::adopt(&db, &format!("{base}/catalog"), &entry, &test_pubkey()).await.unwrap();
    let after_adopt = aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap();
    assert_eq!(before_adopt.manifest_json, after_adopt.manifest_json);
    assert_eq!(aidog_db::plugin_package_install_source(&db, "acme".into()).await.unwrap().as_deref(), Some("official_catalog"));
    db.call_traced(None, std::panic::Location::caller(), |conn| conn.execute("UPDATE plugin_package SET install_source='unknown' WHERE id='acme'", [])).await.unwrap();
    let mut latest = entry.clone();
    latest.version = "2.0.0".into();
    assert!(super::catalog::adopt(&db, &format!("{base}/missing/catalog"), &latest, &test_pubkey()).await.is_err());
    assert_eq!(aidog_db::plugin_package_install_source(&db, "acme".into()).await.unwrap().as_deref(), Some("unknown"));
    assert!(super::catalog::adopt(&db, &format!("{base}/catalog"), &latest, &test_pubkey()).await.is_err());
    assert_eq!(aidog_db::plugin_package_install_source(&db, "acme".into()).await.unwrap().as_deref(), Some("unknown"));
    history_valid.store(true, std::sync::atomic::Ordering::SeqCst);
    super::catalog::adopt(&db, &format!("{base}/catalog"), &latest, &test_pubkey()).await.unwrap();
    assert_eq!(aidog_db::plugin_package_install_source(&db, "acme".into()).await.unwrap().as_deref(), Some("official_catalog"));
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
    // catalog 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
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
async fn vendor_fixture_installs_and_separates_per_platform_config() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &vendor_package("1.0.0", 1.0), true);

    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["novita".to_string(), "cline".to_string()], None)
        .await
        .expect("official vendor package installs");
    assert!(report.official);
    assert_eq!(report.platforms, vec!["novita", "cline"]);
    assert_eq!(report.version, "1.0.0");

    // 添加平台入口数据源 = presets doc：两个 code 都可选中，配置分别归属。
    let doc: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    let protocols = doc.get("protocols").expect("protocols");
    let novita = protocols.get("novita").expect("novita preset present");
    let coding = protocols.get("cline").expect("cline preset present");
    assert!(novita.get("rate_limit_policies").is_none(), "novita 无限频策略 → 不凭空生成");
    assert!(novita.get("peak").is_none(), "novita 无高峰窗口 → 不凭空生成");
    assert!(coding.get("rate_limit_policies").is_some(), "cline 带限频策略");
    assert!(coding.get("peak").is_some(), "cline 带高峰窗口");
    assert_eq!(
        coding.get("peak").and_then(|p| p.get(0)).and_then(|w| w.get("multiplier")).and_then(|m| m.as_f64()),
        Some(3.0)
    );
    assert!(novita.get("endpoints").and_then(|e| e.get("default")).and_then(|d| d.get(0)).is_some(), "novita 端点归属 novita");

    // 模型价格分别归属：novita 1.0 vs cline 0.5（各自 resolve 走各自条目）。
    let r1 = aidog_db::resolve_price(&db, "novita", "kimi-k3", 3.0, 7.5, 1_000_000, 0, false).await.expect("resolve novita");
    let r2 = aidog_db::resolve_price(&db, "cline", "kimi-k3", 3.0, 7.5, 1_000_000, 0, false).await.expect("resolve coding");
    assert_eq!(r1.price.input_cost_per_token, 1.0, "novita 条目价 1.0，非 fallback");
    assert_eq!(r2.price.input_cost_per_token, 0.5, "cline 条目价 0.5，各自归属");
}

// ── 验收 2：真实宿主消费者（计价链 / 限频 / 高峰）──

#[tokio::test]
async fn declarative_config_flows_through_host_consumers() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acmeflow"), &non_official_package("acmeflow", &["acmeflow/glm"]), false);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");

    // 计价链：resolve_price 命中条目价（1.0 $/M in），不是 fallback（3.0）。
    let res = aidog_db::resolve_price(&db, "acmeflow/glm", "glm-4.6", 3.0, 7.5, 1_000_000, 0, false)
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
        aidog_db::registry::rate_limit_policies_in(&doc2, "acmeflow/glm"),
        aidog_db::registry::RegistryLookup::Absent
    ));
}

// ── 验收 3：非官方前缀规则 ──

#[tokio::test]
async fn non_official_package_without_prefix_rejected() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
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
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acmefx"), &non_official_package("acmefx", &["acmefx/models"]), false);
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");
    assert!(!report.official);
    assert_eq!(report.platforms, vec!["acmefx/models"]);
}

#[tokio::test]
async fn tampered_signature_installs_untrusted() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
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

// ── 验收 4：包类型互斥（platform / middleware 不可混装，2026-12-11）──

#[tokio::test]
async fn mixed_package_is_rejected() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let mut pkg = non_official_package("acmemix", &["acmemix/models"]);
    pkg["entries"].as_array_mut().unwrap().push(serde_json::json!({
        "id": "logger", "kind": "middleware", "version": "0.2.0",
        "type": "example.http-logger", "config": { "interval": 30 }
    }));
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acmemix"), &pkg, false);
    let error = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None)
        .await
        .expect_err("mixed kinds must fail");
    assert!(error.contains("cannot mix platform and middleware"), "{error}");
    assert!(package_summaries(&db).await.expect("list").is_empty(), "整包拒绝，原列表不变");
}

#[tokio::test]
async fn pure_middleware_package_registers_pending() {
    // 纯中间件包合法：条目登记为已注册、宿主未执行，摘要带包类型 middleware。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let mut pkg = non_official_package("acmelog", &[]);
    pkg["entries"] = serde_json::json!([
        { "id": "logger", "kind": "middleware", "version": "0.2.0",
          "type": "example.http-logger", "config": { "interval": 30 } }
    ]);
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acmelog"), &pkg, false);
    let report = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");
    assert_eq!(report.middleware, vec!["example.http-logger"]);

    let summary = &package_summaries(&db).await.expect("list")[0];
    assert_eq!(summary.kind, "middleware");
    assert_eq!(summary.pending.len(), 1);
    assert_eq!(summary.pending[0].kind, "middleware");
    assert_eq!(summary.pending[0].r#type, "example.http-logger");
    // 条目行状态 = 已登记、未执行。
    let entries = aidog_db::plugin_entries_of(&db, "acmelog".into()).await.unwrap();
    let mw = entries.iter().find(|e| e.kind == "middleware").unwrap();
    assert_eq!(mw.status, "registered");
}

// ── 验收 5：重码 / 无效条目整包失败，原列表不变；内置覆盖需确认；升级语义 ──

#[tokio::test]
async fn duplicate_code_within_package_rejects_whole_package() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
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
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let d1 = write_package(&tmp.path().join("acmecross"), &non_official_package("acmecross", &["acmecross/x"]), false);
    install_package_from_dir(&db, &d1, &test_pubkey(), &[], &[], None).await.expect("first");
    // 跨包冲突走官方包（前缀规则先于冲突检查，非官方包同 code 会先被前缀规则拦）。
    let mut pkg2 = vendor_package("1.0.0", 1.0);
    pkg2["id"] = serde_json::json!("other");
    pkg2["entries"][0]["code"] = serde_json::json!("acmecross/x");
    let d2 = write_package(&tmp.path().join("other"), &pkg2, true);
    let err = install_package_from_dir(&db, &d2, &test_pubkey(), &[], &["novita".to_string(), "cline".to_string()], None)
        .await
        .expect_err("conflict");
    assert!(err.contains("跨包同 code 冲突"), "{err}");
    assert_eq!(package_summaries(&db).await.expect("list").len(), 1, "原列表不变");
}

/// 内置 code 由内置包独占：非内置来源的包（含官方签名的目录包）声明内置平台 code 一律拒绝，
/// 不再有「覆盖内置 registry 条目」的逐项确认通道（编译期 registry 已空）。
#[tokio::test]
async fn package_declaring_builtin_code_is_rejected_even_when_official() {
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let mut pkg = vendor_package("1.0.0", 1.0);
    pkg["entries"][0]["code"] = serde_json::json!("kimi");
    let dir = write_package(&tmp.path().join("acme"), &pkg, true);
    let err = install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["kimi".to_string()], None)
        .await
        .expect_err("builtin code reserved");
    assert!(err.contains("builtin_reserved"), "{err}");
    assert!(package_summaries(&db).await.expect("list").is_empty());
}

#[tokio::test]
async fn upgrade_applies_new_defaults_and_keeps_user_rows() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let v1 = write_package(&tmp.path().join("v1"), &vendor_package("1.0.0", 1.0), true);
    install_package_from_dir(&db, &v1, &test_pubkey(), &[], &["novita".to_string(), "cline".to_string()], None)
        .await
        .expect("v1");

    // 用户覆盖：用户 platform 行引用 novita（安装路径不写 platform 表，天然保留）。
    let user_before = count_user_platform_rows(&db).await;

    let v2 = write_package(&tmp.path().join("v2"), &vendor_package("1.1.0", 2.5), true);
    let report = install_package_from_dir(&db, &v2, &test_pubkey(), &[], &["novita".to_string(), "cline".to_string()], None)
        .await
        .expect("v2");
    assert_eq!(report.version, "1.1.0");

    // 新默认价随版本生效。
    let res = aidog_db::resolve_price(&db, "novita", "kimi-k3", 3.0, 7.5, 1_000_000, 0, false)
        .await
        .expect("resolve");
    assert_eq!(res.price.input_cost_per_token, 2.5, "upgraded entry price applies");
    assert_eq!(count_user_platform_rows(&db).await, user_before, "用户 platform 行零接触");
}

#[tokio::test]
async fn invalid_contract_update_preserves_active_package() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let v1 = write_package(&tmp.path().join("v1"), &non_official_package("acmeinv", &["acmeinv/a", "acmeinv/b"]), false);
    install_package_from_dir(&db, &v1, &test_pubkey(), &[], &[], None).await.unwrap();
    let before = aidog_db::plugin_entries_of(&db, "acmeinv".into()).await.unwrap();
    let mut update = non_official_package("acmeinv", &["acmeinv/a", "acmeinv/b"]);
    update["version"] = serde_json::json!("2.0.0");
    update["entries"][1]["contract"] = serde_json::json!([]);
    let v2 = write_package(&tmp.path().join("v2"), &update, false);
    let error = install_package_from_dir(&db, &v2, &test_pubkey(), &[], &[], None).await.unwrap_err();
    let after = aidog_db::plugin_entries_of(&db, "acmeinv".into()).await.unwrap();
    let summary = package_summaries(&db).await.unwrap();
    let mut failures = Vec::new();
    for expected in ["acmeinv", "acmeinv/b", "default/0", "convert_request"] {
        if !error.contains(expected) { failures.push(format!("error lacks {expected}: {error}")); }
    }
    if summary.len() != 1 || summary[0].version != "1.0.0" { failures.push("old version changed".into()); }
    if before.len() != after.len() || after.iter().any(|entry| entry.status != "active") { failures.push("old entries changed".into()); }
    assert!(failures.is_empty(), "{failures:#?}");
}

#[tokio::test]
async fn contract_entries_install_and_intercept_unsupported() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    use aidog_plugin::{ensure_supported, parse_package_manifest, CLIENT_FORMATS, OPERATIONS};
    let db = test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let mut pkg = non_official_package("acmect", &["acmect/a"]);
    pkg["entries"][0]["exports"] = serde_json::json!(["chat_openai"]);
    let contract: Vec<serde_json::Value> = OPERATIONS.iter().flat_map(|operation| CLIENT_FORMATS.iter().map(move |format| serde_json::json!({
        "endpoint": "default/0", "operation": operation, "client_format": format, "state": "unsupported"
    }))).collect();
    pkg["entries"][0]["contract"] = serde_json::json!(contract);
    let dir = write_package(&tmp.path().join("acmect"), &pkg, false);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("contract entry installs");

    // 入库的 manifest 可回读：supported 查询按声明拦截（显式 unsupported / 未声明都拒绝）。
    let summary = &package_summaries(&db).await.unwrap()[0];
    assert_eq!(summary.platforms, vec!["acmect/a"]);
    let row = aidog_db::list_plugin_packages(&db).await.unwrap().into_iter().find(|p| p.id == "acmect").expect("package row");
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

#[tokio::test]
async fn rollback_restores_saved_version_after_reopen() {
    let (db, db_dir) = aidog_db::test_support::three_file_db().await;
    let temp = tempfile::tempdir().unwrap();
    let root = temp.path().join("snapshots");
    let v1 = non_official_package("acme", &["acme/old"]);
    let mut v2 = non_official_package("acme", &["acme/new"]);
    v2["version"] = serde_json::json!("2.0.0");
    let dir1 = write_package(&temp.path().join("one"), &v1, false);
    let dir2 = write_package(&temp.path().join("two"), &v2, false);
    install_package_with_root(&db, &dir1, &test_pubkey(), &[], &root).await.unwrap();
    let before_switch = aidog_db::now() / 1000;
    install_package_with_root(&db, &dir2, &test_pubkey(), &[], &root).await.unwrap();
    let retired: i64 = std::fs::read_to_string(root.join("platform/acme/.retired-1.0.0"))
        .unwrap().parse().unwrap();
    assert!(retired >= before_switch && retired <= aidog_db::now() / 1000);
    drop(db);
    let db = aidog_db::Db::new(db_dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "2.0.0");
    let error = super::rollback_with_root(&db, &root, "acme", "missing", &test_pubkey(), &[]).await.unwrap_err();
    assert!(error.contains("not found"));
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "2.0.0");
    aidog_db::install_plugin_package_with_source(&db, aidog_db::PluginPackageInstall {
        package: aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().unwrap(),
        entries: vec![], presets: vec![], models: vec![],
    }, "official_catalog").await.unwrap();
    super::rollback_with_root(&db, &root, "acme", "1.0.0", &test_pubkey(), &[]).await.unwrap();
    assert_eq!(aidog_db::plugin_package_install_source(&db, "acme".into()).await.unwrap().as_deref(), Some("unknown"));
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "1.0.0");
    let codes = aidog_db::sideload_preset_codes(&db).await.unwrap();
    assert!(codes.contains(&"acme/old".to_string()));
    assert!(!codes.contains(&"acme/new".to_string()));
}

#[tokio::test]
async fn upgrade_rejects_missing_current_version_snapshot() {
    let (db, _db_dir) = aidog_db::test_support::three_file_db().await;
    let temp = tempfile::tempdir().unwrap();
    let root = temp.path().join("snapshots");
    let v1 = non_official_package("acme", &["acme/old"]);
    let mut v2 = non_official_package("acme", &["acme/new"]);
    v2["version"] = serde_json::json!("2.0.0");
    let dir1 = write_package(&temp.path().join("one"), &v1, true);
    let dir2 = write_package(&temp.path().join("two"), &v2, false);
    install_package_with_root(&db, &dir1, &test_pubkey(), &[], &root).await.unwrap();
    std::fs::rename(root.join("platform/acme/1.0.0"), temp.path().join("missing")).unwrap();
    let error = install_package_with_root(&db, &dir2, &test_pubkey(), &[], &root).await.unwrap_err();
    assert!(error.contains("current package version cannot be preserved"), "{error}");
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "1.0.0");
    assert!(aidog_db::sideload_preset_codes(&db).await.unwrap().contains(&"acme/old".to_string()));

    let unsigned = write_package(&temp.path().join("unsigned"), &v1, false);
    let error = install_package_with_root(&db, &unsigned, &test_pubkey(), &[], &root).await.unwrap_err();
    assert!(error.contains("conflicts with installed manifest or trust"), "{error}");
    let mut changed = v1.clone();
    changed["description"] = all_locales("changed");
    let different = write_package(&temp.path().join("different"), &changed, true);
    let error = install_package_with_root(&db, &different, &test_pubkey(), &[], &root).await.unwrap_err();
    assert!(error.contains("conflicts with installed manifest or trust"), "{error}");
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "1.0.0");

    install_package_with_root(&db, &dir1, &test_pubkey(), &[], &root).await.unwrap();
    assert!(root.join("platform/acme/1.0.0/package.json").is_file());
    install_package_with_root(&db, &dir2, &test_pubkey(), &[], &root).await.unwrap();
    assert_eq!(package_summaries(&db).await.unwrap()[0].version, "2.0.0");
}

#[tokio::test]
async fn maintenance_preserves_current_unknown_and_in_flight_versions() {
    let (db, _db_dir) = aidog_db::test_support::three_file_db().await;
    let temp = tempfile::tempdir().unwrap();
    let root = temp.path().join("snapshots");
    let v1 = non_official_package("acme", &["acme/old"]);
    let mut v2 = non_official_package("acme", &["acme/new"]);
    v2["version"] = serde_json::json!("2.0.0");
    let dir1 = write_package(&temp.path().join("one"), &v1, false);
    let dir2 = write_package(&temp.path().join("two"), &v2, false);
    install_package_with_root(&db, &dir1, &test_pubkey(), &[], &root).await.unwrap();
    install_package_with_root(&db, &dir2, &test_pubkey(), &[], &root).await.unwrap();
    let parent = root.join("platform/acme");
    std::fs::write(parent.join(".retired-1.0.0"), "1000000").unwrap();
    std::fs::write(parent.join(".retired-2.0.0"), "1000000").unwrap();
    let unknown = root.join("platform/unknown");
    write_package(&unknown.join("1.0.0"), &non_official_package("unknown", &["unknown/a"]), false);
    std::fs::write(unknown.join(".retired-1.0.0"), "1000000").unwrap();
    let deadline = 1_000_000 + 7 * 24 * 60 * 60;
    super::cleanup_retired_versions(&db, &root, deadline - 1).await.unwrap();
    assert!(parent.join("1.0.0").is_dir());
    {
        let switch = super::VERSION_SWITCH_LOCK.lock().await;
        let pin = super::pinned_version("acme", "1.0.0", &switch);
        let nested = super::pinned_version("acme", "1.0.0", &switch);
        drop(switch);
        super::cleanup_retired_versions(&db, &root, deadline).await.unwrap();
        assert!(parent.join("1.0.0").is_dir());
        drop(nested);
        super::cleanup_retired_versions(&db, &root, deadline).await.unwrap();
        assert!(parent.join("1.0.0").is_dir());
        drop(pin);
    }
    super::cleanup_retired_versions(&db, &root, deadline).await.unwrap();
    assert!(!parent.join("1.0.0").exists());
    assert!(parent.join("2.0.0").is_dir());
    assert!(unknown.join("1.0.0").is_dir());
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
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed");
    // 编译期 registry 已空：用 novita 包的预设模拟「旧版本留下的 bundled 镜像行」。
    let bundled_novita = aidog_db::test_support::package_platform_files()
        .iter()
        .find(|(c, _)| c == "novita")
        .map(|(_, json)| json.clone())
        .expect("novita package carries its preset");
    aidog_db::upsert_platform_presets(
        &db,
        vec![aidog_db::models::PlatformPreset { code: "novita".into(), preset_data: bundled_novita.clone(), updated_at: 0 }],
    )
    .await
    .unwrap();

    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &vendor_package("1.0.0", 1.0), true);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["novita".to_string(), "cline".to_string()], None)
        .await
        .expect("override install");

    // 再灌种：sideload 覆盖行不被内置内容冲掉。
    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed again");
    let row = aidog_db::preset_entry(&db, "novita").await.expect("q").expect("row");
    let row_text = serde_json::to_string(&row).unwrap();
    assert!(row_text.contains("fixture.vendor.example"), "插件 preset 保留（唯一标记）：{row_text}");
    assert!(!row_text.contains(&bundled_novita), "未被灌种覆盖");
    let keys = aidog_db::sideload_model_keys(&db).await.unwrap();
    assert!(keys.contains(&("novita".to_string(), "kimi-k3".to_string())), "模型 sideload 行保留");
    let res = aidog_db::resolve_price(&db, "novita", "kimi-k3", 3.0, 7.5, 1_000_000, 0, false)
        .await
        .expect("resolve after seed");
    assert_eq!(res.price.input_cost_per_token, 1.0, "模型价未被灌种冲掉");
}


// ── #266 详情页数据：包行 + 条目 + 镜像来源 ──

#[tokio::test]
async fn package_detail_returns_rows_entries_and_sources() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().expect("tmp");
    let mut package = non_official_package("acme", &["acme/models"]);
    // raw 协议端点不入本 fixture：R1b 安装层 fail closed 要求 wasm 绑定契约，
    // raw 解析与契约语义由 aidog_db test_platform raw 段与 validate_raw_protocol_contract 单测覆盖。
    let endpoints = serde_json::json!([
        {"protocol": "openai", "base_url": "https://example.test/v1"},
        {"protocol": "glm", "base_url": "https://example.test/v1"},
        {"protocol": " glm ", "base_url": "https://example.test/v1"},
        {"protocol": "unknown", "base_url": "https://example.test/v1"},
        {"base_url": "https://example.test/v1"}
    ]);
    package["entries"][0]["preset"]["endpoints"]["default"] = endpoints.clone();
    let dir = write_package(&tmp.path().join("acme"), &package, false);
    let bytes = std::fs::read(dir.join(aidog_plugin::PACKAGE_FILE)).unwrap();
    let preview = super::inspect_package_bytes(&bytes, None, &test_pubkey(), &[]).expect("preview");
    assert_eq!(
        preview.protocols,
        ["openai", "glm", " glm ", "unknown"]
    );
    assert_eq!(preview.known_protocols, ["openai", "glm", " glm "]);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &[], None).await.expect("install");

    let detail = super::package_detail(&db, "acme".into()).await.expect("detail");
    let stored: serde_json::Value = serde_json::from_str(&detail.package.manifest_json).unwrap();
    assert_eq!(stored["entries"][0]["preset"]["endpoints"]["default"], endpoints);
    assert_eq!(detail.known_protocols, ["openai", "glm", " glm "]);
    assert_eq!(detail.package.id, "acme");
    assert!(!detail.package.official);
    assert!(detail.package.manifest_json.contains("acme"), "manifest 原文可读");
    assert!(detail.entries.iter().any(|e| e.kind == "platform" && e.code == "acme/models"));
    assert!(detail.sources.iter().any(|s| s.code == "acme/models" && s.source == "sideload"));

    let err = super::package_detail(&db, "missing".into()).await.expect_err("not found");
    assert!(err.contains("plugin package not found"), "{err}");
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
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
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
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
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
    assert_eq!(serde_json::to_value(&p.name).unwrap(), all_locales("acme"));
    assert_eq!(p.version, "1.0.0");
    assert_eq!(serde_json::to_value(&p.author).unwrap(), all_locales("acme"));
    assert_eq!(p.protocols, vec!["openai"]);

    // 无签名预览：unsigned 档，不拒绝。
    let p = super::inspect_package_bytes(&bytes, None, &official, &[]).expect("unsigned preview");
    assert_eq!(p.sig_state, "unsigned");
    assert!(!p.trusted && !p.official);
}

#[tokio::test]
async fn digest_mismatch_rejects_install() {
    let _home = HomeGuard::new();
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

#[tokio::test]
async fn disabled_package_platforms_leave_presets_doc() {
    // #363 验收 2 声明层：停用包的平台从添加平台入口（presets doc）消失，启用后恢复。
    let _home = HomeGuard::new();
    let db = test_db().await;
    aidog_db::test_support::seed_package_rows(&db, &["anthropic"]).await;
    let tmp = tempfile::tempdir().expect("tmp");
    let dir = write_package(&tmp.path().join("acme"), &vendor_package("1.0.0", 1.0), true);
    install_package_from_dir(&db, &dir, &test_pubkey(), &[], &["novita".to_string(), "cline".to_string()], None)
        .await
        .expect("install");

    let present = |doc: &serde_json::Value, code: &str| {
        doc.get("protocols").expect("protocols").get(code).is_some()
    };
    let doc: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    assert!(present(&doc, "novita"), "启用 → 平台在添加平台入口可选");

    aidog_db::set_plugin_package_enabled(&db, "acme".into(), false)
        .await
        .expect("disable");
    let doc: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    assert!(!present(&doc, "novita"), "停用 → 平台从添加平台入口消失");
    assert!(!present(&doc, "cline"), "停用 → 第二个平台同样消失");
    assert!(present(&doc, "anthropic"), "与停用包无关的普通内置平台照常可选");

    // 平台 status 三态不受包停用影响：包行 enabled 翻转不改 platform 表（本仓无
    // platform 表行写入该链路，这里核 plugin_package.enabled 之外的镜像行仍在）。
    let sources = aidog_db::platform_preset_sources(&db, vec!["novita".into()])
        .await
        .expect("sources");
    assert_eq!(sources.len(), 1, "停用只隐藏文档条目，镜像行保留");

    aidog_db::set_plugin_package_enabled(&db, "acme".into(), true)
        .await
        .expect("enable");
    let doc: serde_json::Value =
        serde_json::from_str(&aidog_db::presets_doc_json(&db).await.expect("doc")).unwrap();
    assert!(present(&doc, "novita"), "重新启用 → 平台恢复可选");
}

/// #285 R2/R3：宿主版本过低或接口版本无法识别 → 激活拒绝（错误含原因），
/// 已装旧版本的注册与启用状态不变，仍可服务。
#[tokio::test]
async fn incompatible_package_rejected_preserving_active_version() {
    // from_dir 安装经 aidog_data_dir 落版本目录，HOME 须隔离防写真实 ~/.aidog。
    let _home = HomeGuard::new();
    let db = test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let v1 = write_package(&tmp.path().join("v1"), &non_official_package("acmever", &["acmever/a"]), false);
    install_package_from_dir(&db, &v1, &test_pubkey(), &[], &[], None).await.unwrap();

    // 升级包 engines.aidog 要求未来宿主版本 → 当前宿主版本过低，拒绝
    let mut update = non_official_package("acmever", &["acmever/a"]);
    update["version"] = serde_json::json!("2.0.0");
    update["engines"] = serde_json::json!({ "aidog": ">=99.0.0" });
    let v2 = write_package(&tmp.path().join("v2"), &update, false);
    let error = install_package_from_dir(&db, &v2, &test_pubkey(), &[], &[], None).await.unwrap_err();
    assert!(error.contains("package.engines.aidog") && error.contains("99.0.0"), "error: {error}");
    let packages = aidog_db::list_plugin_packages(&db).await.unwrap();
    assert_eq!(packages.len(), 1);
    assert_eq!(packages[0].version, "1.0.0");
    assert!(packages[0].enabled, "旧版本启用状态不变");
    assert_eq!(aidog_db::plugin_entries_of(&db, "acmever".into()).await.unwrap()[0].status, "active");

    // 接口版本无法识别 → 同样拒绝，旧版本原样
    let mut update = non_official_package("acmever", &["acmever/a"]);
    update["version"] = serde_json::json!("2.0.0");
    update["entries"][0]["wasm"] = serde_json::json!({"path":"adapter.wasm", "interface_version":"99", "sha256":"0".repeat(64)});
    let v3 = write_package(&tmp.path().join("v3"), &update, false);
    let error = install_package_from_dir(&db, &v3, &test_pubkey(), &[], &[], None).await.unwrap_err();
    assert!(error.contains("wasm.interface_version"), "error: {error}");
    let packages = aidog_db::list_plugin_packages(&db).await.unwrap();
    assert_eq!(packages.len(), 1);
    assert_eq!(packages[0].version, "1.0.0");

    // R3：被拒版本回退为兼容内容 → 旧版本仍可被正常升级替换（服务恢复路径畅通）
    let mut good = non_official_package("acmever", &["acmever/a"]);
    good["version"] = serde_json::json!("2.0.0");
    let v4 = write_package(&tmp.path().join("v4"), &good, false);
    install_package_from_dir(&db, &v4, &test_pubkey(), &[], &[], None).await.unwrap();
    assert_eq!(aidog_db::list_plugin_packages(&db).await.unwrap()[0].version, "2.0.0");
}

#[tokio::test]
async fn official_package_missing_locale_rejected_on_install() {
    let _home = HomeGuard::new();
    let tmp = tempfile::tempdir().unwrap();
    let db = test_db().await;
    let root = tmp.path().join("plugins");
    let source = tmp.path().join("source");
    for field in ["name", "author", "description"] {
        for bad in [serde_json::json!("plain"), {
            let mut m = all_locales("x");
            m.as_object_mut().unwrap().remove("es-ES");
            m
        }] {
            let mut pkg = vendor_package("1.0.0", 1.0);
            pkg[field] = bad;
            write_package(&source, &pkg, true);
            let err = super::install_package_with_root(&db, &source, &test_pubkey(), &[], &root)
                .await
                .unwrap_err();
            assert!(err.contains(&format!("package.{field}")), "{field}: {err}");
        }
    }
    // 8 种齐全放行
    write_package(&source, &vendor_package("1.0.0", 1.0), true);
    let confirm = ["novita".to_string(), "cline".to_string()];
    install_package_from_dir(&db, &source, &test_pubkey(), &[], &confirm, None).await.unwrap();
}

// ---------- 内置智谱插件：启动安装与来源保护（票 02）----------

fn builtin_bytes_with(version: &str) -> Vec<u8> {
    let text = std::str::from_utf8(super::builtin::builtin_package("zhipu").expect("zhipu builtin").0).unwrap();
    // 文本级替换首个版本键（保科学计数法字面），不依赖仓库包当前版本值
    let key = "\"version\": \"";
    let start = text.find(key).expect("zhipu package has version key") + key.len();
    let end = start + text[start..].find('"').unwrap();
    let mut out = String::with_capacity(text.len());
    out.push_str(&text[..start]);
    out.push_str(version);
    out.push_str(&text[end..]);
    out.into_bytes()
}

#[tokio::test]
async fn builtin_install_first_time_marks_source_and_creates_no_platform_rows() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let bytes = builtin_bytes_with("1.0.0");
    let report = super::builtin::install_builtin_package(&db, root.path(), &bytes, &sign_manifest(&bytes), &test_pubkey())
        .await
        .unwrap()
        .expect("first install writes");
    assert!(report.official);
    let row = aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap();
    assert_eq!(row.install_source, "builtin");
    assert!(row.enabled);
    let sources: Vec<(String, String)> = db
        .call_read_traced(None, std::panic::Location::caller(), |conn| {
            let mut stmt = conn.prepare("SELECT code, source FROM platform_preset WHERE deleted_at = 0 AND code IN ('glm','glm_coding','glm_en','glm_coding_en')")?;
            stmt.query_map([], |r| Ok((r.get(0)?, r.get(1)?)))?.collect::<rusqlite::Result<Vec<_>>>()
        })
        .await
        .unwrap();
    assert_eq!(sources.len(), 4, "{sources:?}");
    assert!(sources.iter().all(|(_, s)| s == "builtin"), "{sources:?}");
    assert!(aidog_db::installed_plugin_platform_ids(&db).await.unwrap().is_empty());
}

#[tokio::test]
async fn builtin_install_second_call_is_noop() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let bytes = builtin_bytes_with("1.0.0");
    let sig = sign_manifest(&bytes);
    super::builtin::install_builtin_package(&db, root.path(), &bytes, &sig, &test_pubkey()).await.unwrap();
    let before = aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap();
    tokio::time::sleep(std::time::Duration::from_millis(20)).await;
    let again = super::builtin::install_builtin_package(&db, root.path(), &bytes, &sig, &test_pubkey()).await.unwrap();
    assert!(again.is_none(), "same version and sha256 must skip (no write, no event)");
    let after = aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap();
    assert_eq!(before.updated_at, after.updated_at);
}

#[tokio::test]
async fn builtin_reinstall_keeps_disabled_state() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let v1 = builtin_bytes_with("1.0.0");
    super::builtin::install_builtin_package(&db, root.path(), &v1, &sign_manifest(&v1), &test_pubkey()).await.unwrap();
    aidog_db::set_plugin_package_enabled(&db, "zhipu".into(), false).await.unwrap();
    let v2 = builtin_bytes_with("1.0.1");
    let report = super::builtin::install_builtin_package(&db, root.path(), &v2, &sign_manifest(&v2), &test_pubkey()).await.unwrap();
    assert!(report.is_some());
    let row = aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap();
    assert_eq!(row.version, "1.0.1");
    assert!(!row.enabled);
}

#[tokio::test]
async fn builtin_install_never_downgrades_a_newer_installed_version() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let newer = builtin_bytes_with("1.0.2");
    super::builtin::install_builtin_package(&db, root.path(), &newer, &sign_manifest(&newer), &test_pubkey()).await.unwrap();
    let older = builtin_bytes_with("1.0.1");
    let again = super::builtin::install_builtin_package(&db, root.path(), &older, &sign_manifest(&older), &test_pubkey()).await.unwrap();
    assert!(again.is_none(), "程序自带版本低于已装版本时不动");
    let row = aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap();
    assert_eq!(row.version, "1.0.2");
}

#[tokio::test]
async fn builtin_install_keeps_newer_version_installed_from_market() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let newer = builtin_bytes_with("1.0.2");
    super::builtin::install_builtin_package(&db, root.path(), &newer, &sign_manifest(&newer), &test_pubkey()).await.unwrap();
    db.call_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute("UPDATE plugin_package SET install_source = 'official_catalog' WHERE id = 'zhipu'", [])
    })
    .await
    .unwrap();
    let older = builtin_bytes_with("1.0.1");
    let again = super::builtin::install_builtin_package(&db, root.path(), &older, &sign_manifest(&older), &test_pubkey()).await.unwrap();
    assert!(again.is_none());
    let row = aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap();
    assert_eq!((row.version.as_str(), row.install_source.as_str()), ("1.0.2", "official_catalog"));
}

#[tokio::test]
async fn builtin_install_upgrades_when_bundled_version_is_strictly_higher() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let old = builtin_bytes_with("1.0.0");
    super::builtin::install_builtin_package(&db, root.path(), &old, &sign_manifest(&old), &test_pubkey()).await.unwrap();
    let newer = builtin_bytes_with("1.0.3");
    let report = super::builtin::install_builtin_package(&db, root.path(), &newer, &sign_manifest(&newer), &test_pubkey()).await.unwrap();
    assert!(report.is_some());
    assert_eq!(aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().unwrap().version, "1.0.3");
}

#[tokio::test]
async fn builtin_install_rejects_bad_signature() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let bytes = builtin_bytes_with("1.0.0");
    let other = builtin_bytes_with("9.9.9");
    let err = super::builtin::install_builtin_package(&db, root.path(), &bytes, &sign_manifest(&other), &test_pubkey())
        .await
        .unwrap_err();
    assert!(err.contains("signature"), "{err}");
    assert!(aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().is_none());
}

#[tokio::test]
async fn builtin_package_cannot_be_uninstalled() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let bytes = builtin_bytes_with("1.0.0");
    super::builtin::install_builtin_package(&db, root.path(), &bytes, &sign_manifest(&bytes), &test_pubkey()).await.unwrap();
    let err = aidog_db::uninstall_plugin_package(&db, "zhipu".into()).await.unwrap_err();
    assert!(err.contains("builtin_not_removable"), "{err}");
    let err = aidog_db::plugin_uninstall_impact(&db, "zhipu".into()).await.unwrap_err();
    assert!(err.contains("builtin_not_removable"), "{err}");
    assert!(aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().is_some());
    // 启停不受保护影响。
    aidog_db::set_plugin_package_enabled(&db, "zhipu".into(), false).await.unwrap();
}

#[tokio::test]
async fn non_builtin_install_of_reserved_id_or_code_is_rejected() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let pkg = tempfile::tempdir().unwrap();
    // 冒用包 id zhipu。
    let spoof = builtin_bytes_with("1.0.0");
    std::fs::write(pkg.path().join("package.json"), &spoof).unwrap();
    std::fs::write(pkg.path().join("package.sig"), sign_manifest(&spoof)).unwrap();
    let err = install_package_with_root(&db, pkg.path(), &test_pubkey(), &[], root.path()).await.unwrap_err();
    assert!(err.contains("builtin_reserved"), "{err}");
    // 换 id、仍声明保留 code。
    let renamed = String::from_utf8(spoof).unwrap().replacen("\"id\": \"zhipu\"", "\"id\": \"acme\"", 1).into_bytes();
    std::fs::write(pkg.path().join("package.json"), &renamed).unwrap();
    std::fs::write(pkg.path().join("package.sig"), sign_manifest(&renamed)).unwrap();
    let err = install_package_with_root(&db, pkg.path(), &test_pubkey(), &[], root.path()).await.unwrap_err();
    assert!(err.contains("builtin_reserved"), "{err}");
    assert!(aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().is_none());
    assert!(aidog_db::get_plugin_package(&db, "acme".into()).await.unwrap().is_none());
}

#[test]
fn builtin_reserved_codes_match_compiled_manifests() {
    let ids = super::builtin_package_ids();
    assert!(ids.contains(&"zhipu"));
    let mut all_codes: std::collections::BTreeSet<String> = Default::default();
    let mut failures: Vec<String> = Vec::new();
    for id in &ids {
        let (bytes, _) = super::builtin::builtin_package(id).unwrap();
        match aidog_plugin::parse_package_manifest(std::str::from_utf8(bytes).unwrap()) {
            Ok(m) => {
                if m.id != *id {
                    failures.push(format!("{id}: manifest id {}", m.id));
                }
                all_codes.extend(m.entries.iter().filter(|entry| entry.kind == aidog_plugin::EntryKind::Platform).map(|entry| entry.code.clone()));
            }
            Err(e) => failures.push(format!("{id}: {e}")),
        }
    }
    let reserved: std::collections::BTreeSet<String> = super::builtin_reserved_codes().iter().cloned().collect();
    assert_eq!(all_codes, reserved);
    assert!(failures.is_empty(), "{failures:?}");
}

/// 门禁：编进程序的每个内置包都必须通过官方公钥验签（收集全量失败）。
#[test]
fn builtin_package_signatures_valid() {
    let key = aidog_plugin::official_pubkey().unwrap();
    let mut failures: Vec<String> = Vec::new();
    for id in super::builtin_package_ids() {
        let (bytes, sig) = super::builtin::builtin_package(id).unwrap();
        match sig {
            None => failures.push(format!("{id}: package.sig missing at build time")),
            Some(sig) => {
                if let Err(e) = aidog_plugin::verify_signature(bytes, sig, &key) {
                    failures.push(format!("{id}: {e}"));
                }
            }
        }
    }
    assert!(failures.is_empty(), "{failures:?}");
}

#[tokio::test]
async fn builtin_middleware_startup_migrates_and_does_not_reseed_market_rules() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let before = aidog_db::list_middleware_rules(&db).await.unwrap();
    let original = before.into_iter().find(|rule| rule.priority == 32 && rule.is_builtin).unwrap();
    let mut edited: aidog_db::models::UpdateMiddlewareRule =
        serde_json::from_value(serde_json::to_value(&original).unwrap()).unwrap();
    edited.description = "user description".into();
    edited.enabled = true;
    aidog_db::update_middleware_rule(&db, edited).await.unwrap();
    super::install_builtin_middleware_plugins(&db).await.unwrap();
    aidog_db::reseed_builtin_middleware_rules(&db).await.unwrap();
    super::install_builtin_middleware_plugins(&db).await.unwrap();
    let after = aidog_db::list_middleware_rules(&db).await.unwrap();
    assert_eq!(after.iter().filter(|rule| rule.is_plugin).count(), 17);
    let saved = after.iter().find(|rule| rule.id == original.id).unwrap();
    assert_eq!(saved.description, "user description");
    assert!(saved.enabled && !saved.is_builtin && !saved.is_plugin);
    assert!(after.iter().all(|rule| !matches!(rule.priority, 33 | 35)));
    assert!(after.iter().any(|rule| rule.priority == 15 && !rule.is_plugin));
}

/// 启动入口把每个内置包都装进库：来源 builtin、包行 + 平台预设行齐全，且不建平台行。
#[tokio::test]
async fn install_builtin_plugins_installs_every_builtin_package() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    super::install_builtin_plugins(&db).await.expect("install builtin plugins");
    let mut failures: Vec<String> = Vec::new();
    for id in super::builtin_package_ids() {
        match aidog_db::get_plugin_package(&db, id.to_string()).await.unwrap() {
            None => failures.push(format!("{id}: package row missing")),
            Some(row) => {
                if row.install_source != "builtin" {
                    failures.push(format!("{id}: source {}", row.install_source));
                }
            }
        }
        let manifest = aidog_db::test_support::package_manifest(id);
        for e in manifest["entries"].as_array().unwrap().iter().filter(|entry| entry["kind"] == "platform") {
            let code = e["code"].as_str().unwrap();
            let n = aidog_db::test_support::raw_count(
                &db,
                &format!("SELECT COUNT(*) FROM platform_preset WHERE code = '{code}' AND source = 'builtin' AND deleted_at = 0"),
            )
            .await;
            if n != 1 {
                failures.push(format!("{id}/{code}: builtin preset rows = {n}"));
            }
        }
    }
    assert!(failures.is_empty(), "{failures:?}");
    assert!(aidog_db::installed_plugin_platform_ids(&db).await.unwrap().is_empty());
}

#[tokio::test]
async fn install_builtin_plugins_errors_without_signature() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    if super::builtin::builtin_package("zhipu").unwrap().1.is_none() {
        let err = super::install_builtin_plugins(&db).await.unwrap_err();
        assert!(err.contains("signature missing"), "{err}");
        assert!(aidog_db::get_plugin_package(&db, "zhipu".into()).await.unwrap().is_none());
    }
}

// ---------- 升级场景：glm* 移出编译期 registry 后，老库照常工作（票 03，spec D5 / D7）----------

/// 模拟旧版本留下的状态：glm* 四平台的预设与模型行以 `bundled` 来源躺在镜像表里。
async fn seed_old_bundled_glm_rows(db: &aidog_db::Db) {
    let pkg = aidog_db::test_support::zhipu_package_install();
    let presets = pkg
        .presets
        .iter()
        .map(|(code, json)| aidog_db::models::PlatformPreset { code: code.clone(), preset_data: json.clone(), updated_at: 0 })
        .collect();
    aidog_db::upsert_platform_presets(db, presets).await.unwrap();
    aidog_db::upsert_model_entries(db, pkg.models).await.unwrap();
}

async fn source_counts(db: &aidog_db::Db, table: &str, source: &str) -> i64 {
    aidog_db::test_support::raw_count(
        db,
        &format!(
            "SELECT COUNT(*) FROM {table} WHERE {col} LIKE 'glm%' AND source = '{source}'",
            col = if table == "model_entry" { "platform_code" } else { "code" },
        ),
    )
    .await
}

#[tokio::test]
async fn upgrade_keeps_glm_rows_platforms_pricing_peak_calendar_and_quota() {
    use aidog_db::models::Protocol;
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;

    // 旧版本状态：bundled 镜像行 + 用户的 glm_coding 平台（带自定义时段档）+ 分组关联。
    seed_old_bundled_glm_rows(&db).await;
    aidog_db::refresh_presets_cache(&db).await.unwrap();
    assert_eq!(source_counts(&db, "platform_preset", "bundled").await, 4);
    let old_models = source_counts(&db, "model_entry", "bundled").await;
    assert_eq!(old_models, 63 + 6 + 26 + 23);

    let extra = r#"{"custom_marker":"keep-me","time_windows":[{"windows":[{"start_hour":9,"end_hour":10}],"models":{"default":["glm-5.2"]}}]}"#;
    let group = aidog_db::create_group(&db, aidog_db::test_support::sample_group("g-upgrade", vec![])).await.unwrap();
    let mut input = aidog_db::test_support::sample_platform("my-glm-coding");
    input.platform_type = Protocol::GlmCoding.into();
    input.extra = extra.into();
    input.quota_source = Some("auto".into());
    input.join_group_ids = Some(vec![group.id]);
    let platform = aidog_db::create_platform(&db, input).await.unwrap();
    assert!(!platform.endpoints.is_empty(), "旧版：锁定端点来自镜像行");

    let platform_before = serde_json::to_value(aidog_db::get_platform(&db, platform.id).await.unwrap().unwrap()).unwrap();
    let group_before = serde_json::to_value(aidog_db::get_group_platforms(&db, group.id).await.unwrap()).unwrap();
    const PEAK_MS: i64 = 1_704_178_800_000; // 周二 15:00 Asia/Shanghai
    const OFF_MS: i64 = 1_704_164_400_000; // 周二 11:00 Asia/Shanghai
    let cost = |model: &'static str, at: i64| {
        let db = &db;
        let extra = platform.extra.clone();
        async move {
            crate::gateway::billing::calc_est_cost_detail(db, model, "glm_coding", &extra, 1_000_000, 500_000, 0, 0, 0, platform.id as i64, at, &[]).await
        }
    };
    let (peak_before, off_before) = (cost("glm-5.3", PEAK_MS).await, cost("glm-5.3", OFF_MS).await);

    // 升级：内置安装 → 灌种 → 刷新缓存（与启动顺序一致）。
    let root = tempfile::tempdir().unwrap();
    let bytes = builtin_bytes_with("1.0.0");
    super::builtin::install_builtin_package(&db, root.path(), &bytes, &sign_manifest(&bytes), &test_pubkey())
        .await
        .unwrap()
        .expect("builtin install writes");
    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed");
    aidog_db::refresh_presets_cache(&db).await.unwrap();

    // 镜像行：仍在，来源改写为 builtin，没有被灌种 prune。
    assert_eq!(source_counts(&db, "platform_preset", "builtin").await, 4);
    assert_eq!(source_counts(&db, "model_entry", "builtin").await, old_models);
    assert_eq!(source_counts(&db, "platform_preset", "bundled").await, 0);
    assert_eq!(source_counts(&db, "model_entry", "bundled").await, 0);

    // 用户平台与分组关联原样。
    let platform_after = serde_json::to_value(aidog_db::get_platform(&db, platform.id).await.unwrap().unwrap()).unwrap();
    assert_eq!(platform_after, platform_before, "用户平台行零改动");
    assert_eq!(platform_after["extra"], extra, "自定义时段档与标记原样");
    let group_after = serde_json::to_value(aidog_db::get_group_platforms(&db, group.id).await.unwrap()).unwrap();
    assert_eq!(group_after, group_before, "分组关联零改动");

    // 计价：est_cost 与升级前一致，且等于包内价格 × 高峰倍率（glm-5.3 窗口 ×3，1M 入 + 0.5M 出，CNY 原币 ÷ 汇率）。
    let (peak_after, off_after) = (cost("glm-5.3", PEAK_MS).await, cost("glm-5.3", OFF_MS).await);
    let base = (1_000_000.0 * 7.2e-8 + 500_000.0 * 7.2e-8) / aidog_db::CNY_PER_USD;
    assert!((off_after.est_cost - base).abs() < 1e-12, "off {} vs {}", off_after.est_cost, base);
    assert!((peak_after.est_cost - base * 3.0).abs() < 1e-12, "peak {} vs {}", peak_after.est_cost, base * 3.0);
    assert!(peak_after.is_peak && !off_after.is_peak);
    assert_eq!((peak_after.est_cost, off_after.est_cost), (peak_before.est_cost, off_before.est_cost));
    assert_ne!(off_after.price_source, "fallback");

    // 高峰窗口与 models.peak 分支。
    let windows = crate::gateway::peak::default_peak("glm_coding");
    assert_eq!(windows.len(), 2);
    let peak_models = crate::gateway::peak::default_peak_models("glm_coding").expect("models.peak");
    assert_eq!(peak_models.default, vec!["glm-5.3-flash"]);

    // 节假日日历与余额查询脚本。
    assert_eq!(aidog_db::registry::default_holiday_calendar("glm_coding").as_deref(), Some("CN"));
    assert_eq!(aidog_db::registry::default_holiday_calendar("glm_en").as_deref(), Some("SG"));
    assert!(aidog_db::registry::resolve_quota_script("glm_coding", "{}", "").is_some_and(|s| !s.is_empty()));
    assert_eq!(aidog_db::registry::quota_code_for_base_url("https://open.bigmodel.cn/api/paas/v4").as_deref(), Some("glm"));
    assert_eq!(aidog_db::registry::quota_code_for_base_url("https://api.z.ai/api/paas/v4").as_deref(), Some("glm"));

    aidog_db::registry::invalidate_presets_cache();
}

/// 对照：没有内置安装这一步时，灌种会把旧 bundled glm* 行当作「清单外」清掉——
/// 内置安装先于灌种正是为了避免这个后果。
#[tokio::test]
async fn control_seed_without_builtin_install_prunes_old_bundled_glm_rows() {
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    seed_old_bundled_glm_rows(&db).await;
    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed");
    assert_eq!(source_counts(&db, "platform_preset", "bundled").await, 0, "旧 bundled glm 预设被 prune");
    assert_eq!(source_counts(&db, "model_entry", "bundled").await, 0, "旧 bundled glm 模型被 prune");
    aidog_db::registry::invalidate_presets_cache();
}

// ---------- 市场官方包（仓库根 plugins/）：xai / aliyun 不内置，经市场安装 ----------

const MARKET_INDEX: &str = include_str!("../../../../../plugins/index.json");
const XAI_PACKAGE: &[u8] = include_bytes!("../../../../../plugins/xai/package.json");
const ALIYUN_PACKAGE: &[u8] = include_bytes!("../../../../../plugins/aliyun/package.json");

const ALIYUN_CODES: [&str; 8] = [
    "bailian", "bailian_coding", "bailian_coding_en", "bailian_en",
    "bailian_hk_global", "bailian_hk_local", "bailian_us_global", "bailian_us_local",
];

/// 市场清单与仓库全部包一致（收集全量失败）：每个包目录都在清单里、清单每项都有包目录，
/// 版本 / 相对路径 / sha256 / codes 都对得上；改包后须重算清单摘要。
#[test]
fn official_catalog_matches_repo_packages() {
    let index = super::catalog::parse_index(MARKET_INDEX.as_bytes()).unwrap();
    let raw: serde_json::Value = serde_json::from_str(MARKET_INDEX).unwrap();
    let plugins_dir = aidog_db::test_support::plugins_dir();
    let mut dirs: Vec<String> = std::fs::read_dir(&plugins_dir)
        .unwrap()
        .filter_map(|e| e.ok())
        .filter(|e| e.path().join("package.json").is_file())
        .map(|e| e.file_name().to_string_lossy().into_owned())
        .collect();
    dirs.sort();
    let mut listed: Vec<String> = index.plugins.iter().map(|m| m.entry.id.clone()).collect();
    listed.sort();
    let mut failures: Vec<String> = Vec::new();
    if dirs != listed {
        failures.push(format!("包目录 {dirs:?} 与清单 {listed:?} 不一致"));
    }
    for id in &dirs {
        let bytes = std::fs::read(plugins_dir.join(id).join("package.json")).unwrap();
        let Some(m) = index.plugins.iter().find(|m| &m.entry.id == id) else { continue };
        let entry = &m.entry;
        let manifest = match aidog_plugin::parse_package_manifest(std::str::from_utf8(&bytes).unwrap()) {
            Ok(m) => m,
            Err(e) => {
                failures.push(format!("{id}: 包清单解析失败 {e}"));
                continue;
            }
        };
        if manifest.id != *id {
            failures.push(format!("{id}: 包内 id {}", manifest.id));
        }
        if entry.version != manifest.version.to_string() {
            failures.push(format!("{id}: 清单版本 {} 与包版本 {}", entry.version, manifest.version));
        }
        if entry.url != format!("{id}/package.json") || entry.signature_url != format!("{id}/package.sig") {
            failures.push(format!("{id}: url/signature_url {} {}", entry.url, entry.signature_url));
        }
        if entry.sha256 != super::sha256_hex(&bytes) {
            failures.push(format!("{id}: 清单摘要与包字节不符"));
        }
        let mut pkg_codes: Vec<String> = manifest.entries.iter()
            .filter(|entry| entry.kind == aidog_plugin::EntryKind::Platform)
            .map(|entry| entry.code.clone())
            .collect();
        pkg_codes.sort();
        let mut idx_codes: Vec<String> = raw
            .as_array()
            .and_then(|a| a.iter().find(|x| x["id"] == id.as_str()))
            .and_then(|x| x["codes"].as_array())
            .map(|a| a.iter().filter_map(|c| c.as_str().map(str::to_owned)).collect())
            .unwrap_or_default();
        idx_codes.sort();
        if pkg_codes != idx_codes {
            failures.push(format!("{id}: 清单 codes {idx_codes:?} 与包内平台 {pkg_codes:?}"));
        }
        if !dirs.is_empty() && !plugins_dir.join(id).join("package.sig").is_file() {
            failures.push(format!("{id}: package.sig 缺失"));
        }
    }
    assert!(failures.is_empty(), "{failures:#?}");
}

/// 全部平台 code 恰好分属一个包，且都是已知 Protocol。
#[test]
fn every_platform_code_belongs_to_exactly_one_package() {
    let mut seen: std::collections::BTreeMap<String, String> = Default::default();
    let mut failures: Vec<String> = Vec::new();
    for m in aidog_db::test_support::all_package_manifests() {
        let id = m["id"].as_str().unwrap().to_string();
        for e in m["entries"].as_array().unwrap().iter().filter(|entry| entry["kind"] == "platform") {
            let code = e["code"].as_str().unwrap().to_string();
            if aidog_db::Protocol::from_db_str(&code) == aidog_db::Protocol::Unknown {
                failures.push(format!("{id}/{code}: 不在 Protocol 枚举"));
            }
            if let Some(prev) = seen.insert(code.clone(), id.clone()) {
                failures.push(format!("{code}: 同时在 {prev} 与 {id}"));
            }
        }
    }
    assert!(failures.is_empty(), "{failures:?}");
}

/// xai / aliyun 以官方签名经目录安装：不需要覆盖确认（不在编译期 registry）、不撞保留名，
/// 声明的 code 都是已知 Protocol。
#[tokio::test]
async fn xai_and_aliyun_install_from_catalog_without_override() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let bundled: Vec<&str> = aidog_db::registry::bundled_platform_files().iter().map(|(c, _)| *c).collect();
    for (id, bytes, expect) in [("xai", XAI_PACKAGE, vec!["xai"]), ("aliyun", ALIYUN_PACKAGE, ALIYUN_CODES.to_vec())] {
        for code in &expect {
            assert!(!bundled.contains(code), "{code} 仍在编译期 registry");
            assert_ne!(aidog_db::Protocol::from_db_str(code), aidog_db::Protocol::Unknown, "{code} 不在 Protocol 枚举");
        }
        let root = tempfile::tempdir().unwrap();
        let report = super::install_package_bytes(&db, root.path(), None, bytes, Some(&sign_manifest(bytes)), &test_pubkey(), &[], &[], None, None, "official_catalog")
            .await
            .unwrap_or_else(|e| panic!("{id}: {e}"));
        assert!(report.official);
        let mut platforms = report.platforms.clone();
        platforms.sort();
        assert_eq!(platforms, expect, "{id}");
    }
}

// ---------- 全量插件化：缺插件清单与灌种 prune 保护 ----------

/// code → 包 id 取自编进程序的官方清单 `codes` 字段：多平台包映射到包 id，不在清单里的 code 不提醒。
#[test]
fn missing_in_maps_codes_to_packages_and_skips_unknown() {
    use std::collections::HashSet;
    let catalog = super::missing::parse_code_map(MARKET_INDEX);
    assert!(catalog.len() >= 40, "清单应列出全部包，实测 {}", catalog.len());
    let set = |v: &[&str]| -> HashSet<String> { v.iter().map(|s| s.to_string()).collect() };
    let got = super::missing::missing_in(
        &set(&["openrouter", "kimi_coding", "anthropic", "mock", "my-custom"]),
        &set(&["anthropic"]),
        &catalog,
    );
    let pairs: Vec<(&str, &str)> = got.iter().map(|m| (m.code.as_str(), m.package_id.as_str())).collect();
    assert_eq!(pairs, vec![("kimi_coding", "moonshot"), ("openrouter", "openrouter")]);
    assert!(super::missing::missing_in(&set(&["openrouter"]), &set(&["openrouter"]), &catalog).is_empty());
    // 清单损坏不让命令报错
    assert!(super::missing::parse_code_map("not json").is_empty());
}

/// 命令：已有平台所用 code 中，没有已安装插件的才列出；装了对应包（这里装 zhipu）后消失。
#[tokio::test]
async fn missing_plugin_platforms_lists_in_use_codes_without_installed_plugin() {
    use aidog_db::models::Protocol;
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    for (name, proto) in [("p-or", Protocol::OpenRouter), ("p-glm", Protocol::Glm)] {
        let mut input = aidog_db::test_support::sample_platform(name);
        input.platform_type = proto.into();
        aidog_db::create_platform(&db, input).await.unwrap();
    }
    let before = super::missing::missing_plugin_platforms(&db).await.unwrap();
    let pairs: Vec<(&str, &str)> = before.iter().map(|m| (m.code.as_str(), m.package_id.as_str())).collect();
    assert_eq!(pairs, vec![("glm", "zhipu"), ("openrouter", "openrouter")]);

    let root = tempfile::tempdir().unwrap();
    let bytes = builtin_bytes_with("1.0.0");
    super::builtin::install_builtin_package(&db, root.path(), &bytes, &sign_manifest(&bytes), &test_pubkey())
        .await
        .unwrap();
    let after = super::missing::missing_plugin_platforms(&db).await.unwrap();
    let pairs: Vec<(&str, &str)> = after.iter().map(|m| (m.code.as_str(), m.package_id.as_str())).collect();
    assert_eq!(pairs, vec![("openrouter", "openrouter")]);
}

/// 灌种 prune：用户已有平台所用 code 的旧 bundled 行保留（对应市场插件可能未装），没有平台引用的 code 照旧被清。
#[tokio::test]
async fn seed_keeps_old_bundled_rows_of_in_use_codes_only() {
    use aidog_db::models::Protocol;
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    // 旧版本留下的 bundled 行：openrouter（有用户平台）与 litellm（无平台引用）。
    for (code, pkg) in [("openrouter", "openrouter"), ("litellm", "litellm")] {
        let m = aidog_db::test_support::package_manifest(pkg);
        let e = &m["entries"].as_array().unwrap()[0];
        aidog_db::upsert_platform_presets(
            &db,
            vec![aidog_db::models::PlatformPreset { code: code.into(), preset_data: e["preset"].to_string(), updated_at: 0 }],
        )
        .await
        .unwrap();
        let models: Vec<_> = e["models"]
            .as_array()
            .unwrap()
            .iter()
            .take(3)
            .filter_map(|x| aidog_db::model_entry_from_json(code, &x.to_string()))
            .collect();
        assert_eq!(models.len(), 3);
        aidog_db::upsert_model_entries(&db, models).await.unwrap();
    }
    let mut input = aidog_db::test_support::sample_platform("my-or");
    input.platform_type = Protocol::OpenRouter.into();
    aidog_db::create_platform(&db, input).await.unwrap();

    crate::gateway::price_sync::seed_registry_from_bundled(&db).await.expect("seed");

    let count = |sql: &'static str| aidog_db::test_support::raw_count(&db, sql);
    assert_eq!(count("SELECT COUNT(*) FROM platform_preset WHERE code = 'openrouter' AND source = 'bundled'").await, 1, "在用 code 的预设行保留");
    assert_eq!(count("SELECT COUNT(*) FROM model_entry WHERE platform_code = 'openrouter' AND source = 'bundled'").await, 3, "在用 code 的模型行保留");
    assert_eq!(count("SELECT COUNT(*) FROM platform_preset WHERE code = 'litellm'").await, 0, "无平台引用的预设行被清");
    assert_eq!(count("SELECT COUNT(*) FROM model_entry WHERE platform_code = 'litellm'").await, 0, "无平台引用的模型行被清");
    aidog_db::registry::invalidate_presets_cache();
}

/// 仓库全部包（用测试密钥签名）都能装进同一个库：内置包走内置通道、其余走目录通道，
/// 失败逐个收集（改包字节后签名失效，本测试不依赖仓库里的 package.sig）。
#[tokio::test]
async fn every_repo_package_installs() {
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let root = tempfile::tempdir().unwrap();
    let plugins_dir = aidog_db::test_support::plugins_dir();
    let builtin: Vec<&str> = super::builtin_package_ids();
    let mut failures: Vec<String> = Vec::new();
    let mut installed = 0usize;
    let mut ids: Vec<String> = std::fs::read_dir(&plugins_dir)
        .unwrap()
        .filter_map(|e| e.ok())
        .filter(|e| e.path().join("package.json").is_file())
        .map(|e| e.file_name().to_string_lossy().into_owned())
        .collect();
    ids.sort();
    for id in &ids {
        let bytes = std::fs::read(plugins_dir.join(id).join("package.json")).unwrap();
        let sig = sign_manifest(&bytes);
        let result = if builtin.contains(&id.as_str()) {
            super::builtin::install_builtin_package(&db, root.path(), &bytes, &sig, &test_pubkey()).await.map(|_| ())
        } else {
            super::install_package_bytes(&db, root.path(), None, &bytes, Some(&sig), &test_pubkey(), &[], &[], None, None, "official_catalog")
                .await
                .map(|_| ())
        };
        match result {
            Ok(()) => installed += 1,
            Err(e) => failures.push(format!("{id}: {e}")),
        }
    }
    assert!(failures.is_empty(), "{failures:#?}");
    assert_eq!(installed, ids.len());
    assert!(ids.len() >= 42);
}

/// 内置包装入后，云厂商密钥识别器重播种并带上包内 `key_prefixes`（例：anthropic 的 `sk-ant-`）。
#[tokio::test]
async fn builtin_install_reseeds_pii_recognizer_with_package_key_prefixes() {
    let _cache = aidog_db::test_support::PRESET_CACHE_LOCK.lock().await;
    aidog_db::registry::invalidate_presets_cache();
    let _home = HomeGuard::new();
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let read_pattern = || async {
        let cond: String = db
            .call_read_traced(None, std::panic::Location::caller(), |conn| {
                conn.query_row(
                    "SELECT conditions FROM middleware_rule WHERE is_builtin = 1 AND name = '内置·云厂商密钥脱敏'",
                    [],
                    |r| r.get(0),
                )
            })
            .await
            .unwrap();
        let v: serde_json::Value = serde_json::from_str(&cond).unwrap();
        regex::Regex::new(v["children"][0]["pattern"].as_str().unwrap()).unwrap()
    };
    let key = "token sk-ant-api03-abcdefghijklmnopqrstuvwx";
    assert!(!read_pattern().await.is_match(key), "装入前没有包提供的前缀");
    super::install_builtin_plugins(&db).await.expect("install builtin plugins");
    assert!(read_pattern().await.is_match(key), "装入内置包后识别器应识别 sk-ant- 前缀");
    aidog_db::registry::invalidate_presets_cache();
}
