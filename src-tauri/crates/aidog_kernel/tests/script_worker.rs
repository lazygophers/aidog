//! worker 硬截止 e2e（issue #272 验收：脚本执行与宿主调用超时均停止，返回可识别错误）。

use std::time::{Duration, Instant};

use aidog_plugin::{HostRegistry, ScriptErrorKind, run_hook};
use aidog_plugin::{WorkerRequest, run_in_worker};
use serde_json::json;

fn exe() -> std::path::PathBuf {
    std::path::PathBuf::from(env!("CARGO_BIN_EXE_aidog-kernel"))
}

fn req(script: &str) -> WorkerRequest {
    WorkerRequest {
        script: script.to_string(),
        input: json!(null),
        instruction_budget: None,
        wall_clock_ms: None,
    }
}

#[test]
fn worker_returns_typed_result() {
    let out = run_in_worker(&exe(), &req("return { ok: true, n: 1 + 1 };")).expect("fixture via worker");
    assert_eq!(out, json!({ "ok": true, "n": 2 }));
}

#[test]
fn worker_returns_large_result() {
    let mut r = req("return { data: input.data };");
    let data = "x".repeat(256 * 1024);
    r.input = json!({ "data": data });
    let out = run_in_worker(&exe(), &r).expect("large result must not time out");
    assert_eq!(out, r.input);
}

#[test]
fn worker_reports_budget_exhausted() {
    let mut r = req("let s = 0; for (;;) { s += 1; } return { s };");
    r.instruction_budget = Some(1_000);
    let err = run_in_worker(&exe(), &r).expect_err("budget must stop the loop");
    assert_eq!(err.kind, ScriptErrorKind::BudgetExhausted);
    assert_eq!(err.code(), "budget_exhausted");
}

#[test]
fn worker_denies_host_calls_registry_is_empty() {
    let err = run_in_worker(&exe(), &req("return host.call(\"db_query\");"))
        .expect_err("worker has no whitelisted host calls");
    assert_eq!(err.kind, ScriptErrorKind::HostDenied);
}

#[test]
fn wall_clock_deadline_kills_worker() {
    let mut r = req("let s = 0; for (;;) { s += 1; } return { s };");
    // 大预算：进程级墙钟是唯一拦截者（验证父进程 kill 真生效）。
    r.instruction_budget = Some(usize::MAX);
    r.wall_clock_ms = Some(800);
    let started = Instant::now();
    let err = run_in_worker(&exe(), &r).expect_err("wall clock must stop the worker");
    let elapsed = started.elapsed();
    assert_eq!(err.kind, ScriptErrorKind::WallClockTimeout);
    assert_eq!(err.code(), "wall_clock_timeout");
    // 停止生效：deadline 0.8s + 收尾余量，远小于无截止时的自然耗尽时间。
    assert!(elapsed < Duration::from_secs(5), "kill took too long: {elapsed:?}");
}

#[test]
fn in_process_runner_still_stops_infinite_loop_independently() {
    let err = run_hook(
        &json!(null),
        "let s = 0; for (;;) { s += 1; } return { s };",
        &HostRegistry::new(),
        &aidog_plugin::ScriptLimits { instruction_budget: 1_000, ..Default::default() },
    )
    .expect_err("in-process budget must stop");
    assert_eq!(err.kind, ScriptErrorKind::BudgetExhausted);
}
