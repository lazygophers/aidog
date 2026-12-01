//! 协议转换聚合层：宿主侧转换层 + SDK 调用包装（issue 261）。
//!
//! 转换器纯函数实现已迁入 `aidog_protocol`（SDK，依赖隔离、wasm 可编译）；
//! 本模块职责：
//! 1. **宿主转换层**：`aidog_db::models::Protocol` ↔ SDK `WireProtocol` 双向转换
//!    （SDK 自身不依赖 aidog_db，见 [`wire_protocol`] / [`protocol_from_wire`]）。
//! 2. **签名包装**：保持既有 `&Protocol` 签名不变（trait 默认实现、aidog_core
//!    调用方、既有基线测试零改动），内部转 wire 标识后调 SDK 同名函数。
//! 3. **入站解析**（客户端 → 归一，issue #262 范围）：`parse_incoming_request`
//!    实现留宿主，复用 SDK `protocols::*::from_*`。

use aidog_db::models::Protocol;
use aidog_protocol::wire::WireProtocol;
use aidog_protocol::converter as sdk;
use serde_json::Value;

use crate::types::{ChatRequest, ChatStreamEvent, ThinkingMode};

// ══ 宿主转换层：Protocol ↔ WireProtocol ══

/// 宿主协议枚举 → SDK wire 标识（经 `Protocol::wire_str()`，词表同源不漂移）。
pub fn to_wire(p: &Protocol) -> WireProtocol {
    WireProtocol::from_wire_str(&p.wire_str())
}

/// SDK wire 标识 → 宿主协议枚举；词表外值 → `Protocol::Unknown`
/// （与 `Protocol::from_db_str` 同一回落语义：未知协议平台不参与路由）。
pub fn protocol_from_wire(w: &WireProtocol) -> Protocol {
    Protocol::from_db_str(w.as_str())
}

// ══ SDK 纯函数原样再导出（无 Protocol 入参）══

pub use sdk::{
    decision_api_path, hoist_usage_before_stop, render_anthropic_response, response_model,
    response_model_or, split_stream_inline_reasoning, to_anthropic_sse, AnthropicSseState,
    ClientSseState, NonStreamResponse, ServerToolEvents,
};

// 旧实现文件经 `use super::super::types::*` 把类型带进测试的 `use super::*` 视野；保持同视野
#[cfg(test)]
use crate::types::*;

// ══ 签名包装：&Protocol → &WireProtocol → SDK ══

/// 将内部 ChatRequest 转为目标格式的 JSON body + API 路径。
pub fn convert_request(
    req: &ChatRequest,
    wire_protocol: &Protocol,
    platform_protocol: &Protocol,
) -> (Value, String) {
    sdk::convert_request(
        req,
        &to_wire(wire_protocol),
        &to_wire(platform_protocol),
    )
}

/// 同协议透传时的出站 API 路径（body 不转换）。
pub fn passthrough_api_path(
    wire_protocol: &Protocol,
    model: &str,
    platform_protocol: &Protocol,
    is_stream: bool,
) -> String {
    sdk::passthrough_api_path(
        &to_wire(wire_protocol),
        model,
        &to_wire(platform_protocol),
        is_stream,
    )
}

/// 非流式上游响应 → 客户端协议响应体转换；None = 同族透传。
pub fn convert_response(
    body: &Value,
    wire_protocol: &Protocol,
    client_protocol: &Protocol,
    model: &str,
) -> Option<Value> {
    sdk::convert_response(
        body,
        &to_wire(wire_protocol),
        &to_wire(client_protocol),
        model,
    )
}

/// 上游单帧 `data:` JSON → 中立事件流（帧内带 usage 时多产出一个 Usage）。
pub fn parse_sse(data: &Value, wire_protocol: &Protocol) -> Vec<ChatStreamEvent> {
    sdk::parse_sse(data, &to_wire(wire_protocol))
}

/// 上游原始响应文本按 wire 协议分帧提取 ChatStreamEvent。
pub fn parse_upstream_sse(text: &str, wire_protocol: &Protocol) -> Vec<ChatStreamEvent> {
    sdk::parse_upstream_sse(text, &to_wire(wire_protocol))
}

