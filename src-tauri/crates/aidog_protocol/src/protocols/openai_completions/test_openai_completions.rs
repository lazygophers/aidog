use serde_json::json;

use crate::protocols::openai_completions::convert::*;

#[test]
fn to_completions_joins_messages() {
    let req = ChatRequest {
        thinking_budget: None,
        model: "m".into(),
        messages: vec![
            Message {
                role: Role::System,
                content: MessageContent::Text("sys".into()),
            },
            Message {
                role: Role::User,
                content: MessageContent::Text("hi".into()),
            },
            Message {
                role: Role::Assistant,
                content: MessageContent::Blocks(vec![
                    ContentBlock::Text {
                        text: "a".into(),
                        extra: None,
                    },
                    ContentBlock::ToolUse {
                        id: "i".into(),
                        name: "f".into(),
                        input: json!({}),
                        extra: None,
                    },
                ]),
            },
            Message {
                role: Role::Tool,
                content: MessageContent::Blocks(vec![ContentBlock::ToolResult {
                    tool_use_id: "i".into(),
                    content: "r".into(),
                    name: None,
                    is_error: None,
                    content_blocks: None,
                    extra: None,
                }]),
            },
        ],
        system: None,
        max_tokens: Some(50),
        temperature: Some(0.5),
        top_p: None,
        stream: Some(true),
        tools: None,
        tool_choice: None,
        extra: None,
        thinking_mode: None,
    };
    let c = to_completions(&req);
    assert!(c.prompt.contains("System: sys"));
    assert!(c.prompt.contains("User: hi"));
    assert!(c.prompt.contains("Assistant: a"));
    assert!(c.prompt.contains("Tool: "));
    assert_eq!(c.max_tokens, Some(50));
    assert_eq!(c.stream, Some(true));
}

/// `stop` 不是 ChatRequest 的强类型字段，客户端原值落在 flatten 的 `extra` 里：
/// anthropic 入站写 `stop_sequences`，openai 族写 `stop`，值可以是字符串或数组（票 01）。
#[test]
fn to_completions_fills_stop_from_extra() {
    let base = |extra: Option<serde_json::Value>| ChatRequest {
        model: "m".into(),
        messages: vec![Message {
            role: Role::User,
            content: MessageContent::Text("hi".into()),
        }],
        system: None,
        max_tokens: None,
        temperature: None,
        top_p: None,
        stream: None,
        tools: None,
        tool_choice: None,
        thinking_budget: None,
        thinking_mode: None,
        extra,
    };
    assert_eq!(to_completions(&base(None)).stop, None, "客户端没设就不造");
    assert_eq!(
        to_completions(&base(Some(json!({"stop": ["\n\n", "END"]})))).stop,
        Some(vec!["\n\n".to_string(), "END".to_string()])
    );
    assert_eq!(
        to_completions(&base(Some(json!({"stop_sequences": "END"})))).stop,
        Some(vec!["END".to_string()]),
        "anthropic 写法 + 字符串形态"
    );
    assert_eq!(
        to_completions(&base(Some(json!({"stop": 42})))).stop,
        None,
        "非法形态不写出"
    );
}

#[test]
fn from_completions_basic() {
    let body = json!({"model": "m", "prompt": "hello", "max_tokens": 10, "temperature": 0.2, "top_p": 0.9, "stream": false});
    let r = from_completions(&body).expect("parsed");
    assert_eq!(r.model, "m");
    assert_eq!(r.messages.len(), 1);
    matches!(r.messages[0].role, Role::User);
    assert_eq!(r.max_tokens, Some(10));
    assert_eq!(r.stream, Some(false));
}

#[test]
fn from_completions_missing_model_none() {
    assert!(from_completions(&json!({"prompt": "x"})).is_none());
}

#[test]
fn from_completions_missing_prompt_defaults_empty() {
    let r = from_completions(&json!({"model": "m"}));
    // prompt is required (get("prompt")?) → None
    assert!(r.is_none());
}

