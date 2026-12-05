use crate::gateway;
use aidog_adapter as adapter;
use aidog_db::{self as db, Db};
use gateway::models::*;
use serde_json::Value;

// ── 测试上下文：准备阶段的聚合 ──
struct TestContext {
    platform: gateway::models::Platform,
    model: String,
    prompt: String,
    expected: Option<String>,
    chat_req: aidog_adapter::ChatRequest,
}

// ── HTTP 请求上下文：请求准备阶段的聚合 ──
struct HttpRequestContext {
    target_protocol: Protocol,
    url: String,
    client_type: String,
    eff_api_key: String,
    request_id: String,
    created_at: i64,
    model: String,
    prompt: String,
    req_body_str: String,
    upstream_headers_json: String,
    start: std::time::Instant,
}

// ── 阶段1：准备测试上下文 ──
async fn prepare_test_context(db: &Db, req: &ModelTestRequest) -> Result<TestContext, String> {
    let platform = db::get_platform(db, req.platform_id)
        .await?
        .ok_or_else(|| {
            tracing::warn!(
                command = "model_test",
                platform_id = req.platform_id,
                "platform not found"
            );
            "platform not found".to_string()
        })?;

    let model = req
        .model
        .clone()
        .or(platform.models.default.first().cloned())
        .ok_or_else(|| {
            tracing::warn!(
                command = "model_test",
                platform_id = req.platform_id,
                "no model specified and no default model configured"
            );
            "no model specified and no default model configured".to_string()
        })?;

    // 工具调用探测（builtin-tool-compat T5）：固定提示词 + get_weather 工具定义，
    // 成功判据 = 响应含工具调用（见 extract_tool_call_name）。
    let (prompt, expected, tools) = if req.tool_test.unwrap_or(false) {
        (
            "What is the weather in Tokyo? You must call the get_weather tool.".to_string(),
            None,
            Some(vec![adapter::Tool {
                name: "get_weather".to_string(),
                description: Some("Get current weather for a city".to_string()),
                input_schema: serde_json::json!({
                    "type": "object",
                    "properties": { "city": { "type": "string" } },
                    "required": ["city"]
                }),
                tool_type: None,
                cache_control: None,
                extra: None,
            }]),
        )
    } else {
        let (p, e) = match req.prompt.clone() {
            Some(p) => (p, None),
            None => {
                let (p, e) = random_test_challenge();
                (p, Some(e))
            }
        };
        (p, e, None)
    };

    let chat_req = adapter::ChatRequest {
        thinking_budget: None,
        model: model.clone(),
        messages: vec![adapter::Message {
            role: adapter::Role::User,
            content: adapter::MessageContent::Text(prompt.clone()),
        }],
        system: None,
        max_tokens: Some(req.max_tokens.unwrap_or(1024)),
        temperature: None,
        top_p: None,
        stream: Some(false),
        tools,
        tool_choice: None,
        extra: None,
        thinking_mode: None,
    };

    Ok(TestContext {
        platform,
        model,
        prompt,
        expected,
        chat_req,
    })
}

// ── 阶段2：准备 HTTP 请求 ──
fn prepare_http_request(ctx: &TestContext) -> Result<HttpRequestContext, String> {
    let (target_protocol, target_base_url, client_type, coding_plan) =
        if !ctx.platform.endpoints.is_empty() {
            let ep = ctx
                .platform
                .endpoints
                .iter()
                .find(|ep| ep.coding_plan)
                .unwrap_or(&ctx.platform.endpoints[0]);
            (
                ep.protocol.clone(),
                ep.base_url.clone(),
                ep.client_type.clone(),
                ep.coding_plan,
            )
        } else {
            (
                ctx.platform.platform_type.clone(),
                ctx.platform.base_url.clone(),
                aidog_db::registry::derive_client_type_for_platform(
                    aidog_db::registry::PlatformCode(&ctx.platform.platform_type.wire_str()),
                ),
                false,
            )
        };

    // base_url 缺失 guard：OAuth 未回填 / 用户手建平台漏配 → 友好错误替代 reqwest builder error。
    // 空 base_url 拼 api_path 得无 host 相对 URL，reqwest builder 直接 error → client 502，错误不友好。
    if target_base_url.trim().is_empty() {
        tracing::warn!(
            command = "model_test",
            platform_id = ctx.platform.id,
            "base_url empty, cannot build upstream url"
        );
        return Err("base_url 缺失，请在平台 endpoints 配置上游地址".to_string());
    }

    let (mut req_body, api_path) =
        adapter::convert_request(&ctx.chat_req, &target_protocol, &ctx.platform.platform_type);
    if coding_plan {
        // 平台协议分派、wire 协议门控（与 forward.rs 同口径：prompt_cache_key 仅 openai wire 注入）
        gateway::proxy::inject_coding_plan_fields(&mut req_body, &ctx.platform.platform_type, &target_protocol);
    }
    let req_body_str = serde_json::to_string(&req_body).unwrap_or_default();
    let base_url = target_base_url.trim_end_matches('/');
    let url = format!("{}{}", base_url, api_path);

    let eff_api_key = gateway::proxy::resolve_opencode_zen_key(&ctx.platform);

    let upstream_headers = gateway::proxy::build_upstream_headers_for_model(
        &client_type,
        &target_protocol,
        &eff_api_key,
        &ctx.model,
        &axum::http::HeaderMap::new(),
    );
    let upstream_headers_json = serde_json::Value::Object(
        upstream_headers
            .iter()
            .map(|(k, v)| (k.clone(), serde_json::Value::String(v.clone())))
            .collect(),
    )
    .to_string();

    let start = std::time::Instant::now();
    let request_id = uuid::Uuid::new_v4().simple().to_string();
    let created_at = aidog_db::now();

    Ok(HttpRequestContext {
        target_protocol,
        url,
        client_type,
        eff_api_key,
        request_id,
        created_at,
        model: ctx.model.clone(),
        prompt: ctx.prompt.clone(),
        req_body_str,
        upstream_headers_json,
        start,
    })
}

// ── 阶段3：构造 ProxyLog ──
#[allow(clippy::too_many_arguments)]
fn build_test_proxy_log(
    http_ctx: &HttpRequestContext,
    platform_id: u64,
    target_protocol: &Protocol,
    body_override: &str,
    upstream_status: i32,
    user_status: i32,
    upstream_resp_headers: &str,
    user_resp_body: &str,
    in_tok: i32,
    out_tok: i32,
) -> gateway::models::ProxyLog {
    gateway::models::ProxyLog {
        id: http_ctx.request_id.clone(),
        model: http_ctx.model.clone(),
        actual_model: http_ctx.model.clone(),
        target_protocol: format!("{:?}", target_protocol).to_lowercase(),
        platform_id,
        request_headers: r#"{"source":"model-test"}"#.into(),
        request_body: serde_json::to_string(
            &serde_json::json!({"messages":[{"role":"user","content":&http_ctx.prompt}]}),
        )
        .unwrap_or_default(),
        upstream_request_headers: http_ctx.upstream_headers_json.clone(),
        upstream_request_body: http_ctx.req_body_str.clone(),
        response_body: body_override.into(),
        request_url: format!("/model-test/{}", platform_id),
        upstream_request_url: http_ctx.url.clone(),
        upstream_response_headers: upstream_resp_headers.into(),
        upstream_status_code: upstream_status,
        user_response_body: user_resp_body.into(),
        status_code: user_status,
        duration_ms: http_ctx.start.elapsed().as_millis() as i32,
        input_tokens: in_tok,
        output_tokens: out_tok,
        created_at: http_ctx.created_at,
        updated_at: http_ctx.created_at,
        ..Default::default()
    }
    .out_of_band("[test]", "test")
    // 不经代理出站 body 构造 seam，无字段留痕（票 10）。
}