/// 按 wire 协议识别上游响应里的原生服务端工具事件。
pub fn server_tool_events(body: &Value, wire_protocol: &Protocol) -> ServerToolEvents {
    sdk::server_tool_events(body, &to_wire(wire_protocol))
}

/// 带状态的客户端 SSE 渲染。
pub fn to_client_sse_stateful(
    event: &ChatStreamEvent,
    state: &mut ClientSseState,
    source_protocol: &Protocol,
    model: &str,
    include_usage: bool,
) -> Option<String> {
    sdk::to_client_sse_stateful(
        event,
        state,
        &to_wire(source_protocol),
        model,
        include_usage,
    )
}

/// 无状态客户端 SSE 渲染。
pub fn to_client_sse(
    event: &ChatStreamEvent,
    source_protocol: &Protocol,
    model: &str,
) -> Option<String> {
    sdk::to_client_sse(event, &to_wire(source_protocol), model)
}

// ══ 入站解析（客户端 → 归一，#262 范围；实现留宿主）══

/// 将入站请求按源协议解析为内部 ChatRequest。
///
/// 返回 `Err(String)` 携带解析失败原因(serde 错误细节等)，供上层记录到日志便于诊断。
pub fn parse_incoming_request(
    source_protocol: &Protocol,
    body: &Value,
    raw: Option<&[u8]>,
) -> Result<ChatRequest, String> {
    use aidog_protocol::protocols::{gemini, openai, openai_completions, openai_responses};
    match source_protocol {
        Protocol::OpenAI => openai::from_openai(body)
            .ok_or_else(|| "openai from_openai returned None".to_string()),
        Protocol::OpenAIResponses => openai_responses::from_responses(body)
            .ok_or_else(|| "openai_responses from_responses returned None".to_string()),
        Protocol::OpenAICompletions => openai_completions::from_completions(body)
            .ok_or_else(|| "openai_completions from_completions returned None".to_string()),
        Protocol::Gemini => gemini::from_gemini(body)
            .ok_or_else(|| "gemini from_gemini returned None".to_string()),
        // Anthropic / 其余非 wire 平台变体: ChatRequest 结构已兼容 Anthropic 格式，直接反序列化;
        // ContentBlock 已对未知类型(thinking/image/…)降级 Unknown, 失败时返回 serde 错误细节供诊断。
        // thinking.budget_tokens 落在 serde(flatten) extra 内，反序列化后提取到 thinking_budget。
        // O3（perf-backend spec §2）：raw（原始请求字节，与 body 同一文档）可用时直接 from_slice，
        // 省掉 from_value 前对整棵 Value 树的深拷贝（280 KB 请求体 ≈ 一次全量 memmove+malloc）。
        _ => {
            let mut req: ChatRequest = match raw {
                Some(bytes) => serde_json::from_slice(bytes).map_err(|e| e.to_string())?,
                None => serde_json::from_value(body.clone()).map_err(|e| e.to_string())?,
            };
            req.thinking_budget = req
                .extra
                .as_ref()
                .and_then(|e| e.get("thinking"))
                .and_then(|t| t.get("budget_tokens"))
                .and_then(|v| v.as_u64())
                .map(|v| v as u32);
            // thinking.type 三态与 output_config.effort 档位同样落在 extra 内，提取到 thinking_mode
            let kind = req
                .extra
                .as_ref()
                .and_then(|e| e.get("thinking"))
                .and_then(|t| t.get("type"))
                .and_then(|v| v.as_str())
                .map(str::to_string);
            let effort = req
                .extra
                .as_ref()
                .and_then(|e| e.get("output_config"))
                .and_then(|c| c.get("effort"))
                .and_then(|v| v.as_str())
                .map(str::to_string);
            req.thinking_mode = ThinkingMode::from_parts(kind, effort);
            Ok(req)
        }
    }
}

#[cfg(test)]
#[path = "test_request.rs"]
mod test_request;
#[cfg(test)]
#[path = "test_roundtrip.rs"]
mod test_roundtrip;
#[cfg(test)]
#[path = "test_response.rs"]
mod test_response;
#[cfg(test)]
#[path = "test_usage_matrix.rs"]
mod test_usage_matrix;
#[cfg(test)]
#[path = "test_wire_convert.rs"]
mod test_wire_convert;
