//! Compare native validators with the ABI 1 WASM guest on synthetic inputs.

use aidog_plugin::{Runtime, RuntimeLimits};
use std::{
    hint::black_box,
    time::{Duration, Instant},
};

fn main() {
    let path = std::env::args_os().nth(1).expect("validator WASM path");
    let bytes = std::fs::read(path).expect("read validator WASM");
    let valid_card = format!("4{}2", "0".repeat(14));
    let invalid_card = format!("4{}3", "0".repeat(14));
    let valid_id = format!("{}1", "0".repeat(17));
    let invalid_id = "0".repeat(18);
    let cases: &[(&str, &str, &str, bool)] = &[
        ("luhn", "check_luhn", &valid_card, true),
        ("luhn", "check_luhn", &invalid_card, false),
        ("iban", "check_iban", "GB82 WEST 1234 5698 7654 32", true),
        ("iban", "check_iban", "ZZ00 INVALID", false),
        ("cn_id", "check_cn_id", &valid_id, true),
        ("cn_id", "check_cn_id", &invalid_id, false),
    ];
    let bindings = ["check_luhn", "check_iban", "check_cn_id"];
    let runtime = Runtime::new(
        &bytes,
        &bindings,
        RuntimeLimits {
            memory_bytes: 16 * 1024 * 1024,
            timeout: Duration::from_secs(1),
        },
    )
    .expect("load validator WASM");
    runtime
        .validate_abi(&bindings)
        .expect("check validator ABI");
    for &(kind, binding, input, expected) in cases {
        assert_eq!(aidog_middleware_sdk::validate(kind, input), expected);
        assert_eq!(run_wasm(&runtime, binding, input), expected);
    }
    println!(
        "Equivalent native and WASM results for {} cases",
        cases.len()
    );

    measure("native", 30_000, |index| {
        let (kind, _, input, _) = cases[index % cases.len()];
        aidog_middleware_sdk::validate(black_box(kind), black_box(input))
    });
    measure("WASM ABI 1", 1_000, |index| {
        let (_, binding, input, _) = cases[index % cases.len()];
        run_wasm(&runtime, binding, black_box(input))
    });
}

fn run_wasm(runtime: &Runtime, binding: &str, input: &str) -> bool {
    let output = runtime
        .invoke(binding, input.as_bytes(), 128)
        .expect("execute validator");
    serde_json::from_slice(&output).expect("boolean validator output")
}

fn measure(label: &str, count: usize, call: impl Fn(usize) -> bool) {
    let mut samples = Vec::with_capacity(count);
    for i in 0..count {
        let start = Instant::now();
        black_box(call(i));
        samples.push(start.elapsed().as_nanos());
    }
    samples.sort_unstable();
    println!(
        "{label}: n={count}, p50={} ns, p95={} ns",
        samples[count / 2],
        samples[count * 95 / 100]
    );
}