// ── 阶段4：Mock 平台处理 ──
fn handle_mock_test(ctx: &TestContext, http_ctx: &HttpRequestContext) -> Option<ModelTestResult> {
    if !matches!(http_ctx.target_protocol, Protocol::Mock) {
        return None;
    }

    let req_body: serde_json::Value =
        serde_json::from_str(&http_ctx.req_body_str).unwrap_or_default();
    let cfg = adapter::mock::resolve_mock_config(&ctx.platform.extra, &ctx.chat_req, &req_body);
    // mock 响应形态须match target_protocol（下游 handle_success_response 用同一 target_protocol 解析），而非字面量占位符。
    let target_protocol = &http_ctx.target_protocol;
    let (success, status_code, _resp_body, err_msg, in_tok, out_tok, preview): (
        bool,
        u16,
        String,
        String,
        i32,
        i32,
        String,
    ) = match cfg.error_mode.as_str() {
        "http_error" => {
            let body = adapter::mock::build_error_body(
                target_protocol,
                cfg.status_code,
                "mock http_error",
            );
            let body_str = serde_json::to_string(&body).unwrap_or_default();
            (
                false,
                cfg.status_code,
                body_str,
                format!("mock http_error (status {})", cfg.status_code),
                0,
                0,
                String::new(),
            )
        }
        "rate_limit_429" => {
            let body = adapter::mock::build_error_body(target_protocol, 429, "mock rate limit");
            let body_str = serde_json::to_string(&body).unwrap_or_default();
            (
                false,
                429,
                body_str,
                "mock rate_limit_429".to_string(),
                0,
                0,
                String::new(),
            )
        }
        "timeout" => {
            let body = adapter::mock::build_error_body(target_protocol, 504, "mock timeout");
            let body_str = serde_json::to_string(&body).unwrap_or_default();
            (
                false,
                504,
                body_str,
                "mock timeout".to_string(),
                0,
                0,
                String::new(),
            )
        }
        _ => {
            let body = adapter::mock::build_response(&cfg, target_protocol, &ctx.model);
            let body_str = serde_json::to_string(&body).unwrap_or_default();
            (
                true,
                200,
                body_str,
                String::new(),
                cfg.input_tokens,
                cfg.output_tokens,
                cfg.response_text.clone(),
            )
        }
    };

    tracing::info!(
        command = "model_test",
        platform_id = ctx.platform.id,
        mock = true,
        success,
        status = status_code,
        "model test mock response"
    );
    Some(ModelTestResult {
        success,
        model: ctx.model.clone(),
        prompt_preview: truncate_str(&ctx.prompt, 100),
        response_preview: preview,
        duration_ms: http_ctx.start.elapsed().as_millis() as i32,
        input_tokens: in_tok,
        output_tokens: out_tok,
        error: err_msg,
    })
}

// ── 阶段5：成功响应处理 ──
fn handle_success_response(
    ctx: &TestContext,
    http_ctx: &HttpRequestContext,
    body: &str,
    target_protocol: &Protocol,
) -> ModelTestResult {
    let resp_json: serde_json::Value = serde_json::from_str(body).unwrap_or_default();
    let response_text = extract_response_text(&resp_json, target_protocol);
    let (in_tok, out_tok) = extract_test_usage(&resp_json, target_protocol);

    // 工具探测模式：成功判据 = 响应含工具调用；普通模式走关键词校验。
    let (success, error, preview) = if ctx.chat_req.tools.is_some() {
        match extract_tool_call_name(&resp_json, target_protocol) {
            Some(name) => (true, String::new(), format!("[tool_call] {name}")),
            None => (
                false,
                "模型未发起工具调用".to_string(),
                truncate_str(&response_text, 300),
            ),
        }
    } else {
        let ok = verify_test_response(&response_text, ctx.expected.as_deref());
        let err = if ok {
            String::new()
        } else {
            "响应内容校验失败".to_string()
        };
        (ok, err, truncate_str(&response_text, 300))
    };

    ModelTestResult {
        success,
        model: ctx.model.clone(),
        prompt_preview: truncate_str(&ctx.prompt, 100),
        response_preview: preview,
        duration_ms: http_ctx.start.elapsed().as_millis() as i32,
        input_tokens: in_tok,
        output_tokens: out_tok,
        error,
    }
}

crate::tauri_command! {
    pub async fn model_test(
        req: ModelTestRequest) -> Result<ModelTestResult, String> {
    let db = aidog_ctx::db();
        tracing::debug!(command = "model_test", platform_id = req.platform_id, "command invoked");

        // 阶段1：准备测试上下文
        let ctx = prepare_test_context(db, &req).await?;

        // 阶段2：准备 HTTP 请求
        let http_ctx = prepare_http_request(&ctx)?;

        // 阶段4：Mock 处理
        if let Some(result) = handle_mock_test(&ctx, &http_ctx) {
            let req_body: serde_json::Value = serde_json::from_str(&http_ctx.req_body_str).unwrap_or_default();
            let cfg = adapter::mock::resolve_mock_config(&ctx.platform.extra, &ctx.chat_req, &req_body);
            if cfg.delay_ms > 0 {
                tokio::time::sleep(std::time::Duration::from_millis(cfg.delay_ms)).await;
            }
            if let Err(le) = aidog_logs::upsert_request_log(db, build_test_proxy_log(
                &http_ctx, ctx.platform.id, &http_ctx.target_protocol,
                "", 200, 200, r#"{"content-type":"application/json"}"#, "",
                result.input_tokens, result.output_tokens,
            )).await {
                tracing::debug!(command = "model_test", error = %le, "upsert test proxy_log failed");
            }
            return Ok(result);
        }

        // 构建 HTTP 客户端（复用 proxy.rs 逻辑；非请求路径，现读 DB settings）
        let db_arc = std::sync::Arc::new(db.clone());
        let proxy_client_settings = gateway::http_client::load_proxy_client_settings(&db_arc).await;
        let client = gateway::http_client::build_http_client(
            &proxy_client_settings, 30, 10,
            gateway::http_client::platform_should_use_proxy(&proxy_client_settings, &ctx.platform.extra),
        ).await;

        tracing::info!(method = "POST", url = %http_ctx.url, "model test request");
        tracing::debug!(method = "POST", url = %http_ctx.url, body = %gateway::log_util::log_body_preview(&http_ctx.req_body_str), "model test request body");

        let req_builder = client
            .post(&http_ctx.url)
            .header("Content-Type", "application/json")
            .body(http_ctx.req_body_str.clone());
        let req_builder = gateway::proxy::apply_client_headers_for_model(req_builder, &http_ctx.client_type, &http_ctx.target_protocol, &http_ctx.eff_api_key, &http_ctx.model);

        let resp = match req_builder.send().await {
            Ok(r) => r,
            Err(e) => {
                let result = ModelTestResult {
                    success: false,
                    model: ctx.model.clone(),
                    prompt_preview: truncate_str(&ctx.prompt, 100),
                    response_preview: String::new(),
                    duration_ms: http_ctx.start.elapsed().as_millis() as i32,
                    input_tokens: 0,
                    output_tokens: 0,
                    error: format!("request failed: {e}"),
                };
                tracing::warn!(command = "model_test", platform_id = ctx.platform.id, error = %e, "model test request failed");
                if let Err(le) = aidog_logs::upsert_request_log(db, build_test_proxy_log(
                    &http_ctx, ctx.platform.id, &http_ctx.target_protocol,
                    &format!("upstream error: {e}"), 0, 502, "", &format!("upstream error: {e}"), 0, 0,
                )).await {
                    tracing::debug!(command = "model_test", error = %le, "upsert test proxy_log failed");
                }
                return Ok(result);
            }
        };

        let upstream_status_code = resp.status().as_u16() as i32;
        let status = resp.status();

        let upstream_resp_headers = {
            let mut h = serde_json::Map::new();
            for (k, v) in resp.headers() {
                if let Ok(s) = v.to_str() {
                    h.insert(k.as_str().to_string(), serde_json::Value::String(s.to_string()));
                }
            }
            serde_json::Value::Object(h).to_string()
        };

        let body = match resp.text().await {
            Ok(b) => b,
            Err(e) => {
                let result = ModelTestResult {
                    success: false,
                    model: ctx.model.clone(),
                    prompt_preview: truncate_str(&ctx.prompt, 100),
                    response_preview: String::new(),
                    duration_ms: http_ctx.start.elapsed().as_millis() as i32,
                    input_tokens: 0,
                    output_tokens: 0,
                    error: format!("read upstream response failed: {e}"),
                };
                tracing::warn!(command = "model_test", platform_id = ctx.platform.id, error = %e, "read upstream response failed");
                if let Err(le) = aidog_logs::upsert_request_log(db, build_test_proxy_log(
                    &http_ctx, ctx.platform.id, &http_ctx.target_protocol,
                    &format!("upstream error: {e}"), upstream_status_code, 502,
                    &upstream_resp_headers, &format!("upstream error: {e}"), 0, 0,
                )).await {
                    tracing::debug!(command = "model_test", error = %le, "upsert test proxy_log failed");
                }
                return Ok(result);
            }
        };

        if !status.is_success() {
            let result = ModelTestResult {
                success: false,
                model: ctx.model.clone(),
                prompt_preview: truncate_str(&ctx.prompt, 100),
                response_preview: truncate_str(&body, 200),
                duration_ms: http_ctx.start.elapsed().as_millis() as i32,
                input_tokens: 0,
                output_tokens: 0,
                error: format!("HTTP {}", status),
            };
            tracing::warn!(command = "model_test", platform_id = ctx.platform.id, %status, "model test non-success upstream status");
            if let Err(le) = aidog_logs::upsert_request_log(db, build_test_proxy_log(
                &http_ctx, ctx.platform.id, &http_ctx.target_protocol,
                &body, upstream_status_code, upstream_status_code,
                &upstream_resp_headers, &body, 0, 0,
            )).await {
                tracing::debug!(command = "model_test", error = %le, "upsert test proxy_log failed");
            }
            return Ok(result);
        }

        let result = handle_success_response(&ctx, &http_ctx, &body, &http_ctx.target_protocol);

        if let Err(le) = aidog_logs::upsert_request_log(db, build_test_proxy_log(
            &http_ctx, ctx.platform.id, &http_ctx.target_protocol,
            &body, upstream_status_code, if result.success { 200 } else { 422 },
            &upstream_resp_headers, &body, result.input_tokens, result.output_tokens,
        )).await {
            tracing::debug!(command = "model_test", error = %le, "upsert test proxy_log failed");
        }

        Ok(result)
    }
}