// ── render_completions_response 测试 ──
#[test]
fn render_completions_text_only() {
    use super::render_completions_response;
    use crate::converter::NonStreamResponse;

    let r = NonStreamResponse {
        id: "test".to_string(),
        model: "gpt-3.5".to_string(),
        text: Some("Hello".to_string()),
        tool_uses: vec![],
        stop_reason: "end_turn".to_string(),
        input_tokens: 10,
        output_tokens: 5,
        cache_read_tokens: 0,
        reasoning: None,
        ..Default::default()
    };

    let out = render_completions_response(&r).unwrap();
    assert_eq!(out["id"], "test");
    assert_eq!(out["model"], "gpt-3.5");
    assert_eq!(out["choices"][0]["text"], "Hello");
    assert_eq!(out["choices"][0]["finish_reason"], "stop"); // end_turn → stop
}

#[test]
fn render_completions_with_reasoning() {
    use super::render_completions_response;
    use crate::converter::NonStreamResponse;

    let r = NonStreamResponse {
        id: "test".to_string(),
        model: "gpt-3.5".to_string(),
        text: Some("Answer".to_string()),
        tool_uses: vec![],
        stop_reason: "end_turn".to_string(),
        input_tokens: 20,
        output_tokens: 10,
        cache_read_tokens: 0,
        reasoning: Some("Thinking...".to_string()),
        ..Default::default()
    };

    let out = render_completions_response(&r).unwrap();
    // legacy 格式：reasoning 拼 text 前缀
    assert_eq!(out["choices"][0]["text"], "Thinking...Answer");
}

#[test]
fn render_completions_max_tokens_maps_length() {
    use super::render_completions_response;
    use crate::converter::NonStreamResponse;

    let r = NonStreamResponse {
        id: "test".to_string(),
        model: "gpt-3.5".to_string(),
        text: Some("Truncated".to_string()),
        tool_uses: vec![],
        stop_reason: "max_tokens".to_string(),
        input_tokens: 5,
        output_tokens: 3,
        cache_read_tokens: 0,
        reasoning: None,
        ..Default::default()
    };

    let out = render_completions_response(&r).unwrap();
    assert_eq!(out["choices"][0]["finish_reason"], "length"); // max_tokens → length
}

#[test]
fn render_completions_empty_message() {
    use super::render_completions_response;
    use crate::converter::NonStreamResponse;

    let r = NonStreamResponse {
        id: "empty".to_string(),
        model: "gpt-3.5".to_string(),
        text: None,
        tool_uses: vec![],
        stop_reason: "end_turn".to_string(),
        input_tokens: 0,
        output_tokens: 0,
        cache_read_tokens: 0,
        reasoning: None,
        ..Default::default()
    };

    let out = render_completions_response(&r).unwrap();
    assert_eq!(out["choices"][0]["text"], ""); // 空 text
}

// ── parse_completions_response 测试 ──
#[test]
fn parse_completions_response_legacy_format() {
    use super::parse_completions_response;

    // legacy /v1/completions 格式：choices[0].text
    let body = json!({
        "id": "cmpl_123",
        "object": "text_completion",
        "created": 1699000000,
        "model": "gpt-3.5-turbo-instruct",
        "choices": [{
            "index": 0,
            "text": "This is a legacy completion.",
            "finish_reason": "stop"
        }],
        "usage": {
            "prompt_tokens": 5,
            "completion_tokens": 10,
            "total_tokens": 15
        }
    });

    let parsed = parse_completions_response(&body, "gpt-3.5-turbo-instruct").expect("should parse");
    assert_eq!(parsed.id, "cmpl_123");
    assert_eq!(parsed.model, "gpt-3.5-turbo-instruct");
    assert_eq!(parsed.text.as_deref(), Some("This is a legacy completion."));
    assert!(parsed.reasoning.is_none());
    assert!(parsed.tool_uses.is_empty());
    assert_eq!(parsed.stop_reason, "end_turn");
    assert_eq!(parsed.input_tokens, 5);
    assert_eq!(parsed.output_tokens, 10);
}

#[test]
fn parse_completions_response_chat_format_with_reasoning() {
    use super::parse_completions_response;

    // 部分提供商复用 chat 格式 choices[0].message（含 reasoning_content）
    let body = json!({
        "id": "cmpl_456",
        "model": "glm-3-turbo",
        "choices": [{
            "index": 0,
            "message": {
                "role": "assistant",
                "content": "Final answer here.",
                "reasoning_content": "Step-by-step reasoning."
            },
            "finish_reason": "stop"
        }],
        "usage": {
            "prompt_tokens": 15,
            "completion_tokens": 20,
            "total_tokens": 35
        }
    });

    let parsed = parse_completions_response(&body, "glm-3-turbo").expect("should parse");
    assert_eq!(parsed.text.as_deref(), Some("Final answer here."));
    assert_eq!(parsed.reasoning.as_deref(), Some("Step-by-step reasoning."));
    assert_eq!(parsed.stop_reason, "end_turn");
}

