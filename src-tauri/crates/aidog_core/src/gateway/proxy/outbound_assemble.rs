//! 出站请求体组装纯函数 module（issue 298，Q1-1 选 A）：无 I/O、输入输出显式、可单测。
//!
//! 输入 = 路由目标 + 客户端请求 + 调用方预取的模型数据（ADR 0004：组装不查库）；
//! 输出 = 出站 body + URL + field_trace。三道闸门（中间件 platform 拦截 / 成本预算 /
//! 手动预算 402）是「这次尝试要不要发」，不在此 module，留在调用方 prepare_outbound。
//! 唯一非纯点：中间件 body 改写（仅透传分支）以同步闭包注入，module 本体不持 state。
//! 工序顺序约束（「必须在第 N 步之前 / 之后」的注释）只写在这一处。

use aidog_adapter::converter;
use aidog_adapter::platform::hooks;
use aidog_adapter::platform::PlatformAdapter;
use aidog_adapter::protocols::strip_unsigned_thinking_blocks;
use aidog_adapter::types::ChatRequest;
use aidog_db::models::Protocol;
use serde_json::Value;

use super::builtin_tools;
use super::headers::is_official_anthropic_host;
use super::outbound_shape::{
    build_field_trace, dropped_media_fields, dropped_server_tools,
    fold_openai_max_completion_tokens, hoist_mid_messages_system, rename_openai_max_tokens_key,
    strip_default_image_detail, strip_redacted_thinking_blocks, strip_thinking_if_unmatched,
    strip_unsupported_reasoning_effort,
};
use super::passthrough;
use super::tool_search;

/// 组装输入聚合。`model_max` / `model_forces_thinking` / `supported_reasoning_efforts`
/// 由调用方预取（ADR 0004 + 票 10）；`middleware_rewrite` 由调用方闭包供给（见 module 注释）。
pub(crate) struct AssembleInput<'a> {
    pub pa: &'static dyn PlatformAdapter,
    pub chat_req: &'a mut ChatRequest,
    pub req_value: &'a Value,
    /// 端点协议（wire）；platform_protocol = 平台协议别名。
    pub target_protocol: &'a Protocol,
    pub target_base_url: &'a str,
    pub platform_protocol: &'a Protocol,
    pub coding_plan: bool,
    pub same_protocol_passthrough: bool,
    pub actual_model: &'a str,
    pub model_max: Option<i64>,
    pub model_forces_thinking: bool,
    /// registry 条目 `supported_reasoning_efforts`（None = 未标注不拦截）
    pub supported_reasoning_efforts: Option<&'a [String]>,
    pub is_stream: bool,
    pub disable_thinking: bool,
    /// builtin_tool_compat 全局总开关（settings scope "proxy"，调用方预读）
    pub btc_global: bool,
    /// 已在 chat_req 层裁过 max_tokens（field_trace 留痕与 body 层合并）
    pub capped_on_chat_req: bool,
    /// 平台 id（middleware 改写日志行用，与 proxy_log.platform_id 同值）
    pub platform_id: i64,
    /// 中间件 body 改写（apply_middleware_body；仅透传分支被调用）。返回是否发生改写。
    pub middleware_rewrite: &'a mut dyn FnMut(&mut Value) -> bool,
}

/// 组装产物：最终上游 body + URL + 留痕（调用方负责写进 proxy_log）。
pub(crate) struct Assembled {
    pub req_body: Value,
    pub url: String,
    pub field_trace: String,
}

