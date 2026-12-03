use super::*;

pub(crate) fn is_count_tokens_endpoint(path: &str) -> bool {
    let api_path = match path.find("/v1/") {
        Some(idx) => &path[idx..],
        None => return false,
    };
    api_path
        .trim_end_matches('/')
        .ends_with("/v1/messages/count_tokens")
}

/// 本地近似估算 anthropic count_tokens body 的 input_tokens（透传失败兜底）。
/// 累计 system + messages + tools 全部字符串值拼单串，按 `model` 对应 tokenizer 真 BPE 分词
/// （glm/qwen 走 HF bundled tokenizer.json；gpt-4o/o 系走 o200k；其余 cl100k；失败链路 → chars/4）。
/// 计费口径：proxy_log 单行仍保留估算的 input_tokens + est_cost（供单行审计可见），
/// 但聚合路径（log.rs first_agg gate 按 request_url 识别 count_tokens）跳过 stats_agg，
/// 故不计入 Stats 页/托盘总统计。
/// model 无法判定 / 未知族 → cl100k 兜底（仍优于纯 chars/4）。拿不到任何文本字段 → 返回保底 1。
pub(crate) fn estimate_input_tokens(body: &Value, model: &str) -> i64 {
    fn collect_text(v: &Value, acc: &mut String) {
        match v {
            Value::String(s) => acc.push_str(s),
            Value::Array(arr) => arr.iter().for_each(|e| collect_text(e, acc)),
            Value::Object(map) => map.values().for_each(|e| collect_text(e, acc)),
            _ => {}
        }
    }
    let mut buf = String::new();
    if let Some(obj) = body.as_object() {
        for key in ["system", "messages", "tools"] {
            if let Some(v) = obj.get(key) {
                collect_text(v, &mut buf);
            }
        }
    }
    if buf.is_empty() {
        return 1;
    }
    let tokens = super::tokenizer::count_tokens(&buf, model) as i64;
    tokens.max(1)
}