#[allow(dead_code)]
pub(crate) fn truncate_str(s: &str, max: usize) -> String {
    if s.len() <= max {
        s.to_string()
    } else {
        format!("{}\u{2026}", &s[..max])
    }
}

#[allow(dead_code)]
pub(crate) fn extract_response_text(v: &Value, protocol: &Protocol) -> String {
    match protocol {
        Protocol::Anthropic => v
            .get("content")
            .and_then(|c| c.get(0))
            .and_then(|b| b.get("text"))
            .and_then(|t| t.as_str())
            .unwrap_or("")
            .to_string(),
        _ => v
            .get("choices")
            .and_then(|c| c.get(0))
            .and_then(|c| c.get("message"))
            .and_then(|m| m.get("content"))
            .and_then(|t| t.as_str())
            .unwrap_or("")
            .to_string(),
    }
}

#[allow(dead_code)]
pub(crate) fn extract_tool_call_name(v: &Value, protocol: &Protocol) -> Option<String> {
    // anthropic：content blocks 内 type=tool_use → name；openai 系：message.tool_calls → function.name
    match protocol {
        Protocol::Anthropic => v.get("content")?.as_array()?.iter().find_map(|b| {
            (b.get("type").and_then(Value::as_str) == Some("tool_use"))
                .then(|| b.get("name").and_then(Value::as_str).map(str::to_string))
                .flatten()
        }),
        _ => v
            .get("choices")?
            .get(0)?
            .get("message")?
            .get("tool_calls")?
            .get(0)?
            .get("function")?
            .get("name")
            .and_then(Value::as_str)
            .map(str::to_string),
    }
}

#[allow(dead_code)]
pub(crate) fn extract_test_usage(v: &Value, protocol: &Protocol) -> (i32, i32) {
    let usage = v.get("usage");
    match protocol {
        Protocol::Anthropic => {
            let in_tok = usage
                .and_then(|u| u.get("input_tokens"))
                .and_then(|t| t.as_i64())
                .unwrap_or(0) as i32;
            let out_tok = usage
                .and_then(|u| u.get("output_tokens"))
                .and_then(|t| t.as_i64())
                .unwrap_or(0) as i32;
            (in_tok, out_tok)
        }
        _ => {
            let in_tok = usage
                .and_then(|u| u.get("prompt_tokens"))
                .and_then(|t| t.as_i64())
                .unwrap_or(0) as i32;
            let out_tok = usage
                .and_then(|u| u.get("completion_tokens"))
                .and_then(|t| t.as_i64())
                .unwrap_or(0) as i32;
            (in_tok, out_tok)
        }
    }
}

#[cfg(test)]
mod test_tool_call {
    use super::*;

    #[test]
    fn anthropic_tool_use_block_extracted() {
        let v = serde_json::json!({
            "content": [
                {"type": "text", "text": "let me check"},
                {"type": "tool_use", "id": "t1", "name": "get_weather", "input": {"city": "Tokyo"}}
            ]
        });
        assert_eq!(
            extract_tool_call_name(&v, &Protocol::Anthropic).as_deref(),
            Some("get_weather")
        );
    }

    #[test]
    fn openai_tool_calls_extracted() {
        let v = serde_json::json!({
            "choices": [{"message": {"tool_calls": [
                {"id": "c1", "type": "function", "function": {"name": "get_weather", "arguments": "{}"}}
            ]}}]
        });
        assert_eq!(
            extract_tool_call_name(&v, &Protocol::OpenAI).as_deref(),
            Some("get_weather")
        );
    }

    #[test]
    fn no_tool_call_returns_none() {
        let v = serde_json::json!({"content": [{"type": "text", "text": "hi"}]});
        assert_eq!(extract_tool_call_name(&v, &Protocol::Anthropic), None);
        let v = serde_json::json!({"choices": [{"message": {"content": "hi"}}]});
        assert_eq!(extract_tool_call_name(&v, &Protocol::OpenAI), None);
    }
}

// ── 生图连通性测试（生图-模型类型 票 10）──

