//! 插件平台非流式聊天端到端（issue #267 审查 B1）：真 ProxyState（three_file_db，split
//! 路由可见）+ 本地记录型 stub 上游，覆盖：未注册拒 / 注册启用转发（出站 URL、认证头、
//! 模型链首、attempts）+ 原始 code 计费 / 停用包候选排除与端到端不可路由 / per-request
//! wire 不匹配拒 / 模型类失败排除 pair 且平台健康不变。

use super::*;
use crate::gateway::models::{GroupPlatformInput, Protocol};
use crate::gateway::router::{select_candidates_gated, ClientGate, RequestKind};
use aidog_db::models::ModelEntry;
use aidog_db::test_support::three_file_db;
use aidog_db::{
    create_plugin_platform_row, install_plugin_package, set_plugin_package_enabled,
    PluginEntryRow, PluginPackageInstall, PluginPackageRow, PluginPlatformSeed,
};
use axum::http::Request as HttpRequest;
use std::sync::Mutex;

/// stub 上游捕获的单次请求（uri / headers / body）。
struct CapturedRequest {
    uri: String,
    headers: Vec<(String, String)>,
    body: String,
}

type Captures = std::sync::Arc<Mutex<Vec<CapturedRequest>>>;

const MODEL_NOT_FOUND_400: &str =
    r#"{"type":"error","error":{"type":"not_found_error","message":"model not found: demo-fail"}}"#;

