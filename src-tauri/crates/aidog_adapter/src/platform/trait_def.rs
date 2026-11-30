//! [`PlatformAdapter`] trait 定义与默认实现（家族基座 = trait 默认实现 + 协议构件组合）。

use aidog_db::models::Protocol;
use serde_json::Value;

use crate::converter;
use crate::platform::error;
use crate::platform::hooks;
use crate::types::{ChatRequest, ChatStreamEvent};

/// 平台出站适配器接口：一个适配器覆盖该平台全部端点（wire 协议作入参传入）。
///
/// 四件核心接口（请求构造 / 非流式响应解析 / 流式事件解析 / 错误体处理）
/// 与差异钩子的默认实现 = 协议构件组合，即家族基座；成员覆盖差异
/// （示例 [`crate::platform::registry::KimiFamilyAdapter`]）。
/// issue 298：usage 抽取等 6 个从未被覆写的假设性 seam 已删，调用方直调自由函数。
pub trait PlatformAdapter: Send + Sync {
    /// ① 请求构造：内部归一请求 → 出站 JSON body + API path。
    /// `wire` = 端点协议（用户平台配置 `platform.endpoints[].protocol`），
    /// `platform` = 平台协议（`platform_type`）。
    fn build_request(
        &self,
        chat_req: &ChatRequest,
        wire: &Protocol,
        platform: &Protocol,
    ) -> (Value, String) {
        converter::convert_request(chat_req, wire, platform)
    }

    /// ② 非流式响应解析：上游 JSON → 客户端协议 body；None = 同族透传。
    /// `wire` = 端点协议（上游响应格式），`client` = 客户端协议（入站 source）。
    fn convert_response(
        &self,
        body: &Value,
        wire: &Protocol,
        client: &Protocol,
        model: &str,
    ) -> Option<Value> {
        converter::convert_response(body, wire, client, model)
    }

    /// ③ 流式事件解析：上游单帧 `data:` JSON → 中立事件流（帧内带 usage 时多产出一个
    /// `ChatStreamEvent::Usage`，见 converter::parse_sse，issue 71）。
    fn parse_sse_frame(&self, data: &Value, wire: &Protocol) -> Vec<ChatStreamEvent> {
        converter::parse_sse(data, wire)
    }

    /// ④ 错误体处理：上游非 2xx 错误体分类（模型类 / 服务类 / 未知）。
    fn classify_error(&self, status: u16, body: &str) -> error::UpstreamErrorClass {
        error::classify_upstream_error(status, body)
    }

    // ══ 平台差异钩子（家族成员覆盖差异；默认 = 现状通用行为）══

    /// 适配器额外出站请求头；默认不添加。返回静态名值对，由网关用于真实请求与日志。
    fn additional_request_headers(
        &self,
        wire: &Protocol,
        is_stream: bool,
    ) -> &'static [(&'static str, &'static str)] {
        let _ = (wire, is_stream);
        &[]
    }

    /// disable_thinking 出站写入（含强制思考剥除，语义见 hooks 实现注释）。
    fn apply_disable_thinking(
        &self,
        body: &mut Value,
        disable: bool,
        wire: &Protocol,
        upstream_url: &str,
        forced_thinking: bool,
    ) {
        hooks::apply_disable_thinking(body, disable, wire, upstream_url, forced_thinking)
    }

    /// tool_choice 出站调整（家族成员覆盖差异；默认不改动）。透传与转换两分支共用本钩子。
    fn adjust_tool_choice(&self, body: &mut Value, wire: &Protocol, model: &str) {
        let _ = (body, wire, model);
    }
}
