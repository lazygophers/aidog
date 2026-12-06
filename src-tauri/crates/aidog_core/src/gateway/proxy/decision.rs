//! TypeSafe 决策请求（`/v1/systemone`，jev-decision-proxy §3.4）：
//! 经 router 选候选（复用过滤 / 冷却 / 熔断，不照抄 responses.rs 的绕过路由做法），
//! 原样转发 body 仅改写 `model`，响应剥非官方字段后回客户端，计费优先上游 `usage.cost`。
//!
//! 规则对照（spec §2）：R1 入口分流（handler.rs）→ R2–R6 router（candidates.rs）→
//! R7 本文件 route-fail 落库 → R8 模型改写（router 侧 resolve_decision_model）→
//! R9/R10 endpoint + URL → R11 原样转发 → R12 字段剥离 → R13 错误沿用 handle_non_success →
//! R14 est_cost 优先 usage.cost（无则由 process_upsert 回落 registry 价）→ R15 无新列。

use super::*;

/// 路由失败原因 → 面向用户的 message（R7：措辞面向用户，非内部术语）。
/// `no_chat_platform` 分支由 handler.rs 的聊天 route-fail 路径复用。
pub(crate) fn kind_route_error_message(e: &RouteFailReason) -> String {
    match e {
        RouteFailReason::NoPlatformFor(NoPlatformKind::Decision) => {
            "分组内没有可用的决策平台：请为平台配置 jev 决策模型槽位，或接入带 decision 能力模型的平台"
                .to_string()
        }
        RouteFailReason::NoPlatformFor(NoPlatformKind::Chat) => {
            "分组内没有可用的聊天平台：平台仅支持决策请求，或模型不支持此类请求".to_string()
        }
        // spec-独立搜索转发 语义 4：不区分「无人声明该 path」vs「声明平台全不可用」，同一措辞。
        RouteFailReason::NoPlatformFor(NoPlatformKind::Tools) => {
            "分组内没有可用的搜索平台：组内平台未声明该搜索端点".to_string()
        }
        other => format!("route error: {other}"),
    }
}

/// 全组额度用完（402）文案：coding plan 类 →「套餐额度已用完，将于 <时刻> 恢复」（无已知重置时刻省略后半句），
/// 否则「余额不足」。重置时刻按本机本地时间 `%Y-%m-%d %H:%M`。
pub(crate) fn quota_exhausted_message(lang: Lang, q: QuotaExhausted) -> String {
    if !q.coding_plan {
        return i18n::t(lang, ErrorKey::BalanceInsufficient).to_string();
    }
    match q.earliest_reset_ms.and_then(chrono::DateTime::from_timestamp_millis) {
        Some(utc) => {
            let at = utc.with_timezone(&chrono::Local).format("%Y-%m-%d %H:%M").to_string();
            i18n::t(lang, ErrorKey::QuotaExhaustedCodingPlanResume).replace("{{time}}", &at)
        }
        None => i18n::t(lang, ErrorKey::QuotaExhaustedCodingPlan).to_string(),
    }
}

/// 路由兜底失败的状态码（依据 RFC 9110 §15）：
/// - `group has no platforms`：分组没配上游，服务端不具备完成请求的能力 → 501（§15.6.2）；
/// - `group's only platform is manually disabled`：管理员停用，类计划维护 → 503（§15.6.4）；
/// - `no available platform…`：熔断 / 冷却 / 禁用的暂时不可用 → 503（§15.6.4）；
/// - `no_*_platform`（全部 7 类）：分组内没有平台能服务该类请求，该端点对此分组不存在 → 404（§15.5.5）；
/// - `group's only platform is censorship-blocked`：上游内容审核拒绝（用户裁决 2026-11-14）→ 451（RFC 7725）；
/// - 其余（实际不可达：其他原因在 `route_fail_response` 提前分派）→ 400（旧通配分支口径）。
pub(crate) fn route_fallback_status(err: &RouteFailReason) -> StatusCode {
    match err {
        RouteFailReason::GroupNoPlatforms => StatusCode::NOT_IMPLEMENTED,
        RouteFailReason::OnlyPlatformCensorshipBlocked => StatusCode::UNAVAILABLE_FOR_LEGAL_REASONS,
        RouteFailReason::OnlyPlatformManuallyDisabled | RouteFailReason::NoAvailablePlatform => {
            StatusCode::SERVICE_UNAVAILABLE
        }
        RouteFailReason::NoPlatformFor(_) => StatusCode::NOT_FOUND,
        _ => StatusCode::BAD_REQUEST,
    }
}

