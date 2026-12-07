//! 插件平台 raw 专有协议端到端（issue #282 R1b）：词表外协议端点（`protocol_raw`）经
//! 活动包清单契约核验后参与非流式聊天路由——anthropic 客户端请求由插件 wasm
//! convert_request 产出专有格式出站体（恒等夹具 = ChatRequest 序列化形状），假上游
//! 回包经 convert_response 换回客户端格式；est_cost 沿 #277 原始 code 身份计价。
//! 未注册（无包 / 停用 / 契约缺 op）维持 Unknown 隔离（500，fail closed 不变）。
//!
//! wasm 载入走 `aidog_data_dir()`（HOME 派生），用例以 HomeGuard 隔离并把模块文件
//! 写进隔离 HOME 的 `<home>/.aidog/plugins/platform/acmeraw/1.0.0/`。
//! 上游一律 127.0.0.1 回环假上游（test-no-real-calls.md），禁真实外呼。

use super::*;
use crate::gateway::models::GroupPlatformInput;
use aidog_db::models::ModelEntry;
use aidog_db::test_support::{three_file_db, HomeGuard};
use aidog_db::{
    create_plugin_platform_row, install_plugin_package, PluginEntryRow, PluginPackageInstall,
    PluginPackageRow, PluginPlatformSeed,
};
use axum::http::Request as HttpRequest;
use sha2::{Digest, Sha256};
use std::sync::Mutex;

const RAW_CODE: &str = "acme/rawdemo";
/// preset 端点 protocol 原值（词表外专有上游协议标识）。
const RAW_WIRE: &str = "acme_gateway";

/// 上游「专有格式」回包（恒等 wasm 夹具下原样回客户端；带 usage 供计费断言）。
const RAW_UPSTREAM: &str = r#"{
  "id": "msg_raw_1", "type": "message", "role": "assistant", "model": "demo-model",
  "content": [{"type": "text", "text": "raw ok"}],
  "stop_reason": "end_turn", "stop_sequence": null,
  "usage": {"input_tokens": 7, "output_tokens": 4}
}"#;

/// 记录型 stub 上游：捕获 uri/body 后固定回 (200, `response`)（回环假上游）。
async fn spawn_stub(response: &'static str) -> (String, Captures) {
    use axum::routing::any;
    let captures: Captures = std::sync::Arc::default();
    let captured = captures.clone();
    let app = axum::Router::new().fallback(any(
        move |req: HttpRequest<Body>| async move {
            let uri = req.uri().to_string();
            let bytes = axum::body::to_bytes(req.into_body(), 1 << 20).await.unwrap();
            let body = String::from_utf8_lossy(&bytes).to_string();
            captured.lock().unwrap().push(CapturedRequest { uri, body });
            (
                axum::http::StatusCode::OK,
                [("content-type", "application/json")],
                response.to_string(),
            )
        },
    ));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    tokio::spawn(async move {
        axum::serve(listener, app).await.ok();
    });
    (format!("http://{addr}"), captures)
}

struct CapturedRequest {
    uri: String,
    body: String,
}

type Captures = std::sync::Arc<Mutex<Vec<CapturedRequest>>>;

async fn make_state(db: aidog_db::Db) -> Arc<ProxyState> {
    let (log_tx, log_rx) = tokio::sync::mpsc::channel(1024);
    let state = Arc::new(ProxyState {
        db: Arc::new(db),
        middleware: Arc::new(MiddlewareEngine::new()),
        scheduler: Arc::new(crate::gateway::scheduling::SchedulerState::new()),
        sticky: Arc::new(crate::gateway::scheduling::StickyTable::new()),
        log_snapshots: dashmap::DashMap::new(),
        agg_done: std::sync::Mutex::new((
            std::collections::VecDeque::new(),
            std::collections::HashSet::new(),
        )),
        settings_cache: Arc::new(tokio::sync::RwLock::new(Default::default())),
        log_tx,
        log_queue_bytes: std::sync::atomic::AtomicU64::new(0),
    });
    spawn_log_writer(state.clone(), log_rx);
    state
}

fn messages_request(gk: &str, body: &str) -> Request {
    HttpRequest::builder()
        .method("POST")
        .uri("/v1/messages")
        .header("authorization", format!("Bearer {gk}"))
        .header("content-type", "application/json")
        .body(Body::from(body.to_string()))
        .unwrap()
}

fn anthropic_body(model: &str) -> String {
    format!(
        r#"{{"model":"{model}","max_tokens":64,"stream":false,"messages":[{{"role":"user","content":"hi"}}]}}"#
    )
}

