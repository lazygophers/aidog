use super::*;
use super::outbound_shape::{
    append_field_trace_tokens, dropped_response_server_events, server_tool_event_drop_tokens,
};
use crate::gateway::proxy::stream::has_stream_terminator;

/// forward_attempt 里一次路由决策产出的协议/模型元数据，供 finish_nonstream / finish_stream 共用。
/// 收拢原先散落的 5 个协议相关参数（source_protocol / target_protocol_enum /
/// same_protocol_passthrough / needs_model_remap / coding_plan）+ 模型对 + api_key/base_url，
/// 把 finish_* 参数个数从 16/18 压到 ≤9（含 state/log/log_settings/group/route/upstream_resp_headers/start）。
pub(crate) struct AttemptCtx {
    pub source_protocol: Protocol,
    pub target_protocol: Protocol,
    pub same_protocol_passthrough: bool,
    pub coding_plan: bool,
    pub requested_model: String,
    pub actual_model: String,
    pub eff_api_key: String,
    // 校准/预估链路用的 base_url：endpoint 真 base_url（coding plan 平台级 base_url 恒空，
    // 用它 dispatch query_quota 子串匹配才命中）。空则回退平台级，见 finish_nonstream/finish_stream 开头。
    pub quota_base_url: String,
    /// 客户端显式禁用思考（请求体 `disable_thinking: true`）。出站已写显式禁用参数，
    /// 但 MiniMax-M2 等内置思考模型照发思维链回来 → 响应侧再剥一次，兑现「禁用」语义。
    pub disable_thinking: bool,
    /// 限频占位（extra.rate_limits）；结束后按 usage 修正 TPM 预占。
    pub rate: Option<Arc<crate::gateway::rate_limit::Access>>,
    /// 缓存亲和信号键（票 magpie-08）：Some = 聊天主路径且 cache_affinity 开，
    /// 响应侧凭它 record 缓存信号；None = 开关关 / 其他路径（不记录）。
    pub cache_key: Option<String>,
    /// 客户端请求带 `stream_options.include_usage`（issue 71）：OpenAI Chat / Completions
    /// 客户端的流式 usage 块门控；其余客户端协议忽略。
    pub include_usage: bool,
    /// issue #262：插件平台跨协议转换（仅非流式可达；流式请求不路由到插件平台）。
    pub plugin: Option<super::forward::PluginChat>,
}