/// 按请求类型 route fail 落库（R7，聊天 / 决策两路径共用）：`blocked_by='router'`、`est_cost=0`。
/// - `peak_disabled`（整组被高峰禁用排除）→ 503 + `blocked_reason='peak'`；
/// - `slot_disabled`（整组因命中槽位被关闭排除）→ 503 + `blocked_reason='slot_disabled'`；
/// - `client_not_allowed`（全部候选被客户端白名单拦）→ 403（§15.5.4）+ `blocked_reason='client_not_allowed'`；
///   `client_not_allowed_mixed`（白名单与其他排除原因并存）→ 503 + `blocked_reason='client_not_allowed_mixed'`；
/// - `unknown_protocol`（整组候选皆未知协议，票 06）→ 500（§15.6.1，用户裁决 2026-11-14）+ `blocked_reason='unknown_protocol'`；
/// - `direct_model_unavailable`（声明直通模型的平台全不可用）→ 503 + `blocked_reason='direct_model_unavailable'`；
///   其中全因额度窗口耗尽（extra.quota_windows）→ 429 + `blocked_reason='quota_window_exhausted'`（2026-11-17）；
/// - 其余（`no_decision_platform` / `no_chat_platform` …）→ 400 + `blocked_reason`=Err 字符串。
pub(crate) async fn route_fail_response(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    err: &RouteFailReason,
    start: std::time::Instant,
    lang: Lang,
) -> Response {
    log.blocked_by = "router".to_string();
    log.done = true;
    let err_str = err.to_string();
    let (status, client_msg) = match err {
        RouteFailReason::PeakDisabled => {
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            (
                StatusCode::SERVICE_UNAVAILABLE,
                format!("{}: {err_str}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        RouteFailReason::QuotaExhausted(q) => {
            // 多平台组全部额度用完：402 + blocked_reason='quota_exhausted'；body 沿用手动预算 402 的 JSON 错误形状。
            log.blocked_reason = err.blocked_reason();
            // body 按入站协议（spec：沿用该入站协议的错误格式）：anthropic 带 `type:"error"` 外壳
            let msg = quota_exhausted_message(lang, *q);
            let body = match aidog_db::models::Protocol::from_db_str(&log.source_protocol) {
                aidog_db::models::Protocol::Anthropic => serde_json::json!({
                    "type": "error",
                    "error": { "type": "quota_exhausted", "message": msg }
                })
                .to_string(),
                _ => serde_json::json!({
                    "error": { "type": "quota_exhausted", "message": msg }
                })
                .to_string(),
            };
            log.response_body = body.clone();
            log.user_response_body = body.clone();
            log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
            log.status_code = 402;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(state, log, log_settings).await;
            let mut r = (
                StatusCode::PAYMENT_REQUIRED,
                [(axum::http::header::CONTENT_TYPE, "application/json")],
                body,
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
        RouteFailReason::RateLimit => {
            // 平台限频超限（extra.rate_limits）/ 上游限频冷却，无可用平台（含混合原因）：429 + blocked_reason='rate_limit'。
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            (
                StatusCode::TOO_MANY_REQUESTS,
                format!("{}: {err_str}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        RouteFailReason::QuotaWindowExhausted => {
            // 额度窗口耗尽（extra.quota_windows 执行，2026-11-16）：429 + Retry-After（锚点为
            // 路由快照里记的命中窗口结束时刻，add_retry_after 读取）。
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            (
                StatusCode::TOO_MANY_REQUESTS,
                format!("{}: {err_str}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        RouteFailReason::SlotDisabled => {
            // 命中槽位被关闭（extra.disabled_slots）导致整组无候选：503 + blocked_reason='slot_disabled'。
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            (
                StatusCode::SERVICE_UNAVAILABLE,
                format!("{}: {err_str}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        RouteFailReason::UnknownProtocol => {
            // 整组候选皆未知协议（票 06）：DB 数据错误而非客户端错误或暂时不可用 → 500（用户裁决 2026-11-14，原 503），
            // est_cost 0 不计价（billing.rs 对 "unknown" 同 passthrough 先例短路）。
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            (
                StatusCode::INTERNAL_SERVER_ERROR,
                format!("{}: {err_str}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        RouteFailReason::ClientNotAllowed | RouteFailReason::ClientNotAllowedMixed => {
            // 客户端白名单：全部候选被拦 → 403 + client_not_allowed；与其他排除原因并存 → 503 + client_not_allowed_mixed。
            log.blocked_reason = err.blocked_reason();
            let (status, msg) = if matches!(err, RouteFailReason::ClientNotAllowed) {
                (StatusCode::FORBIDDEN, "client not allowed: no platform in this group accepts this client")
            } else {
                (StatusCode::SERVICE_UNAVAILABLE, "no available platform: some blocked by client whitelist, others unavailable")
            };
            log.response_body = format!("route error: {msg}");
            (status, format!("{}: {msg}", i18n::t(lang, ErrorKey::Route)))
        }
        RouteFailReason::NoPlatformFor(
            NoPlatformKind::Embedding
            | NoPlatformKind::Rerank
            | NoPlatformKind::Audio
            | NoPlatformKind::Image,
        ) => {
            // 分组无可用向量化/重排序/音频/生图平台（槽位全空 / 无 OpenAI 系 endpoint）：该端点对此分组不存在 → 404（用户裁决 2026-11-14，原 503）。
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            let msg = if matches!(err, RouteFailReason::NoPlatformFor(NoPlatformKind::Image)) {
                i18n::t(lang, ErrorKey::NoImagePlatform).to_string()
            } else {
                err_str.clone()
            };
            (
                StatusCode::NOT_FOUND,
                format!("{}: {msg}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        RouteFailReason::DirectModelUnavailable => {
            // 声明直通模型的平台全不可用（直接模型转发）：DB 数据条件而非客户端错误 → 503。
            log.blocked_reason = err.blocked_reason();
            log.response_body = format!("route error: {err_str}");
            (
                StatusCode::SERVICE_UNAVAILABLE,
                format!("{}: {err_str}", i18n::t(lang, ErrorKey::Route)),
            )
        }
        other => {
            log.blocked_reason = other.blocked_reason();
            let msg = kind_route_error_message(other);
            log.response_body = msg.clone();
            (
                route_fallback_status(other),
                format!("{}: {}", i18n::t(lang, ErrorKey::Route), msg),
            )
        }
    };
    log.status_code = status.as_u16() as i32;
    log.duration_ms = start.elapsed().as_millis() as i32;
    upsert_log(state, log, log_settings).await;
    let mut r = (status, client_msg).into_response();
    add_retry_after(&mut r, log);
    inject_trace_header(&mut r);
    r
}

/// 决策响应（2xx）处理：取 `usage.cost` 计费（R14）→ 删非官方顶层字段（R12）→ 回客户端。
/// 返回 (发给客户端的 body 字节, 上游 usage.cost)。非 JSON body 原样返回（cost=None）。
fn process_decision_response(body: &[u8]) -> (Vec<u8>, Option<f64>) {
    let Ok(mut v) = serde_json::from_slice::<Value>(body) else {
        // 非 JSON（上游非标准但有内容）：原样返回，不计费（R12 仅约束 JSON 官方格式）
        return (body.to_vec(), None);
    };
    let cost = v
        .get("usage")
        .and_then(|u| u.get("cost"))
        .and_then(|c| c.as_f64());
    if let Some(obj) = v.as_object_mut() {
        obj.shift_remove("id");
        obj.shift_remove("provider");
    }
    if let Some(usage) = v.get_mut("usage").and_then(|u| u.as_object_mut()) {
        usage.shift_remove("cost");
    }
    match serde_json::to_vec(&v) {
        Ok(bytes) => (bytes, cost),
        Err(_) => (body.to_vec(), cost),
    }
}

/// 决策请求主入口（handler.rs 在 count_tokens 分支后调用）。
pub(crate) async fn handle_decision(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    group: &Group,
    bytes: &[u8],
    ctx: super::call_scope::ReqCtx<'_>,
) -> Response {
    let super::call_scope::ReqCtx { log_settings, start, lang, client } = ctx;
    log.source_protocol = "typesafe".to_string();
    log.target_protocol = "typesafe".to_string();
    log.is_stream = false;

    // ── 解析请求 body（取 model 供路由 / 映射）──
    let req_value: Value = match serde_json::from_slice(bytes) {
        Ok(v) => v,
        Err(e) => {
            log.response_body = format!("parse request json error: {e}");
            log.status_code = 400;
            log.done = true;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(state, log, log_settings).await;
            let mut r = (
                StatusCode::BAD_REQUEST,
                format!("{}: {e}", i18n::t(lang, ErrorKey::ParseJson)),
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };
    let requested_model = req_value
        .get("model")
        .and_then(|m| m.as_str())
        .unwrap_or("")
        .to_string();
    log.model = requested_model.clone();

    // ── 路由选候选（复用过滤 / 冷却 / 熔断；Decision 类型过滤见 candidates.rs）──
    // 限频：`rate_body: None` = 只被路由层限频筛选只读判定，不占并发 / RPM / TPM 名额
    // （有意豁免，2026-11-13 拍板；全貌与复活条件见 candidates.rs `ScheduleCtx::rate_body`）。
    let sched_settings = aidog_db::get_scheduling_settings(&state.db).await;
    let sched_ctx = ScheduleCtx {
        scheduler: &state.scheduler,
        sticky: &state.sticky,
        settings: &sched_settings,
        sticky_key: Some(format!("{}|decision", group.group_key)),
        rate_body: None,
    };
    let candidate_set = match select_candidates_gated(
        &state.db,
        group,
        &requested_model,
        Some(&sched_ctx),
        RequestKind::Decision,
        client.clone(),
        None,
    )
    .await
    {
        Ok(c) => {
            log.routing = Some(c.routing.clone());
            c
        }
        Err(e) => {
            log.routing = Some(e.routing.clone());
            tracing::warn!(group = %group.name, error = %e, "decision route failed");
            return route_fail_response(state, log, log_settings, &e.reason, start, lang).await;
        }
    };
    let candidates = candidate_set.candidates;

    // ── 尝试编排：与聊天共用 AttemptLoop（逐次重排 + 按类排除 + 最大尝试次数）──
    let attempt_loop = super::attempt_plan::AttemptLoop::new(group.max_retries, RequestKind::Decision, &requested_model, client, candidate_set.inputs.clone(), candidates);
    let mut attempts: Vec<ProxyAttempt> = Vec::new();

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

    attempt_loop
        .run(
            state,
            group,
            &sched_ctx,
            super::attempt_plan::ScopeEnv {
                sched_settings: &sched_settings,
                proxy_client: &proxy_client,
                req_timeout,
                conn_timeout,
                start,
                log_settings,
                lang,
            },
            log,
            &mut attempts,
            DecisionSender {
                req_value: &req_value,
                requested_model: &requested_model,
            },
        )
        .await
}

/// 决策请求的「发一次」（票 299 Q2-1 A）：装配由 [`AttemptLoop::run`] 统一做；决策不占限频
/// 名额、不过额度窗口（gates 豁免表）。
struct DecisionSender<'a> {
    req_value: &'a Value,
    requested_model: &'a str,
}

impl super::attempt_plan::AttemptSender for DecisionSender<'_> {
    async fn send_once(
        &mut self,
        scope: &super::call_scope::CallScope<'_>,
        log: &mut ProxyLog,
        attempts: &mut Vec<ProxyAttempt>,
        _rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
    ) -> AttemptOutcome {
        decision_attempt(scope, log, attempts, self.req_value, self.requested_model, &mut false).await
    }
}

/// 阶段 fn：单候选 decision 尝试（endpoint 选择 → 建请求 → 发送 → 非 2xx 沿用
/// handle_non_success → 2xx 记账终态）。Next=换候选 continue；Respond=结束循环返回客户端。
async fn decision_attempt(
    scope: &super::call_scope::CallScope<'_>,
    log: &mut ProxyLog,
    attempts: &mut Vec<ProxyAttempt>,
    req_value: &Value,
    requested_model: &str,
    switched: &mut bool,
) -> AttemptOutcome {
    let (route, log_settings, group) = (scope.route, scope.log_settings, scope.group);
    let (start, attempt_start, attempt_ts) = (scope.start, scope.attempt_start, scope.attempt_ts);
    let (is_last_candidate, has_next_model) = (scope.is_last_candidate, scope.has_next_model);
    // endpoint 选择（R9）：typesafe 优先，否则 OpenAI 系；都没有回退平台主 base_url。
    // supported_protocols 约束（4dbbc7c4 同族）：模型支持子集内硬序，无数据（None→空集）全回落。
    let supported = aidog_db::model_supported_protocols(
        &route.platform.platform_type.wire_str(),
        &route.target_model,
    );
    let ep = select_endpoint_for_decision_model(&route.platform.endpoints, supported.as_deref().unwrap_or(&[]));
    let base_url = ep
        .map(|e| e.base_url.clone())
        .unwrap_or_else(|| route.platform.base_url.clone());
    // R10：URL = endpoint base_url（含 /v1）+ /systemone，禁额外拼接。
    let url = join_upstream_path(&base_url, &adapter::decision_api_path());

    // R8：模型改写已由 router 完成（jev 槽位 / available_models 推导），此处仅写入 body。
    let actual_model = route.target_model.clone();
    let mut upstream_body = req_value.clone();
    if let Some(obj) = upstream_body.as_object_mut() {
        obj.insert("model".to_string(), Value::String(actual_model.clone()));
    }
    let upstream_body_str = serde_json::to_string(&upstream_body).unwrap_or_default();

    log.platform_id = route.platform.id;
    log.actual_model = actual_model.clone();
    log.upstream_request_url = url.clone();
    log.upstream_request_headers = r#"{"authorization":"[REDACTED]","content-type":"application/json"}"#.to_string();
    log.upstream_request_body = if log_settings.log_upstream_request {
        upstream_body_str.clone()
    } else {
        String::new()
    };

    let client = scope.build_client().await;
    let rb = client
        .post(&url)
        .header("Content-Type", "application/json")
        .header("Authorization", format!("Bearer {}", route.platform.api_key))
        .body(upstream_body_str.clone());
    tracing::info!(group = %group.name, platform = %route.platform.name, model = %actual_model, url = %url, "decision upstream request");

    let resp = match rb.send().await {
        Ok(r) => r,
        // transport 错误：judge(Transport) + apply 记账（connect 计熔断 + 降权，其余仅降权）。
        Err(e) => return scope.transport_failed(log, attempts, &e, &url).await,
    };

    let status = resp.status();
    log.upstream_status_code = status.as_u16() as i32;
    log.upstream_response_headers =
        upstream_headers_json_for_log(resp.headers(), log_settings.log_upstream_request);

    // R13：非 2xx 沿用 handle_non_success（429 冷却 / 5xx·529 换平台计熔断 / 401 auth 冷却 / 400·422 直返）。
    if !status.is_success() {
        match handle_non_success(
            resp,
            status,
            scope.state,
            log,
            attempts,
            route,
            group,
            &scope.breaker_th,
            NonSuccessCtx {
                url: &url,
                start,
                attempt_start,
                attempt_ts,
                is_last_candidate,
                log_settings,
                requested_model,
                has_next_model,
                switched,
                ttfb_ms: None,
                candidate_total: scope.candidate_total,
                image: false,
                adapter_wire: None,
            },
        )
        .await
        {
            AttemptOutcome::Respond(r) => return AttemptOutcome::Respond(r),
            AttemptOutcome::Next { .. } => return AttemptOutcome::Next { connect_failed: false },
        }
    }

    // ── 2xx：非流式。取 usage.cost 计费（R14）→ 剥字段（R12）→ 成功记账 → 终态。──
    let body = resp.bytes().await.unwrap_or_default();
    let (client_body, upstream_cost) = process_decision_response(&body);
    let body_str = String::from_utf8_lossy(&body).to_string();

    // 成功记账（CallScope 统一：延迟 EMA + last_error 清空 + auto_disabled 恢复 + attempt 留痕，
    // 对齐 forward.rs commit_2xx_success）。
    scope.succeeded(attempts, status.as_u16()).await;

    // token 记账：usage.input_tokens / output_tokens（Anthropic 同名字段，extract_usage 已认）。
    let (input, output, cache, cache_write, cache_write_1h, tool_counts) = extract_usage(&body_str);
    log.input_tokens = input;
    log.output_tokens = output;
    log.cache_tokens = cache;
    log.cache_write_tokens = cache_write;
    log.cache_write_1h_tokens = cache_write_1h;
    log.tool_call_counts = tool_counts;
    // R14：上游显式 cost 直接采用（est_cost != 0 时 process_upsert 跳过 registry 价回落；
    // 无 cost 则留 0，由 process_upsert 按 registry 价 × tokens 计算，高峰倍率链照常生效）。
    if let Some(cost) = upstream_cost {
        // 有意规则（用户 2026-10-01 确认）：不信任上游 `usage.cost: 0`。cost=0 落到这里后由
        // log.rs 的 est_cost==0 回落条件按 registry 价重算：registry 标 `price.free: true`
        // → 0；input/output 全 0 但未标 free 视同未定价 → PriceSyncSettings 默认价。
        log.est_cost = cost;
    }

    let client_str = String::from_utf8_lossy(&client_body).to_string();
    log.status_code = status.as_u16() as i32;
    log.done = true;
    log.response_body = body_str;
    log.user_response_body = client_str;
    log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
    log.duration_ms = start.elapsed().as_millis() as i32;
    log.retry_count = aidog_db::models::retry_count_of(attempts);
    log.attempts = std::mem::take(attempts);
    upsert_log(scope.state, log, log_settings).await;
    let mut response = (
        StatusCode::OK,
        [(axum::http::header::CONTENT_TYPE, "application/json")],
        client_body,
    )
        .into_response();
    inject_trace_header(&mut response);
    AttemptOutcome::Respond(response)
}

#[cfg(test)]
#[path = "test_decision.rs"]
mod test_decision;