/// raw 包 manifest：preset 端点 protocol = `acme_gateway`（词表外），契约五 op ×
/// 三客户端格式全 supported 且携带 upstream_format == acme_gateway。`drop_op` =
/// Some(op) 时该 op 不声明（验证运行时核验 fail closed 用）。
fn raw_manifest_json(drop_op: Option<&str>) -> String {
    let digest: String = Sha256::digest(identity_fixture_module())
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect();
    let mut contract = Vec::new();
    for operation in aidog_plugin::OPERATIONS {
        if drop_op == Some(*operation) {
            continue;
        }
        for format in aidog_plugin::CLIENT_FORMATS {
            contract.push(serde_json::json!({
                "endpoint": "default/0",
                "operation": operation,
                "client_format": format,
                "state": "supported",
                "binding": format!("{operation}_{format}"),
                "upstream_format": RAW_WIRE,
            }));
        }
    }
    serde_json::json!({
        "id": "acmeraw",
        "name": "Acme Raw",
        "version": "1.0.0",
        "author": "acme",
        "description": "raw proprietary protocol plugin test package",
        "engines": { "aidog": ">=0.1.0" },
        "permissions": [],
        "entries": [{
            "id": "raw0",
            "kind": "platform",
            "version": "1.0.0",
            "code": RAW_CODE,
            "preset": {
                "name": { "zh-Hans": "Acme Raw" },
                "endpoints": { "default": [{"protocol": RAW_WIRE, "base_url": "http://127.0.0.1:1"}] }
            },
            "models": [
                { "model_id": "demo-model", "price": { "input": 0.000001, "output": 0.000002 } }
            ],
            "wasm": {"path": "adapter.wasm", "interface_version": "1", "sha256": digest},
            "exports": contract.iter().filter_map(|item| item["binding"].as_str()).collect::<Vec<_>>(),
            "contract": contract
        }]
    })
    .to_string()
}

/// 恒等 wasm 夹具（与 test_plugin_cross::semantic_fixture_module 同构）：alloc 常 0、
/// convert_request_* = 恒等（出站 = ChatRequest 序列化）、convert_response_* = 恒等。
fn identity_fixture_module() -> Vec<u8> {
    fn leb(mut n: u64) -> Vec<u8> {
        let mut bytes = Vec::new();
        loop {
            let byte = (n & 0x7f) as u8;
            n >>= 7;
            bytes.push(if n == 0 { byte } else { byte | 0x80 });
            if n == 0 { return bytes; }
        }
    }
    fn section(module: &mut Vec<u8>, id: u8, data: &[u8]) {
        module.push(id);
        module.extend(leb(data.len() as u64));
        module.extend_from_slice(data);
    }
    let mut module = b"\0asm\x01\0\0\0".to_vec();
    section(&mut module, 1, &[2, 0x60, 1, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 1, 0x7e]);
    section(&mut module, 3, &[2, 0, 1]);
    section(&mut module, 5, &[1, 0, 1]);
    let export_count = 2u8 + (aidog_plugin::OPERATIONS.len() * aidog_plugin::CLIENT_FORMATS.len()) as u8;
    let mut exports = vec![export_count, 6, b'm', b'e', b'm', b'o', b'r', b'y', 2, 0, 5, b'a', b'l', b'l', b'o', b'c', 0, 0];
    // 契约声明的全部 op × format 均导出为同一恒等函数（Runtime::new 校验导出齐全）。
    for operation in aidog_plugin::OPERATIONS {
        for format in aidog_plugin::CLIENT_FORMATS {
            let name = format!("{operation}_{format}");
            exports.extend(leb(name.len() as u64));
            exports.extend(name.as_bytes());
            exports.extend([0, 1]);
        }
    }
    section(&mut module, 7, &exports);
    // func0（alloc）= i32.const 0；func1（恒等）= local.get 1 → i64（out_ptr=0, out_len=输入长）。
    section(&mut module, 10, &[2, 4, 0, 0x41, 0, 0x0b, 5, 0, 0x20, 1, 0xad, 0x0b]);
    module
}

