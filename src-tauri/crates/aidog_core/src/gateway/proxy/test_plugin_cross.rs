//! 插件平台跨协议聊天端到端（issue #262）：wasm 契约声明的 openai 端点承接 anthropic
//! 客户端请求，宿主跳过 convert_request、插件 wasm 直接产出出站体；响应侧同一
//! adapter convert_response 换回客户端格式。覆盖：e2e 跨协议转发、双客户端语义等价
//! （工具调用 id/名称/参数、停止原因、usage，样本落盘 + 对比脚本）、extra 三策略
//! （reject / omit / passthrough）。
//!
//! wasm 载入走 `aidog_data_dir()`（HOME 派生），用例以 HomeGuard 隔离并把模块文件
//! 写进隔离 HOME 的 `<home>/.aidog/plugins/platform/acme/1.0.0/`。
//! openai 客户端对 openai 端点走既有同协议直配路径（#267 直配语义），等价判定仍按
//! 两客户端输出对比。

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

const CODE: &str = "acme/demo";
/// 同包第二平台条目 code（多平台条目包回归用）。
const CODE2: &str = "acme/demo2";

/// 上游 openai 形状响应：工具调用 id/名称/参数、停止原因、usage 三类字段齐备，
/// 供双客户端等价判定。
const OPENAI_UPSTREAM: &str = r#"{
  "id": "chatcmpl-1", "object": "chat.completion", "model": "demo-model",
  "choices": [{
    "index": 0,
    "message": {
      "role": "assistant", "content": null,
      "tool_calls": [{"id": "call_1", "type": "function",
        "function": {"name": "get_weather", "arguments": "{\"city\":\"sf\"}"}}]
    },
    "finish_reason": "tool_calls"
  }],
  "usage": {"prompt_tokens": 7, "completion_tokens": 4, "total_tokens": 11}
}"#;