/// 非流式 2xx 成功响应处理：usage 提取 + 跨协议转换 + 模型回填 + 出站中间件 + 响应头透传。
/// commit_2xx_success! 已在调用方执行（log.attempts 已填充）。返回最终客户端响应。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn finish_nonstream(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    group: &Group,
    route: &RouteResult,
    ctx: &AttemptCtx,
    upstream_resp_headers: &reqwest::header::HeaderMap,
    start: std::time::Instant,
    // 中间件可还原 mask 映射表：响应在出站中间件之后还原；日志侧（user_response_body）保持占位符形态。
    mw_restore: Option<Arc<super::middleware_body::RestoreMappings>>,
    body: Bytes,
) -> Response {
    let source_protocol = &ctx.source_protocol;
    let target_protocol_enum = &ctx.target_protocol;
    let same_protocol_passthrough = ctx.same_protocol_passthrough;
    let coding_plan = ctx.coding_plan;
    let requested_model = ctx.requested_model.as_str();
    let actual_model = ctx.actual_model.as_str();
    let eff_api_key = ctx.eff_api_key.as_str();
    let quota_base_url = if ctx.quota_base_url.trim().is_empty() {
        route.platform.base_url.clone()
    } else {
        ctx.quota_base_url.clone()
    };
    // 请求私有计价身份（issue #277）：插件平台从路由快照钉死原始 code 与路由模型，
    // 终态日志计价与余额预估共用，不回读 DB（转换失败 502 / 并发改动漂移防护）。
    let billing_identity = route.plugin_entry.as_ref().map(|pinned| {
        (
            pinned.entry().code.clone(),
            log.attempts
                .last()
                .and_then(|a| a.model.clone())
                .filter(|m| !m.is_empty())
                .unwrap_or_else(|| actual_model.to_string()),
        )
    });
    // issue 68 / 298：usage 抽取无平台差异（原 adapter 钩子为唯一实现，已删假设性 seam），
    // 直接调自由函数（= stream::extract_usage 同一实现）。
    let pa = aidog_adapter::platform::adapter_for(&route.platform.platform_type.wire_str());
    let (
        (input_tokens, output_tokens, cache_tokens, cache_write_tokens, cache_write_1h_tokens, tool_counts),
        (has_input, has_output, has_other),
    ) = aidog_adapter::platform::usage::extract_usage_with_presence(String::from_utf8_lossy(&body).as_ref());
    if route.plugin_entry.is_some() {
        log.fee_state = Some(if has_input && has_output {
            "known"
        } else if has_input || has_output || has_other {
            "incomplete"
        } else {
            "unknown"
        }.to_string());
    }

    // 实际模型口径（统计按上游自报模型聚合，2026-09-21）：actual_model 从路由目标模型改为
    // 上游响应自报的模型名，缺失回退客户端请求模型（用户口径，不回退路由映射名）。
    // 必须在下方 replace_model_in_json 把下发 model 改写回请求名之前，从原始上游 body 提取；
    // 转换与同协议透传两分支共用此一处（此处 body 尚未被改写）。预估链路（spawn_estimate /
    // StreamEstCtx）继续用路由目标模型，不受影响。
    log.actual_model = upstream_resp_headers
        .get("x-magpie-provider")
        .and_then(|value| value.to_str().ok())
        .filter(|model| !model.is_empty())
        .map(str::to_string)
        .or_else(|| {
            serde_json::from_slice::<Value>(&body)
                .ok()
                .and_then(|body| adapter::response_model(&body))
        })
        .unwrap_or_else(|| requested_model.to_string());

    // ── record gate（与 finish_stream :186-187 对称）：上游侧 body 受 log_upstream_request，
    //   客户端侧 body 受 log_user_request。body 先不分配——gate 开才走 cap_nonstream_body 截断 + 落库。──
    let record_upstream_body = log_settings.log_upstream_request;
    let upstream_body_str: String = if record_upstream_body {
        cap_nonstream_body(&body)
    } else {
        String::new()
    };

    log.response_body = upstream_body_str;
    log.status_code = 200;
    log.done = true;
    log.duration_ms = start.elapsed().as_millis() as i32;
    log.input_tokens = input_tokens;
    log.output_tokens = output_tokens;
    if let Some(r) = &ctx.rate {
        r.settle(input_tokens as i64 + output_tokens as i64);
    }
    log.cache_tokens = cache_tokens;
    log.cache_write_tokens = cache_write_tokens;
    log.cache_write_1h_tokens = cache_write_1h_tokens;
    log.tool_call_counts = tool_counts;
    // 插件按次工具费按请求钉死的原始 code 查价（platform_type=Unknown 时 wire 查价恒 0）。
    let tool_cost_usd = match &billing_identity {
        Some((code, _)) => {
            let refs: Vec<(&str, i64)> = log
                .tool_call_counts
                .iter()
                .map(|(k, n)| (k.as_str(), *n))
                .collect();
            crate::gateway::billing::tools_cost(
                crate::gateway::billing::default_tools_pricing(code).as_ref(),
                &refs,
            )
        }
        None => chat_tool_cost_usd(&route.platform.platform_type, &log.tool_call_counts),
    };

    // 缓存亲和（票 magpie-08）：聊天主路径响应侧记录缓存信号（cache_affinity 开才有关键）。
    if let Some(key) = &ctx.cache_key {
        state.scheduler.cache_signals.record(
            key,
            cache_tokens > 0 || cache_write_tokens > 0 || cache_write_1h_tokens > 0,
            aidog_db::now(),
        );
    }

    // ── 非流式跨协议响应转换 ──
    // 流式路径靠 parse_sse→to_client_sse 转换响应格式，但非流式分支历史上**直接透传上游 body**，
    // 致 source≠target 且非同协议透传时（如 anthropic 客户端 ↔ openai 平台），CC 收到上游原生
    // openai chat completion JSON（含 tool_calls）而非 anthropic messages → "empty or malformed (200)"。
    // 这里补齐：同协议透传跳过；否则按 (wire=target, client=source) 转换。返回 None 表示无需转换，透传原文。
    let mut response_drops: Vec<String> = Vec::new();
    let body = if let Some(plugin) = &ctx.plugin {
        let converted = serde_json::from_slice::<Value>(&body)
            .map_err(|error| error.to_string())
            .and_then(|upstream| plugin.adapter.adapt(&plugin.endpoint, "convert_response", plugin.client_format, &upstream).map_err(|error| error.message()));
        match converted {
            Ok(value) => serde_json::to_vec(&value).unwrap_or_default(),
            Err(error) => {
                let message = format!("plugin convert_response failed: {error}");
                let error_body = adapter::wire_error_body(source_protocol, "api_error", &message).to_string();
                log.status_code = 502;
                log.user_response_body = if log_settings.log_user_request { error_body.clone() } else { String::new() };
                log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
                let created_at_ms = log.created_at;
                super::log::queue_upsert_with_billing(state, log, log_settings, billing_identity.clone()).await;
                spawn_rate_limit(state, route.platform.id, upstream_resp_headers, tracing::Span::current());
                spawn_estimate(state, route.platform.id, &route.platform.platform_type, quota_base_url, eff_api_key.to_string(), actual_model.to_string(), route.platform.extra.clone(), input_tokens, output_tokens, cache_tokens, cache_write_tokens, cache_write_1h_tokens, coding_plan, created_at_ms, tool_cost_usd, 0, true, billing_identity.clone(), tracing::Span::current());
                let mut response = (StatusCode::BAD_GATEWAY, error_body).into_response();
                response.headers_mut().insert(axum::http::header::CONTENT_TYPE, axum::http::HeaderValue::from_static("application/json"));
                inject_trace_header(&mut response);
                return response;
            }
        }
    } else if !same_protocol_passthrough {
        let upstream_json: Value = serde_json::from_slice(&body).unwrap_or(Value::Null);
        // issue #176：响应侧原生服务端事件的丢弃留痕（识别与转换共用 adapter 判定）
        response_drops =
            dropped_response_server_events(&upstream_json, target_protocol_enum, source_protocol);
        match pa.convert_response(
            &upstream_json,
            target_protocol_enum,
            source_protocol,
            requested_model,
        ) {
            Some(converted) => serde_json::to_vec(&converted).unwrap_or_else(|_| body.to_vec()),
            None => body.to_vec(),
        }
    } else {
        body.to_vec()
    };
    let body = Bytes::from(body);
    // 请求侧 field_trace（forward.rs 写入）之后追加响应侧 `drop:resp:` token
    append_field_trace_tokens(&mut log.field_trace, &response_drops);

    // ── 禁用思考的响应侧兑现（转换与透传两分支共用本 seam）──
    // 出站已按目标协议写了显式禁用参数，但 MiniMax-M2 这类内置思考模型不认，照回思维链
    // （实测 request 3ed5a698：整条响应只有 thinking 块）。按客户端协议剥掉思维链载体，
    // 客户端拿到干净正文；上游已花的思考 token 无法追回，仍照实计费。
    let body = if ctx.disable_thinking {
        let mut json: Value = serde_json::from_slice(&body).unwrap_or(Value::Null);
        if adapter::strip_thinking_in_body(&mut json, source_protocol) {
            tracing::info!(model = %actual_model, "disable_thinking: stripped thinking from upstream response");
            // ── 过滤后既无正文也无工具调用 → 明确报错（request 42c14a59）──
            // 上游 200 thinking-only，剥完只剩空壳：不发空 200，改 502（RFC 9110 §15.6.3
            // Bad Gateway：gateway 收到的 upstream response 无法用于完成请求）。保留上游 stop_reason；思考文本
            // 不进错误体；不声称额度耗尽，不重试不换模型。上游已花 token 照实计费
            // （usage 提取在上，estimate 照常后台生成），日志记 502。
            if adapter::response_contentless_after_strip(&json, source_protocol) {
                let stop_reason = json
                    .get("stop_reason")
                    .and_then(|v| v.as_str())
                    .map(str::to_string);
                let err_body = adapter::wire_error_body(
                    source_protocol,
                    "api_error",
                    &format!(
                        "upstream returned thinking-only response (disable_thinking=true), nothing deliverable after filter; upstream stop_reason: {}",
                        stop_reason.as_deref().unwrap_or("none")
                    ),
                )
                .to_string();
                log.status_code = 502;
                log.user_response_body = if log_settings.log_user_request {
                    err_body.clone()
                } else {
                    String::new()
                };
                log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
                let created_at_ms = log.created_at;
                super::log::queue_upsert_with_billing(state, log, log_settings, billing_identity.clone()).await;
                spawn_rate_limit(
                    state,
                    route.platform.id,
                    upstream_resp_headers,
                    tracing::Span::current(),
                );
                spawn_estimate(
                    state,
                    route.platform.id,
                    &route.platform.platform_type,
                    quota_base_url,
                    eff_api_key.to_string(),
                    actual_model.to_string(),
                    route.platform.extra.clone(),
                    input_tokens,
                    output_tokens,
                    cache_tokens,
                    cache_write_tokens,
                    cache_write_1h_tokens,
                    coding_plan,
                    created_at_ms,
                    tool_cost_usd,
                    0,    // chat 路径无按次计量次数
                    true, // 额度窗口执行范围：聊天计入
                    billing_identity.clone(),
                    tracing::Span::current(),
                );
                tracing::info!(
                    platform = %route.platform.name, model = %actual_model,
                    status = 502, "disable_thinking: thinking-only upstream response, nothing deliverable after filter"
                );
                let mut response = (StatusCode::BAD_GATEWAY, err_body).into_response();
                response.headers_mut().insert(
                    axum::http::header::CONTENT_TYPE,
                    axum::http::HeaderValue::from_static("application/json"),
                );
                inject_trace_header(&mut response);
                return response;
            }
            Bytes::from(serde_json::to_vec(&json).unwrap_or_else(|_| body.to_vec()))
        } else {
            body
        }
    } else {
        body
    };

    // ── DSML 文本工具标记 → tool_use（书生·端砚 dsv4：工具调用以 <｜DSML｜tool_calls>
    //    文本写进 text 块）。anthropic wire 客户端（转换 / 透传两分支的 body 此时都是
    //    anthropic 形状）统一在此改写；无标记时零改动直通。──
    let body = if is_anthropic_wire_client(source_protocol) {
        let mut json: Value = serde_json::from_slice(&body).unwrap_or(Value::Null);
        if adapter::convert_dsml_in_body(&mut json) {
            Bytes::from(serde_json::to_vec(&json).unwrap_or_else(|_| body.to_vec()))
        } else {
            body
        }
    } else {
        body
    };

    // 下发 model 始终回填客户端请求的模型名（含未 remap 但上游自报名不符的场景）
    let body = if !requested_model.is_empty() {
        replace_model_in_json(&body, requested_model)
    } else {
        body.to_vec()
    };

    // ── 中间件出站规则（非流式 2xx）：response_override/redaction/content_filter 改写 body。
    //   在 usage 提取后改写（脱敏不影响计费/统计）；与入站脱敏幂等。
    //   总开关/子开关 OFF 时为 no-op。error_rule 不在此（仅非 2xx 路径分类）。──
    let body = {
        let mut s = String::from_utf8_lossy(&body).to_string();
        let mw_settings = state
            .settings_cache
            .read()
            .await
            .middleware_settings
            .clone();
        let mw_resp_headers = upstream_headers_to_json(upstream_resp_headers);
        super::middleware_body::observe_fixed_masks(&state.db, &log.id, || {
            state.middleware.apply_outbound(
                &mw_settings,
                &mut s,
                Some(&group.group_key),
                Some(route.platform.id as i64),
                requested_model,
                Some(&mw_resp_headers),
            )
        });
        if mw_settings.enabled
            && let Some(rewritten) = crate::plugin_cmd::middleware_hooks::rewrite_response(requested_model, s.as_bytes()).await
        {
            s = rewritten;
        }
        s.into_bytes()
    };
    // 客户端侧 body gate（受 log_user_request）+ 16MB cap
    let record_client_body = log_settings.log_user_request;
    log.user_response_body = if record_client_body {
        cap_nonstream_body(&body)
    } else {
        String::new()
    };

    // 中间件可还原 mask：日志已记占位符形态，下发客户端前还原（替换值做 JSON 转义）。
    let body = if let Some(mappings) = mw_restore.as_ref() {
        let text = String::from_utf8_lossy(&body);
        match mappings.authorize(&state.db, &text, false).await {
            Some(map) => aidog_middleware::placeholder::restore_json_escaped(&text, &map).into_bytes(),
            None => body,
        }
    } else {
        body
    };

    // ── 透传上游响应头（黑名单剔除 content-encoding/content-length/hop-by-hop）──
    let mut filtered = filter_upstream_resp_headers(upstream_resp_headers, false);
    // 上游缺 content-type 时回退默认 application/json
    if !filtered
        .iter()
        .any(|(n, _)| n == axum::http::header::CONTENT_TYPE)
    {
        filtered.push((
            axum::http::header::CONTENT_TYPE,
            axum::http::HeaderValue::from_static("application/json"),
        ));
    }
    // 日志字段 = 实际发回客户端的头集合（不再写死 content-type）
    log.user_response_headers = resp_headers_to_log_json(&filtered);

    tracing::info!(
        platform = %route.platform.name, model = %actual_model, status = 200, stream = false,
        duration_ms = log.duration_ms, input_tokens, output_tokens, cache_tokens,
        "request completed"
    );
    let created_at_ms = log.created_at;
    super::log::queue_upsert_with_billing(state, log, log_settings, billing_identity.clone()).await;

    // ── 上游速率限制余量落库（后台）──
    spawn_rate_limit(
        state,
        route.platform.id,
        upstream_resp_headers,
        tracing::Span::current(),
    );

    // ── 请求驱动预估（后台，不阻塞响应）──
    spawn_estimate(
        state,
        route.platform.id,
        &route.platform.platform_type,
        quota_base_url,
        eff_api_key.to_string(),
        actual_model.to_string(),
        route.platform.extra.clone(),
        input_tokens,
        output_tokens,
        cache_tokens,
        cache_write_tokens,
        cache_write_1h_tokens,
        coding_plan,
        created_at_ms,
        tool_cost_usd,
        0,    // chat 路径无按次计量次数
        true, // 额度窗口执行范围：聊天计入
        billing_identity.clone(),
        tracing::Span::current(),
    );

    let mut response = (StatusCode::OK, body.to_vec()).into_response();
    // into_response 对 Vec<u8> 写死 content-type: application/octet-stream；
    // HeaderMap::extend 用 append 语义，直接 extend 会产生重复 content-type（octet-stream + 真实值）。
    // 故先 remove 默认 content-type，再 extend（filtered 已含真实 content-type 或回退 application/json）。
    response
        .headers_mut()
        .remove(axum::http::header::CONTENT_TYPE);
    response.headers_mut().extend(filtered);
    inject_trace_header(&mut response);
    response
}