/// HomeGuard 隔离下安装 raw wasm 包：模块文件写进隔离 HOME（for_chat 读取布局），
/// manifest / 条目 / 模型价直写入库（绕过安装管线的 wasm 导出核验，与 test_plugin_cross 同口径）。
async fn install_raw_package(db: &aidog_db::Db, home: &HomeGuard, manifest_json: String) {
    let module_dir = home.dir.path().join(".aidog/plugins/platform/acmeraw/1.0.0");
    std::fs::create_dir_all(&module_dir).unwrap();
    std::fs::write(module_dir.join("adapter.wasm"), identity_fixture_module()).unwrap();
    install_plugin_package(
        db,
        PluginPackageInstall {
            package: PluginPackageRow {
                id: "acmeraw".into(),
                version: "1.0.0".into(),
                official: false,
                trusted_author_fp: String::new(),
                manifest_json,
                installed_at: 1000,
                updated_at: 1000,
                install_source: "sideload".into(),
                enabled: true,
            },
            entries: vec![PluginEntryRow {
                package_id: "acmeraw".into(),
                entry_id: "raw0".into(),
                kind: "platform".into(),
                status: "active".into(),
                code: RAW_CODE.into(),
                r#type: String::new(),
                config_json: "{}".into(),
            }],
            presets: vec![],
            models: vec![ModelEntry {
                platform_code: RAW_CODE.into(),
                model_id: "demo-model".into(),
                display_name: String::new(),
                canonical_model: "demo-model".into(),
                family: "demo".into(),
                version: "1".into(),
                predecessor: String::new(),
                capabilities: vec!["text".into()],
                builtin_tools_excluded: vec![],
                max_input_tokens: Some(131072),
                max_output_tokens: Some(32768),
                context_window: Some(131072),
                official: true,
                price_data: r#"{"model_id":"demo-model","price":{"input":0.000001,"output":0.000002}}"#.into(),
                updated_at: 0,
            }],
        },
    )
    .await
    .unwrap();
}

/// 平台行：raw 端点（protocol = acme_gateway → protocol_raw 原值保留）指 stub + 建组挂平台。
async fn setup_raw_group(state: &Arc<ProxyState>, gk: &str, base_url: &str) -> u64 {
    create_plugin_platform_row(
        &state.db,
        PluginPlatformSeed {
            code: RAW_CODE.into(),
            name: "raw 平台".into(),
            endpoints_json: format!(
                r#"[{{"protocol":"{RAW_WIRE}","base_url":"{base_url}"}}]"#
            ),
            quota_contract: false,
        },
    )
    .await
    .unwrap();
    let caller = std::panic::Location::caller();
    let code = RAW_CODE.to_string();
    let plat_id: i64 = state
        .db
        .call_read_platform_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT id FROM platform WHERE platform_type = ?1 AND deleted_at = 0",
                rusqlite::params![code],
                |r| r.get(0),
            )
        })
        .await
        .unwrap();
    let group = aidog_db::create_group(
        &state.db,
        aidog_db::test_support::sample_group(gk, vec![]),
    )
    .await
    .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        group.id,
        &[GroupPlatformInput {
            platform_id: plat_id as u64,
            priority: Some(0),
            weight: Some(1),
            level_priority: Some(0),
        }],
    )
    .await
    .unwrap();
    plat_id as u64
}