/// Anthropic `/v1/messages/count_tokens` 子端点：透传优先 + 本地估算兜底（方案 X）。
/// 1. 复用 `select_candidates_gated` 选首选平台 + 拿模型映射（claude-opus-4-8 → glm-5.1）。
/// 2. 取该平台 anthropic 端点 base_url（无则回退平台主 base_url），URL = base_url + `/v1/messages/count_tokens`
///    （遵 url-construction-rule：anthropic base_url 不含 /v1，仅拼 endpoint 后缀，与 build_models_url 同款）。
/// 3. 透传客户端原始 body（仅 patch model 字段为路由目标模型），x-api-key + anthropic-version 鉴权 POST。
/// 4. 上游 2xx → 原样回客户端（anthropic count_tokens 响应 schema）。
/// 5. 上游 4xx/5xx 或连接失败（平台不支持该端点）→ 本地估算 `{"input_tokens": N}` 返 200，
///    不返回错误，避免 claude-cli 预估流程被上游 500/404 阻断。
///
/// proxy_log：source/target protocol=anthropic，upstream_request_url 含尾段，status 记真实结果。
pub(crate) async fn handle_count_tokens(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    group: &Group,
    bytes: &[u8],
    start: std::time::Instant,
    client: ClientGate,
) -> Response {
    log.source_protocol = "anthropic".to_string();
    log.target_protocol = "anthropic".to_string();

    // 原始 body（用于透传 + 估算兜底）+ 入站 model
    let raw_body: Value = serde_json::from_slice(bytes).unwrap_or(Value::Null);
    let requested_model = raw_body
        .get("model")
        .and_then(|m| m.as_str())
        .unwrap_or_default()
        .to_string();
    log.model = requested_model.clone();

    // 兜底响应：返回本地估算 `{"input_tokens":N}` 200，并把回客户端正文记入 log.user_response_body
    // （与 handle_responses_subendpoint 成功路径一致：客户端实际收到的正文落库）。
    let est_response = |body: &str| -> Response {
        let mut r = (
            StatusCode::OK,
            [(axum::http::header::CONTENT_TYPE, "application/json")],
            body.to_string(),
        )
            .into_response();
        inject_trace_header(&mut r);
        r
    };
    // ponytail: 惰性估算 — 本地 BPE 估算(触发 tokenizer 初始化)只在真正走到兜底分支时才算,
    // 上游成功路径(透传)全程不碰 estimate_input_tokens。宏在各调用点内联展开, 各分支独立计算一次。
    // 在各兜底分支统一回写 log 的客户端响应正文/头（est_response 闭包不可借 &mut log，故在调用点写 log）。
    macro_rules! fallback_response {
        () => {{
            let est_tokens = estimate_input_tokens(&raw_body, &requested_model);
            let est_body = serde_json::json!({ "input_tokens": est_tokens }).to_string();
            log.input_tokens = est_tokens as i32;
            log.user_response_body = est_body.clone();
            log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
            log.duration_ms = start.elapsed().as_millis() as i32;
            // 四个兜底分支（路由失败 / 无候选 / 连接失败 / 上游 4xx5xx）走到这里即定稿回客户端，
            // 之后只剩一次 upsert_log → 终态置位，否则日志页不刷新（票 06 的 done 列语义）。
            log.done = true;
            est_body
        }};
    }

    // 路由选平台（复用 group→platform 选择，拿模型映射目标）
    let sched_settings = aidog_db::get_scheduling_settings(&state.db).await;
    let sched_ctx = ScheduleCtx {
        scheduler: &state.scheduler,
        sticky: &state.sticky,
        settings: &sched_settings,
        sticky_key: Some(format!("{}|count_tokens", group.group_key)),
        rate_body: None,
    };
    let candidate_set = match select_candidates_gated(
        &state.db,
        group,
        &requested_model,
        Some(&sched_ctx),
        RequestKind::Chat,
        client,
        false,
    )
    .await
    {
        Ok(c) => {
            log.routing = Some(c.routing.clone());
            c
        }
        Err(e) => {
            log.routing = Some(e.routing.clone());
            // 路由失败 → 本地估算兜底（不阻断 claude-cli）
            tracing::warn!(group = %group.name, model = %requested_model, error = %e, "count_tokens: route failed, falling back to local estimate");
            log.status_code = 200;
            log.response_body = format!("route error (local estimate fallback): {e}");
            let est_body = fallback_response!();
            upsert_log(state, log, log_settings).await;
            return est_response(&est_body);
        }
    };
    let route = match candidate_set.candidates.into_iter().next() {
        Some(r) => r,
        None => {
            tracing::warn!(group = %group.name, "count_tokens: no candidate platform, local estimate fallback");
            log.status_code = 200;
            log.response_body = "no candidate platform (local estimate fallback)".to_string();
            let est_body = fallback_response!();
            upsert_log(state, log, log_settings).await;
            return est_response(&est_body);
        }
    };

    let actual_model = route.target_model.clone();
    log.platform_id = route.platform.id;
    log.actual_model = actual_model.clone();

    // 取 anthropic 端点 base_url（无则回退平台主 base_url）
    let base_url = route
        .platform
        .endpoints
        .iter()
        .find(|ep| matches!(ep.protocol, Protocol::Anthropic))
        .map(|ep| ep.base_url.clone())
        .unwrap_or_else(|| route.platform.base_url.clone());
    // URL：base_url + /v1/messages/count_tokens。base_url 已含 /v1（newapi 聚合站、
    // 回退到 openai 端点 base_url 时）由 join_upstream_path 去重，否则拼出 /v1/v1/... → 404。
    let url = super::passthrough::join_upstream_path(&base_url, "/v1/messages/count_tokens");
    log.upstream_request_url = url.clone();
    log.upstream_request_headers =
        r#"{"x-api-key":"[REDACTED]","anthropic-version":"2023-06-01"}"#.to_string();

    // 透传 body：仅 patch model 字段为路由目标模型
    let mut upstream_body = raw_body.clone();
    if let Some(obj) = upstream_body.as_object_mut() {
        obj.insert("model".to_string(), Value::String(actual_model.clone()));
    }
    let upstream_body_str = serde_json::to_string(&upstream_body).unwrap_or_default();
    // O2（perf-backend spec §2）：日志存原文（紧凑 JSON），展示侧格式化。
    log.upstream_request_body = if log_settings.log_upstream_request {
        upstream_body_str.clone()
    } else {
        String::new()
    };

    let (system_timeout, proxy_client) = {
        let c = state.settings_cache.read().await;
        (c.system_timeout.clone(), c.proxy_client.clone())
    };
    let req_timeout = if system_timeout.request_timeout_secs > 0 {
        system_timeout.request_timeout_secs
    } else {
        60
    };
    let conn_timeout = if system_timeout.connect_timeout_secs > 0 {
        system_timeout.connect_timeout_secs
    } else {
        10
    };
    let client = super::http_client::build_http_client(
        &proxy_client,
        req_timeout,
        conn_timeout,
        super::http_client::platform_should_use_proxy(&proxy_client, &route.platform.extra),
    )
    .await;

    let rb = client
        .post(&url)
        .header("Content-Type", "application/json")
        .header("x-api-key", &route.platform.api_key)
        .header("anthropic-version", "2023-06-01")
        .body(upstream_body_str.clone());
    tracing::info!(group = %group.name, platform = %route.platform.name, model = %actual_model, url = %url, "count_tokens upstream request");

    let resp = match rb.send().await {
        Ok(r) => r,
        Err(e) => {
            // 连接失败 / 超时 → 本地估算兜底（不阻断 claude-cli）
            tracing::warn!(url = %url, error = %e, "count_tokens upstream request failed, local estimate fallback");
            log.upstream_status_code = 0;
            log.status_code = 200;
            log.response_body = format!("upstream error (local estimate fallback): {e}");
            let est_body = fallback_response!();
            upsert_log(state, log, log_settings).await;
            return est_response(&est_body);
        }
    };

    let status = resp.status();
    log.upstream_status_code = status.as_u16() as i32;
    let body = resp.bytes().await.unwrap_or_default();
    let body_str = String::from_utf8_lossy(&body).to_string();

    if status.is_success() {
        // 上游支持 count_tokens → 原样回客户端真实值
        log.status_code = status.as_u16() as i32;
        log.done = true;
        log.response_body = body_str.clone();
        log.user_response_body = body_str;
        log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
        log.input_tokens = serde_json::from_slice::<Value>(&body)
            .ok()
            .and_then(|v| v.get("input_tokens").and_then(|t| t.as_i64()))
            .unwrap_or(0) as i32;
        log.duration_ms = start.elapsed().as_millis() as i32;
        tracing::info!(url = %url, status = status.as_u16(), "count_tokens upstream responded (passthrough)");
        upsert_log(state, log, log_settings).await;
        let mut response = (StatusCode::OK, body.to_vec()).into_response();
        response.headers_mut().insert(
            axum::http::header::CONTENT_TYPE,
            axum::http::HeaderValue::from_static("application/json"),
        );
        inject_trace_header(&mut response);
        return response;
    }

    // 上游不支持该端点（4xx/5xx）→ 本地估算兜底，返回 200 而非透传错误
    tracing::warn!(url = %url, upstream_status = status.as_u16(), "count_tokens upstream unsupported, local estimate fallback");
    log.status_code = 200;
    log.response_body = format!(
        "upstream {} (local estimate fallback): {}",
        status.as_u16(),
        body_str
    );
    let est_body = fallback_response!();
    upsert_log(state, log, log_settings).await;
    est_response(&est_body)
}

#[cfg(test)]
#[path = "test_count_tokens.rs"]
mod test_count_tokens;