/// 起一个记录型 stub 上游：每次请求先捕获 uri / headers / body 再应答（回环假上游，无真实外呼）。
/// `fail_model` = Some(m) 时 body.model == m 的请求回 400 模型类错误体，其余回 (200, ANTHROPIC_OK)。
async fn spawn_recording_upstream(fail_model: Option<&'static str>) -> (String, Captures) {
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
            let model = serde_json::from_str::<serde_json::Value>(&body)
                .ok()
                .and_then(|v| v.get("model").and_then(|m| m.as_str()).map(str::to_owned));
            let hit_fail = fail_model.is_some_and(|m| model.as_deref() == Some(m));
            captured.lock().unwrap().push(CapturedRequest { uri, headers, body });
            if hit_fail {
                (
                    axum::http::StatusCode::BAD_REQUEST,
                    [("content-type", "application/json")],
                    MODEL_NOT_FOUND_400.to_string(),
                )
            } else {
                (
                    axum::http::StatusCode::OK,
                    [("content-type", "application/json")],
                    ANTHROPIC_OK.to_string(),
                )
            }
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

const CODE: &str = "acme/demo";

/// 合法包清单（validate_preset 形状：preset.endpoints 对象含 default 分支数组）。
fn manifest_json(protocols: &[&str], base_url: &str) -> String {
    let endpoints: Vec<serde_json::Value> = protocols
        .iter()
        .map(|p| serde_json::json!({"protocol": p, "base_url": base_url}))
        .collect();
    serde_json::json!({
        "id": "acme",
        "name": "Acme",
        "version": "1.0.0",
        "author": "acme",
        "description": "plugin nonstream chat test package",
        "engines": { "aidog": ">=0.1.0" },
        "permissions": [],
        "entries": [{
            "id": "e0",
            "kind": "platform",
            "version": "1.0.0",
            "code": CODE,
            "preset": {
                "name": { "zh-Hans": "Acme" },
                "endpoints": { "default": endpoints }
            },
            "models": [
                { "model_id": "demo-model", "price": { "input": 0.000001, "output": 0.000002 } }
            ]
        }]
    })
    .to_string()
}

/// 安装 acme 包（platform 条目，声明 protocols，模型价 input 1.0 / output 2.0 $/M，
/// 即 price_data 每 token 1e-6 / 2e-6 $）。
async fn install_acme(db: &aidog_db::Db, protocols: &[&str], base_url: &str) {
    install_acme_with_model(
        db,
        protocols,
        base_url,
        r#"{"model_id":"demo-model","price":{"input":0.000001,"output":0.000002}}"#,
        Some(32768),
    )
    .await;
}

/// 带条目定制的安装（issue #278 回归用）：`price_data` / `max_output_tokens` 可注入
/// thinking_toggleable、max_output_tokens 等出站闸门字段。
async fn install_acme_with_model(
    db: &aidog_db::Db,
    protocols: &[&str],
    base_url: &str,
    price_data: &str,
    max_output_tokens: Option<i64>,
) {
    install_plugin_package(
        db,
        PluginPackageInstall {
            package: PluginPackageRow {
                id: "acme".into(),
                version: "1.0.0".into(),
                official: true,
                trusted_author_fp: String::new(),
                manifest_json: manifest_json(protocols, base_url),
                installed_at: 1000,
                updated_at: 1000,
                install_source: "sideload".into(),
                enabled: true,
            },
            entries: vec![PluginEntryRow {
                package_id: "acme".into(),
                entry_id: "e0".into(),
                kind: "platform".into(),
                status: "active".into(),
                code: CODE.into(),
                r#type: String::new(),
                config_json: "{}".into(),
            }],
            presets: vec![(
                CODE.into(),
                r#"{"name":{"zh-Hans":"Acme"},"endpoints":{"default":[]}}"#.into(),
            )],
            models: vec![ModelEntry {
                platform_code: CODE.into(),
                model_id: "demo-model".into(),
                display_name: String::new(),
                canonical_model: "demo-model".into(),
                family: "demo".into(),
                version: "1".into(),
                predecessor: String::new(),
                capabilities: vec!["text".into()],
                builtin_tools_excluded: vec![],
                max_input_tokens: Some(131072),
                max_output_tokens,
                context_window: Some(131072),
                official: true,
                price_data: price_data.into(),
                updated_at: 0,
            }],
        },
    )
    .await
    .unwrap();
}

/// B2 直建平台行（原始带前缀 code 落 platform_type 列，anthropic 端点指 stub）+ 建组挂平台。
/// `models_json` 写进 platform.models（模型链测试传槽位链 JSON，其余传 "{}"）。
async fn setup_plugin_group(
    state: &Arc<ProxyState>,
    gk: &str,
    code: &str,
    protocol: &str,
    base_url: &str,
    models_json: &str,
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
    let code_owned = code.to_string();
    let models = models_json.to_string();
    state
        .db
        .call_platform_traced(None, caller, move |conn| {
            conn.execute(
                "UPDATE platform SET models = ?1 WHERE platform_type = ?2 AND deleted_at = 0",
                rusqlite::params![models, code_owned],
            )
        })
        .await
        .unwrap();
    let caller = std::panic::Location::caller();
    let code_owned = code.to_string();
    let plat_id: i64 = state
        .db
        .call_read_platform_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT id FROM platform WHERE platform_type = ?1 AND deleted_at = 0",
                rusqlite::params![code_owned],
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

const ANTHROPIC_OK: &str = r#"{"id":"msg_1","type":"message","role":"assistant","model":"demo-model","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":3}}"#;

fn chat_body(model: &str) -> String {
    format!(
        r#"{{"model":"{model}","max_tokens":64,"stream":false,"messages":[{{"role":"user","content":"hi"}}]}}"#
    )
}

#[tokio::test]
async fn enabled_wasm_middleware_blocks_before_upstream() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    use crate::plugin_cmd::{load_installed_middleware_hooks, middleware_hooks::tests::fixed_verdict_module};
    use sha2::{Digest, Sha256};

    let _home = aidog_db::test_support::HomeGuard::new();
    let (db, _dir) = three_file_db().await;
    let state = make_state(db).await;
    let upstream = spawn_recording_upstream(None).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(&state, "gkmiddleware", CODE, "anthropic", &upstream.0,
        r#"{"default":["demo-model"]}"#).await;

    let module = fixed_verdict_module(br#"{"action":"block"}"#);
    let digest: String = Sha256::digest(&module).iter().map(|byte| format!("{byte:02x}")).collect();
    let manifest = serde_json::json!({
        "id": "test-wasm-hook", "name": "Test middleware", "description": "Local fixture", "author": "Test",
        "version": "0.0.0.1", "engines": { "aidog": "*" },
        "entries": [{"id": "hooks", "kind": "middleware", "type": "hooks", "version": "0.0.0.1",
            "config": {"hooks": [{"phase": "inbound_group", "binding": "run"}]},
            "wasm": {"path": "hook.wasm", "interface_version": "1", "sha256": digest}}]
    });
    let root = crate::shared::aidog_data_dir().unwrap().join("plugins/middleware/test-wasm-hook/0.0.0.1");
    std::fs::create_dir_all(&root).unwrap();
    std::fs::write(root.join("hook.wasm"), module).unwrap();
    let now = aidog_db::now();
    install_plugin_package(&state.db, PluginPackageInstall {
        package: PluginPackageRow {
            id: "test-wasm-hook".into(), version: "0.0.0.1".into(), official: false,
            trusted_author_fp: String::new(), enabled: true, manifest_json: manifest.to_string(),
            installed_at: now, updated_at: now, install_source: "sideload".into(),
        },
        entries: vec![PluginEntryRow {
            package_id: "test-wasm-hook".into(), entry_id: "hooks".into(), kind: "middleware".into(),
            status: "active".into(), code: String::new(), r#type: "hooks".into(),
            config_json: manifest["entries"][0]["config"].to_string(),
        }],
        presets: Vec::new(), models: Vec::new(),
    }).await.unwrap();

    load_installed_middleware_hooks(&state.db).await.unwrap();
    let request = || messages_request("gkmiddleware", &chat_body("demo-model"));
    let blocked = handle_proxy(AxumState(state.clone()), request()).await;
    let before = upstream.1.lock().unwrap().len();
    set_plugin_package_enabled(&state.db, "test-wasm-hook".into(), false).await.unwrap();
    load_installed_middleware_hooks(&state.db).await.unwrap();
    let allowed = handle_proxy(AxumState(state), request()).await;

    assert_eq!(blocked.status(), StatusCode::FORBIDDEN);
    assert_eq!(before, 0);
    assert_eq!(allowed.status(), StatusCode::OK);
    assert_eq!(upstream.1.lock().unwrap().len(), 1);
}

/// 行为 1：未注册插件平台（Unknown 且无活动包条目）非流式请求被拒，不转发上游。
#[tokio::test]
async fn unregistered_plugin_platform_rejected_for_nonstream_chat() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(None).await;
    let state = make_state(three_file_db().await.0).await;
    setup_plugin_group(&state, "gkghost", "ghost-1/noplatform", "anthropic", &upstream.0, "{}").await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkghost", &chat_body("demo-model")),
    )
    .await;
    // 未注册插件平台 = 无 wire 格式可转（票 06 契约）：decision.rs::route_fail_response
    // 将 UnknownProtocol 映射为 500（DB 数据错误，用户裁决 2026-11-14）。
    assert_eq!(resp.status(), StatusCode::INTERNAL_SERVER_ERROR);
    assert_eq!(
        upstream.1.lock().unwrap().len(),
        0,
        "不得触达上游"
    );
}

/// 行为 2 + 5：注册且启用的插件平台非流式请求转发成功；出站落正确上游 URL
/// （base_url + anthropic 透传路径 /v1/messages）、平台 api_key 以既有认证头名
/// （x-api-key）落上游、出站 body.model = 模型链链首、attempts 恰 1 次无排除；
/// est_cost 按原始 code 取价（demo-model 条目 input 1.0 / output 2.0 $/M × usage 5/3 = 1.1e-5，
/// ≠ fallback 单价）。
#[tokio::test]
async fn registered_plugin_platform_forwards_nonstream_and_bills_raw_code() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(None).await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(
        &state,
        "gkplug",
        CODE,
        "anthropic",
        &upstream.0,
        r#"{"default":["demo-model","demo-model-b"]}"#,
    )
    .await;
    let caller = std::panic::Location::caller();
    let code = CODE.to_string();
    state
        .db
        .call_platform_traced(None, caller, move |conn| {
            conn.execute(
                "UPDATE platform SET api_key = 'sk-acme-test-key' WHERE platform_type = ?1 AND deleted_at = 0",
                rusqlite::params![code],
            )
        })
        .await
        .unwrap();

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkplug", &chat_body("requested-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK);
    let body = axum::body::to_bytes(resp.into_body(), 1 << 20).await.unwrap();
    assert!(
        std::str::from_utf8(&body).unwrap().contains("msg_1"),
        "应回传上游响应: {body:?}"
    );
    // 锁收进作用域块（clippy await-holding-lock 对 drop 位置不敏感，块终结即释放）。
    {
        let caps = upstream.1.lock().unwrap();
        assert_eq!(caps.len(), 1, "恰一次上游调用");
        // 出站 URL：base_url + 协议路径（anthropic 透传 = /v1/messages，stub base_url 无路径段）。
        assert_eq!(caps[0].uri, "/v1/messages", "出站应落 base_url + /v1/messages");
        // 认证头：平台 api_key 经既有 anthropic 认证通道（x-api-key）落上游。
        let api_key = caps[0]
            .headers
            .iter()
            .find(|(k, _)| k == "x-api-key")
            .map(|(_, v)| v.as_str());
        assert_eq!(api_key, Some("sk-acme-test-key"), "平台 api_key 应以 x-api-key 落上游");
        // 模型链首：default 槽链 ["demo-model","demo-model-b"]，出站 body.model = 链首。
        let outbound_model = serde_json::from_str::<serde_json::Value>(&caps[0].body)
            .unwrap()
            .get("model")
            .and_then(|m| m.as_str())
            .unwrap_or("")
            .to_string();
        assert_eq!(outbound_model, "demo-model", "出站 body.model 应为模型链链首");
    }

    flush_log_queue(&state).await;
    let logs = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
    let summary = logs
        .iter()
        .find(|l| l.group_key == "gkplug" && l.status_code == 200)
        .expect("成功请求落 proxy_log");
    let row = aidog_logs::get_proxy_log(&state.db, &summary.id)
        .await
        .unwrap()
        .expect("完整行可读回");
    assert!(
        (row.est_cost - 1.1e-5).abs() < 1e-9,
        "est_cost 须按原始 code 的模型条目价（5×1.0+3×2.0 每百万）计，实得 {}",
        row.est_cost
    );
    // attempts：恰 1 次尝试、无排除项、无错误。
    assert_eq!(row.attempts.len(), 1, "成功请求应恰 1 次尝试");
    assert_eq!(row.attempts[0].exclusion, None, "成功尝试无排除项");
    assert!(row.attempts[0].error.is_empty(), "成功尝试无错误");
    assert_eq!(row.attempts[0].model.as_deref(), Some("demo-model"));
}

