//! 协议转换聚合层：请求转换（request）与响应解析 / 转换（response）。
//!
//! 自 aidog_adapter 迁入（issue 261），`Protocol` 入参一律换成 [`crate::wire::WireProtocol`]；
//! 入站请求解析（客户端 → 归一）留宿主，属 issue #262。

mod request;
mod response;

pub use request::{convert_request, decision_api_path, passthrough_api_path};
pub use response::{
    hoist_usage_before_stop, render_anthropic_response, response_model, response_model_or,
    to_anthropic_sse, to_client_sse, to_client_sse_stateful, split_stream_inline_reasoning,
    server_tool_events, AnthropicSseState, ClientSseState, NonStreamResponse, ServerToolEvents,
    convert_response, parse_sse, parse_upstream_sse,
};
