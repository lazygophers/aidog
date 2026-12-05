//! group_info 端点覆盖：鉴权 / 未知 group / 多平台 not-applicable / 单平台 applicable。
use super::*;
use crate::gateway::models::GroupPlatformInput;
use aidog_db::test_support::{sample_group, sample_platform, test_db};
use aidog_middleware::MiddlewareEngine;
use axum::http::HeaderMap;
use std::sync::Arc;

async fn make_state(db: aidog_db::Db) -> Arc<ProxyState> {
    let (log_tx, _log_rx) = tokio::sync::mpsc::channel(1024);
    Arc::new(ProxyState {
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
    })
}

fn bearer(gk: &str) -> HeaderMap {
    let mut h = HeaderMap::new();
    h.insert("authorization", format!("Bearer {gk}").parse().unwrap());
    h
}

fn ci(ip: &str) -> axum::extract::ConnectInfo<std::net::SocketAddr> {
    axum::extract::ConnectInfo(ip.parse().unwrap())
}

async fn body_json(resp: Response) -> serde_json::Value {
    let bytes = axum::body::to_bytes(resp.into_body(), 1 << 20)
        .await
        .unwrap();
    serde_json::from_slice(&bytes).unwrap()
}

#[tokio::test]
async fn missing_auth_returns_401() {
    let state = make_state(test_db().await).await;
    let resp = handle_group_info(AxumState(state), HeaderMap::new(), ci("127.0.0.1:50000")).await;
    assert_eq!(resp.status(), StatusCode::UNAUTHORIZED);
}

/// loopback 闸：非回环来源（bind_lan 下同网段设备）直接 403，不碰鉴权。
#[tokio::test]
async fn non_loopback_rejected_403() {
    let state = make_state(test_db().await).await;
    let resp = handle_group_info(AxumState(state), bearer("g0"), ci("192.168.1.5:50000")).await;
    assert_eq!(resp.status(), StatusCode::FORBIDDEN);
}

#[tokio::test]
async fn unknown_group_returns_not_applicable() {
    let state = make_state(test_db().await).await;
    let resp = handle_group_info(AxumState(state), bearer("nope"), ci("127.0.0.1:50000")).await;
    assert_eq!(resp.status(), StatusCode::OK);
    let v = body_json(resp).await;
    assert_eq!(v["applicable"], false);
}

#[tokio::test]
async fn group_no_platform_not_applicable() {
    let state = make_state(test_db().await).await;
    aidog_db::create_group(&state.db, sample_group("g0", vec![]))
        .await
        .unwrap();
    let resp = handle_group_info(AxumState(state), bearer("g0"), ci("127.0.0.1:50000")).await;
    let v = body_json(resp).await;
    assert_eq!(v["applicable"], false);
}


