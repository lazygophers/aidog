//! issue 261 WASM fixture：无网络、本地构造，调用 SDK 的请求构造与流式帧解析。
//! 验证方式：host `cargo run` 证明调用成功；`--target wasm32-unknown-unknown` check 证明可编译。

use aidog_protocol::converter::{convert_request, parse_sse};
use aidog_protocol::types::{ChatRequest, ChatStreamEvent, Message, MessageContent, Role};
use aidog_protocol::WireProtocol;

fn sample_request() -> ChatRequest {
    ChatRequest {
        model: "fixture-model".into(),
        messages: vec![Message {
            role: Role::User,
            content: MessageContent::Text("hello".into()),
        }],
        system: None,
        max_tokens: None,
        temperature: None,
        top_p: None,
        stream: Some(true),
        tools: None,
        tool_choice: None,
        thinking_budget: None,
        thinking_mode: None,
        extra: None,
    }
}

fn main() {
    // ① 请求构造：归一 ChatRequest → anthropic 出站 body + API path
    let (body, path) = convert_request(&sample_request(), &WireProtocol::ANTHROPIC, &WireProtocol::ANTHROPIC);
    assert_eq!(path, "/v1/messages");
    assert_eq!(body["model"], "fixture-model");

    // ② 流式帧解析：anthropic content_block_delta 帧 → 中立事件流
    let frame = serde_json::json!({
        "type": "content_block_delta",
        "index": 0,
        "delta": { "type": "text_delta", "text": "hi" }
    });
    let events = parse_sse(&frame, &WireProtocol::ANTHROPIC);
    assert!(matches!(events.first(), Some(ChatStreamEvent::Delta { text }) if text == "hi"));

    println!("fixture ok: path={} events={}", path, events.len());
}