/// 流式 2xx 成功响应处理：peek 已确认有内容，此处构建 StreamLogGuard + SSE relay/转换闭包。
/// commit_2xx_success! 已在调用方执行（log.attempts 已填充）。stream 为调用方已把 peek 阶段
/// 缓冲的首批 chunk prepend 回上游剩余流后的完整流（见 forward.rs 调用点）。返回 SSE 流式响应。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn finish_stream<S>(
    stream: S,
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    group: &Group,
    route: &RouteResult,
    ctx: &mut AttemptCtx,
    upstream_resp_headers: &reqwest::header::HeaderMap,
    start: std::time::Instant,
    // 中间件可还原 mask 映射表：还原在 masker / 旧隐私还原之后；client 侧日志记还原前形态。
    mw_restore: Option<Arc<super::middleware_body::RestoreMappings>>,
) -> Response
where
    S: futures::Stream<Item = reqwest::Result<Bytes>> + Unpin + Send + 'static,
{
    // 速率限制头随响应起始就到齐（不在 SSE 尾部），此处记录即可，无需等流结束
    spawn_rate_limit(
        state,
        route.platform.id,
        upstream_resp_headers,
        tracing::Span::current(),
    );

    let source_protocol = &ctx.source_protocol;
    let requested_model = ctx.requested_model.as_str();
    let actual_model = ctx.actual_model.as_str();
    let eff_api_key = ctx.eff_api_key.as_str();
    let target_protocol_enum = &ctx.target_protocol;
    let same_protocol_passthrough = ctx.same_protocol_passthrough;
    let coding_plan = ctx.coding_plan;
    let quota_base_url = if ctx.quota_base_url.trim().is_empty() {
        route.platform.base_url.clone()
    } else {
        ctx.quota_base_url.clone()
    };

    // 流式：转换 SSE 格式为 Anthropic 格式返回
    // 同协议透传时（passthrough_response），下方闭包内原样 relay 上游 SSE，仅提取 usage。
    let passthrough_response = same_protocol_passthrough;
    // issue 68：流式事件解析经平台适配器分派（聚合器按适配器 parse_sse_frame 解帧）。
    let pa = aidog_adapter::platform::adapter_for(&route.platform.platform_type.wire_str());
    let protocol = target_protocol_enum.clone();
    let client_protocol = source_protocol.clone();
    // client_protocol 被 move 进 map 闭包，ping 包装在闭包之后按客户端 wire 分流，故另留一份。
    let client_protocol_for_ping = source_protocol.clone();
    let model_for_sse = requested_model.to_string();

    // ── 中间件出站流式逐块改写上下文：在构建 stream 闭包前读取 settings（闭包在 req span 外轮询，
    //   不可再 await DB）。引擎 Arc clone 进闭包，每 chunk 文本应用 mask/override/sensitive。
    //   error 已由上游 HTTP 状态码在 forward 后判定（非 2xx 不会走到这里，故流式无需再判 error）。──
    let mw_engine = state.middleware.clone();
    let mw_settings = state
        .settings_cache
        .read()
        .await
        .middleware_settings
        .clone();
    let mw_group = group.group_key.clone();
    let mw_platform_id = route.platform.id as i64;
    // 滑窗脱敏器（票 05）：窗口大小在建流时按当前生效规则一次性定死（流中途改规则不影响本流）。
    let fixed_masks = super::middleware_body::fixed_mask_observer(&state.db, &log.id);
    let mut mw_masker = mw_engine.stream_masker(
        &mw_settings,
        Some(mw_group.as_str()),
        Some(mw_platform_id),
        requested_model,
    );

    // ── 票 02 流式还原窗口（中间件 masker 之后串联）：占位符跨 chunk 完整性切分——
    //   扣留至多 MAX_PLACEHOLDER_LEN 字节，跨块占位符攒齐再还原。应用在最终 out_bytes，
    //   覆盖 passthrough / 转换两分支的正文、工具调用参数与思维链；上游原文聚合
    //   （push_upstream）不受影响，log 保持占位符形态。──
    // 中间件可还原 mask 的还原窗口（串在旧隐私还原之后）；client 侧日志取其输入（占位符形态）。
    let mut mw_restorer = mw_restore.as_ref().map(|map| map.stream_coalescer());

    // ── 旁路聚合器：累积 token + 上游 SSE 原文 + 转换后下发客户端的 SSE。
    // 闭包内对其加同步锁是短临界区（push），禁持锁跨 await（闭包本身同步，不 await）。──
    let agg = Arc::new(StreamAggregator::new());
    if let Some(model) = upstream_resp_headers
        .get("x-magpie-provider")
        .and_then(|value| value.to_str().ok())
        .filter(|model| !model.is_empty())
    {
        agg.set_served_model(model.to_string());
    }
    let est_fired = Arc::new(std::sync::atomic::AtomicBool::new(false));

    // 闭包由 axum 在 req span 外轮询（Response 返回后），故此处捕获当前 req span 链回 trace_id。
    let req_span = tracing::Span::current();

    // ── body 记录受 ProxyLogSettings 开关控制：仅相应开关开启才聚合，零开关时不耗内存。
    // OOM 止血：response_body(上游) 改受 log_upstream_request 同侧控制（默认关 → 流式不累积上游原文，
    // 内存占用与开关语义一致；upstream response_body 仍按 settings 二次脱敏写库）。
    // user_response_body 受 log_user_request 控制。master switch(enabled) 仍由 upsert_log 早退兜底。──
    let record_upstream_body = log_settings.log_upstream_request;
    let record_client_body = log_settings.log_user_request;

    // ── 最终回写 guard：[DONE] 正常结束 或 客户端断连 Drop 时回写聚合 token/body（幂等）。──
    let guard = StreamLogGuard {
        agg: agg.clone(),
        est_fired: est_fired.clone(),
        log: log.clone(),
        state: state.clone(),
        settings: log_settings.clone(),
        start,
        record_upstream_body,
        record_client_body,
        req_span: req_span.clone(),
        rate: ctx.rate.clone(),
        cache_key: ctx.cache_key.clone(),
        est: Some(StreamEstCtx {
            platform_id: route.platform.id,
            platform_type: route.platform.platform_type.clone(),
            base_url: quota_base_url,
            api_key: eff_api_key.to_string(),
            model: actual_model.to_string(),
            extra: route.platform.extra.clone(),
            coding_plan,
        }),
    };

    // guard 被 move 进闭包，随 stream 生命周期存活；stream 被 Drop（含客户端断连）时 guard.drop 触发兜底 flush。
    // 决策 B（peek 阶段已缓冲的首批 chunk prepend 回流）已在调用方 forward.rs 完成，此处直接消费完整流。
    // utf8_buf：跨 chunk 字节重组器（红线 2 修复），逐 chunk 顺序 poll、closure 内独占可变捕获，无需加锁。
    let mut utf8_buf = Utf8ChunkReassembler::new();
    // sse_line_buf：内容路径跨 chunk 行重组（design.md sse-chunk-line-reassembly，与
    // guard.agg.feed_sse_usage 的 sse_line_buf 同型 idiom）。只在转换分支（!passthrough_response）
    // 使用；passthrough 分支原样 relay 字节，无需按行解析，零改动。
    let mut sse_line_buf = SseLineReassembler::new();
    // 客户端流式渲染状态机：跨 chunk 维护状态（issue 70）——Anthropic 系 content block
    // index 分配与开块表（tool/thinking 块完整 content_block_start·stop 序列；ticket 08），
    // Responses 客户端 response item 生命周期与 sequence_number；按协议按需换轨。
    let mut client_sse_state = adapter::ClientSseState::default();
    // 行内思维链标签（`<thinking>` / `<think>`）跨 chunk 分离器：部分上游把思考写进正文文本而非
    // 结构化思维链字段，不分流则标签原样渲染到客户端界面。与 client_sse_state 同生命周期
    // （逐 chunk 顺序 poll，闭包内独占可变捕获）。
    let mut inline_reasoning = adapter::InlineReasoningSplitter::new();
    // 禁用思考（客户端 disable_thinking=true）时的流式剥离：
    // 透传分支按客户端 wire 逐帧剔思维链帧（含 Anthropic block index 重编号），
    // 转换分支直接丢 ReasoningDelta 事件（不必过状态机）。
    let disable_thinking = ctx.disable_thinking;
    let mut sse_thinking_stripper =
        disable_thinking.then(|| adapter::SseThinkingStripper::new(client_protocol.clone()));
    // 转换分支的跨 chunk 内容标记：禁用思考时过滤后是否还下发了正文/工具调用
    // （thinking-only 上游 → Stop 或流末哨兵处换 error 帧）。
    let mut saw_client_content = false;
    let mut converted_stop_error = false;
    // DSML 文本工具标记改写（书生·端砚 dsv4：工具调用以 <｜DSML｜tool_calls> 文本吐出）：
    // 透传分支逐帧剥标记 + 合成 tool_use 帧；仅 anthropic wire 客户端（rewriter 按其帧格式实现）。
    // 未激活且帧不含 "DSML" 时零解析成本直通。
    let mut dsml_rewriter = (passthrough_response && is_anthropic_wire_client(&client_protocol))
        .then(adapter::DsmlSseRewriter::new);
    // 上游流自然耗尽哨兵：chain 在 map 之前，上游 Stream 返 None 时置 exhausted 位，使 Drop
    // 兜底 flush 能区分「上游读完（无 [DONE]/message_stop 也算正常收尾，如 Gemini）」与
    // 「客户端提前断连」。哨兵额外产一个 `None` item（上游 item 包成 `Some`），供 map 冲刷
    // 滑窗尾窗残留——无终止符收尾（如 Gemini）时全靠它，尾窗内文本不能被吞。
    let agg_end = agg.clone();
    let mut end_sentinel_done = false;
    let stream = stream.map(Some).chain(futures::stream::poll_fn(move |_| {
        if end_sentinel_done {
            return std::task::Poll::Ready(None);
        }
        end_sentinel_done = true;
        agg_end.mark_exhausted();
        std::task::Poll::Ready(Some(None))
    }));
    // move 闭包带着 stream 逃出本函数：ctx 引用不能进闭包，提前拷出标量
    let include_usage = ctx.include_usage;
    let plugin = ctx.plugin.take();
    let plugin_entry = route.plugin_entry.clone();
    let mut plugin_framer = super::stream::SseEventFramer::default();
    let mut plugin_stop_seen = false;
    let stream = stream.map(move |item| {
        // 流响应可能比路由函数活得更久，整个响应继续持有版本引用。
        let _pin = &plugin_entry;
        let Some(chunk_result) = item else {
            if plugin.is_some() && plugin_framer.has_incomplete_frame() {
                guard.agg.mark_upstream_err();
                return Err(std::io::Error::new(std::io::ErrorKind::UnexpectedEof, "incomplete plugin SSE event"));
            }
            // 流末哨兵：冲刷尾窗残留（已含终止符的那块已冲刷过 → 此处为空串，幂等）。
            // 票 02：masker 尾窗先过还原窗口再整体冲出（顺序 = 原文顺序）。
            let mut tail = aidog_middleware::observe_fixed_masks(fixed_masks.clone(), || mw_masker.finish());
            if let Some(s) = sse_thinking_stripper.as_mut() {
                let pending = sse_line_buf.finish();
                guard.agg.feed_sse_usage(&pending);
                tail.push_str(&s.push(&pending));
                tail.push_str(&s.finish());
                if s.converted_to_error() {
                    guard.agg.mark_filtered_empty();
                }
            }
            // 转换分支没有 ChatStreamEvent::Stop 的自然耗尽：禁思考且没有正文 / 工具调用时，
            // 在流末补协议错误帧；若有 Stop，前面的事件循环已 mark_done 并兑换错误。
            if disable_thinking
                && !passthrough_response
                && !saw_client_content
                && !converted_stop_error
            {
                guard.agg.mark_filtered_empty();
                client_sse_state.mark_done();
                tail.push_str(&wire_error_frame(
                    &client_protocol,
                    "api_error",
                    "upstream returned thinking-only response (disable_thinking=true), nothing deliverable after filter; upstream stop_reason: none",
                ));
            }
            // issue 71：[DONE] 哨兵压到 usage 块之后，流结束仍无 usage 时在此补发
            // （仅转换分支；passthrough 原样 relay 字节，状态机未被使用）。
            let flushed = (!passthrough_response)
                .then(|| client_sse_state.flush())
                .flatten()
                .unwrap_or_default();
            let tail = match mw_restorer.as_mut() {
                Some(r) => {
                    let mut s = r.push_bytes(tail.as_bytes());
                    s.push_str(&flushed);
                    s.push_str(&r.finish());
                    Bytes::from(s)
                }
                None => {
                    let mut t = tail;
                    t.push_str(&flushed);
                    let tail = Bytes::from(t);
                    if record_client_body {
                        guard.agg.push_client(&tail);
                    }
                    tail
                }
            };
            return Ok::<_, std::io::Error>(tail);
        };
        let chunk = match chunk_result {
            Ok(c) => c,
            Err(e) => {
                // 上游流中途断裂（如 cometapi 10-12s 掐断）：按客户端协议合成 error 帧 +
                // Stop 终止事件收尾，已输出内容保留。2026-08-21 用户决策恢复 error 帧：
                // 完整性明确感知优先于 CC 显示 "API Error" 的干扰（静默截断会让客户端
                // 把半截文本当完整答案，比报错更糟）。
                tracing::warn!(error = %e, "SSE upstream stream chunk error; sending error frame");
                // 终态标记：本次流是被上游掐断的（flush 回写 502，禁再记 200 成功）。
                guard.agg.mark_upstream_err();
                // 上游中断也要把滑窗扣住的正文先冲出去（在 error 帧之前，顺序即原文顺序），
                // 否则最后 window 字节被静默吞掉。冲刷后 masker 为空，不再卡任何字节。
                // 票 02：masker 尾窗过还原窗口后连同其残留一并冲出。
                let mut out = aidog_middleware::observe_fixed_masks(fixed_masks.clone(), || mw_masker.finish());
                if !out.is_empty() && record_client_body {
                    guard.agg.push_client(&Bytes::from(out.clone()));
                }
                if let Some(r) = mw_restorer.as_mut() {
                    let mut s = r.push_bytes(out.as_bytes());
                    s.push_str(&r.finish());
                    out = s;
                }
                // issue 71：错误帧自带终止哨兵（openai 系 [DONE]），标记后流末 flush 不再补发
                client_sse_state.mark_done();
                out.push_str(&upstream_break_error_frame(&client_protocol));
                out.push_str(
                    &adapter::to_client_sse(
                        &ChatStreamEvent::Stop {
                            finish_reason: Some("end_turn".to_string()),
                        },
                        &client_protocol,
                        &model_for_sse,
                    )
                    .unwrap_or_default(),
                );
                return Ok::<_, std::io::Error>(Bytes::from(out));
            }
        };

        // 旁路累积上游响应原文（受 master 开关控制；push_upstream 内部 O(1) 判断是否已达
        // STREAM_BODY_MAX_BYTES 上限，达上限后跳过不再增长，累积期本身有界）
        if record_upstream_body {
            guard.agg.push_upstream(&chunk);
        }

        // 跨 chunk 字节层重组：被 chunk 边界切断的多字节字符尾部留到下次拼接后再解码一次，
        // 避免逐 chunk 独立 lossy 解码把半个字符替换为 U+FFFD（原 `String::from_utf8_lossy(&chunk)`）。
        let text = utf8_buf.feed(&chunk);

        // ── 同协议透传：跳过 parse_sse→to_client_sse 格式转换，relay 上游 SSE 字节。
        // usage 提取仍保留（accumulate_sse_usage），est_cost / 统计不丢。
        // 下发 model 与客户端请求对齐：完整行内改写 model 字段（跨 chunk 切断的行经
        // sse_line_buf 拼接后完整，同转换分支 idiom；字节内容除 model 外原样 relay）。──
        let out_bytes = if passthrough_response {
            // 跨 chunk 行重组后累计 usage（逐 chunk .lines() 会因 data: 行被切断而丢 usage）。
            // O8 收尾（perf-followup 票 10）：先经 sse_line_buf 重组再喂 usage，
            // 一份行切分喂两处（原 feed_sse_usage(&text) 自带一套缓冲切分，重复扫一遍）。
            let line_ready_text = sse_line_buf.feed(&text);
            guard.agg.feed_sse_usage(&line_ready_text);
            // 禁用思考：逐帧剔上游思维链帧（帧被 chunk 切断时由 stripper 内部缓冲）。
            // 末帧可能不带结尾空行 → 见到终止哨兵时冲刷残留，避免吞掉 message_stop / [DONE]。
            let line_ready_text = match sse_thinking_stripper.as_mut() {
                Some(s) => {
                    let mut out = s.push(&line_ready_text);
                    if line_ready_text.contains("[DONE]")
                        || line_ready_text.contains("message_stop")
                    {
                        out.push_str(&s.finish());
                    }
                    // thinking-only 上游：stripper 已把 message_stop 换成 error 帧 →
                    // 日志终态从 200 改记 502（flush 在本 chunk 之后执行，此刻置位生效）。
                    if s.converted_to_error() {
                        guard.agg.mark_filtered_empty();
                    }
                    out
                }
                None => line_ready_text,
            };
            // DSML 改写（书生端砚 text 工具标记 → tool_use 帧）：终态帧到达时冲刷
            // rewriter 内部残留（无终止符收尾的上游由流末哨兵分支兜底不了——透传分支
            // 无哨兵处理，接受此限：anthropic wire 恒发 message_stop）。
            let line_ready_text = match dsml_rewriter.as_mut() {
                Some(r) => {
                    let mut out = r.push(&line_ready_text);
                    if line_ready_text.contains("message_stop") {
                        out.push_str(&r.finish());
                    }
                    out
                }
                None => line_ready_text,
            };
            if line_ready_text.contains("\"model\"")
                // O8 收尾：上游自报模型已定格且与客户端请求一致时，改写必是恒等替换，
                // 整块跳过 contains 扫描后的正则改写（同模型透传是常态路径）。
                && guard
                    .agg
                    .peek_served_model()
                    .is_none_or(|m| m != model_for_sse)
            {
                Bytes::from(replace_model_in_sse_text(&line_ready_text, &model_for_sse))
            } else {
                Bytes::from(line_ready_text)
            }
        } else {
            // O8 收尾（perf-followup 票 10）：usage 累计并入事件解析单遍完成
            // （parse_sse_events_and_usage 一次 serde 同时出事件 + usage + model 观察），
            // 替代 feed_sse_usage + parse_upstream_sse 对同一批行的两次解析。
            // 内容路径同型跨 chunk 行重组：完整行立即随本 chunk 下发（不攒批，避免首 token
            // 时延退化），不完整尾行留 sse_line_buf 等下个 chunk 拼接（design.md 修法）。
            let line_ready_text = sse_line_buf.feed(&text);
            // issue #176 流式留痕②：gemini 未识别原生服务端事件帧（executableCode /
            // codeExecutionResult）parse 不产事件，旁路检出后记入 flush 回写的 field_trace。
            // contains 预筛：只有命中才逐行解析，长流零成本。
            if matches!(protocol, Protocol::Gemini)
                && (line_ready_text.contains("executableCode")
                    || line_ready_text.contains("codeExecutionResult"))
            {
                let names = adapter::gemini::unrecognized_server_event_names_in_text(&line_ready_text);
                let tokens: Vec<String> = names
                    .iter()
                    .map(|n| format!("drop:resp:{n}"))
                    .collect();
                guard.agg.note_response_drops(&tokens);
            }
            let events = if let Some(plugin) = &plugin {
                match plugin_framer.convert_plugin_events(&chunk, |input| {
                    if let Some(data) = input["data"].as_str()
                        && let Ok(json) = serde_json::from_str(data)
                    {
                        guard.agg.record_upstream_sse_data(&json);
                    }
                    plugin.adapter.adapt(&plugin.endpoint, "parse_sse", plugin.client_format, input)
                        .map_err(|error| error.message())
                }) {
                    Ok(events) => events,
                    Err(error) => {
                        guard.agg.mark_upstream_err();
                        tracing::warn!(%error, "plugin SSE conversion failed");
                        return Err(std::io::Error::new(std::io::ErrorKind::InvalidData, error));
                    }
                }
            } else {
                guard.agg.parse_sse_events_and_usage(&line_ready_text, pa, &protocol)
            };
            let mut output = String::new();
            for event in events {
                // issue #176 流式留痕①：非 Anthropic 客户端状态机静默丢 ServerToolResult
                // → 按 server_tool_use.name 记 token（Anthropic 客户端函数内返回空）。
                guard.agg.note_response_drops(&server_tool_event_drop_tokens(
                    &event,
                    &client_protocol,
                ));
                let event = if !model_for_sse.is_empty() {
                    match event {
                        ChatStreamEvent::Start { id, model: _ } => ChatStreamEvent::Start {
                            id,
                            model: model_for_sse.clone(),
                        },
                        other => other,
                    }
                } else {
                    event
                };
                // 正文里的行内思维链标签 → ReasoningDelta（出口与结构化思维链一致：
                // Anthropic 客户端得 thinking 块，OpenAI 客户端得 reasoning_content）。
                for event in adapter::split_stream_inline_reasoning(event, &mut inline_reasoning) {
                    // 禁用思考：思维链事件（含行内标签分出来的）不下发
                    if disable_thinking && matches!(event, ChatStreamEvent::ReasoningDelta { .. }) {
                        continue;
                    }
                    // 禁用思考时跟踪过滤后剩余的可下发内容（正文 / 工具调用）
                    if disable_thinking {
                        match &event {
                            ChatStreamEvent::Delta { text } if !text.is_empty() => {
                                saw_client_content = true;
                            }
                            ChatStreamEvent::ToolDelta { .. } => saw_client_content = true,
                            _ => {}
                        }
                    }
                    // 过滤后无正文无工具调用且上游终止 → Stop 换 error 帧
                    // （保留上游 finish_reason；不重试不换模型；mark_done 抑制流末补发终止帧）。
                    if disable_thinking
                        && !saw_client_content
                        && let ChatStreamEvent::Stop { finish_reason } = &event
                    {
                        converted_stop_error = true;
                        guard.agg.mark_filtered_empty();
                        client_sse_state.mark_done();
                        output.push_str(&wire_error_frame(
                            &client_protocol,
                            "api_error",
                            &format!(
                                "upstream returned thinking-only response (disable_thinking=true), nothing deliverable after filter; upstream stop_reason: {}",
                                finish_reason.as_deref().unwrap_or("none")
                            ),
                        ));
                        continue;
                    }
                    if plugin.is_some() && matches!(event, ChatStreamEvent::Stop { .. }) {
                        plugin_stop_seen = true;
                    }
                    if let Some(sse) = adapter::to_client_sse_stateful(
                        &event,
                        &mut client_sse_state,
                        &client_protocol,
                        &model_for_sse,
                        include_usage,
                    ) {
                        output.push_str(&sse);
                    }
                }
            }
            // 插件合成流不等上游耗尽：Stop 事件当块冲刷客户端状态机终止帧（上游挂起时
            // 流末哨兵永不执行，客户端须先收到终帧才能安全关闭）；mark_done 防流末哨兵
            // 重复补发。取舍：Stop 之后晚到的 usage 帧随状态机关闭丢弃——插件响应的用量
            // 已随前序帧交付，不等待晚到值。
            if plugin.is_some() && plugin_stop_seen {
                if let Some(flushed) = client_sse_state.flush() {
                    output.push_str(&flushed);
                }
                client_sse_state.mark_done();
            }
            Bytes::from(output)
        };

        // ── 中间件出站流式改写：对下发客户端的 chunk 文本应用 mask/override/sensitive。
        //   走 StreamMasker 滑窗：每块尾部至多 window 字节延后一块下发，故被 SSE 分块切成
        //   两半的密钥/敏感词照样命中。首字延迟代价上界 = 一个 chunk（不是整条流）。
        //   见终止符时同块冲刷尾窗，确保 flush 落库的 client_body 与实发字节一致。
        //   总开关 OFF / 无 mask 规则时 window=0（is_active()=false），整段跳过：原始 Bytes
        //   原样下发，连一次 UTF-8 解码都不做，零额外延迟。
        //   走 push_bytes 而非 push(from_utf8_lossy(..))：SSE 可在任意字节切块，lossy 会把
        //   被切成两半的中文字符变成 `�`（评审 F1）。──
        let out_bytes = if mw_masker.is_active() {
            let mut rewritten = aidog_middleware::observe_fixed_masks(fixed_masks.clone(), || mw_masker.push_bytes(&out_bytes));
            // 插件终帧（状态机 flush 产物）不在上游原文 text 里，见 Stop 即同块冲刷尾窗；
            // finish 幂等，后续 chunk 重复调用返回空串。
            if has_stream_terminator(&text) || (plugin.is_some() && plugin_stop_seen) {
                rewritten.push_str(&aidog_middleware::observe_fixed_masks(fixed_masks.clone(), || mw_masker.finish()));
            }
            Bytes::from(rewritten)
        } else {
            out_bytes
        };

        // ── 票 02 流式还原（中间件 masker 之后串联）：占位符换回原值；终止符帧顺带
        //   冲刷还原窗口残留（无终止符收尾由流末哨兵分支兜底）。──
        // 旁路累积下发客户端的 SSE（受 log_user_request 开关控制；push_client 同 O(1) 上限判断）
        // 中间件可还原 mask 在场时：日志记还原前（占位符形态），再对下发字节还原。
        if record_client_body && !out_bytes.is_empty() {
            guard.agg.push_client(&out_bytes);
        }
        let out_bytes = match mw_restorer.as_mut() {
            Some(r) => {
                let mut s = r.push_bytes(&out_bytes);
                if has_stream_terminator(&text) || (plugin.is_some() && plugin_stop_seen) {
                    s.push_str(&r.finish());
                }
                Bytes::from(s)
            }
            None => out_bytes,
        };
        // 插件终态：Stop 事件当块已冲刷状态机终止帧（见事件循环）并发布 published——
        // 上游挂起时客户端也收到终帧、可安全关闭，断开不再按取消记。发布后上游报错或
        // 残帧仍会把终态改判 502（upstream_err 优先于发布位）；Stop 后继续处理上游事件
        // 以保留用量与截断检测，状态机已 mark_done，后续帧不再产终止输出——语义即
        // 「Stop 之后的输出不可达」，不发明新协议字段。
        if plugin.is_none() {
            guard.flush_if_done(&text);
        } else {
            guard.agg.set_plugin_incomplete(plugin_framer.has_incomplete_frame());
            if plugin_stop_seen && has_stream_terminator(&String::from_utf8_lossy(&out_bytes)) {
                guard.agg.mark_plugin_stop_published();
            }
        }

        Ok(out_bytes)
    });

    let redaction_db = state.db.clone();
    let stream = stream.then(move |result| {
        let mappings = mw_restore.clone();
        let db = redaction_db.clone();
        async move {
            let bytes = result?;
            let Some(mappings) = mappings else { return Ok(bytes) };
            let text = String::from_utf8_lossy(&bytes);
            let Some(map) = mappings.authorize(&db, &text, true).await else { return Ok(bytes) };
            let mut restorer = aidog_middleware::placeholder::SseStreamRestorer::from_assembled_frames(map);
            let mut restored = restorer.push_bytes(&bytes);
            restored.push_str(&restorer.finish());
            Ok(Bytes::from(restored))
        }
    });

    // ── 长思考静默兜底：客户端是 Anthropic 系时，静默超 IDLE_PING_INTERVAL 自发一个 ping 帧。
    //   上游自己发 ping 时计时器每次都被重置，本包装永不触发，对那些上游零副作用。
    //   只包 Anthropic 系：ping 帧是 Messages SSE 的事件，openai / gemini 客户端不认这个形状。──
    let stream = if is_anthropic_wire_client(&client_protocol_for_ping) {
        futures::future::Either::Left(with_idle_ping(
            stream,
            ANTHROPIC_PING_FRAME,
            IDLE_PING_INTERVAL,
        ))
    } else {
        futures::future::Either::Right(stream)
    };

    let body = Body::from_stream(stream);

    // Upsert（返回 stream 前的占位）：标记流进行中，token=0、body 占位；
    // 最终态由 guard.flush（[DONE] 或断连 Drop）覆盖。
    // ── SSE 三自管头（content-type/cache-control/connection）+ 叠加筛选上游头（is_stream=true 额外剔这三者，防上游覆盖）──
    let sse_self_managed: [(axum::http::HeaderName, axum::http::HeaderValue); 3] = [
        (
            axum::http::header::CONTENT_TYPE,
            axum::http::HeaderValue::from_static("text/event-stream"),
        ),
        (
            axum::http::header::CACHE_CONTROL,
            axum::http::HeaderValue::from_static("no-cache"),
        ),
        (
            axum::http::header::CONNECTION,
            axum::http::HeaderValue::from_static("keep-alive"),
        ),
    ];
    let stream_filtered = filter_upstream_resp_headers(upstream_resp_headers, true);
    // 日志字段 = 实发头 = SSE 三自管头 + 透传上游头
    let mut all_stream_headers: Vec<(axum::http::HeaderName, axum::http::HeaderValue)> =
        sse_self_managed.to_vec();
    all_stream_headers.extend(stream_filtered.iter().cloned());

    log.status_code = 200;
    log.user_response_headers = resp_headers_to_log_json(&all_stream_headers);
    log.duration_ms = start.elapsed().as_millis() as i32;
    upsert_log(state, log, log_settings).await;

    let mut response = (StatusCode::OK, body).into_response();
    {
        let h = response.headers_mut();
        for (n, v) in sse_self_managed {
            h.insert(n, v);
        }
        h.extend(stream_filtered);
    }
    inject_trace_header(&mut response);
    response
}