#[tokio::test]
async fn qianfan_group_info_refreshes_old_usage_without_request() {
    let (db, _dir) = aidog_db::test_support::three_file_db().await;
    let state = make_state(db).await;
    let mut input = sample_platform("qianfan");
    input.platform_type = aidog_db::models::Protocol::QianfanCoding.into();
    input.extra = "{}".into();
    // qianfan_coding 无 quota 脚本 → create_platform 缺省落 manual；本测走真查回写，显式 auto
    input.quota_source = Some("auto".into());
    let p = aidog_db::create_platform(&state.db, input).await.unwrap();
    let old = r#"{"tiers":[{"name":"weekly_limit","est_utilization":80,"window_start":1},{"name":"monthly","est_utilization":90,"window_start":1}]}"#;
    super::estimate::write_real_quota(&state.db, p.id, 0.0, old, aidog_db::now())
        .await
        .unwrap();
    let g = aidog_db::create_group(&state.db, sample_group("calendar", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        g.id,
        &[GroupPlatformInput {
            platform_id: p.id,
            priority: Some(0),
            weight: Some(1),
            level_priority: Some(0),
        }],
    )
    .await
    .unwrap();
    let resp = handle_group_info(AxumState(state), bearer("calendar"), ci("127.0.0.1:50000")).await;
    let v = body_json(resp).await;
    let tiers = v["coding_plan"].as_array().unwrap();
    assert_eq!(tiers.len(), 1);
    assert_eq!(tiers[0]["name"], "weekly_limit");
    assert_eq!(tiers[0]["utilization"], 0.0);
    assert!(tiers[0]["reset_at"].as_i64().unwrap() > aidog_db::now() / 1000);
}
#[tokio::test]
async fn single_platform_applicable() {
    let state = make_state(test_db().await).await;
    let p = aidog_db::create_platform(&state.db, sample_platform("p1"))
        .await
        .unwrap();
    let g = aidog_db::create_group(&state.db, sample_group("g1", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        g.id,
        &[GroupPlatformInput {
            platform_id: p.id,
            priority: Some(0),
            weight: Some(1),
            level_priority: Some(0),
        }],
    )
    .await
    .unwrap();

    let resp = handle_group_info(AxumState(state), bearer("g1"), ci("127.0.0.1:50000")).await;
    assert_eq!(resp.status(), StatusCode::OK);
    let v = body_json(resp).await;
    assert_eq!(v["applicable"], true);
    assert!(v["balance_level"].is_string());
    assert!(v["coding_plan"].is_array());
}

#[tokio::test]
async fn balance_cny_converted_to_usd() {
    let state = make_state(test_db().await).await;
    let p = aidog_db::create_platform(&state.db, sample_platform("p1"))
        .await
        .unwrap();
    aidog_db::update_platform_quota(&state.db, p.id, 70.0, "{}")
        .await
        .unwrap();
    aidog_db::set_setting(
        &state.db,
        aidog_db::models::SetSettingInput {
            scope: aidog_db::currency::BALANCE_CCY_SCOPE.to_string(),
            key: p.id.to_string(),
            value: serde_json::Value::String("CNY".into()),
        },
    )
    .await
    .unwrap();
    let g = aidog_db::create_group(&state.db, sample_group("g1", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        g.id,
        &[GroupPlatformInput {
            platform_id: p.id,
            priority: Some(0),
            weight: Some(1),
            level_priority: Some(0),
        }],
    )
    .await
    .unwrap();

    let resp = handle_group_info(AxumState(state), bearer("g1"), ci("127.0.0.1:50000")).await;
    let v = body_json(resp).await;
    let want = 70.0 / aidog_db::CNY_PER_USD;
    assert!((v["balance"].as_f64().unwrap() - want).abs() < 1e-9, "balance={}", v["balance"]);
}

#[tokio::test]
async fn two_platforms_not_applicable() {
    let state = make_state(test_db().await).await;
    let p1 = aidog_db::create_platform(&state.db, sample_platform("a"))
        .await
        .unwrap();
    let p2 = aidog_db::create_platform(&state.db, sample_platform("b"))
        .await
        .unwrap();
    let g = aidog_db::create_group(&state.db, sample_group("g2", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        g.id,
        &[
            GroupPlatformInput {
                platform_id: p1.id,
                priority: Some(0),
                weight: Some(1),
                level_priority: Some(0),
            },
            GroupPlatformInput {
                platform_id: p2.id,
                priority: Some(1),
                weight: Some(1),
                level_priority: Some(0),
            },
        ],
    )
    .await
    .unwrap();

    let resp = handle_group_info(AxumState(state), bearer("g2"), ci("127.0.0.1:50000")).await;
    let v = body_json(resp).await;
    assert_eq!(v["applicable"], false);
}

/// 多平台组有成功记录时，按「最近成功命中的平台」出数据（applicable == true）。
#[tokio::test]
async fn two_platforms_with_success_log_uses_last_platform() {
    let state = make_state(test_db().await).await;
    let p1 = aidog_db::create_platform(&state.db, sample_platform("a"))
        .await
        .unwrap();
    let p2 = aidog_db::create_platform(&state.db, sample_platform("b"))
        .await
        .unwrap();
    let g = aidog_db::create_group(&state.db, sample_group("g3", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        g.id,
        &[
            GroupPlatformInput {
                platform_id: p1.id,
                priority: Some(0),
                weight: Some(1),
                level_priority: Some(0),
            },
            GroupPlatformInput {
                platform_id: p2.id,
                priority: Some(1),
                weight: Some(1),
                level_priority: Some(0),
            },
        ],
    )
    .await
    .unwrap();
    let pid = p2.id as i64;
    state
        .db
        .call_traced(None, std::panic::Location::caller(), move |conn| {
            conn.execute(
                "INSERT INTO proxy_log (id, platform_id, group_key, status_code, created_at, updated_at, deleted_at) \
                 VALUES ('log-g3', ?1, 'g3', 200, 1000, 0, 0)",
                rusqlite::params![pid],
            )?;
            Ok(())
        })
        .await
        .unwrap();

    let resp = handle_group_info(AxumState(state), bearer("g3"), ci("127.0.0.1:50000")).await;
    let v = body_json(resp).await;
    assert_eq!(v["applicable"], true);
    assert_eq!(v["last_platform_name"], p2.name);
    assert!(v["coding_plan"].is_array());
}

/// 单启用平台分组短路（single-enabled-platform-shortcut）：3 平台仅 1 enabled，其余 disabled → applicable == true。
#[tokio::test]
async fn multi_platform_sole_enabled_applicable() {
    let state = make_state(test_db().await).await;
    let p1 = aidog_db::create_platform(&state.db, sample_platform("only-enabled"))
        .await
        .unwrap();
    let p2 = aidog_db::create_platform(&state.db, sample_platform("disabled-2"))
        .await
        .unwrap();
    let p3 = aidog_db::create_platform(&state.db, sample_platform("disabled-3"))
        .await
        .unwrap();
    for pid in [p2.id, p3.id] {
        aidog_db::update_platform(
            &state.db,
            crate::gateway::models::UpdatePlatform {
                id: pid,
                name: None,
                platform_type: None,
                base_url: None,
                api_key: None,
                extra: None,
                models: None,
                available_models: None,
                endpoints: None,
                enabled: None,
                status: Some(crate::gateway::models::PlatformStatus::Disabled),
                manual_budgets: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap();
    }
    let g = aidog_db::create_group(&state.db, sample_group("g3", vec![]))
        .await
        .unwrap();
    aidog_db::set_group_platforms(
        &state.db,
        g.id,
        &[
            GroupPlatformInput {
                platform_id: p1.id,
                priority: Some(0),
                weight: Some(1),
                level_priority: Some(0),
            },
            GroupPlatformInput {
                platform_id: p2.id,
                priority: Some(1),
                weight: Some(1),
                level_priority: Some(0),
            },
            GroupPlatformInput {
                platform_id: p3.id,
                priority: Some(2),
                weight: Some(1),
                level_priority: Some(0),
            },
        ],
    )
    .await
    .unwrap();

    let resp = handle_group_info(AxumState(state), bearer("g3"), ci("127.0.0.1:50000")).await;
    assert_eq!(resp.status(), StatusCode::OK);
    let v = body_json(resp).await;
    assert_eq!(v["applicable"], true);
}
