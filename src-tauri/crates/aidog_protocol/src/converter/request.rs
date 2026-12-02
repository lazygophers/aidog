//! 入站请求解析与出站请求转换：内部 ChatRequest ↔ 各 wire 协议 body + API 路径。

use crate::wire::WireProtocol;
use serde_json::Value;

use crate::types::*;

/// 将内部 ChatRequest 转为目标格式的 JSON body + API 路径。
///
/// - `wire_protocol`: 请求体格式（由 endpoint 协议决定：anthropic/openai/openai_responses/openai_completions/gemini）
/// - `platform_protocol`: 平台类型（由平台主协议决定，决定 OpenAI-compatible 平台的 API 路径）
pub fn convert_request(
    req: &ChatRequest,
    wire_protocol: &WireProtocol,
    platform_protocol: &WireProtocol,
) -> (Value, String) {
    match wire_protocol.as_str() {
        "anthropic" => {
            let anthropic_req = crate::protocols::anthropic::to_anthropic(req);
            let json = serde_json::to_value(&anthropic_req).unwrap();
            (json, "/v1/messages".to_string())
        }
        "gemini" => {
            let gemini_req = crate::protocols::gemini::to_gemini(req);
            let json = serde_json::to_value(&gemini_req).unwrap();
            // verb 跟随请求的 stream 位：非流式打 :generateContent（stream 端点对非流式请求
            // 返回 JSON 数组，is_nonstream_body_valid 判无效 → 全候选 failover → 502）。
            let verb = if req.stream.unwrap_or(false) {
                "streamGenerateContent"
            } else {
                "generateContent"
            };
            let path = format!("/v1beta/models/{}:{verb}", req.model);
            (json, path)
        }
        "openai_responses" => {
            let responses_req = crate::protocols::openai_responses::to_responses(req);
            let json = serde_json::to_value(&responses_req).unwrap();
            (json, "/responses".to_string())
        }
        "openai_completions" => {
            let completions_req = crate::protocols::openai_completions::to_completions(req);
            let json = serde_json::to_value(&completions_req).unwrap();
            (json, "/completions".to_string())
        }
        // OpenAI Chat Completions — 标准 /v1/chat/completions，OpenAI-compatible 平台用各自路径
        _ => {
            let openai_req = crate::protocols::openai::to_openai(req);
            let json = serde_json::to_value(&openai_req).unwrap();
            let path = provider_api_path(platform_protocol);
            (json, path)
        }
    }
}

/// OpenAI Chat Completions 端点路径（统一后缀，base_url 负责版本前缀）
fn provider_api_path(_protocol: &WireProtocol) -> String {
    "/chat/completions".to_string()
}

/// 同协议透传时的出站 API 路径：与 `convert_request` 对各 wire 协议产出的 path 保持一致，
/// 但**不转换 body**（透传保留原始请求体结构）。
///
/// - `wire_protocol`: 出站 wire 协议（= 入站协议，因为透传仅在精确同协议时触发）
/// - `model`: 用于 Gemini path 中的模型段（其余协议忽略）
/// - `platform_protocol`: 平台类型，决定 OpenAI-compatible 平台的 chat path 后缀
///
/// 路径约定：Anthropic/Gemini 的 base_url 不带版本，path 含 `/v1`；OpenAI 系（chat/responses/completions）
/// base_url 约定带 `/v1`，path 只返后缀，禁重复拼。
pub fn passthrough_api_path(
    wire_protocol: &WireProtocol,
    model: &str,
    platform_protocol: &WireProtocol,
    is_stream: bool,
) -> String {
    match wire_protocol.as_str() {
        "anthropic" => "/v1/messages".to_string(),
        // verb 与 convert_request 同规则（非流式 :generateContent，见该函数注释）
        "gemini" => {
            let verb = if is_stream {
                "streamGenerateContent"
            } else {
                "generateContent"
            };
            format!("/v1beta/models/{model}:{verb}")
        }
        "openai_responses" => "/responses".to_string(),
        "openai_completions" => "/completions".to_string(),
        _ => provider_api_path(platform_protocol),
    }
}


/// TypeSafe 决策 API 端点路径（jev-decision-proxy R10）：
/// URL = endpoint `base_url`（已含版本前缀如 `/v1`）+ `/systemone`，禁额外拼版本段。
/// 不并入 `passthrough_api_path`：该函数按 wire 协议派生 chat 路径，决策路径独立成函数。
pub fn decision_api_path() -> String {
    "/systemone".to_string()
}