#[tokio::test]
async fn plugin_nonstream_records_raw_usage_and_missing_fields() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    use axum::routing::any;
    let app = axum::Router::new().fallback(any(|| async {
        (
            [("content-type", "application/json")],
            r#"{"id":"msg_1","type":"message","role":"assistant","model":"demo-model","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":0,"cache_read_input_tokens":7,"cache_creation_input_tokens":3}}"#,
        )
    }));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    let base_url = format!("http://{addr}");
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &base_url).await;
    setup_plugin_group(&state, "gkusage", CODE, "anthropic", &base_url, r#"{"default":["demo-model"]}"#).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkusage", &chat_body("requested-model")),
    ).await;
    assert_eq!(resp.status(), StatusCode::OK);
    flush_log_queue(&state).await;
    let logs = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
    let summary = logs.iter().find(|l| l.group_key == "gkusage" && l.status_code == 200).unwrap();
    let row = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap().unwrap();
    assert_eq!(row.input_tokens, 5);
    assert_eq!(row.output_tokens, 0);
    assert_eq!(row.cache_tokens, 7);
    assert_eq!(row.cache_write_tokens, 3);
    assert_eq!(row.cache_write_1h_tokens, 0);
    assert_eq!(row.fee_state.as_deref(), Some("known"));
    assert!((row.est_cost - 5e-6).abs() < 1e-9);
}