/// 记录型 stub 上游：捕获 uri/headers/body 后固定回 (200, `response`)（回环假上游）。
async fn spawn_stub(response: &'static str) -> (String, Captures) {
    use axum::routing::any;
    let captures: Captures = std::sync::Arc::default();
    let captured = captures.clone();
    let app = axum::Router::new().fallback(any(
        move |req: HttpRequest<Body>| async move {
            let uri = req.uri().to_string();
            let headers: Vec<(String, String)> = req
                .headers()
                .iter()
                .map(|(k, v)| (k.as_str().to_string(), v.to_str().unwrap_or("").to_string()))
                .collect();
            let bytes = axum::body::to_bytes(req.into_body(), 1 << 20).await.unwrap();
            let body = String::from_utf8_lossy(&bytes).to_string();
            captured.lock().unwrap().push(CapturedRequest { uri, headers, body });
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

/// stub 捕获结构（与 test_plugin_chat 同形状，模块内自含）。
struct CapturedRequest {
    uri: String,
    #[allow(dead_code)]
    headers: Vec<(String, String)>,
    body: String,
}

type Captures = std::sync::Arc<Mutex<Vec<CapturedRequest>>>;

/// 带 extra 声明的 wasm 包 manifest。`extra_policy`：None = 缺省 passthrough。
/// base_url 用占位（路由真值在平台行 endpoints_json，for_chat 只读协议）。
fn wasm_manifest_json(extra_policy: Option<&str>) -> String {
    wasm_manifest_entries_json(&[(CODE, "openai")], extra_policy)
}

/// 多平台条目包 manifest：`entries` = (code, protocol) 列表，每条目独立契约
/// （default/0 全格式 supported）与单端点 preset；wasm 模块共用同一文件。
fn wasm_manifest_entries_json(entries: &[(&str, &str)], extra_policy: Option<&str>) -> String {
    let digest: String = Sha256::digest(semantic_fixture_module(false))
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect();
    let entry_values: Vec<serde_json::Value> = entries
        .iter()
        .enumerate()
        .map(|(index, (code, protocol))| {
            let mut contract = Vec::new();
            for operation in aidog_plugin::OPERATIONS {
                for format in aidog_plugin::CLIENT_FORMATS {
                    let supported = matches!(*operation, "convert_request" | "convert_response");
                    let mut item = serde_json::json!({
                        "endpoint": "default/0",
                        "operation": operation,
                        "client_format": format,
                        "state": if supported { "supported" } else { "unsupported" },
                    });
                    if supported {
                        item["binding"] = format!("{operation}_{format}").into();
                    }
                    if let Some(policy) = extra_policy.filter(|_| *operation == "convert_request") {
                        item["extra_fields"] = serde_json::json!(policy);
                    }
                    contract.push(item);
                }
            }
            serde_json::json!({
                "id": format!("e{index}"),
                "kind": "platform",
                "version": "1.0.0",
                "code": code,
                "preset": {
                    "name": { "zh-Hans": "Acme" },
                    "endpoints": { "default": [{"protocol": protocol, "base_url": "http://127.0.0.1:1"}] }
                },
                "models": [
                    { "model_id": "demo-model", "price": { "input": 0.000001, "output": 0.000002 } }
                ],
                "wasm": {"path": "adapter.wasm", "interface_version": "1", "sha256": digest},
                "exports": contract.iter().filter_map(|item| item["binding"].as_str()).collect::<Vec<_>>(),
                "contract": contract
            })
        })
        .collect();
    serde_json::json!({
        "id": "acme",
        "name": "Acme",
        "version": "1.0.0",
        "author": "acme",
        "description": "plugin cross-protocol chat test package",
        "engines": { "aidog": ">=0.1.0" },
        "permissions": [],
        "entries": entry_values
    })
    .to_string()
}

/// HomeGuard 隔离下安装 wasm 包：manifest 入库 + 模块文件写进隔离
/// `<home>/.aidog/plugins/platform/acme/1.0.0/adapter.wasm`（for_chat 的读取布局）。
/// `codes` = manifest 内 platform 条目的 code 列表（DB entry 行 + 每码一条模型价）。
async fn install_wasm_package(
    db: &aidog_db::Db,
    home: &HomeGuard,
    manifest_json: String,
    codes: &[&str],
) {
    let module_dir = home.dir.path().join(".aidog/plugins/platform/acme/1.0.0");
    std::fs::create_dir_all(&module_dir).unwrap();
    std::fs::write(module_dir.join("adapter.wasm"), semantic_fixture_module(false)).unwrap();
    let entries: Vec<PluginEntryRow> = codes
        .iter()
        .enumerate()
        .map(|(index, code)| PluginEntryRow {
            package_id: "acme".into(),
            entry_id: format!("e{index}"),
            kind: "platform".into(),
            status: "active".into(),
            code: (*code).into(),
            r#type: String::new(),
            config_json: "{}".into(),
        })
        .collect();
    let models: Vec<ModelEntry> = codes
        .iter()
        .map(|code| ModelEntry {
            platform_code: (*code).into(),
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
        })
        .collect();
    install_plugin_package(
        db,
        PluginPackageInstall {
            package: PluginPackageRow {
                id: "acme".into(),
                version: "1.0.0".into(),
                official: true,
                trusted_author_fp: String::new(),
                manifest_json,
                installed_at: 1000,
                updated_at: 1000,
                install_source: "sideload".into(),
                enabled: true,
            },
            entries,
            presets: vec![],
            models,
        },
    )
    .await
    .unwrap();
}

async fn install_wasm_acme(db: &aidog_db::Db, home: &HomeGuard, extra_policy: Option<&str>) {
    install_wasm_package(db, home, wasm_manifest_json(extra_policy), &[CODE]).await;
}

/// B2 直建平台行：平台端点表 = `protocol` 端点指 stub（与包声明一致），建组挂平台。
async fn setup_plugin_group_proto(
    state: &Arc<ProxyState>,
    gk: &str,
    code: &str,
    protocol: &str,
    base_url: &str,
) -> u64 {
    create_plugin_platform_row(
        &state.db,
        PluginPlatformSeed {
            code: code.into(),
            name: "插件平台".into(),
            quota_contract: false,
            endpoints_json: format!(r#"[{{"protocol":"{protocol}","base_url":"{base_url}"}}]"#),
        },
    )
    .await
    .unwrap();
    let caller = std::panic::Location::caller();
    let code = code.to_string();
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
    let group = aidog_db::create_group(&state.db, aidog_db::test_support::sample_group(gk, vec![]))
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

/// 单码 openai 平台便捷封装（既有用例入口）。
async fn setup_plugin_group_openai(state: &Arc<ProxyState>, gk: &str, base_url: &str) -> u64 {
    setup_plugin_group_proto(state, gk, CODE, "openai", base_url).await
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

fn openai_request(gk: &str, body: &str) -> Request {
    HttpRequest::builder()
        .method("POST")
        .uri("/v1/chat/completions")
        .header("authorization", format!("Bearer {gk}"))
        .header("content-type", "application/json")
        .body(Body::from(body.to_string()))
        .unwrap()
}

/// anthropic 客户端请求体；`extra_field` = 带未建模顶层字段 top_k。
fn anthropic_body(model: &str, extra_field: bool) -> String {
    let extra = if extra_field { r#","top_k":40"# } else { "" };
    format!(
        r#"{{"model":"{model}","max_tokens":64,"stream":false,"messages":[{{"role":"user","content":"hi"}}]{extra}}}"#
    )
}

fn openai_body(model: &str) -> String {
    format!(r#"{{"model":"{model}","stream":false,"messages":[{{"role":"user","content":"hi"}}]}}"#)
}

/// 样本落盘目录（env `PLUGIN_CROSS_SAMPLES_DIR` 可覆盖；CI 可作工件上传）。
/// 默认 = 仓库根 .tmp/issue-262/samples（CARGO_MANIFEST_DIR = src-tauri），
/// 与 scripts/check-plugin-cross-samples.mjs 的默认读取目录一致。
fn samples_dir() -> std::path::PathBuf {
    std::env::var_os("PLUGIN_CROSS_SAMPLES_DIR")
        .map(std::path::PathBuf::from)
        .unwrap_or_else(|| {
            std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../../../.tmp/issue-262/samples")
        })
}

/// 行为 1（e2e 跨协议）：anthropic 客户端 → 插件 openai 端点。出站 body 为插件 wasm
/// 的恒等产物（ChatRequest 序列化形状，跳过宿主 convert_request），URL 落 openai
/// 端点 /chat/completions；响应经 convert_response 原样回客户端。
#[tokio::test]
async fn cross_protocol_plugin_chat_via_wasm() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(OPENAI_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_wasm_acme(&state.db, &_home, None).await;
    setup_plugin_group_openai(&state, "gkcross", &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkcross", &anthropic_body("demo-model", false)),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "跨协议插件聊天应成功");
    let body = axum::body::to_bytes(resp.into_body(), 1 << 20).await.unwrap();
    let client_json: serde_json::Value = serde_json::from_slice(&body).unwrap();
    assert_eq!(client_json["id"], "chatcmpl-1", "客户端收到上游响应体（恒等转换）");
    assert_eq!(client_json["choices"][0]["finish_reason"], "tool_calls");

    let caps = upstream.1.lock().unwrap();
    assert_eq!(caps.len(), 1, "恰一次上游调用");
    assert_eq!(caps[0].uri, "/chat/completions", "出站落 openai 端点路径");
    let outbound: serde_json::Value = serde_json::from_str(&caps[0].body).unwrap();
    // 恒等 wasm：出站 = ChatRequest 序列化（含 model remap、max_tokens），无宿主 wire 改写痕迹。
    assert_eq!(outbound["model"], "demo-model");
    assert_eq!(outbound["max_tokens"], 64);
    assert_eq!(outbound["messages"][0]["role"], "user");
}

/// 固定夹具：各操作使用独立导出名，语义样本的 Anthropic 响应使用固定消息。
fn semantic_fixture_module(anthropic_response: bool) -> Vec<u8> {
    const RESPONSE: &str = r#"{"id":"msg_1","type":"message","role":"assistant","model":"demo-model","content":[{"type":"tool_use","id":"call_1","name":"get_weather","input":{"city":"sf"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":7,"output_tokens":4}}"#;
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
    section(&mut module, 3, &[3, 0, 1, 1]);
    section(&mut module, 5, &[1, 0, 1]);
    let mut exports = vec![8, 6, b'm', b'e', b'm', b'o', b'r', b'y', 2, 0, 5, b'a', b'l', b'l', b'o', b'c', 0, 0];
    for operation in ["convert_request", "convert_response"] {
        for format in aidog_plugin::CLIENT_FORMATS {
            let name = format!("{operation}_{format}");
            exports.extend(leb(name.len() as u64));
            exports.extend(name.as_bytes());
            exports.extend([0, if anthropic_response && operation == "convert_response" && *format == "claude_code" { 2 } else { 1 }]);
        }
    }
    section(&mut module, 7, &exports);
    let mut code = vec![3, 4, 0, 0x41, 0, 0x0b, 5, 0, 0x20, 1, 0xad, 0x0b];
    let mut response = vec![0, 0x42];
    let mut packed = leb((8192_u64 << 32) | RESPONSE.len() as u64);
    if packed.last().unwrap() & 0x40 != 0 { *packed.last_mut().unwrap() |= 0x80; packed.push(0); }
    response.extend(packed);
    response.push(0x0b);
    code.extend(leb(response.len() as u64));
    code.extend(response);
    section(&mut module, 10, &code);
    let mut data = vec![1, 0, 0x41, 0x80, 0xc0, 0, 0x0b];
    data.extend(leb(RESPONSE.len() as u64));
    data.extend(RESPONSE.as_bytes());
    section(&mut module, 11, &data);
    module
}

/// 行为 2（双客户端等价 + 样本归档）：同一上游响应对 anthropic（wasm 跨协议）/
/// openai（同协议直配）两客户端各走完整链，提取工具调用 id/名称/参数、停止原因、
/// usage 落样本文件；断言三类字段逐字段等价（对比脚本
/// `scripts/check-plugin-cross-samples.mjs` 对归档样本复核同一口径）。
#[tokio::test]
async fn dual_client_semantic_equivalence_with_samples() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    // 样本任务同时提供 guest 和输出目录。常规测试无需安装 WASM 编译目标。
    let Some(guest) = std::env::var_os("PLUGIN_CROSS_GUEST_WASM") else {
        assert!(std::env::var_os("PLUGIN_CROSS_SAMPLES_DIR").is_none(), "sample CI must provide the WASM guest");
        return;
    };
    let module = std::fs::read(guest).expect("read guest WASM");
    let _home = HomeGuard::new();
    const SECOND_UPSTREAM: &str = r#"{"id":"chatcmpl-2","object":"chat.completion","model":"demo-model","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_2","type":"function","function":{"name":"lookup","arguments":"{\"city\":\"ny\"}"}}]},"finish_reason":"length"}],"usage":{"prompt_tokens":19,"completion_tokens":8,"total_tokens":27}}"#;
    for (case, upstream_body, expected) in [
        ("first", OPENAI_UPSTREAM, serde_json::json!({"tool_call_id":"call_1","tool_call_name":"get_weather","tool_call_arguments":{"city":"sf"},"stop_reason":"tool_use","usage":{"input_tokens":7,"output_tokens":4}})),
        ("second", SECOND_UPSTREAM, serde_json::json!({"tool_call_id":"call_2","tool_call_name":"lookup","tool_call_arguments":{"city":"ny"},"stop_reason":"max_tokens","usage":{"input_tokens":19,"output_tokens":8}})),
    ] {
    let upstream = spawn_stub(upstream_body).await;
    let state = make_state(three_file_db().await.0).await;
    setup_plugin_group_openai(&state, "gkequiv", &upstream.0).await;
    let mut manifest: serde_json::Value = serde_json::from_str(&wasm_manifest_json(None)).unwrap();
    let digest: String = Sha256::digest(&module).iter().map(|b| format!("{b:02x}")).collect();
    manifest["entries"][0]["wasm"]["sha256"] = digest.into();
    let package_dir = _home.dir.path().join("sample-package");
    std::fs::create_dir_all(&package_dir).unwrap();
    std::fs::write(package_dir.join("adapter.wasm"), &module).unwrap();
    let pubkey = aidog_plugin::official_pubkey().unwrap();
    let mut invalid = manifest.clone();
    invalid["entries"][0]["contract"][0]["binding"] = "missing_binding".into();
    invalid["entries"][0]["exports"][0] = "missing_binding".into();
    std::fs::write(package_dir.join(aidog_plugin::PACKAGE_FILE), invalid.to_string()).unwrap();
    let error = crate::plugin_cmd::install_package_from_dir(
        &state.db, &package_dir, &pubkey, &[], &[], None,
    ).await.expect_err("不存在的 WASM binding 必须拒装");
    assert!(error.contains("无效 WASM"), "拒装原因应为 WASM 校验: {error}");
    std::fs::write(package_dir.join(aidog_plugin::PACKAGE_FILE), manifest.to_string()).unwrap();
    crate::plugin_cmd::install_package_from_dir(
        &state.db, &package_dir, &pubkey, &[], &[], None,
    ).await.expect("真实安装管线应接受样本包");

    let mut samples = serde_json::Map::new();
    for (name, req) in [
        (
            "anthropic_client",
            messages_request("gkequiv", &anthropic_body("demo-model", false)),
        ),
        (
            "openai_client",
            openai_request("gkequiv", &openai_body("demo-model")),
        ),
    ] {
        let resp = handle_proxy(AxumState(state.clone()), req).await;
        assert_eq!(resp.status(), StatusCode::OK, "{name} 应成功");
        let bytes = axum::body::to_bytes(resp.into_body(), 1 << 20).await.unwrap();
        let json: serde_json::Value = serde_json::from_slice(&bytes).unwrap();
        let sample = if name == "anthropic_client" {
            assert_eq!(json["type"], "message");
            assert_eq!(json["role"], "assistant");
            assert_eq!(json["content"][0]["type"], "tool_use");
            assert_eq!(json["stop_reason"], expected["stop_reason"]);
            serde_json::json!({
                "tool_call_id": json["content"][0]["id"],
                "tool_call_name": json["content"][0]["name"],
                "tool_call_arguments": json["content"][0]["input"],
                "stop_reason": json["stop_reason"],
                "usage": {"input_tokens": json["usage"]["input_tokens"], "output_tokens": json["usage"]["output_tokens"]},
            })
        } else {
            assert_eq!(json["object"], "chat.completion");
            assert_eq!(json["choices"][0]["message"]["role"], "assistant");
            assert_eq!(json["choices"][0]["message"]["tool_calls"][0]["type"], "function");
            let stop_reason = match json["choices"][0]["finish_reason"].as_str().unwrap() {
                "tool_calls" => "tool_use", "length" => "max_tokens", other => panic!("unexpected finish reason: {other}"),
            };
            let arguments = json["choices"][0]["message"]["tool_calls"][0]["function"]["arguments"].as_str().unwrap();
            serde_json::json!({
                "tool_call_id": json["choices"][0]["message"]["tool_calls"][0]["id"],
                "tool_call_name": json["choices"][0]["message"]["tool_calls"][0]["function"]["name"],
                "tool_call_arguments": serde_json::from_str::<serde_json::Value>(arguments).unwrap(),
                "stop_reason": stop_reason,
                "usage": {"input_tokens": json["usage"]["prompt_tokens"], "output_tokens": json["usage"]["completion_tokens"]},
            })
        };
        assert_eq!(sample, expected, "{case}: {name} 的必要字段必须匹配上游");
        samples.insert(name.into(), sample);
    }

    {
        let caps = upstream.1.lock().unwrap();
        assert_eq!(caps.len(), 2, "两客户端均须调用同一假上游");
        assert!(caps.iter().all(|cap| cap.uri == "/chat/completions"));
    }

    // 样本落盘归档（env 可重定向；CI 上传工件）。
    let dir = samples_dir();
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(
        dir.join(format!("dual-client-equivalence-{case}.json")),
        serde_json::to_string_pretty(&serde_json::Value::Object(samples.clone())).unwrap(),
    )
    .unwrap();

    // 测试内直接断言等价（CI 红/绿不依赖工件）；脚本对归档样本复核同一口径。
    let a = &samples["anthropic_client"];
    let b = &samples["openai_client"];
    for field in ["tool_call_id", "tool_call_name", "tool_call_arguments", "stop_reason", "usage"] {
        assert_eq!(a[field], b[field], "字段 {field} 双客户端须逐字段等价");
    }
    }
}

#[tokio::test]
async fn cross_protocol_plugin_stream_via_installed_wasm() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let Some(wasm_path) = std::env::var_os("PLUGIN_CROSS_GUEST_WASM") else {
        assert!(std::env::var_os("PLUGIN_CROSS_SAMPLES_DIR").is_none(), "sample CI must provide the WASM guest");
        return;
    };
    let home = HomeGuard::new();
    let module = std::fs::read(wasm_path).expect("read guest WASM");
    let calls = Arc::new(std::sync::atomic::AtomicUsize::new(0));
    let upstream_calls = calls.clone();
    // 客户端收到终帧后才注入上游错误，避免断连抢在终帧之前。
    let (terminal_tx, terminal_rx) = tokio::sync::watch::channel(false);
    let app = axum::Router::new().fallback(axum::routing::any(move || {
        let call = upstream_calls.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
        let terminal_rx = terminal_rx.clone();
        async move {
            let mut chunks: Vec<&'static [u8]> = vec![
                b"data: {\"usage\":{\"prompt_tokens\":17,\"completion_tokens\":0}}\n\n",
                b"data: {\"usage\":{\"prompt_tokens\":17,\"completion_tokens\":9}}\n\n",
                b"event: plugin_",
                b"text\ndata: {\"text\":\"wasm ",
                b"converted\"}\n\n",
            ];
            if call == 0 || call == 3 || call == 4 || call == 5 {
                chunks.extend([b"event: plugin_stop\ndata: {}\n\n".as_slice(), b"data: [DO", b"NE]\n", b"\n"]);
            } else if call == 1 {
                chunks.push(b"event: plugin_stop\ndata: [DONE]\n");
            }
            if call == 5 {
                // Stop 发布后上游残帧：流末 framer 持半帧 → 哨兵按上游截断记 502
                chunks.push(b"data: {\"truncated\"");
            }
            let stream = futures::StreamExt::then(futures::stream::iter(chunks), |chunk| async move {
                tokio::time::sleep(std::time::Duration::from_millis(20)).await;
                Ok::<_, std::io::Error>(axum::body::Bytes::from_static(chunk))
            });
            // call 4：Stop 发布后上游掐断（错误帧路径）→ 502
            let stream: std::pin::Pin<Box<dyn futures::Stream<Item = Result<axum::body::Bytes, std::io::Error>> + Send>> = if call == 4 {
                let error = futures::stream::once(async move {
                    let mut terminal_rx = terminal_rx;
                    tokio::time::timeout(std::time::Duration::from_secs(5), terminal_rx.wait_for(|seen| *seen))
                        .await.expect("客户端等待终帧超时").expect("终帧确认通道关闭");
                    Err(std::io::Error::new(std::io::ErrorKind::ConnectionReset, "mock upstream reset"))
                });
                Box::pin(futures::StreamExt::chain(stream, error))
            } else {
                Box::pin(stream)
            };
            let tail = if call == 2 || call == 3 {
                futures::future::Either::Left(futures::stream::pending())
            } else {
                futures::future::Either::Right(futures::stream::empty())
            };
            let body = Body::from_stream(futures::StreamExt::chain(stream, tail));
            ([ ("content-type", "text/event-stream") ], body)
        }
    }));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    let state = make_state(three_file_db().await.0).await;
    setup_plugin_group_openai(&state, "gkstream", &format!("http://{addr}")).await;
    state.db.call_proxy_log_traced(None, std::panic::Location::caller(), |conn| {
        conn.execute_batch(
            "CREATE TABLE stream_terminal_writes (request_id TEXT NOT NULL);
             CREATE TRIGGER count_stream_terminal_insert AFTER INSERT ON proxy_log
             WHEN NEW.done = 1 AND NEW.status_code != 0 BEGIN
                 INSERT INTO stream_terminal_writes VALUES (NEW.id);
             END;
             CREATE TRIGGER count_stream_terminal_update AFTER UPDATE ON proxy_log
             WHEN NEW.done = 1 AND NEW.status_code != 0 BEGIN
                 INSERT INTO stream_terminal_writes VALUES (NEW.id);
             END;",
        )
    }).await.unwrap();

    let mut manifest: serde_json::Value = serde_json::from_str(&wasm_manifest_json(None)).unwrap();
    let digest: String = Sha256::digest(&module).iter().map(|b| format!("{b:02x}")).collect();
    manifest["entries"][0]["wasm"]["sha256"] = digest.into();
    let entry = &mut manifest["entries"][0];
    let contract = entry["contract"].as_array_mut().unwrap();
    let binding = contract.iter_mut().find(|item| {
        item["operation"] == "parse_sse" && item["client_format"] == "claude_code"
    }).unwrap();
    binding["state"] = "supported".into();
    binding["binding"] = "parse_sse_claude_code".into();
    entry["exports"].as_array_mut().unwrap().push("parse_sse_claude_code".into());
    let package_dir = home.dir.path().join("stream-package");
    std::fs::create_dir_all(&package_dir).unwrap();
    std::fs::write(package_dir.join("adapter.wasm"), module).unwrap();
    std::fs::write(package_dir.join(aidog_plugin::PACKAGE_FILE), manifest.to_string()).unwrap();
    let pubkey = aidog_plugin::official_pubkey().unwrap();
    crate::plugin_cmd::install_package_from_dir(&state.db, &package_dir, &pubkey, &[], &[], None)
        .await.expect("真实安装管线应接受流式插件包");

    let body = anthropic_body("demo-model", false).replace("\"stream\":false", "\"stream\":true");
    for expected in 1..=6 {
        terminal_tx.send_replace(false);
        let resp = handle_proxy(AxumState(state.clone()), messages_request("gkstream", &body)).await;
        assert_eq!(resp.status(), StatusCode::OK);
        let response_body = resp.into_body();
        if expected == 3 || expected == 4 {
            use futures::StreamExt;
            let mut stream = response_body.into_data_stream();
            let received = tokio::time::timeout(std::time::Duration::from_secs(5), async {
                let mut received = String::new();
                while let Some(chunk) = stream.next().await {
                    received.push_str(&String::from_utf8_lossy(&chunk.unwrap()));
                    if (expected == 3 && received.contains("plugin: wasm converted"))
                        || (expected == 4 && received.contains("event: message_stop")) {
                        return received;
                    }
                }
                panic!("取消前应收到完整插件事件");
            }).await.expect("取消前等待插件内容超时");
            if expected == 3 {
                assert!(!received.contains("event: message_stop"), "取消必须发生在 Stop 前");
            } else {
                assert!(received.contains("event: message_delta"), "挂起场景客户端也须收到终帧");
            }
            drop(stream);
        } else {
            use futures::StreamExt;
            let mut stream = response_body.into_data_stream();
            let mut text = String::new();
            let mut body_error = None;
            while let Some(chunk) = stream.next().await {
                match chunk {
                    Ok(bytes) => {
                        text.push_str(&String::from_utf8_lossy(&bytes));
                        if expected == 5 && text.contains("event: message_stop") {
                            terminal_tx.send_replace(true);
                        }
                    }
                    Err(err) => {
                        body_error = Some(err);
                        break;
                    }
                }
            }
            assert!(text.contains("plugin: wasm converted"), "客户端必须收到 WASM 转换的正文: {text}");
            if expected == 2 || expected == 6 {
                assert!(body_error.is_some(), "上游半帧 / Stop 后残帧结束必须返回响应体错误");
            } else if expected == 5 {
                assert!(text.contains("upstream stream interrupted"), "Stop 后上游错误必须下发错误帧: {text}");
            } else {
                assert!(body_error.is_none(), "正常流不得返回响应体错误: {body_error:?}");
            }
            if expected == 1 {
                assert_eq!(text.matches("event: message_stop").count(), 1);
            } else if expected == 2 {
                assert!(!text.contains("event: message_stop"), "不完整的 Stop 不得生成终态帧: {text}");
            } else {
                assert!(text.contains("event: message_stop"), "客户端必须收到终态帧: {text}");
            }
        }
        let logs = tokio::time::timeout(std::time::Duration::from_secs(5), async {
            loop {
                super::log::flush_log_queue(&state).await;
                let summaries = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
                let mut logs = Vec::new();
                for summary in summaries {
                    if let Some(log) = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap() {
                        logs.push(log);
                    }
                }
                if logs.len() == expected && logs.iter().all(|log| log.done) {
                    break logs;
                }
                tokio::time::sleep(std::time::Duration::from_millis(20)).await;
            }
        }).await.expect("流式日志应在期限内全部终结");
        assert_eq!(logs.len(), expected, "每次请求恰好一行终态日志");
        let mut statuses: Vec<_> = logs.iter().map(|log| log.status_code).collect();
        statuses.sort_unstable();
        assert_eq!(statuses, match expected {
            1 => vec![200],
            2 => vec![200, 502],
            3 => vec![200, 499, 502],
            4 => vec![200, 200, 499, 502],
            5 => vec![200, 200, 499, 502, 502],
            _ => vec![200, 200, 499, 502, 502, 502],
        }, "正常结束、半帧截断、取消、挂起后关闭与 Stop 后截断必须分别记入终态");
        assert!(logs.iter().all(|log| log.attempts.len() == 1), "流式 2xx 后不得再尝试上游");
        if expected == 1 {
            assert_eq!(logs[0].input_tokens, 17, "日志输入 token 使用上游原始用量");
            assert_eq!(logs[0].output_tokens, 9, "日志输出 token 使用上游原始用量");
        }
    }
    assert_eq!(calls.load(std::sync::atomic::Ordering::SeqCst), 6);
    let terminal_writes = state.db.call_proxy_log_traced(
        None,
        std::panic::Location::caller(),
        |conn| conn.query_row(
            "SELECT COUNT(*), COUNT(DISTINCT request_id) FROM stream_terminal_writes",
            [],
            |row| Ok((row.get::<_, i64>(0)?, row.get::<_, i64>(1)?)),
        ),
    ).await.unwrap();
    assert_eq!(terminal_writes, (6, 6), "每次请求只写一次终态");
    server.abort();
}

#[tokio::test]
async fn stream_retry_keeps_installed_version_snapshot() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let Some(wasm_path) = std::env::var_os("PLUGIN_CROSS_GUEST_WASM") else {
        assert!(std::env::var_os("PLUGIN_CROSS_SAMPLES_DIR").is_none(), "sample CI must provide the WASM guest");
        return;
    };
    let home = HomeGuard::new();
    let module = std::fs::read(wasm_path).expect("read guest WASM");
    let state = make_state(three_file_db().await.0).await;
    let package_dir = home.dir.path().join("retry-package");
    std::fs::create_dir_all(&package_dir).unwrap();
    std::fs::write(package_dir.join("adapter.wasm"), &module).unwrap();
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    let mut manifest: serde_json::Value = serde_json::from_str(&wasm_manifest_json(None)).unwrap();
    manifest["entries"][0]["preset"]["endpoints"]["default"][0]["base_url"] = format!("http://{addr}").into();
    manifest["entries"][0]["wasm"]["sha256"] = Sha256::digest(&module).iter().map(|b| format!("{b:02x}")).collect::<String>().into();
    let entry = &mut manifest["entries"][0];
    let binding = entry["contract"].as_array_mut().unwrap().iter_mut().find(|item| {
        item["operation"] == "parse_sse" && item["client_format"] == "claude_code"
    }).unwrap();
    binding["state"] = "supported".into();
    binding["binding"] = "parse_sse_claude_code".into();
    entry["exports"].as_array_mut().unwrap().push("parse_sse_claude_code".into());
    std::fs::write(package_dir.join(aidog_plugin::PACKAGE_FILE), manifest.to_string()).unwrap();
    let pubkey = aidog_plugin::official_pubkey().unwrap();
    crate::plugin_cmd::install_package_from_dir(&state.db, &package_dir, &pubkey, &[], &[], None)
        .await.expect("安装旧版本");

    manifest["version"] = "2.0.0".into();
    manifest["entries"][0]["version"] = "2.0.0".into();
    for item in manifest["entries"][0]["contract"].as_array_mut().unwrap() {
        if item["operation"] == "convert_request" {
            item["extra_fields"] = "reject".into();
        }
    }
    let upgrade_dir = home.dir.path().join("retry-upgrade");
    std::fs::create_dir_all(&upgrade_dir).unwrap();
    std::fs::write(upgrade_dir.join("adapter.wasm"), &module).unwrap();
    std::fs::write(upgrade_dir.join(aidog_plugin::PACKAGE_FILE), manifest.to_string()).unwrap();
    let calls = Arc::new(std::sync::atomic::AtomicUsize::new(0));
    let upstream_calls = calls.clone();
    let db = state.db.clone();
    let app = axum::Router::new().fallback(axum::routing::any(move || {
        let call = upstream_calls.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
        let db = db.clone();
        let upgrade_dir = upgrade_dir.clone();
        let pubkey = pubkey.clone();
        async move {
            if call == 0 {
                crate::plugin_cmd::install_package_from_dir(&db, &upgrade_dir, &pubkey, &[], &[], None)
                    .await.expect("首次响应前安装新版本");
                (
                    StatusCode::INTERNAL_SERVER_ERROR,
                    [("content-type", "application/json")],
                    r#"{"error":{"message":"model not found"}}"#,
                )
            } else {
                (
                    StatusCode::OK,
                    [("content-type", "text/event-stream")],
                    "event: plugin_text\ndata: {\"text\":\"wasm converted\"}\n\n",
                )
            }
        }
    }));
    let server = tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    setup_plugin_group_openai(&state, "gkretryversion", &format!("http://{addr}")).await;
    let group = aidog_db::list_groups(&state.db).await.unwrap().into_iter().find(|g| g.group_key == "gkretryversion").unwrap();
    aidog_db::update_group(&state.db, aidog_db::models::UpdateGroup {
        id: group.id, name: None, routing_mode: None, request_timeout_secs: 0, connect_timeout_secs: 0,
        source_protocol: None, max_retries: Some(2), model_mappings: group.model_mappings,
        is_default: None,
    }).await.unwrap();
    state.db.invalidate_group_details_cache();
    let body = anthropic_body("demo-model", true).replace("\"stream\":false", "\"stream\":true");
    let response = handle_proxy(AxumState(state.clone()), messages_request("gkretryversion", &body)).await;
    let status = response.status();
    let bytes = axum::body::to_bytes(response.into_body(), 1 << 20).await.unwrap();
    let text = String::from_utf8_lossy(&bytes).to_string();
    assert_eq!(status, StatusCode::OK, "重试必须继续使用旧契约，响应体: {text}");
    assert!(text.contains("plugin: wasm converted"));
    assert_eq!(calls.load(std::sync::atomic::Ordering::SeqCst), 2);
    let response = handle_proxy(AxumState(state.clone()), messages_request("gkretryversion", &body)).await;
    assert_eq!(response.status(), StatusCode::BAD_REQUEST, "新请求必须使用新版本的 reject 契约");
    assert_eq!(calls.load(std::sync::atomic::Ordering::SeqCst), 2);
    server.abort();
}

/// 行为 3（extra=reject）：契约声明 reject 且请求带未建模顶层字段 → 400，
/// 错误含字段名与声明出处（package / endpoint / client_format / extra_fields=reject）。
#[tokio::test]
async fn extra_fields_reject_lists_fields_and_origin() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(OPENAI_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_wasm_acme(&state.db, &_home, Some("reject")).await;
    setup_plugin_group_openai(&state, "gkreject", &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkreject", &anthropic_body("demo-model", true)),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::BAD_REQUEST);
    let body = axum::body::to_bytes(resp.into_body(), 1 << 20).await.unwrap();
    let text = String::from_utf8_lossy(&body).to_string();
    assert!(text.contains("top_k"), "错误须含字段名: {text}");
    assert!(text.contains("extra_fields=reject"), "错误须含声明出处: {text}");
    assert!(
        text.contains("package=acme")
            && text.contains("endpoint=default/0")
            && text.contains("client_format=claude_code"),
        "错误须含包/端点/格式出处: {text}"
    );
    assert_eq!(upstream.1.lock().unwrap().len(), 0, "reject 不触达上游");
}

/// 行为 4（extra=omit）：声明 omit 且请求带未建模字段 → 出站无该字段，
/// 200 正常转发（apply_field_passthrough 不得补回）。
#[tokio::test]
async fn extra_fields_omit_strips_and_does_not_return() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(OPENAI_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_wasm_acme(&state.db, &_home, Some("omit")).await;
    setup_plugin_group_openai(&state, "gkomit", &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkomit", &anthropic_body("demo-model", true)),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK);
    let caps = upstream.1.lock().unwrap();
    let outbound: serde_json::Value = serde_json::from_str(&caps[0].body).unwrap();
    assert!(outbound.get("top_k").is_none(), "omit 后出站不得含未建模字段: {outbound}");
}

/// 行为 5（extra=passthrough 缺省）：未声明策略时未建模字段随 wasm 转换透传出站。
#[tokio::test]
async fn extra_fields_passthrough_default_keeps_fields() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let upstream = spawn_stub(OPENAI_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_wasm_acme(&state.db, &_home, None).await;
    setup_plugin_group_openai(&state, "gkpass", &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkpass", &anthropic_body("demo-model", true)),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK);
    let caps = upstream.1.lock().unwrap();
    let outbound: serde_json::Value = serde_json::from_str(&caps[0].body).unwrap();
    assert_eq!(outbound["top_k"], 40, "缺省 passthrough 应保留未建模字段");
}

/// 多平台条目包按 code 路由（review R2 回归）：同包 e0=CODE(openai) / e1=CODE2(anthropic)。
/// openai 客户端请求 CODE2 平台：候选按 code 核验放行（e1 契约），端点选择必须取 e1 的
/// anthropic 端点（跨协议 → wasm 转换，出站 /v1/messages 落 stub2）；若拿错条目
/// （e0 的 openai preset），CODE2 平台无 openai 端点 → route fail。另发 openai 客户端
/// 请求 CODE 平台回归直配（stub1 /chat/completions），两 stub 互不串。
#[tokio::test]
async fn multi_entry_package_routes_by_code() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let _home = HomeGuard::new();
    let stub_openai = spawn_stub(OPENAI_UPSTREAM).await;
    let stub_anthropic = spawn_stub(OPENAI_UPSTREAM).await;
    let state = make_state(three_file_db().await.0).await;
    install_wasm_package(
        &state.db,
        &_home,
        wasm_manifest_entries_json(&[(CODE, "openai"), (CODE2, "anthropic")], None),
        &[CODE, CODE2],
    )
    .await;
    setup_plugin_group_proto(&state, "gkmulti-a", CODE, "openai", &stub_openai.0).await;
    setup_plugin_group_proto(&state, "gkmulti-b", CODE2, "anthropic", &stub_anthropic.0).await;

    // CODE2（仅 anthropic 端点）接 openai 客户端 → 跨协议走 e1 契约 + wasm 转换。
    let resp = handle_proxy(
        AxumState(state.clone()),
        openai_request("gkmulti-b", &openai_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "按 code 选 e1 条目应路由成功");
    {
        let caps = stub_anthropic.1.lock().unwrap();
        assert_eq!(caps.len(), 1, "CODE2 请求恰一次落 stub2");
        assert_eq!(caps[0].uri, "/v1/messages", "e1 anthropic 端点 → anthropic 出站路径");
    }
    assert_eq!(
        stub_openai.1.lock().unwrap().len(),
        0,
        "CODE2 请求不得串到 e0 的 openai 端点"
    );

    // CODE（openai 端点）openai 客户端回归：同协议直配落 stub1，不串 stub2。
    let resp = handle_proxy(
        AxumState(state.clone()),
        openai_request("gkmulti-a", &openai_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "CODE 平台直配应成功");
    {
        let caps = stub_openai.1.lock().unwrap();
        assert_eq!(caps.len(), 1, "CODE 请求恰一次落 stub1");
        assert_eq!(caps[0].uri, "/chat/completions");
    }
    assert_eq!(stub_anthropic.1.lock().unwrap().len(), 1, "stub2 不被 CODE 请求触碰");
}