/// 客户端是否说 Anthropic Messages wire（含 glm / kimi 等平台变体）。
/// 判据与 `upstream_break_error_frame` 的 `_` 兜底臂对称：openai 三兄弟与 gemini 之外都是。
pub(crate) fn is_anthropic_wire_client(client_protocol: &aidog_db::models::Protocol) -> bool {
    use aidog_db::models::Protocol;
    !matches!(
        client_protocol,
        Protocol::OpenAI
            | Protocol::OpenAIResponses
            | Protocol::OpenAICompletions
            | Protocol::Gemini
    )
}

/// 上游流中途断裂时按客户端协议合成的 error 帧（纯函数，便于单测）。
/// - Anthropic 系（含平台变体）→ `event: error`（Messages SSE 规范的终端错误事件）
/// - OpenAI 系（openai/openai_responses/openai_completions）→ error chunk + `[DONE]`
/// - Gemini → Gemini generateContent SSE 错误载荷
pub(crate) fn upstream_break_error_frame(client_protocol: &aidog_db::models::Protocol) -> String {
    wire_error_frame(
        client_protocol,
        "overloaded_error",
        "upstream stream interrupted",
    )
}

/// 按客户端 wire 协议合成 SSE 错误帧（通用形状；`anthropic_error_type` 仅 anthropic 臂用）。
pub(crate) fn wire_error_frame(
    client_protocol: &aidog_db::models::Protocol,
    anthropic_error_type: &str,
    message: &str,
) -> String {
    adapter::wire_error_frame(client_protocol, anthropic_error_type, message)
}

#[cfg(test)]
mod test_break_frame {
    use super::upstream_break_error_frame;
    use aidog_db::models::Protocol;

    #[test]
    fn anthropic_family_gets_error_event() {
        let f = upstream_break_error_frame(&Protocol::Anthropic);
        assert!(f.starts_with("event: error\n"));
        assert!(f.contains("overloaded_error"));
        // 平台变体同走 anthropic 格式
        assert!(upstream_break_error_frame(&Protocol::Glm).starts_with("event: error\n"));
    }

    #[test]
    fn openai_family_gets_error_chunk_and_done() {
        for p in [
            Protocol::OpenAI,
            Protocol::OpenAIResponses,
            Protocol::OpenAICompletions,
        ] {
            let f = upstream_break_error_frame(&p);
            assert!(f.contains("\"error\""));
            assert!(f.ends_with("data: [DONE]\n\n"));
        }
    }

    #[test]
    fn gemini_gets_unavailable_payload() {
        let f = upstream_break_error_frame(&Protocol::Gemini);
        assert!(f.contains("\"status\":\"UNAVAILABLE\""));
    }
}