#[test]
fn parse_completions_response_max_tokens_maps() {
    use super::parse_completions_response;

    let body = json!({
        "id": "cmpl_789",
        "model": "text-davinci-003",
        "choices": [{
            "index": 0,
            "text": "Truncated response",
            "finish_reason": "length"
        }],
        "usage": {
            "prompt_tokens": 100,
            "completion_tokens": 150,
            "total_tokens": 250
        }
    });

    let parsed = parse_completions_response(&body, "text-davinci-003").expect("should parse");
    assert_eq!(parsed.stop_reason, "max_tokens"); // length → max_tokens
    assert_eq!(parsed.text.as_deref(), Some("Truncated response"));
}

#[test]
fn parse_completions_sse_text_and_stop() {
    use super::parse_completions_sse;
    use crate::types::ChatStreamEvent;

    let chunk = json!({"id":"cmpl_1","choices":[{"text":"Hi","index":0}]});
    assert!(
        matches!(parse_completions_sse(&chunk), Some(ChatStreamEvent::Delta { ref text }) if text == "Hi")
    );

    let fin = json!({"id":"cmpl_1","choices":[{"text":"","index":0,"finish_reason":"stop"}]});
    assert!(
        matches!(parse_completions_sse(&fin), Some(ChatStreamEvent::Stop { finish_reason: Some(ref r) }) if r == "stop")
    );

    let empty = json!({"id":"cmpl_1","choices":[{"text":"","index":0}]});
    assert!(parse_completions_sse(&empty).is_none());
}

// ═══ 合并自 aidog_protocol/src/protocols/openai_completions/test_sse.rs（原 super = crate::protocols::openai_completions::sse） ═══
#[cfg(test)]
mod merged_from_sse {
//! issue 70：Completions 流式渲染器测试。全部本地构造事件，无真实外呼。

use crate::protocols::openai_completions::sse::*;
use crate::types::ChatStreamEvent;
use crate::wire::WireProtocol;

#[test]
fn completions_stream_text_chunk() {
    let out = to_completions_sse(
        &ChatStreamEvent::Delta { text: "Hi".into() },
        "gpt-5",
    )
    .unwrap();
    assert!(out.contains("\"object\":\"text_completion\""), "实得 {out:?}");
    assert!(out.contains("\"text\":\"Hi\""), "实得 {out:?}");
    assert!(!out.contains("chat.completion.chunk"), "不得渲染成 Chat 分块: {out:?}");
}

#[test]
fn completions_stream_start_and_stop() {
    let start = to_completions_sse(
        &ChatStreamEvent::Start { id: "cmpl-1".into(), model: "gpt-5".into() },
        "gpt-5",
    )
    .unwrap();
    assert!(start.contains("\"id\":\"cmpl-1\""), "实得 {start:?}");

    let stop = to_completions_sse(
        &ChatStreamEvent::Stop { finish_reason: Some("end_turn".into()) },
        "gpt-5",
    )
    .unwrap();
    assert!(stop.contains("\"finish_reason\":\"stop\""), "实得 {stop:?}");
    assert!(stop.contains("data: [DONE]"), "实得 {stop:?}");

    // max_tokens → length
    let stop = to_completions_sse(
        &ChatStreamEvent::Stop { finish_reason: Some("max_tokens".into()) },
        "gpt-5",
    )
    .unwrap();
    assert!(stop.contains("\"finish_reason\":\"length\""), "实得 {stop:?}");
}

#[test]
fn completions_client_dispatch_renders_text_completion() {
    let out = crate::converter::to_client_sse(
        &ChatStreamEvent::Delta { text: "Hi".into() },
        &WireProtocol::OPENAI_COMPLETIONS,
        "gpt-5",
    )
    .unwrap();
    assert!(out.contains("\"object\":\"text_completion\""), "实得 {out:?}");
}
}