#[tokio::test]
async fn plugin_nonstream_zero_missing_and_cache_only() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    use axum::routing::any;
    for (usage, expected_state, price, expected_cost) in [
        (r#"{"input_tokens":0,"output_tokens":0}"#, "known", r#"{"price":{"unit":"request","unit_price":0.1}}"#, 0.1),
        (r#"{}"#, "unknown", r#"{"price":{"unit":"char","unit_price":0.1}}"#, 0.0),
        (r#"{"cache_read_input_tokens":7}"#, "incomplete", r#"{"price":{"input":0.000001,"cache_read":0.000002}}"#, 14e-6),
    ] {
        let body = format!(r#"{{"id":"msg","type":"message","role":"assistant","model":"demo-model","content":[{{"type":"text","text":"hi"}}],"stop_reason":"end_turn","usage":{usage}}}"#);
        let app = axum::Router::new().fallback(any(move || {
            let body = body.clone();
            async move { ([ ("content-type", "application/json") ], body) }
        }));
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
        let base_url = format!("http://{addr}");
        let state = make_state(three_file_db().await.0).await;
        install_acme(&state.db, &["anthropic"], &base_url).await;
        state.db.call_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute("UPDATE model_entry SET price_data = ?1 WHERE platform_code = ?2 AND model_id = 'demo-model'", rusqlite::params![price, CODE])
        }).await.unwrap();
        setup_plugin_group(&state, "gkpresence", CODE, "anthropic", &base_url, r#"{"default":["demo-model"]}"#).await;
        let response = handle_proxy(AxumState(state.clone()), messages_request("gkpresence", &chat_body("requested-model"))).await;
        assert_eq!(response.status(), StatusCode::OK);
        flush_log_queue(&state).await;
        let logs = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
        let summary = logs.iter().find(|l| l.group_key == "gkpresence" && l.status_code == 200).unwrap();
        let row = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap().unwrap();
        assert_eq!(row.fee_state.as_deref(), Some(expected_state));
        assert_eq!(row.cache_tokens, if expected_state == "incomplete" { 7 } else { 0 });
        assert!((row.est_cost - expected_cost).abs() < 1e-9, "{} != {expected_cost}", row.est_cost);
    }
}

#[tokio::test]
async fn plugin_nonstream_settlement_uses_routed_model_for_log_and_balance() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    use axum::routing::any;
    for (usage, price, expected, state_name, cache) in [
        (r#"{"input_tokens":0,"output_tokens":0}"#, r#"{"price":{"unit":"request","unit_price":0.1}}"#, 0.1, "known", 0),
        (r#"{"cache_read_input_tokens":7}"#, r#"{"price":{"input":0.000001,"cache_read":0.000002}}"#, 14e-6, "incomplete", 7),
    ] {
        let body = format!(r#"{{"id":"msg","type":"message","role":"assistant","model":"reported-model","content":[{{"type":"text","text":"hi"}}],"stop_reason":"end_turn","usage":{usage}}}"#);
        let app = axum::Router::new().fallback(any(move || {
            let body = body.clone();
            async move { ([ ("content-type", "application/json") ], body) }
        }));
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
        let base_url = format!("http://{addr}");
        let state = make_state(three_file_db().await.0).await;
        install_acme(&state.db, &["anthropic"], &base_url).await;
        state.db.call_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute("UPDATE model_entry SET price_data = ?1 WHERE platform_code = ?2 AND model_id = 'demo-model'", rusqlite::params![price, CODE])
        }).await.unwrap();
        let id = setup_plugin_group(&state, "gksettle", CODE, "anthropic", &base_url, r#"{"default":["demo-model"]}"#).await;
        state.db.call_platform_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute("UPDATE platform SET est_balance_remaining = 100, last_real_query_at = ?1, manual_budgets = ?2 WHERE id = ?3", rusqlite::params![aidog_db::now(), r#"[{"id":"b1","kind":"total","unit":"usd","amount":10.0,"enabled":true}]"#, id as i64])
        }).await.unwrap();
        let response = handle_proxy(AxumState(state.clone()), messages_request("gksettle", &chat_body("requested-model"))).await;
        assert_eq!(response.status(), StatusCode::OK);
        flush_log_queue(&state).await;
        let logs = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
        let summary = logs.iter().find(|l| l.group_key == "gksettle" && l.status_code == 200).unwrap();
        let row = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap().unwrap();
        assert_eq!(row.actual_model, "reported-model");
        assert_eq!(row.attempts.last().unwrap().model.as_deref(), Some("demo-model"));
        assert_eq!((row.input_tokens, row.output_tokens, row.cache_tokens), (0, 0, cache));
        assert_eq!(row.fee_state.as_deref(), Some(state_name));
        assert!((row.est_cost - expected).abs() < 1e-9);
        let mut platform = aidog_db::get_platform(&state.db, id).await.unwrap().unwrap();
        for _ in 0..100 {
            if platform.estimate_count > 0 && (platform.manual_budgets[0].consumed - expected).abs() < 1e-9 {
                break;
            }
            tokio::time::sleep(std::time::Duration::from_millis(50)).await;
            platform = aidog_db::get_platform(&state.db, id).await.unwrap().unwrap();
        }
        assert!(platform.estimate_count > 0, "settlement did not finish");
        assert!((100.0 - platform.est_balance_remaining - row.est_cost).abs() < 1e-9);
        assert!((platform.manual_budgets[0].consumed - row.est_cost).abs() < 1e-9);
    }
}

#[test]
fn plugin_usage_presence_distinguishes_zero_missing_and_partial() {
    let extract = aidog_adapter::platform::usage::extract_usage_with_presence;
    assert_eq!(extract(r#"{"usage":{"input_tokens":0,"output_tokens":0}}"#).1, (true, true, false));
    assert_eq!(extract(r#"{"usage":{}}"#).1, (false, false, false));
    assert_eq!(extract(r#"{"usage":{"cache_read_input_tokens":7}}"#).1, (false, false, true));
    assert_eq!(extract(r#"{"usage":{"input_tokens":null,"prompt_tokens":4,"output_tokens":0}}"#).1, (false, true, false));
    assert_eq!(extract(r#"{"usage":{"input_tokens":4,"output_tokens":2,"cachedContentTokenCount":1}}"#).1, (false, false, true));
    assert_eq!(extract(r#"{"usage":{"prompt_tokens":0}}"#).1, (true, false, false));
}

#[tokio::test]
async fn plugin_nonstream_price_matrix() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let cases = [
        ("peak", r#"{"price":{"input":0.000001,"output":0.000002,"peak":{"input":0.000004,"output":0.000005}}}"#, 35e-6),
        ("tier", r#"{"price":{"input":0.000001,"output":0.000002,"context_tiers":[{"min_tokens":5,"input":0.000003,"output":0.000004}]}}"#, 81e-6),
        ("missing", r#"{}"#, 72e-6),
        ("request", r#"{"price":{"unit":"request","unit_price":0.1}}"#, 0.1),
        ("char", r#"{"price":{"unit":"char","unit_price":0.1}}"#, 0.0),
        ("second", r#"{"price":{"unit":"second","unit_price":0.1}}"#, 0.0),
    ];
    for (name, price, expected) in cases {
        let upstream = spawn_recording_upstream(None).await;
        let state = make_state(three_file_db().await.0).await;
        install_acme(&state.db, &["anthropic"], &upstream.0).await;
        let price = price.to_string();
        state.db.call_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute("UPDATE model_entry SET price_data = ?1 WHERE platform_code = ?2 AND model_id = 'demo-model'", rusqlite::params![price, CODE])
        }).await.unwrap();
        setup_plugin_group(&state, name, CODE, "anthropic", &upstream.0, r#"{"default":["demo-model"]}"#).await;
        state.db.call_platform_traced(None, std::panic::Location::caller(), |conn| {
            conn.execute("UPDATE platform SET extra = ?1 WHERE platform_type = ?2", rusqlite::params![r#"{"peak":[{"start_hour":0,"end_hour":24,"multiplier":3.0}]}"#, CODE])
        }).await.unwrap();
        let response = handle_proxy(AxumState(state.clone()), messages_request(name, &chat_body("requested-model"))).await;
        assert_eq!(response.status(), StatusCode::OK, "{name}");
        flush_log_queue(&state).await;
        let logs = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
        let summary = logs.iter().find(|l| l.group_key == name && l.status_code == 200).unwrap();
        let row = aidog_logs::get_proxy_log(&state.db, &summary.id).await.unwrap().unwrap();
        assert!((row.est_cost - expected).abs() < 1e-9, "{name}: {} != {expected}", row.est_cost);
    }
}

/// 行为 3：停用包后候选选取排除该插件平台；启用即恢复（单元级，candidates 链）。
#[tokio::test]
async fn disabled_package_platform_excluded_from_candidates() {
    let state_db = three_file_db().await.0;
    install_acme(&state_db, &["anthropic"], "http://127.0.0.1:1").await;
    create_plugin_platform_row(
        &state_db,
        PluginPlatformSeed {
            code: CODE.into(),
            name: "插件平台".into(),
            quota_contract: false,
            endpoints_json: r#"[{"protocol":"anthropic","base_url":"http://127.0.0.1:1"}]"#.into(),
        },
    )
    .await
    .unwrap();
    let caller = std::panic::Location::caller();
    let plat_id: i64 = state_db
        .call_read_platform_traced(None, caller, |conn| {
            conn.query_row(
                "SELECT id FROM platform WHERE platform_type = ?1 AND deleted_at = 0",
                rusqlite::params![CODE],
                |r| r.get(0),
            )
        })
        .await
        .unwrap();
    let group = aidog_db::create_group(
        &state_db,
        aidog_db::test_support::sample_group("gkcand", vec![]),
    )
    .await
    .unwrap();
    aidog_db::set_group_platforms(
        &state_db,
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

    // 启用：anthropic wire 请求放行（声明 ∩ 端点实存）。
    let cand = select_candidates_gated(
        &state_db,
        &group,
        "demo-model",
        None,
        RequestKind::Chat,
        ClientGate::Off,
        Some((Protocol::Anthropic, false)),
    )
    .await
    .unwrap();
    assert_eq!(cand.candidates.len(), 1);
    assert_eq!(cand.candidates[0].platform.id, plat_id as u64);

    // 停用包：候选排除。
    set_plugin_package_enabled(&state_db, "acme".into(), false)
        .await
        .unwrap();
    assert!(
        select_candidates_gated(
            &state_db,
            &group,
            "demo-model",
            None,
            RequestKind::Chat,
            ClientGate::Off,
            Some((Protocol::Anthropic, false)),
        )
        .await
        .is_err(),
        "停用包后不得有候选"
    );
}

/// 行为 4：per-request 协议不匹配（请求 openai wire，声明/端点仅 anthropic）被拒。
#[tokio::test]
async fn wire_mismatch_request_rejected() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(None).await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(&state, "gkmismatch", CODE, "anthropic", &upstream.0, "{}").await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        openai_request(
            "gkmismatch",
            r#"{"model":"demo-model","stream":false,"messages":[{"role":"user","content":"hi"}]}"#,
        ),
    )
    .await;
    // 请求 wire 不在核验集内 → 平台保持 Unknown 拒绝（票 06 契约 → 500，同行为 1）。
    assert_eq!(resp.status(), StatusCode::INTERNAL_SERVER_ERROR);
    assert_eq!(
        upstream.1.lock().unwrap().len(),
        0,
        "不得触达上游"
    );
}

/// 行为 6：模型类失败（链首 demo-fail 400 model-not-found）只排除（平台，模型）组合
/// （exclusion=pair、零健康记账），链上次位 demo-model 重发成功；平台熔断计数 / 降权 /
/// last_error 全不变（failure_verdict.rs::judge：Model → ExcludeScope::Pair）。
#[tokio::test]
async fn model_class_failure_excludes_pair_and_keeps_platform_health() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(Some("demo-fail")).await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    let plat_id = setup_plugin_group(
        &state,
        "gkfail",
        CODE,
        "anthropic",
        &upstream.0,
        r#"{"default":["demo-fail","demo-model"]}"#,
    )
    .await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkfail", &chat_body("demo-fail")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK, "链首失败后换链上次模型应成功");
    assert_eq!(upstream.1.lock().unwrap().len(), 2, "链首 400 + 换模型重发");

    flush_log_queue(&state).await;
    let logs = aidog_logs::list_proxy_logs(&state.db, 100, 0).await.unwrap();
    let summary = logs
        .iter()
        .find(|l| l.group_key == "gkfail" && l.status_code == 200)
        .expect("换模型成功的请求落 proxy_log");
    let row = aidog_logs::get_proxy_log(&state.db, &summary.id)
        .await
        .unwrap()
        .expect("完整行可读回");
    assert_eq!(row.attempts.len(), 2);
    let first = &row.attempts[0];
    assert_eq!(first.model.as_deref(), Some("demo-fail"), "首次尝试打链首");
    assert_eq!(first.error_class.as_deref(), Some("model"), "400 model-not-found 归模型类");
    assert_eq!(first.exclusion, Some(ExcludeScope::Pair), "模型类失败只排除（平台，模型）组合");
    assert!(
        first.effects.is_empty(),
        "模型类失败零健康记账，实得 {:?}",
        first.effects
    );
    assert_eq!(row.attempts[1].model.as_deref(), Some("demo-model"), "重发改打链上次位");
    assert_eq!(row.attempts[1].exclusion, None);
    assert!(row.attempts[1].error.is_empty());

    let p = aidog_db::list_platforms(&state.db)
        .await
        .unwrap()
        .into_iter()
        .find(|p| p.id == plat_id)
        .expect("插件平台行可读回");
    assert!(p.last_error.is_empty(), "模型类失败不写 last_error: {:?}", p.last_error);
    assert_eq!(state.scheduler.breaker_fails(p.id), 0, "模型类失败不计熔断");
    assert_eq!(state.scheduler.penalty_consecutive(p.id), 0, "模型类失败不降权");
}

/// 行为 7：enabled=false 包的平台端到端不可路由（请求路径整链拒绝，非仅候选过滤）。
#[tokio::test]
async fn disabled_package_platform_not_routable_end_to_end() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(None).await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(&state, "gkdead", CODE, "anthropic", &upstream.0, "{}").await;
    set_plugin_package_enabled(&state.db, "acme".into(), false)
        .await
        .unwrap();

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkdead", &chat_body("demo-model")),
    )
    .await;
    // decision.rs::route_fallback_status 将过滤后的空分组映射为 501。
    assert_eq!(resp.status(), StatusCode::NOT_IMPLEMENTED);
    assert_eq!(
        upstream.1.lock().unwrap().len(),
        0,
        "不得触达上游"
    );
}

/// 行为 8（issue #278 R2）：插件模型条目的出站闸门生效——条目 max_output_tokens=8 时
/// 客户端 max_tokens=64 被裁到 8。插件 model_entry 按插件原始 code 落库，闸门预取键
/// 由 platform wire 名（"unknown"，恒 miss）改为插件 code 后命中。
#[tokio::test]
async fn plugin_model_entry_gates_cap_outbound_max_tokens() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(None).await;
    let state = make_state(three_file_db().await.0).await;
    install_acme_with_model(
        &state.db,
        &["openai"],
        &upstream.0,
        r#"{"model_id":"demo-model","price":{"input":0.000001,"output":0.000002}}"#,
        Some(8),
    )
    .await;
    setup_plugin_group(&state, "gkcap", CODE, "openai", &upstream.0, "{}").await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        openai_request("gkcap", &chat_body("demo-model")),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK);
    let caps = upstream.1.lock().unwrap();
    assert_eq!(caps.len(), 1, "恰一次上游调用");
    let outbound: serde_json::Value = serde_json::from_str(&caps[0].body).unwrap();
    assert_eq!(outbound["model"], "demo-model");
    assert_eq!(
        outbound["max_tokens"], 8,
        "出站 max_tokens 应按插件条目上限裁到 8: {outbound}"
    );
}

/// 行为 9（issue #278 R2）：条目 `thinking_toggleable: false`（强制思考）时，客户端显式
/// 禁用参数（reasoning_effort:"none"）在出站被剥除（hooks::strip_disable_shaped_params）。
/// 闸门键未修复时条目查不到 → forced=false → 禁用参数原样上送。
#[tokio::test]
async fn plugin_forced_thinking_model_strips_disable_params() {
    let _g = super::PROXY_E2E_LOCK.lock().await;
    let upstream = spawn_recording_upstream(None).await;
    let state = make_state(three_file_db().await.0).await;
    install_acme_with_model(
        &state.db,
        &["openai"],
        &upstream.0,
        r#"{"model_id":"demo-model","price":{"input":0.000001,"output":0.000002},"thinking_toggleable":false}"#,
        Some(32768),
    )
    .await;
    setup_plugin_group(&state, "gkthink", CODE, "openai", &upstream.0, "{}").await;
    let body = r#"{"model":"demo-model","max_tokens":64,"stream":false,"reasoning_effort":"none","messages":[{"role":"user","content":"hi"}]}"#;

    let resp = handle_proxy(AxumState(state.clone()), openai_request("gkthink", body)).await;
    assert_eq!(resp.status(), StatusCode::OK);
    let caps = upstream.1.lock().unwrap();
    let outbound: serde_json::Value = serde_json::from_str(&caps[0].body).unwrap();
    assert_eq!(outbound["model"], "demo-model");
    assert!(
        outbound.get("reasoning_effort").is_none(),
        "强制思考模型应剥客户端显式禁用参数: {outbound}"
    );
}