pub(crate) fn assemble_outbound_with_plugin(input: AssembleInput<'_>, plugin_body: Option<Value>) -> Assembled {
    let plugin_conversion = plugin_body.is_some();
    let AssembleInput {
        pa,
        chat_req,
        req_value,
        target_protocol,
        target_base_url,
        platform_protocol,
        coding_plan,
        same_protocol_passthrough,
        actual_model,
        model_max,
        model_forces_thinking,
        supported_reasoning_efforts,
        is_stream,
        disable_thinking,
        btc_global,
        capped_on_chat_req,
        platform_id,
        middleware_rewrite,
    } = input;

    // 协议转换 / 同协议透传：
    // - 透传分支（同协议）：用客户端原始请求体，仅 patch model 字段，跳过 messages/tools 结构转换；
    //   path 由 wire 协议决定（passthrough_api_path，与 convert_request 一致但不转 body）。
    // - 转换分支：wire format 由 endpoint 协议决定，API path 由平台类型决定。
    // issue 68：按平台 code 取出站适配器（registry code = platform_type 的 wire 名），
    // 请求构造 / 响应解析 / 差异钩子全部经它分派，不再直接按 wire 协议调通用转换。
    let (mut req_body, api_path) = if let Some(body) = plugin_body {
        // raw 专有协议（issue #282 R1b）：目标 wire 无宿主路径映射，插件端点 base_url
        // 即完整上游 URL（不加路径后缀）。标准 wire 端点照旧按 wire 派生 path。
        let path = if matches!(target_protocol, Protocol::Unknown) {
            String::new()
        } else {
            converter::passthrough_api_path(target_protocol, actual_model, platform_protocol, is_stream)
        };
        (body, path)
    } else if same_protocol_passthrough {
        // O3 判定：保留 clone。model remap 对几乎每个透传请求都要改写 body（&mut 必需），
        // 下方 cap/strip/hoist 链也全按 &mut Value 写；Cow 只在「零改写」请求上省这一次拷贝，
        // 覆盖面太窄，不值当把整条链改成 to_mut。真正的全量拷贝已在 request.rs 从 raw 解析处省掉。
        let mut body = req_value.clone();
        tool_search::emulate_value(&mut body, target_base_url);
        // model remap：透传下仍必须替换路由模型名（请求体 model 字段）
        if let Some(obj) = body.as_object_mut() {
            match target_protocol {
                // Gemini generateContent 的 body 规范里没有顶层 model（模型在 URL path，
                // 由下方 passthrough_api_path 用改写后的 actual_model 构造）。客户端若带了这个键，
                // 上游按未知字段判 400，故剔除而非改写（票 09）。
                Protocol::Gemini => {
                    obj.remove("model");
                }
                _ => {
                    obj.insert("model".to_string(), Value::String(actual_model.to_string()));
                }
            }
        }
        // 无签名 thinking 块清洗（仅 Anthropic wire 上游）：客户端回灌的历史里可能带 aidog 从
        // 非 Anthropic 上游合成的 thinking 块（reasoning_content / 行内 `<thinking>` 标签转换而来），
        // 这类块没有 Anthropic 签名，原样上送官方端点判 400。转换分支早有同语义丢弃，此处补齐透传分支。
        if target_protocol.same_wire_family(&Protocol::Anthropic) {
            let removed = strip_unsigned_thinking_blocks(&mut body);
            if removed > 0 {
                tracing::info!(
                    removed,
                    "passthrough: stripped unsigned thinking blocks before anthropic upstream"
                );
            }
        }
        // messages 数组中间夹带的 role:"system" 归一（仅非官方 anthropic 上游）：新版 Claude Code
        // 的 skills 上下文提示会把 system role 消息夹在 user/assistant 之间，官方 api.anthropic.com
        // 接受，第三方 anthropic 兼容端点只认 user|assistant → 400。转换分支经 to_anthropic 已把
        // system role 消息丢弃（convert.rs filter），透传分支在此归一为 user（上游对连续 user 已实证可用）。
        if *target_protocol == Protocol::Anthropic && !is_official_anthropic_host(target_base_url) {
            let n = normalize_system_roles(&mut body);
            if n > 0 {
                tracing::info!(
                    count = n,
                    model = %actual_model,
                    "passthrough: normalized mid-array system role to user for non-official anthropic upstream"
                );
            }
        }
        let path = converter::passthrough_api_path(target_protocol, actual_model, platform_protocol, is_stream);
        tracing::debug!(protocol = %target_protocol.wire_str(), "same-protocol passthrough: skip request format conversion");
        (body, path)
    } else {
        tool_search::emulate_chat_req(chat_req, target_base_url);
        pa.build_request(chat_req, target_protocol, platform_protocol)
    };

    // Coding Plan 特殊处理：注入平台特有字段（issue 68：原 adapter 钩子为唯一实现，
    // 已删假设性 seam，直接调自由函数；原 override_coding_plan_path 空 hook 已删——api_path 无需覆盖）。
    if coding_plan {
        hooks::inject_coding_plan_fields(&mut req_body, platform_protocol, target_protocol);
    }

    // disable_thinking：aidog 本地扩展字段（客户端请求禁用思考）。非标字段任何上游不认 →
    // 识别后必剥除。语义 = 剔掉开启型思考参数后，按目标 wire 协议写入显式禁用参数
    // （用户决策 2026-08-26；只剔不写会让上游按自身默认开启思考，见 apply_disable_thinking 注释）。
    // MiniMax-M2 等内置思考模型上游仍无法真正禁用，响应不剥离。
    //
    // 强制思考模型（registry `thinking_toggleable: false`，MiniMax-M3.1-Flash 实证 400 code 2013
    // "requires adaptive thinking"）：显式禁用参数一个都不写出站。该 registry 读由
    // 调用方预取进 AssembleInput，不按需读。
    let explicit_disable = disable_thinking
        || req_body
            .get("thinking")
            .and_then(|t| t.get("type"))
            .and_then(Value::as_str)
            == Some("disabled")
        || req_body.get("reasoning_effort").and_then(Value::as_str) == Some("none")
        || req_body
            .get("reasoning")
            .and_then(|r| r.get("effort"))
            .and_then(Value::as_str)
            == Some("none");
    let forced_thinking = explicit_disable && model_forces_thinking;
    pa.apply_disable_thinking(
        &mut req_body,
        disable_thinking,
        target_protocol,
        target_base_url,
        forced_thinking,
    );

    // supported_reasoning_efforts 出站闸门（2026-11-25 用户拍板）：registry 条目声明了支持
    // 档位列表且请求 effort 不在列表内 → 剔除 reasoning_effort / reasoning.effort（newapi
    // code 3051 实证 400「not supported for this model」）。放在 apply_disable_thinking 之后：
    // 它写的 "none" 禁思考哨兵在闸门内恒放行，禁用语义不受影响。透传与转换两分支共用本 seam。
    strip_unsupported_reasoning_effort(&mut req_body, supported_reasoning_efforts);

    // tool_choice 平台差异调整（issue 76 跟进：Kimi 家族 kimi-k2.6 / kimi-k2.7-code 系
    // 上游对 `tool_choice:"required"` 报错 → 降级为 "auto"；透传与转换两分支共用本 seam）。
    pa.adjust_tool_choice(&mut req_body, target_protocol, actual_model);

    // builtin-tool-compat：内置工具兼容（全局总开关，调用方预读）。开启 = 所有平台所有模型
    // 剔除内置工具定义。透传与转换两分支共用本 seam（见 builtin_tools.rs 模块注释）。
    builtin_tools::apply_builtin_tool_compat(&mut req_body, actual_model, btc_global);

    // ── max_completion_tokens 归一（必须排在下方裁剪之前）──
    // 透传分支的 body 是客户端原体：新版 OpenAI SDK 只发 `max_completion_tokens`，
    // 不折成 `max_tokens` 的话下方 cap 找不到槽位 → 超模型上限的值原样上送（票 05）。
    fold_openai_max_completion_tokens(&mut req_body, target_protocol);

    // ── 图片块默认 detail 剔除（透传与转换两分支共用本 seam）──
    // OpenAI SDK 会自己填 `image_url.detail:"auto"`，部分兼容上游只认 low/high 见 auto 即 400。
    let stripped_detail = strip_default_image_detail(&mut req_body, target_protocol);
    if stripped_detail > 0 {
        tracing::info!(
            count = stripped_detail, model = %actual_model,
            "stripped default image_url.detail=auto before upstream"
        );
    }

    // ── max_tokens 出站裁剪（body 层，透传与转换两分支共用本 seam）──
    // 上限口径与 chat_req 侧同源（调用方同一个 `model_max`，不会出现「裁两次不同上限」）：
    // 转换分支此处为幂等复裁（chat_req 已裁到同值，不再命中）；透传分支此处是唯一生效点，
    // 修掉「客户端 max_tokens 超模型上限 → 上游 400」（票 02）。
    // 留痕：proxy_log 同时存客户端原始 body（request_body）与上游实际 body
    // （upstream_request_body），两者一比即知裁到多少。
    // 票 10：本次出站 body 被丢弃 / 被改写的字段名 token（只记名不记值），落 proxy_log.field_trace。
    // 原 adapter 钩子为唯一实现（issue 298 删假设性 seam），直接调自由函数。
    let capped_on_body = hooks::cap_body_max_tokens(&mut req_body, model_max, target_protocol);
    if let Some((requested, capped)) = capped_on_body {
        tracing::info!(
            model = %actual_model, requested, capped_to = capped,
            passthrough = same_protocol_passthrough,
            "max_tokens exceeds model limit, capping outbound body"
        );
    }

    // ── 中间件入站改写（Value 层，仅透传分支）──
    // 转换分支的 mask/override/inject 已在分叉前作用于 chat_req，两处都跑会把 system_append
    // 注入两遍，故此处只补透传分支（脱敏规则不再因为「恰好同协议」被绕过，票 02）。
    // I/O（middleware 状态）经闭包注入，module 保持纯函数边界。
    let mut middleware_changed = false;
    if same_protocol_passthrough {
        middleware_changed = middleware_rewrite(&mut req_body);
        if middleware_changed {
            tracing::info!(
                platform_id, model = %actual_model,
                "middleware inbound rules rewrote passthrough body"
            );
        }
    }

    // ── 未建模顶层字段兜底透传（票 01，透传与转换两分支共用本 seam）──
    // 客户端设的采样参数（stop / top_k / seed / response_format / …）在 ChatRequest 强类型模型里
    // 没有对应字段，转换分支经 wire struct 序列化后静默消失。本 seam 从客户端原体按**目标 wire
    // 协议的允许集合**补齐（键名按协议换名），允许集合外的字段一律不写出。
    // 原 adapter 钩子为唯一实现（issue 298 删假设性 seam），直接调自由函数。
    let dropped = if plugin_conversion {
        Vec::new()
    } else {
        hooks::apply_field_passthrough(&mut req_body, req_value, target_protocol, target_base_url)
    };

    // 票 10：留痕（无丢弃无改写时写空串，不产生噪音记录；本值随后续 upsert 入库，
    // 受 log_upstream_request 开关与 upstream_request_retention_days 清理约束）。
    // 每个候选平台重跑本段 → 无条件赋值，换平台重试时不残留上一候选的留痕。
    let mut dropped_fields = dropped;
    if !same_protocol_passthrough {
        dropped_fields.extend(dropped_media_fields(chat_req, target_protocol));
        dropped_fields.extend(dropped_server_tools(chat_req, target_protocol));
    }
    let field_trace = build_field_trace(
        capped_on_chat_req,
        capped_on_body.is_some(),
        middleware_changed,
        &dropped_fields,
    );

    // ── 官方 OpenAI 输出长度键改写（票 05）──
    // 排在裁剪、中间件与兜底透传之后：前几步都按 `max_tokens` 认字段，改名放最后才不会漏。
    if rename_openai_max_tokens_key(&mut req_body, target_protocol, target_base_url) {
        tracing::debug!(model = %actual_model, "official OpenAI host: max_tokens → max_completion_tokens");
    }

    // 构建目标 URL
    let base_url = target_base_url.trim_end_matches('/');
    // api_path 版本段与 base_url 末段重复时去重（anthropic 系 api_path 自带 /v1，聚合站 base_url 也带）。
    let mut url = passthrough::join_upstream_path(base_url, &api_path);
    // Gemini streamGenerateContent 不带 alt=sse 时上游返回单个 JSON 数组（非 SSE），流式解析全部落空。
    if matches!(target_protocol, Protocol::Gemini) && is_stream {
        url.push_str("?alt=sse");
    }

    // ── 第三方 anthropic 端点不支持字段剔除 / 非标结构规整 ──
    // host-gated（仅 !is_official_anthropic_host）：
    //   - context_management：thinking 开启即无条件剔（第三方不认该协商字段；首轮 GLM 1210 + 有历史 DeepSeek 400）
    //   - thinking：仅历史 assistant 轮缺 thinking block（必 400 的不匹配）才剔，齐全直传
    //   - messages 内 role=system 非标位置规整：非流式多轮（有 assistant 历史）+ messages 内含 role=system
    //     时，GLM/DeepSeek 等 anthropic-compat 端点拒绝 → 400 code 1210 "API 调用参数有误"
    //     （DB 全样本交叉验证：9/9 失败均为 no_stream+assistant+messages 内 role=system；
    //      官方 Anthropic 接受该 CC 注入的非标位置，第三方严格）。规整=将 messages 内 role=system
    //     合并到顶层 system 数组（语义等价、Anthropic 规范形式），messages 数组移除该消息。
    //     仅非流式触发：流式 + 同结构当前工作正常（9279 PASS），不动避免回归。
    if matches!(target_protocol, Protocol::Anthropic) && !is_official_anthropic_host(&url) {
        strip_thinking_if_unmatched(&mut req_body);
        // 无条件剥离 redacted_thinking content block：第三方 anthropic 端点（火山 doubao coding、
        // deepseek 等）不认该 Claude 4.x extended thinking 加密块 → 400 InvalidParameter
        // "invalid value: `redacted_thinking`"。同协议 passthrough 不走 to_anthropic 转换
        // （后者已 filter Unknown 含 redacted_thinking），content 原样透传即触发。redacted 内容
        // 加密 opaque 不可回放，剥离安全。trace 81dc4466 / 87e3c500 实证。
        strip_redacted_thinking_blocks(&mut req_body);
        if !is_stream {
            hoist_mid_messages_system(&mut req_body);
        }
    }
    Assembled { req_body, url, field_trace }
}