crate::tauri_command! {
    /// 平台生图连通性测试（生图-模型类型 票 10）：平台 image 槽位模型发一次
    /// OpenAI Images 生成请求（`base_url + /images/generations`），
    /// 2xx 且响应 `data[]` 含可展示条目（url / b64_json）即成功；写 request_log（kind='test'），
    /// 平台卡「最近测试」徽章经 get_last_test_result 读同一张表。usage 提取与 /v1/images
    /// 出站同源（`gateway::proxy::image_usage`，票 03 token 口径）。
    pub async fn image_test(
        req: ModelTestRequest) -> Result<ModelTestResult, String> {
    let db = aidog_ctx::db();
        tracing::debug!(command = "image_test", platform_id = req.platform_id, "command invoked");

        let platform = db::get_platform(db, req.platform_id)
            .await?
            .ok_or_else(|| {
                tracing::warn!(command = "image_test", platform_id = req.platform_id, "platform not found");
                "platform not found".to_string()
            })?;

        let model = req
            .model
            .clone()
            .filter(|m| !m.trim().is_empty())
            .or_else(|| platform.models.image.first().filter(|m| !m.is_empty()).cloned())
            .ok_or_else(|| {
                tracing::warn!(command = "image_test", platform_id = req.platform_id, "no image model");
                "未配置生图模型（models.image 槽位为空）".to_string()
            })?;
        let prompt = req
            .prompt
            .clone()
            .filter(|p| !p.trim().is_empty())
            .unwrap_or_else(|| "a simple red circle on a white background".to_string());

        // 出站目标：gemini 方言平台走 Interactions 出站（票 06 同口径）；其余 OpenAI 系硬序
        //（与 /v1/images 出站同口径，candidates.rs RequestKind::Image 门一致）；零端点平台回平台主 base_url。
        let (gemini, base_url, client_type, target_protocol) = image_test_outbound(&platform);

        // base_url 缺失 guard：与 model_test 同文案（OAuth 未回填 / 手建平台漏配 → 友好错误）。
        if base_url.trim().is_empty() {
            tracing::warn!(command = "image_test", platform_id = platform.id, "base_url empty");
            return Err("base_url 缺失，请在平台 endpoints 配置上游地址".to_string());
        }

        let openai_body = serde_json::json!({ "model": model, "prompt": prompt, "n": 1 });
        // URL 构造对齐「URL 构造」约束：base_url 已含版本前缀，直接拼出站后缀（无版本段，无需 dedupe）。
        let url = if gemini {
            format!(
                "{}{}",
                base_url.trim_end_matches('/'),
                gateway::proxy::image_dialect::GEMINI_API_PATH
            )
        } else {
            format!("{}/images/generations", base_url.trim_end_matches('/'))
        };
        let eff_api_key = gateway::proxy::resolve_opencode_zen_key(&platform);
        // 出站 body / 请求头：gemini 方言先做 OpenAI→Interactions 等价转换（与网关 aux_attempt
        // 同转换；API key 走 x-goog-api-key），其余照 OpenAI Images 出站（headers 按模型客户端形态注入）。
        let (req_body_str, upstream_headers_json) = if gemini {
            let converted = gateway::proxy::image_dialect::generation_to_gemini(&openai_body, &model)?;
            (
                serde_json::to_string(&converted).unwrap_or_default(),
                serde_json::json!({
                    "x-goog-api-key": "[REDACTED]",
                    "content-type": "application/json",
                    "api-revision": gateway::proxy::image_dialect::GEMINI_API_REVISION,
                })
                .to_string(),
            )
        } else {
            let upstream_headers = gateway::proxy::build_upstream_headers_for_model(
                &client_type,
                &target_protocol,
                &eff_api_key,
                &model,
                &axum::http::HeaderMap::new(),
            );
            let headers_json = serde_json::Value::Object(
                upstream_headers
                    .iter()
                    .map(|(k, v)| (k.clone(), serde_json::Value::String(v.clone())))
                    .collect(),
            )
            .to_string();
            (serde_json::to_string(&openai_body).unwrap_or_default(), headers_json)
        };

        let http_ctx = HttpRequestContext {
            target_protocol: target_protocol.clone(),
            url,
            client_type,
            eff_api_key,
            request_id: uuid::Uuid::new_v4().simple().to_string(),
            created_at: aidog_db::now(),
            model: model.clone(),
            prompt: prompt.clone(),
            req_body_str,
            upstream_headers_json,
            start: std::time::Instant::now(),
        };

        #[allow(clippy::too_many_arguments)]
        async fn finish(
            db: &Db,
            http_ctx: &HttpRequestContext,
            platform_id: u64,
            body_override: &str,
            upstream_status: i32,
            user_status: i32,
            upstream_resp_headers: &str,
            user_resp_body: &str,
            in_tok: i32,
            out_tok: i32,
        ) {
            let mut log = build_test_proxy_log(
                http_ctx,
                platform_id,
                &http_ctx.target_protocol,
                body_override,
                upstream_status,
                user_status,
                upstream_resp_headers,
                user_resp_body,
                in_tok,
                out_tok,
            );
            // 生图测试留痕：路径与 source 与聊天测试区分（审计可分）。
            log.request_url = format!("/image-test/{}", platform_id);
            log.request_headers = r#"{"source":"image-test"}"#.into();
            log.request_body = http_ctx.req_body_str.clone();
            if let Err(le) = aidog_logs::upsert_request_log(db, log).await {
                tracing::debug!(command = "image_test", error = %le, "upsert test request_log failed");
            }
        }

        #[allow(clippy::too_many_arguments)]
        async fn fail(
            db: &Db,
            http_ctx: &HttpRequestContext,
            platform_id: u64,
            error: String,
            body_override: &str,
            upstream_status: i32,
            user_status: i32,
            upstream_resp_headers: &str,
            user_resp_body: &str,
        ) -> ModelTestResult {
            let result = ModelTestResult {
                success: false,
                model: http_ctx.model.clone(),
                prompt_preview: truncate_str(&http_ctx.prompt, 100),
                response_preview: truncate_str(body_override, 200),
                duration_ms: http_ctx.start.elapsed().as_millis() as i32,
                input_tokens: 0,
                output_tokens: 0,
                error,
            };
            finish(
                db, http_ctx, platform_id, body_override,
                upstream_status, user_status, upstream_resp_headers, user_resp_body, 0, 0,
            )
            .await;
            result
        }

        // 构建 HTTP 客户端（复用 proxy.rs 逻辑；非请求路径，现读 DB settings）
        let db_arc = std::sync::Arc::new(db.clone());
        let proxy_client_settings = gateway::http_client::load_proxy_client_settings(&db_arc).await;
        let client = gateway::http_client::build_http_client(
            &proxy_client_settings, 60, 10,
            gateway::http_client::platform_should_use_proxy(&proxy_client_settings, &platform.extra),
        ).await;

        tracing::info!(command = "image_test", method = "POST", url = %http_ctx.url, "image test request");

        let req_builder = client
            .post(&http_ctx.url)
            .header("Content-Type", "application/json")
            .body(http_ctx.req_body_str.clone());
        let req_builder = if gemini {
            // Gemini REST：API key 走 x-goog-api-key 头 + Api-Revision（与网关 aux_attempt 同口径）。
            req_builder
                .header("x-goog-api-key", &http_ctx.eff_api_key)
                .header("Api-Revision", gateway::proxy::image_dialect::GEMINI_API_REVISION)
        } else {
            gateway::proxy::apply_client_headers_for_model(
                req_builder,
                &http_ctx.client_type,
                &http_ctx.target_protocol,
                &http_ctx.eff_api_key,
                &http_ctx.model,
            )
        };

        let resp = match req_builder.send().await {
            Ok(r) => r,
            Err(e) => {
                tracing::warn!(command = "image_test", platform_id = platform.id, error = %e, "image test request failed");
                return Ok(fail(db, &http_ctx, platform.id, format!("request failed: {e}"),
                    &format!("upstream error: {e}"), 0, 502, "", &format!("upstream error: {e}")).await);
            }
        };

        let upstream_status_code = resp.status().as_u16() as i32;
        let status = resp.status();
        let upstream_resp_headers = {
            let mut h = serde_json::Map::new();
            for (k, v) in resp.headers() {
                if let Ok(s) = v.to_str() {
                    h.insert(k.as_str().to_string(), serde_json::Value::String(s.to_string()));
                }
            }
            serde_json::Value::Object(h).to_string()
        };
        let body = match resp.text().await {
            Ok(b) => b,
            Err(e) => {
                tracing::warn!(command = "image_test", platform_id = platform.id, error = %e, "image test read upstream response failed");
                return Ok(fail(db, &http_ctx, platform.id,
                    format!("read upstream response failed: {e}"),
                    &format!("upstream error: {e}"), upstream_status_code, 502,
                    &upstream_resp_headers, &format!("upstream error: {e}")).await);
            }
        };
        if !status.is_success() {
            tracing::warn!(command = "image_test", platform_id = platform.id, %status, "image test non-success upstream status");
            return Ok(fail(db, &http_ctx, platform.id, format!("HTTP {status}"),
                &body, upstream_status_code, upstream_status_code, &upstream_resp_headers, &body).await);
        }

        // gemini 方言：interaction → ImagesResponse 再走既有校验 / usage 提取（与网关同转换）；
        // 不可转换 = 上游契约不符，按失败落 request_log。
        let body = if gemini {
            match serde_json::from_str::<Value>(&body)
                .map_err(|e| e.to_string())
                .and_then(|v| gateway::proxy::image_dialect::interaction_to_openai(&v, &model))
            {
                Ok(v) => v.to_string(),
                Err(e) => {
                    tracing::warn!(command = "image_test", platform_id = platform.id, error = %e, "image test interaction not convertible");
                    return Ok(fail(
                        db, &http_ctx, platform.id,
                        format!("gemini interaction response not convertible: {e}"),
                        &body,
                        upstream_status_code, 502,
                        &upstream_resp_headers, &body,
                    ).await);
                }
            }
        } else {
            body
        };

        let (in_tok, out_tok) = gateway::proxy::image_usage(&body);
        let result = match validate_image_response(&body) {
            Ok((_n, summary)) => ModelTestResult {
                success: true,
                model,
                prompt_preview: truncate_str(&prompt, 100),
                response_preview: summary,
                duration_ms: http_ctx.start.elapsed().as_millis() as i32,
                input_tokens: in_tok,
                output_tokens: out_tok,
                error: String::new(),
            },
            Err(e) => {
                tracing::warn!(command = "image_test", platform_id = platform.id, error = %e, "image test response invalid");
                ModelTestResult {
                    success: false,
                    model,
                    prompt_preview: truncate_str(&prompt, 100),
                    response_preview: truncate_str(&body, 200),
                    duration_ms: http_ctx.start.elapsed().as_millis() as i32,
                    input_tokens: in_tok,
                    output_tokens: out_tok,
                    error: e,
                }
            }
        };

        finish(
            db, &http_ctx, platform.id, &body,
            upstream_status_code,
            if result.success { 200 } else { 422 },
            &upstream_resp_headers, &body, in_tok, out_tok,
        )
        .await;

        Ok(result)
    }
}