/// 行为 1（e2e）：raw 端点平台承接 anthropic 客户端非流式聊天——出站为 wasm 恒等产物
/// （ChatRequest 序列化形状），URL = raw 端点 base_url 原样（无 wire path 后缀，axum 空
/// path 记 "/"）；客户端收上游回包（convert_response 恒等）；est_cost 按 #277 原始 code
/// 模型条目价计（7×1e-6 + 4×2e-6 = 1.5e-5）。
#[tokio::test]
async fn raw_protocol_plugin_chat_end_to_end() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(RAW_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_raw_package(&state.db, &_home, raw_manifest_json(None)).await;
    setup_raw_group(&state, "gkraw", &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkraw", &anthropic_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "raw 端点平台应承接非流式聊天");
    let body = axum::body::to_bytes(resp.into_body(), 1 << 20).await.unwrap();
    let client_json: serde_json::Value = serde_json::from_slice(&body).unwrap();
    assert_eq!(client_json["id"], "msg_raw_1", "客户端收上游回包（恒等转换）");
    assert_eq!(client_json["content"][0]["text"], "raw ok");

    {
        let caps = upstream.1.lock().unwrap();
        assert_eq!(caps.len(), 1, "恰一次上游调用");
        assert_eq!(caps[0].uri, "/", "raw 端点 base_url 即完整 URL，无 path 后缀");
        let outbound: serde_json::Value = serde_json::from_str(&caps[0].body).unwrap();
        assert_eq!(outbound["model"], "demo-model", "出站 = wasm 恒等产物（含 model remap）");
        assert_eq!(outbound["max_tokens"], 64);
    }

    // 日志经队列异步落库：读行前先冲队列，否则读到的是首写的待完成行（est_cost 尚未回填）。
    super::log::flush_log_queue(&state).await;
    let summary = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
    let summary = summary.first().expect("成功请求落 proxy_log").clone();
    let row = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap().unwrap();
    assert!(
        (row.est_cost - 1.5e-5).abs() < 1e-9,
        "est_cost 须按原始 code 模型条目价（7×1e-6+4×2e-6）计，实得 {}",
        row.est_cost
    );
}

/// 行为 2（fail closed）：同一 raw 平台在包未注册 / 契约缺 op 两态下维持 Unknown
/// 隔离——500、不触达上游。
#[tokio::test]
async fn raw_platform_stays_fail_closed_without_verified_package() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(RAW_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    setup_raw_group(&state, "gkclosed", &upstream.0).await;

    // 未注册任何包
    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkclosed", &anthropic_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::INTERNAL_SERVER_ERROR, "未注册 raw 平台必须拒绝");
    assert_eq!(upstream.1.lock().unwrap().len(), 0, "不得触达上游");

    // 契约缺一个 op → 运行时核验不过 → 照旧拒绝
    install_raw_package(&state.db, &_home, raw_manifest_json(Some("parse_sse"))).await;
    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkclosed", &anthropic_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::INTERNAL_SERVER_ERROR, "契约缺 op 的 raw 平台必须拒绝");
    assert_eq!(upstream.1.lock().unwrap().len(), 0, "不得触达上游");
}

/// 行为 3（停用即时生效）：完整契约包停用 → 拒绝；重新启用 → 恢复承接。
#[tokio::test]
async fn raw_platform_toggles_with_package_enabled() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(RAW_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_raw_package(&state.db, &_home, raw_manifest_json(None)).await;
    setup_raw_group(&state, "gktoggle", &upstream.0).await;

    aidog_db::set_plugin_package_enabled(&state.db, "acmeraw".into(), false).await.unwrap();
    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gktoggle", &anthropic_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::NOT_IMPLEMENTED, "停用包的 raw 平台必须拒绝（停用即候选整组清空 → GroupNoPlatforms → 501 路由兜底映射）");
    assert_eq!(upstream.1.lock().unwrap().len(), 0, "不得触达上游");

    aidog_db::set_plugin_package_enabled(&state.db, "acmeraw".into(), true).await.unwrap();
    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gktoggle", &anthropic_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "重新启用后 raw 平台应恢复承接");
    assert_eq!(upstream.1.lock().unwrap().len(), 1, "仅启用后那一次触达上游");
}

/// 行为 3（重启身份回归，文件库）：安装 + 平台行落库后 drop 连接重开 Db，
/// raw code / 端点 protocol_raw / 条目激活态逐项保留（再发请求仍 200）。
#[tokio::test]
async fn raw_identity_survives_restart() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(RAW_UPSTREAM).await;
    let (db, dir) = three_file_db().await;
    install_raw_package(&db, &_home, raw_manifest_json(None)).await;
    {
        let state = make_state(db).await;
        setup_raw_group(&state, "gkrestart", &upstream.0).await;
        // state（连带 Db 连接）出块即释放，模拟进程重启。
    }
    // dir（TempDir）持有所属文件路径；重开同一文件库。
    let main = dir.path().join("aidog.db");
    let db = aidog_db::Db::new(main.to_str().unwrap()).await.unwrap();

    let caller = std::panic::Location::caller();
    let (plat_type, endpoints_json): (String, String) = db
        .call_read_platform_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT platform_type, endpoints FROM platform WHERE deleted_at = 0 LIMIT 1",
                [],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
        })
        .await
        .unwrap();
    assert_eq!(plat_type, RAW_CODE, "重启后平台原始 code 保留");
    let endpoints: Vec<aidog_db::models::PlatformEndpoint> =
        serde_json::from_str(&endpoints_json).unwrap();
    assert_eq!(
        endpoints[0].protocol_raw.as_deref(),
        Some(RAW_WIRE),
        "重启后端点 raw 协议标识保留"
    );
    let pinned = crate::plugin_cmd::PinnedPluginEntry::read(&db, RAW_CODE).await.unwrap();
    assert!(pinned.is_some(), "重启后活动条目身份核验仍可解析");

    // 重启后端到端（棒 B 口径）：身份 / 端点 / 计价三链完整——再发请求仍 200，
    // est_cost 仍按原始 code 模型条目价计（7×1e-6 + 4×2e-6 = 1.5e-5）。
    let state = make_state(db).await;
    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkrestart", &anthropic_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "重启后 raw 平台应承接非流式聊天");
    assert_eq!(upstream.1.lock().unwrap().len(), 1, "重启后恰一次上游调用");
    super::log::flush_log_queue(&state).await;
    let summary = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
    let summary = summary.first().expect("重启后请求落 proxy_log").clone();
    let row = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap().unwrap();
    assert!(
        (row.est_cost - 1.5e-5).abs() < 1e-9,
        "重启后 est_cost 仍按原始 code 价计，实得 {}",
        row.est_cost
    );
}