/// 出站适配器 / 码义查询键（issue #278）：标准平台按平台协议 wire 名（issue 68：registry
/// code = platform_type 的 wire 名）；插件平台（platform_type=Unknown）按目标端点 wire 名
/// 取共享家族适配器——声明式 glm 端点由此复用 GlmFamilyAdapter，不复制第二份家族逻辑。
pub(crate) fn outbound_adapter_key(platform_type: &Protocol, target_wire: &Protocol) -> String {
    if *platform_type == Protocol::Unknown {
        target_wire.wire_str()
    } else {
        platform_type.wire_str()
    }
}

/// 同协议透传 body 内 `role:"system"` → `"user"`（返回改写条数）。仅 anthropic wire 上游、
/// 非官方 host 时由透传分支调用；官方端点原样透传不改写。
pub(crate) fn normalize_system_roles(body: &mut Value) -> usize {
    let mut n = 0usize;
    if let Some(msgs) = body.get_mut("messages").and_then(Value::as_array_mut) {
        for m in msgs.iter_mut() {
            if m.get("role").and_then(Value::as_str) == Some("system")
                && let Some(obj) = m.as_object_mut()
            {
                obj.insert("role".to_string(), Value::String("user".to_string()));
                n += 1;
            }
        }
    }
    n
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn system_role_in_messages_normalizes_to_user() {
        let mut body = serde_json::json!({
            "model": "m",
            "system": "top",
            "messages": [
                {"role": "user", "content": "a"},
                {"role": "system", "content": "skill ctx"},
                {"role": "assistant", "content": "b"},
                {"role": "system", "content": [{"type": "text", "text": "blocks"}]},
                {"role": "user", "content": "c"}
            ]
        });
        let n = normalize_system_roles(&mut body);
        assert_eq!(n, 2);
        let roles: Vec<&str> = body["messages"]
            .as_array()
            .unwrap()
            .iter()
            .map(|m| m["role"].as_str().unwrap())
            .collect();
        assert_eq!(roles, ["user", "user", "assistant", "user", "user"]);
        // 内容与顶层 system 不动
        assert_eq!(body["messages"][1]["content"], "skill ctx");
        assert_eq!(body["system"], "top");
    }

    #[test]
    fn normalize_system_roles_noop_without_messages_or_system() {
        let mut body = serde_json::json!({"messages": [
            {"role": "user", "content": "a"},
            {"role": "assistant", "content": "b"}
        ]});
        assert_eq!(normalize_system_roles(&mut body), 0);
        let mut no_msgs = serde_json::json!({"model": "m"});
        assert_eq!(normalize_system_roles(&mut no_msgs), 0);
    }

    // issue #278：插件平台（Unknown）出站键 = 目标 wire 名；标准平台维持平台 wire 名。
    #[test]
    fn outbound_adapter_key_selects_by_target_wire_for_plugin_platforms() {
        use aidog_adapter::platform::adapter_for;
        assert_eq!(outbound_adapter_key(&Protocol::Unknown, &Protocol::Glm), "glm");
        assert_eq!(outbound_adapter_key(&Protocol::Unknown, &Protocol::Anthropic), "anthropic");
        // 标准平台不随目标端点漂移：glm 平台开 anthropic 端点仍是 glm 家族。
        assert_eq!(outbound_adapter_key(&Protocol::Glm, &Protocol::Anthropic), "glm");

        // 行为断言：经该键选出的 glm 家族适配器，openai wire 禁思考写官方 thinking.type=disabled
        // （GlmFamilyAdapter 覆写），基座写法是 vLLM 式 chat_template_kwargs.enable_thinking——
        // 插件 glm 端点由此复用 GlmFamilyAdapter。
        let pa = adapter_for(&outbound_adapter_key(&Protocol::Unknown, &Protocol::Glm));
        let mut body = serde_json::json!({"model": "glm-4.6"});
        pa.apply_disable_thinking(&mut body, true, &Protocol::OpenAI, "http://127.0.0.1:1/v1", false);
        assert_eq!(body["thinking"]["type"], "disabled", "glm 家族适配器应写官方 thinking.type=disabled");
        assert!(body.get("chat_template_kwargs").is_none());
    }
}
