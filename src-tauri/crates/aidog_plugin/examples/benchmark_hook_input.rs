//! Compare the host-side encoding cost for a middleware request body.

use serde::Serialize;
use serde_json::{json, value::RawValue};
use std::{hint::black_box, time::Instant};

#[derive(Serialize)]
struct RequestView<'a, Body: ?Sized> {
    phase: &'static str,
    model: &'static str,
    status: Option<u16>,
    body: &'a Body,
}

fn main() {
    let meta = br#"{"phase":"inbound_group","model":"demo","status":null}"#;
    for size in [1024, 128 * 1024, 900 * 1024] {
        let body = json!({"messages":[{"role":"user","content":"x".repeat(size)}]});
        let raw = serde_json::to_vec(&body).unwrap();
        let view = RequestView {
            phase: "inbound_group",
            model: "demo",
            status: None,
            body: &body,
        };
        println!("text bytes: {size}");
        measure("JSON envelope, existing structured body", || {
            serde_json::to_vec(&view).unwrap()
        });
        measure("JSON envelope, existing raw body", || {
            let raw_body: &RawValue = serde_json::from_slice(&raw).unwrap();
            serde_json::to_vec(&RequestView {
                phase: view.phase,
                model: view.model,
                status: view.status,
                body: raw_body,
            })
            .unwrap()
        });
        measure("byte frame, existing raw body", || byte_frame(meta, &raw));
        measure("byte frame, generated body", || {
            byte_frame(meta, &serde_json::to_vec(&body).unwrap())
        });
    }
}

fn byte_frame(meta: &[u8], body: &[u8]) -> Vec<u8> {
    let mut frame = Vec::with_capacity(4 + meta.len() + body.len());
    frame.extend_from_slice(&(meta.len() as u32).to_le_bytes());
    frame.extend_from_slice(meta);
    frame.extend_from_slice(body);
    frame
}

fn measure(label: &str, encode: impl Fn() -> Vec<u8>) {
    const SAMPLES: usize = 200;
    let mut samples = Vec::with_capacity(SAMPLES);
    for _ in 0..SAMPLES {
        let start = Instant::now();
        black_box(encode());
        samples.push(start.elapsed().as_nanos());
    }
    samples.sort_unstable();
    println!(
        "{label}: n={SAMPLES}, p50={} ns, p95={} ns",
        samples[SAMPLES / 2],
        samples[SAMPLES * 95 / 100]
    );
}
