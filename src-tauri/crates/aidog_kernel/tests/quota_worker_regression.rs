use std::sync::{Arc, Mutex};

use aidog_plugin::{CancelToken, HostRegistry, WorkerRequest, worker::run_in_worker_with_host};
use serde_json::{Value, json};

fn run(script: &str, host: &HostRegistry) -> Result<Value, aidog_plugin::ScriptError> {
    let request = WorkerRequest {
        script: script.into(),
        input: Value::Null,
        instruction_budget: None,
        wall_clock_ms: None,
    };
    run_in_worker_with_host(
        std::path::Path::new(env!("CARGO_BIN_EXE_aidog-kernel")),
        &request,
        host,
    )
}

#[test]
fn quota_worker_returns_balance_and_plan_from_multiple_callbacks() {
    let calls = Arc::new(Mutex::new(Vec::new()));
    let recorded = Arc::clone(&calls);
    let host = HostRegistry::new().register("quota_http", move |args: &[Value], _cancel: &CancelToken| {
        recorded.lock().unwrap().push(args.to_vec());
        match args {
            [index, method, body] if *index == json!(0) && *method == json!("GET") && *body == json!("") =>
                Ok(json!(r#"{"remaining":42,"total":100}"#)),
            [index, method, body] if *index == json!(1) && *method == json!("POST") && *body == json!("plan") =>
                Ok(json!(r#"{"level":"pro","utilization":25}"#)),
            _ => Err("quota request denied".into()),
        }
    });
    let result = run(r#"
        const balance = JSON.parse(host.call("quota_http", 0, "GET", ""));
        const plan = JSON.parse(host.call("quota_http", 1, "POST", "plan"));
        return { success: true, error: null, queried_at: 1,
            balance: { remaining: balance.remaining, total: balance.total, used: 58,
                currency: "USD", is_valid: true },
            coding_plan: { level: plan.level, tiers: [ { name: "weekly_limit",
                utilization: plan.utilization, resets_at: null } ] } };
    "#, &host).expect("worker quota result");
    let quota: aidog_adapter::quota::PlatformQuota = serde_json::from_value(result).expect("quota contract");
    let balance = quota.balance.expect("balance");
    assert_eq!(balance.remaining, 42.0);
    assert_eq!(balance.total, Some(100.0));
    let plan = quota.coding_plan.expect("plan");
    assert_eq!(plan.level.as_deref(), Some("pro"));
    assert_eq!(plan.tiers[0].utilization, 25.0);
    assert_eq!(*calls.lock().unwrap(), vec![vec![json!(0), json!("GET"), json!("")], vec![json!(1), json!("POST"), json!("plan")]]);
}

#[test]
fn quota_worker_propagates_restricted_callback_failure() {
    let host = HostRegistry::new().register("quota_http", |args: &[Value], _cancel: &CancelToken| {
        if args == [json!(0), json!("GET"), json!("")] {
            Ok(json!("{}"))
        } else {
            Err("quota endpoint denied".into())
        }
    });
    let error = run(r#"
        host.call("quota_http", 0, "GET", "");
        return host.call("quota_http", 1, "DELETE", "");
    "#, &host).expect_err("restricted callback must fail");
    assert!(error.message.contains("quota endpoint denied"), "{error:?}");
}

/// 回调阻塞时，父进程 deadline 杀 worker 并取消宿主令牌；回调在其
/// 自己的 deadline 窗口内退出，不能继续持有凭据执行出站请求。
#[test]
fn blocking_callback_observes_worker_deadline_cancellation() {
    let (started_tx, started_rx) = std::sync::mpsc::sync_channel(1);
    let (ended_tx, ended_rx) = std::sync::mpsc::sync_channel(1);
    let host = HostRegistry::new().register("quota_http", move |_args: &[Value], cancel: &CancelToken| {
        started_tx.send(()).unwrap();
        while !cancel.is_cancelled() && cancel.remaining().is_some_and(|left| !left.is_zero()) {
            std::thread::sleep(std::time::Duration::from_millis(5));
        }
        ended_tx.send(()).unwrap();
        Err("cancelled".into())
    });
    let request = WorkerRequest {
        script: r#"return host.call("quota_http");"#.into(),
        input: Value::Null,
        instruction_budget: None,
        wall_clock_ms: Some(1_000),
    };
    let result = run_in_worker_with_host(
        std::path::Path::new(env!("CARGO_BIN_EXE_aidog-kernel")),
        &request,
        &host,
    );
    started_rx.recv_timeout(std::time::Duration::from_millis(100)).expect("callback started");
    assert!(result.is_err());
    ended_rx.recv_timeout(std::time::Duration::from_millis(200)).expect("callback cancelled promptly");
}

#[test]
fn quota_worker_denies_unregistered_callback() {
    let error = run(r#"return host.call("db_query", "secret");"#, &HostRegistry::new())
        .expect_err("unregistered callback must fail");
    assert_eq!(error.kind, aidog_plugin::ScriptErrorKind::HostDenied);
}
