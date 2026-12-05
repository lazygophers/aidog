//! runner 单元测试（issue #272 验收：三类错误类别码可区分 + 宿主超时无迟到副作用）。

use std::thread::sleep;
use std::time::Duration;

use serde_json::json;

use crate::runner::{
    HostRegistry, ScriptErrorKind, ScriptLimits, run_hook,
};

fn limits(budget: usize, timeout: Duration) -> ScriptLimits {
    ScriptLimits { instruction_budget: budget, host_call_timeout: timeout }
}

#[test]
fn fixture_script_returns_typed_object() {
    let out = run_hook(
        &json!({ "n": 2, "tag": "x" }),
        "return { doubled: input.n * 2, tag: input.tag };",
        &HostRegistry::new(),
        &ScriptLimits::default(),
    )
    .expect("fixture script should succeed");
    assert_eq!(out, json!({ "doubled": 4, "tag": "x" }));
}

#[test]
fn non_object_result_is_invalid_output() {
    let err = run_hook(
        &json!(null),
        "return 42;",
        &HostRegistry::new(),
        &ScriptLimits::default(),
    )
    .expect_err("non-object result must fail");
    assert_eq!(err.kind, ScriptErrorKind::InvalidOutput);
    assert_eq!(err.code(), "invalid_output");
}

#[test]
fn thrown_error_is_script_runtime() {
    let err = run_hook(
        &json!(null),
        "throw new Error(\"boom\");",
        &HostRegistry::new(),
        &ScriptLimits::default(),
    )
    .expect_err("thrown error must fail");
    assert_eq!(err.kind, ScriptErrorKind::ScriptRuntime);
    assert!(err.message.contains("boom"));
}

#[test]
fn infinite_loop_hits_instruction_budget() {
    let err = run_hook(
        &json!(null),
        "let s = 0; for (;;) { s += 1; } return { s };",
        &HostRegistry::new(),
        &limits(1_000, Duration::from_secs(30)),
    )
    .expect_err("infinite loop must stop at budget");
    assert_eq!(err.kind, ScriptErrorKind::BudgetExhausted);
    assert_eq!(err.code(), "budget_exhausted");
}

#[test]
fn unregistered_host_call_is_denied() {
    let err = run_hook(
        &json!(null),
        "return host.call(\"db_query\", 1);",
        &HostRegistry::new(),
        &ScriptLimits::default(),
    )
    .expect_err("non-whitelisted host call must be denied");
    assert_eq!(err.kind, ScriptErrorKind::HostDenied);
    assert_eq!(err.code(), "host_denied");
}

#[test]
fn whitelisted_host_call_round_trips() {
    let host = HostRegistry::new().register("double", |args: &[serde_json::Value], _cancel: &crate::CancelToken| {
        let n = args.first().and_then(|v| v.as_u64()).ok_or("need number")?;
        Ok(json!({ "doubled": n * 2 }))
    });
    let out = run_hook(
        &json!(null),
        "return host.call(\"double\", 21);",
        &host,
        &ScriptLimits::default(),
    )
    .expect("whitelisted call should succeed");
    assert_eq!(out, json!({ "doubled": 42 }));
}

#[test]
fn host_call_timeout_discards_late_result() {
    let late_result = std::sync::Arc::new(std::sync::Mutex::new(None));
    let sink = late_result.clone();
    let host = HostRegistry::new().register("slow", move |_args: &[serde_json::Value], _cancel: &crate::CancelToken| {
        sleep(Duration::from_millis(120));
        let v = json!({ "late": true });
        *sink.lock().unwrap() = Some(v.clone());
        Ok(v)
    });
    let err = run_hook(
        &json!(null),
        "return host.call(\"slow\");",
        &host,
        &limits(1_000_000, Duration::from_millis(20)),
    )
    .expect_err("late host result must be discarded");
    assert_eq!(err.kind, ScriptErrorKind::HostTimeout);
    assert_eq!(err.code(), "host_timeout");
    // 宿主确实产生了迟到结果（证明超时路径真的丢弃了值，而非没调到）
    assert_eq!(late_result.lock().unwrap().as_ref().unwrap()["late"], json!(true));
    // 迟到值未进入任何成功路径：错误类别是 host_timeout 即证。
}