/// 生图测试响应校验：2xx 后 JSON `data[]` 至少一条带非空 `url` 或 `b64_json`。
/// 返回 (可展示张数, 摘要)；不满足 → Err(原因)。（口径与 aux_model::links_from_data 同：可展示条目）。
fn validate_image_response(body: &str) -> Result<(usize, String), String> {
    let v: Value = serde_json::from_str(body).map_err(|e| format!("response json parse error: {e}"))?;
    let data = v
        .get("data")
        .and_then(Value::as_array)
        .ok_or_else(|| "响应缺少 data 数组".to_string())?;
    let displayable = data
        .iter()
        .filter(|it| {
            let s = |k: &str| {
                it.get(k)
                    .and_then(Value::as_str)
                    .map(|s| !s.is_empty())
                    .unwrap_or(false)
            };
            s("url") || s("b64_json")
        })
        .count();
    if displayable == 0 {
        return Err("响应 data 条目缺少 url / b64_json".to_string());
    }
    Ok((displayable, format!("{displayable} image(s) generated")))
}

/// 生图测试出站目标：gemini 方言平台（`extra.image_dialect=gemini`）走 Interactions 出站
///（与 /v1/images 网关路径同口径，票 06）；其余 OpenAI 系硬序（与网关 RequestKind::Image
/// 门同口径）；零端点平台回平台主 base_url（aux_model 同兜底）。
/// 返回 (gemini 方言, base_url, endpoint client_type, 目标协议)。
fn image_test_outbound(platform: &gateway::models::Platform) -> (bool, String, String, Protocol) {
    let gemini = aidog_db::image_dialect_is_gemini(&platform.extra);
    if gemini {
        return (
            true,
            platform.base_url.clone(),
            String::new(),
            platform.platform_type.clone(),
        );
    }
    let (base_url, client_type, target_protocol) =
        gateway::proxy::select_endpoint_for_openai_family(&platform.endpoints)
            .map(|ep| (ep.base_url.clone(), ep.client_type.clone(), ep.protocol.clone()))
            .unwrap_or_else(|| {
                (
                    platform.base_url.clone(),
                    aidog_db::registry::derive_client_type_for_platform(
                        aidog_db::registry::PlatformCode(&platform.platform_type.wire_str()),
                    ),
                    platform.platform_type.clone(),
                )
            });
    (gemini, base_url, client_type, target_protocol)
}

#[cfg(test)]
mod test_image_outbound {
    use super::*;

    fn platform_from(extra: &str, endpoints: serde_json::Value) -> gateway::models::Platform {
        serde_json::from_value(serde_json::json!({
            "id": 1,
            "name": "test",
            "platform_type": "gemini",
            "base_url": "https://g.example",
            "api_key": "",
            "extra": extra,
            "models": {},
            "available_models": [],
            "created_at": 0,
            "updated_at": 0,
            "endpoints": endpoints,
        }))
        .unwrap()
    }

    /// gemini 方言平台 → Interactions 出站（平台主 base_url），不走 OpenAI Images 硬序
    ///（gemini-only 端点平台旧逻辑测试必败，而网关 /v1/images 经方言转换本可成功）。
    #[test]
    fn gemini_dialect_platform_uses_interactions_outbound() {
        let platform = platform_from(
            r#"{"image_dialect":"gemini"}"#,
            serde_json::json!([{"protocol":"gemini","base_url":"https://g.example/v1beta","client_type":"default","coding_plan":false}]),
        );
        let (gemini, base_url, _ct, proto) = image_test_outbound(&platform);
        assert!(gemini, "gemini 方言走 Interactions 出站");
        assert_eq!(base_url, "https://g.example", "gemini 走平台主 base_url");
        assert_eq!(proto, Protocol::Gemini);
    }

    /// 非 gemini 方言平台维持 OpenAI Images 硬序（既有行为不变）。
    #[test]
    fn openai_endpoint_platform_keeps_images_outbound() {
        let platform = platform_from(
            "",
            serde_json::json!([{"protocol":"openai","base_url":"https://o.example/v1","client_type":"default","coding_plan":false}]),
        );
        let (gemini, base_url, _ct, proto) = image_test_outbound(&platform);
        assert!(!gemini);
        assert_eq!(base_url, "https://o.example/v1");
        assert_eq!(proto, Protocol::OpenAI);
    }
}

#[cfg(test)]
mod test_image_response {
    use super::*;
    #[test]
    fn b64_entries_validate() {
        let body = serde_json::json!({
            "data": [{"b64_json": "aGVsbG8="}, {"url": "https://x/img.png"}]
        })
        .to_string();
        let (n, summary) = validate_image_response(&body).expect("both entries valid");
        assert_eq!(n, 2);
        assert!(summary.contains("2"));
    }

    #[test]
    fn empty_data_fails() {
        let body = serde_json::json!({ "data": [] }).to_string();
        assert!(validate_image_response(&body).is_err());
    }

    #[test]
    fn no_display_entry_fails() {
        let body = serde_json::json!({ "data": [{"revised_prompt": "x"}] }).to_string();
        let err = match validate_image_response(&body) {
            Err(e) => e,
            Ok(_) => panic!("expected validation failure"),
        };
        assert!(err.contains("url") || err.contains("b64_json"), "实际: {err}");
    }

