//! 插件平台非流式聊天端到端（issue #267 审查 B1）：真 ProxyState（three_file_db，split
//! 路由可见）+ 本地 stub 上游，覆盖：未注册拒 / 注册启用转发 + 原始 code 计费 / 停用包
//! 候选排除与端到端不可路由 / per-request wire 不匹配拒。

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
use std::sync::atomic::{AtomicUsize, Ordering};

/// 起一个带请求计数的 stub 上游，所有 POST 返回 (200, ANTHROPIC_OK)。
async fn spawn_counting_upstream() -> (String, std::sync::Arc<AtomicUsize>) {
    use axum::routing::any;
    let hits = std::sync::Arc::new(AtomicUsize::new(0));
    let counter = hits.clone();
    let app = axum::Router::new().fallback(any(move || async move {
        counter.fetch_add(1, Ordering::SeqCst);
        (
            axum::http::StatusCode::OK,
            [("content-type", "application/json")],
            ANTHROPIC_OK,
        )
    }));
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    tokio::spawn(async move {
        axum::serve(listener, app).await.ok();
    });
    (format!("http://{addr}"), hits)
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
        listen_addr: std::sync::OnceLock::new(),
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
                { "model_id": "demo-model", "price": { "input": 1.0, "output": 2.0 } }
            ]
        }]
    })
    .to_string()
}

/// 安装 acme 包（platform 条目，声明 protocols，模型价 input 1.0 / output 2.0 $/M）。
async fn install_acme(db: &aidog_db::Db, protocols: &[&str], base_url: &str) {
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
                max_output_tokens: Some(32768),
                context_window: Some(131072),
                official: true,
                price_data: r#"{"model_id":"demo-model","price":{"input":1.0,"output":2.0}}"#.into(),
                updated_at: 0,
            }],
        },
    )
    .await
    .unwrap();
}

/// B2 直建平台行（原始带前缀 code 落 platform_type 列，anthropic 端点指 stub）+ 建组挂平台。
async fn setup_plugin_group(
    state: &Arc<ProxyState>,
    gk: &str,
    code: &str,
    base_url: &str,
) -> u64 {
    create_plugin_platform_row(
        &state.db,
        PluginPlatformSeed {
            code: code.into(),
            name: "插件平台".into(),
            endpoints_json: format!(
                r#"[{{"protocol":"anthropic","base_url":"{base_url}"}}]"#
            ),
        },
    )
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

fn chat_body() -> String {
    r#"{"model":"demo-model","max_tokens":64,"stream":false,"messages":[{"role":"user","content":"hi"}]}"#.into()
}

/// 行为 1：未注册插件平台（Unknown 且无活动包条目）非流式请求被拒，不转发上游。
#[tokio::test]
async fn unregistered_plugin_platform_rejected_for_nonstream_chat() {
    let upstream = spawn_counting_upstream().await;
    let state = make_state(three_file_db().await.0).await;
    setup_plugin_group(&state, "gkghost", "ghost-1/noplatform", &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkghost", &chat_body()),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::SERVICE_UNAVAILABLE);
    assert_eq!(upstream.1.load(Ordering::SeqCst), 0, "不得触达上游");
}

/// 行为 2 + 5：注册且启用的插件平台非流式请求转发成功；est_cost 按原始 code 取价
/// （demo-model 条目 input 1.0 / output 2.0 $/M × usage 5/3 = 1.1e-5，≠ fallback 单价）。
#[tokio::test]
async fn registered_plugin_platform_forwards_nonstream_and_bills_raw_code() {
    let upstream = spawn_counting_upstream().await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(&state, "gkplug", CODE, &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkplug", &chat_body()),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::OK);
    let body = axum::body::to_bytes(resp.into_body(), 1 << 20).await.unwrap();
    assert!(
        std::str::from_utf8(&body).unwrap().contains("msg_1"),
        "应回传上游响应: {body:?}"
    );
    assert_eq!(upstream.1.load(Ordering::SeqCst), 1, "恰一次上游调用");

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
        Some(Protocol::Anthropic),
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
            Some(Protocol::Anthropic),
        )
        .await
        .is_err(),
        "停用包后不得有候选"
    );
}

/// 行为 4：per-request 协议不匹配（请求 openai wire，声明/端点仅 anthropic）被拒。
#[tokio::test]
async fn wire_mismatch_request_rejected() {
    let upstream = spawn_counting_upstream().await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(&state, "gkmismatch", CODE, &upstream.0).await;

    let resp = handle_proxy(
        AxumState(state.clone()),
        openai_request(
            "gkmismatch",
            r#"{"model":"demo-model","stream":false,"messages":[{"role":"user","content":"hi"}]}"#,
        ),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::SERVICE_UNAVAILABLE);
    assert_eq!(upstream.1.load(Ordering::SeqCst), 0, "不得触达上游");
}

/// 行为 7：enabled=false 包的平台端到端不可路由（请求路径整链拒绝，非仅候选过滤）。
#[tokio::test]
async fn disabled_package_platform_not_routable_end_to_end() {
    let upstream = spawn_counting_upstream().await;
    let state = make_state(three_file_db().await.0).await;
    install_acme(&state.db, &["anthropic"], &upstream.0).await;
    setup_plugin_group(&state, "gkdead", CODE, &upstream.0).await;
    set_plugin_package_enabled(&state.db, "acme".into(), false)
        .await
        .unwrap();

    let resp = handle_proxy(
        AxumState(state.clone()),
        messages_request("gkdead", &chat_body()),
    )
    .await;
    assert_eq!(resp.status(), StatusCode::SERVICE_UNAVAILABLE);
    assert_eq!(upstream.1.load(Ordering::SeqCst), 0, "不得触达上游");
}