    #[test]
    fn missing_data_array_fails() {
        assert!(validate_image_response(r#"{"ok":true}"#).is_err());
    }

    #[test]
    fn invalid_json_fails() {
        assert!(validate_image_response("not json").is_err());
    }
}

#[cfg(test)]
mod test_prepare_http_request {
    use super::*;
    use aidog_adapter::{ChatRequest, Message, MessageContent, Role};
    use serde_json::json;

    fn make_ctx(base_url: &str, endpoints: Vec<gateway::models::PlatformEndpoint>) -> TestContext {
        let platform = serde_json::from_value(serde_json::json!({
            "id": 1,
            "name": "test",
            "platform_type": "openai",
            "base_url": base_url,
            "api_key": "",
            "extra": "",
            "models": {},
            "available_models": [],
            "created_at": 0,
            "updated_at": 0,
            "endpoints": endpoints,
        }))
        .unwrap();
        TestContext {
            platform,
            model: "gpt-4".to_string(),
            prompt: "hi".to_string(),
            expected: None,
            chat_req: ChatRequest {
                thinking_budget: None,
                model: "gpt-4".to_string(),
                messages: vec![Message {
                    role: Role::User,
                    content: MessageContent::Text("hi".to_string()),
                }],
                system: None,
                max_tokens: Some(16),
                temperature: None,
                top_p: None,
                stream: Some(false),
                tools: None,
                tool_choice: None,
                extra: None,
                thinking_mode: None,
            },
        }
    }

    #[test]
    fn empty_base_url_no_endpoints_returns_friendly_error() {
        // 平台 base_url 空 + 无 endpoints → guard 触发返友好错误，非 reqwest builder error。
        let ctx = make_ctx("", vec![]);
        let err = prepare_http_request(&ctx).err().expect("expected error");
        assert!(
            err.contains("base_url"),
            "错误文案应含 base_url，实际: {err}"
        );
        assert!(
            !err.to_lowercase().contains("builder"),
            "不应是 reqwest builder error"
        );
    }

    #[test]
    fn whitespace_base_url_returns_friendly_error() {
        // 纯空白 base_url 视为缺失（trim 后空）。
        let ctx = make_ctx("   ", vec![]);
        let err = prepare_http_request(&ctx).err().expect("expected error");
        assert!(err.contains("base_url"));
    }

    #[test]
    fn empty_endpoint_base_url_falls_back_to_platform_then_errors() {
        // endpoints 存在但端点 base_url 空 + 平台 base_url 空 → 仍 guard 拦截。
        let ep = serde_json::from_value(serde_json::json!({
            "protocol": "openai", "base_url": "", "client_type": "default", "coding_plan": false,
        }))
        .unwrap();
        let ctx = make_ctx("", vec![ep]);
        let err = prepare_http_request(&ctx).err().expect("expected error");
        assert!(err.contains("base_url"));
    }

    #[test]
    fn success_response_checks_text_usage_and_tool_calls() {
        let mut ctx = make_ctx("http://127.0.0.1:1/v1", vec![]);
        let http = prepare_http_request(&ctx).unwrap();
        let body = serde_json::json!({
            "choices": [{"message": {"content": "The answer is 42"}}],
            "usage": {"prompt_tokens": 12, "completion_tokens": 4}
        }).to_string();
        ctx.expected = Some("42".into());
        let result = handle_success_response(&ctx, &http, &body, &Protocol::OpenAI);
        assert!(result.success);
        assert_eq!((result.input_tokens, result.output_tokens), (12, 4));
        ctx.expected = Some("missing".into());
        assert!(!handle_success_response(&ctx, &http, &body, &Protocol::OpenAI).success);
        ctx.chat_req.tools = Some(vec![]);
        let tool_body = serde_json::json!({"choices": [{"message": {
            "tool_calls": [{"function": {"name": "get_weather"}}]
        }}]}).to_string();
        let result = handle_success_response(&ctx, &http, &tool_body, &Protocol::OpenAI);
        assert!(result.success);
        assert_eq!(result.response_preview, "[tool_call] get_weather");
        assert!(!handle_success_response(&ctx, &http, &body, &Protocol::OpenAI).success);
    }

    #[test]
    fn anthropic_response_and_request_log_preserve_usage_and_status() {
        let ctx = make_ctx("http://127.0.0.1:1/v1", vec![]);
        let http = prepare_http_request(&ctx).unwrap();
        let body = serde_json::json!({"content": [{"text": "hello"}],
            "usage": {"input_tokens": 7, "output_tokens": 3}}).to_string();
        let result = handle_success_response(&ctx, &http, &body, &Protocol::Anthropic);
        assert!(result.success);
        assert_eq!((result.input_tokens, result.output_tokens), (7, 3));
        let log = build_test_proxy_log(&http, 1, &Protocol::Anthropic, &body, 200, 422, "{}", "invalid", 7, 3);
        assert_eq!(log.upstream_status_code, 200);
        assert_eq!(log.status_code, 422);
        assert_eq!((log.input_tokens, log.output_tokens), (7, 3));
        assert_eq!(log.response_body, body);
    }

    #[test]
    fn non_empty_base_url_proceeds_past_guard() {
        // 正常 base_url → 通过 guard（后续 url 拼接成功，不验证完整 HTTP 链路）。
        let ctx = make_ctx("https://api.openai.com/v1", vec![]);
        let http_ctx = prepare_http_request(&ctx).expect("non-empty base_url should pass guard");
        assert!(http_ctx.url.starts_with("https://api.openai.com/v1"));
    }

    #[test]
    fn truncate_str_short_long_and_boundary() {
        assert_eq!(truncate_str("hi", 100), "hi");
        assert_eq!(truncate_str("hi", 1), "h\u{2026}");
        assert_eq!(truncate_str("abcdefgh", 8), "abcdefgh", "等长不截断");
    }

    #[test]
    fn extract_response_text_and_usage_both_protocols() {
        let openai = serde_json::json!({
            "choices": [{"message": {"content": "hi"}}],
            "usage": {"prompt_tokens": 3, "completion_tokens": 5}
        });
        assert_eq!(extract_response_text(&openai, &Protocol::OpenAI), "hi");
        assert_eq!(extract_test_usage(&openai, &Protocol::OpenAI), (3, 5));
        let anthropic = serde_json::json!({
            "content": [{"text": "hello"}],
            "usage": {"input_tokens": 2, "output_tokens": 6}
        });
        assert_eq!(extract_response_text(&anthropic, &Protocol::Anthropic), "hello");
        assert_eq!(extract_test_usage(&anthropic, &Protocol::Anthropic), (2, 6));
        // 字段缺失 → 空文本 / 0 tokens
        assert_eq!(extract_response_text(&serde_json::json!({}), &Protocol::OpenAI), "");
        assert_eq!(extract_test_usage(&serde_json::json!({}), &Protocol::Anthropic), (0, 0));
        // tools 字段在模型测试 wire 形态下不参与文本提取
        assert_eq!(extract_tool_call_name(&openai, &Protocol::OpenAI), None);
    }

    async fn db_with_platform(models: Option<gateway::models::PlatformModels>) -> Db {
        let db = aidog_db::test_support::test_db().await;
        db::create_platform(
            &db,
            CreatePlatform {
                name: "p".into(),
                platform_type: Protocol::OpenAI.into(),
                base_url: "http://127.0.0.1:1/v1".into(),
                api_key: "sk".into(),
                extra: String::new(),
                models,
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .expect("create platform");
        db
    }

    #[tokio::test]
    async fn prepare_context_resolves_model_from_request_or_default() {
        let models = serde_json::from_value(json!({"default": ["gpt-def"], "embedding": [], "rerank": []})).unwrap();
        let db = db_with_platform(Some(models)).await;
        let req = ModelTestRequest { platform_id: 1, model: None, prompt: None, max_tokens: None, tool_test: None };
        let ctx = prepare_test_context(&db, &req).await.expect("ctx");
        assert_eq!(ctx.model, "gpt-def", "未指定 model → 回落 default 槽位首个");
        assert!(ctx.expected.is_some(), "无 prompt → 随机可校验题");
        let req = ModelTestRequest { platform_id: 1, model: Some("m1".into()), prompt: Some("hi".into()), max_tokens: Some(8), tool_test: None };
        let ctx = prepare_test_context(&db, &req).await.expect("ctx");
        assert_eq!(ctx.model, "m1");
        assert_eq!(ctx.prompt, "hi");
        assert_eq!(ctx.expected, None, "自定义 prompt 不做关键词校验");
    }

    #[tokio::test]
    async fn prepare_context_errors_on_missing_platform_or_model() {
        let db = aidog_db::test_support::test_db().await;
        let req = ModelTestRequest { platform_id: 99, model: None, prompt: None, max_tokens: None, tool_test: None };
        assert!(prepare_test_context(&db, &req).await.err().expect("platform not found must error").contains("platform not found"));
        let db = db_with_platform(None).await;
        let req = ModelTestRequest { platform_id: 1, model: None, prompt: None, max_tokens: None, tool_test: None };
        assert!(prepare_test_context(&db, &req).await.err().expect("no model must error").contains("no model"));
    }

    #[tokio::test]
    async fn prepare_context_tool_test_uses_fixed_prompt_and_weather_tool() {
        let db = db_with_platform(None).await;
        let req = ModelTestRequest { platform_id: 1, model: Some("m".into()), prompt: None, max_tokens: None, tool_test: Some(true) };
        let ctx = prepare_test_context(&db, &req).await.expect("ctx");
        assert!(ctx.prompt.contains("get_weather"), "固定工具探测提示词");
        assert!(ctx.chat_req.tools.is_some(), "工具探测必须携带工具定义");
        assert!(ctx.expected.is_none(), "工具探测不走关键词校验");
    }

    fn mock_ctx(extra: &str) -> TestContext {
        let platform = serde_json::from_value(json!({
            "id": 1, "name": "mock", "platform_type": "mock",
            "base_url": "http://127.0.0.1:9", "api_key": "", "extra": extra,
            "models": {}, "available_models": [], "created_at": 0, "updated_at": 0,
            "endpoints": [],
        })).unwrap();
        TestContext {
            platform,
            model: "mock-model".into(),
            prompt: "hi".into(),
            expected: None,
            chat_req: ChatRequest {
                thinking_budget: None, model: "mock-model".into(),
                messages: vec![Message { role: Role::User, content: MessageContent::Text("hi".into()) }],
                system: None, max_tokens: Some(16), temperature: None, top_p: None,
                stream: Some(false), tools: None, tool_choice: None, extra: None, thinking_mode: None,
            },
        }
    }

    #[test]
    fn mock_test_error_modes_and_success_shape() {
        for (extra, want_success, want_status, want_err) in [
            (r#"{"mock":{"error_mode":"http_error","status_code":599}}"#, false, 599u16, "http_error"),
            (r#"{"mock":{"error_mode":"rate_limit_429"}}"#, false, 429, "rate_limit_429"),
            (r#"{"mock":{"error_mode":"timeout"}}"#, false, 504, "timeout"),
            ("", true, 200, ""),
        ] {
            let ctx = mock_ctx(extra);
            let http = prepare_http_request(&ctx).expect("mock http ctx");
            let result = handle_mock_test(&ctx, &http).expect("mock 平台必须有结果");
            assert_eq!(result.success, want_success, "{extra}");
            assert!(
                result.error.contains(want_err),
                "{extra}: {} 应含 {want_err}",
                result.error
            );
            let _ = want_status;
            assert_eq!(result.model, "mock-model");
        }
        // 非 mock 协议 → None（走真实转发路径）
        let ctx = make_ctx("http://127.0.0.1:1/v1", vec![]);
        let http = prepare_http_request(&ctx).unwrap();
        assert!(handle_mock_test(&ctx, &http).is_none());
    }

    #[test]
    fn coding_plan_endpoint_is_selected_over_first_endpoint() {
        // endpoints 非空 → 选 coding_plan 端点（协议随端点，非平台主协议）
        let ep0 = serde_json::from_value::<gateway::models::PlatformEndpoint>(json!({
            "protocol": "anthropic", "base_url": "http://127.0.0.1:1/anthropic", "client_type": "default", "coding_plan": false,
        })).unwrap();
        let ep1 = serde_json::from_value::<gateway::models::PlatformEndpoint>(json!({
            "protocol": "openai", "base_url": "http://127.0.0.1:1/coding", "client_type": "codex_tui", "coding_plan": true,
        })).unwrap();
        let mut ctx = make_ctx("http://127.0.0.1:1", vec![ep0, ep1]);
        ctx.platform.platform_type = Protocol::Anthropic;
        let http = prepare_http_request(&ctx).expect("ctx");
        assert_eq!(http.target_protocol, Protocol::OpenAI, "选中的是 coding_plan 端点");
        assert!(http.url.starts_with("http://127.0.0.1:1/coding"));
    }
}

/// 批次 4 补测：model_test / image_test 命令体（经测试态 AppCtx + 本地 stub 上游）。
#[cfg(test)]
mod test_model_commands_ctx {
    use super::*;
    use crate::test_app_ctx::{ctx_tests_lock, test_db};
    use axum::extract::Request;
    use axum::response::IntoResponse;
    use aidog_db::models::ModelTestRequest;
    use serde_json::json;

    /// 本地 stub：POST /chat/completions → OpenAI chat body + usage；
    /// POST /images/generations → Images body；其余 404。可按 path 强制非 2xx。
    async fn spawn_stub(status: u16, chat_body: &'static str) -> String {
        use axum::routing::any;
        let app = axum::Router::new().fallback(any(move |req: Request| async move {
            let path = req.uri().path().to_string();
            let st = if path == "/v1/fail" { 500u16 } else { status };
            let body = if path.ends_with("/images/generations") {
                r#"{"data":[{"url":"https://x/img.png"}],"usage":{}}"#.to_string()
            } else {
                chat_body.to_string()
            };
            (
                axum::http::StatusCode::from_u16(st).unwrap(),
                [(axum::http::header::CONTENT_TYPE, "application/json")],
                body,
            )
                .into_response()
        }));
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        tokio::spawn(async move {
            axum::serve(listener, app).await.ok();
        });
        format!("http://{addr}")
    }

    fn req(platform_id: u64, model: Option<&str>, prompt: Option<&str>) -> ModelTestRequest {
        ModelTestRequest {
            platform_id,
            model: model.map(str::to_string),
            prompt: prompt.map(str::to_string),
            max_tokens: None,
            tool_test: None,
        }
    }

    #[tokio::test]
    async fn mock_model_test_command_succeeds_via_ctx() {
        let db = test_db().await;
        let _lock = ctx_tests_lock().await;
        let _h = aidog_db::test_support::HomeGuard::new();
        // mock 平台：短路径不触网
        let pid = aidog_db::create_platform(
            db,
            CreatePlatform {
                name: "mock".into(),
                platform_type: Protocol::Mock.into(),
                base_url: "http://127.0.0.1:9".into(),
                api_key: String::new(),
                extra: String::new(),
                models: None,
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap()
        .id;
        let result = model_test(req(pid, Some("mock-model"), Some("hi"))).await.unwrap();
        assert!(result.success, "{result:?}");
        assert_eq!(result.response_preview, "Hello from mock");
        assert_eq!((result.input_tokens, result.output_tokens), (100, 50));
        // 平台不存在 → Err
        assert!(model_test(req(999999, Some("m"), Some("hi"))).await.is_err());
    }

    #[tokio::test]
    async fn openai_model_test_command_success_error_and_dead_port() {
        let db = test_db().await;
        let _lock = ctx_tests_lock().await;
        let ok_body: &'static str =
            r#"{"choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":5}}"#;
        let up = spawn_stub(200, ok_body).await;
        let pid = aidog_db::create_platform(
            db,
            CreatePlatform {
                name: "oai".into(),
                platform_type: Protocol::OpenAI.into(),
                base_url: up.clone(),
                api_key: "sk".into(),
                extra: String::new(),
                models: None,
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap()
        .id;
        // 成功：usage 提取 + 关键词校验通过
        let result = model_test(req(pid, Some("gpt"), Some("pong"))).await.unwrap();
        assert!(result.success, "{result:?}");
        assert_eq!((result.input_tokens, result.output_tokens), (3, 5));
        assert_eq!(result.response_preview, "pong");
        // 上游 500 → HTTP 错误分支；死端口 → request failed 分支（各自独立平台）
        let bad = spawn_stub(500, "boom").await;
        let mk = |name: String, url: String| Box::pin(async move {
            aidog_db::create_platform(
                db,
                CreatePlatform {
                    name,
                    platform_type: Protocol::OpenAI.into(),
                    base_url: url,
                    api_key: "sk".into(),
                    extra: String::new(),
                    models: None,
                    available_models: None,
                    endpoints: None,
                    manual_budgets: None,
                    auto_group: None,
                    join_group_ids: None,
                    expires_at: None,
                    quota_source: None,
                },
            )
            .await
            .unwrap()
            .id
        });
        let pid500 = mk("oai-500".into(), bad).await;
        let result = model_test(req(pid500, Some("gpt"), Some("pong"))).await.unwrap();
        assert!(!result.success);
        assert!(result.error.contains("HTTP"), "{result:?}");
        let piddead = mk("oai-dead".to_string(), "http://127.0.0.1:9".to_string()).await;
        let result = model_test(req(piddead, Some("gpt"), Some("pong"))).await.unwrap();
        assert!(!result.success);
        assert!(result.error.contains("request failed"), "{result:?}");
    }

    #[tokio::test]
    async fn image_test_command_success_guards_and_failure() {
        let db = test_db().await;
        let _lock = ctx_tests_lock().await;
        let _h = aidog_db::test_support::HomeGuard::new();
        let ok_body: &'static str = r#"{"choices":[],"usage":{}}"#;
        let up = spawn_stub(200, ok_body).await;
        let models = serde_json::from_value(json!({
            "default": [], "embedding": [], "rerank": [], "image": ["img-1"]
        }))
        .unwrap();
        let pid = aidog_db::create_platform(
            db,
            CreatePlatform {
                name: "img".into(),
                platform_type: Protocol::OpenAI.into(),
                base_url: up.clone(),
                api_key: "sk".into(),
                extra: String::new(),
                models: Some(models),
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap()
        .id;
        // 无 model 入参且 image 槽位空 → Err
        let pid_noimg = aidog_db::create_platform(
            db,
            CreatePlatform {
                name: "img-none".into(),
                platform_type: Protocol::OpenAI.into(),
                base_url: up.clone(),
                api_key: "sk".into(),
                extra: String::new(),
                models: None,
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap()
        .id;
        let err = image_test(req(pid_noimg, None, None)).await.unwrap_err();
        assert!(err.contains("生图模型"), "{err}");
        // base_url 缺失 → Err（槽位有模型才到得了这条 guard）
        let models2 = serde_json::from_value(json!({
            "default": [], "embedding": [], "rerank": [], "image": ["img-1"]
        }))
        .unwrap();
        let pid2 = aidog_db::create_platform(
            db,
            CreatePlatform {
                name: "img-empty".into(),
                platform_type: Protocol::OpenAI.into(),
                base_url: " ".into(),
                api_key: String::new(),
                extra: String::new(),
                models: Some(models2),
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap()
        .id;
        let err = image_test(req(pid2, None, None)).await.unwrap_err();
        assert!(err.contains("base_url"), "{err}");
        // 成功：data[] url 条目 → success
        let result = image_test(req(pid, None, Some("a red circle"))).await.unwrap();
        assert!(result.success, "{result:?}");
        assert!(result.response_preview.contains("1 image"), "{result:?}");
        // 死端口 → 失败分支
        let piddead = aidog_db::create_platform(
            db,
            CreatePlatform {
                name: "img-dead".into(),
                platform_type: Protocol::OpenAI.into(),
                base_url: "http://127.0.0.1:9".into(),
                api_key: "sk".into(),
                extra: String::new(),
                models: Some(serde_json::from_value(json!({
                    "default": [], "embedding": [], "rerank": [], "image": ["img-1"]
                }))
                .unwrap()),
                available_models: None,
                endpoints: None,
                manual_budgets: None,
                auto_group: None,
                join_group_ids: None,
                expires_at: None,
                quota_source: None,
            },
        )
        .await
        .unwrap()
        .id;
        let result = image_test(req(piddead, None, Some("x"))).await.unwrap();
        assert!(!result.success);
        assert!(result.error.contains("request failed"), "{result:?}");
    }
}

// ═══ 合并自 aidog_core/src/ai_tools_cmd/test_script_executor.rs（原 super = crate::ai_tools_cmd::script_executor） ═══
#[cfg(test)]
mod merged_from_script_executor {
use crate::*;
use aidog_db as db;
use aidog_db::test_support::test_db;

// check_uv_runs 已删除：它 spawn 真实 `uv` 二进制探测，无实质断言（注释「just exercise
// the path」明示为覆盖率），违反测试隔离。check_uv() 的 bool 逻辑无业务断言价值。

/// aidog_core 不能 dev-dep aidog_test_util（后者依赖 aidog_core，会成环），
/// 故不经 tauri::State/AppHandle 走 command 包装层，直测 command 内联的规范化 + db:: 写入逻辑
/// （command 本身只是薄转发 + tracing，逻辑等价）。
#[tokio::test]
async fn set_executor_normalizes() {
    let db = test_db().await;
    for executor in ["uv", "python3", "garbage"] {
        let normalized = gateway::scripts::ScriptInvoker::from_setting(Some(executor)).as_setting();
        db::set_setting(
            &db,
            SetSettingInput {
                scope: "app".to_string(),
                key: "script_executor".to_string(),
                value: serde_json::Value::String(normalized.to_string()),
            },
        )
        .await
        .unwrap();
    }
}
}

// ═══ 合并自 aidog_core/src/ai_tools_cmd/test_plugins.rs（原 super = crate::ai_tools_cmd::plugins） ═══
#[cfg(test)]
mod merged_from_plugins {
//! 插件管理单元测试（随 plugins.rs 1:1）。全部落 tempdir，不碰真实 ~/.codex，
//! 不调用真实 codex CLI。
use crate::ai_tools_cmd::plugins::*;

#[test]
fn parse_codex_list_matches_cli_contract() {
    // 本机 codex-cli 0.168.0 `codex plugin list --json` 实测输出（隔离 HOME），
    // 前置 stderr WARNING 行证明容错。
    let raw = concat!(
        "WARNING: proceeding, even though we could not create PATH aliases: Refusing to create helper binaries under temporary dir\n",
        r#"{
  "installed": [
    {
      "pluginId": "hello@testmkt",
      "name": "hello",
      "marketplaceName": "testmkt",
      "version": "0.1.0",
      "installed": true,
      "enabled": true,
      "source": {"source": "local", "path": "/tmp/mkt/hello"},
      "marketplaceSource": {"sourceType": "local", "source": "/tmp/mkt"},
      "installPolicy": "AVAILABLE",
      "authPolicy": "ON_INSTALL"
    }
  ],
  "available": []
}"#,
    );
    let list = parse_codex_list(raw).unwrap();
    assert_eq!(list.len(), 1, "got: {list:?}");
    let p = &list[0];
    assert_eq!(p.plugin_id, "hello@testmkt");
    assert_eq!(p.name, "hello");
    assert_eq!(p.marketplace_name, "testmkt");
    assert_eq!(p.version, "0.1.0");
    assert!(p.installed);
    assert!(p.enabled);

    let empty = parse_codex_list("{\n  \"installed\": [],\n  \"available\": []\n}").unwrap();
    assert!(empty.is_empty());
}

#[test]
fn parse_codex_marketplaces_matches_cli_contract() {
    let raw = concat!(
        "WARNING: proceeding\n",
        r#"{
  "marketplaces": [
    {
      "name": "testmkt",
      "root": "/tmp/mkt",
      "marketplaceSource": {"sourceType": "local", "source": "/tmp/mkt"}
    }
  ]
}"#,
    );
    let list = parse_codex_marketplaces(raw).unwrap();
    assert_eq!(list.len(), 1, "got: {list:?}");
    assert_eq!(list[0].name, "testmkt");
    assert_eq!(list[0].source, "/tmp/mkt");
    assert_eq!(list[0].root, "/tmp/mkt");
}
}
