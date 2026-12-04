use super::*;

/// 主代理处理函数 — 渐进式日志：每个阶段即时 upsert，用 request_id 串联
pub async fn handle_proxy(state: AxumState<Arc<ProxyState>>, req: Request) -> Response {
    // 更新排空（票 magpie-05）：确认安装后拒新请求；管理接口 / 健康端点不经此处不受影响。
    // CONNECT 升级握手不包流式 guard（见 drain::track_response 注释）。
    let guard = match admit() {
        Some(g) => g,
        None => {
            return (
                StatusCode::SERVICE_UNAVAILABLE,
                Json(serde_json::json!({
                    "error": { "type": "updating", "message": "kernel is updating, retry after restart" }
                })),
            )
                .into_response();
        }
    };
    // 每请求生成 trace id（复用为 ProxyLog 主键）, 建 span → 该请求生命周期内所有日志
    // 自动携带 req{id=xxxxxxxx} 前缀（含 mock/passthrough 子调用, fmt 默认渲染当前 span）。
    let request_id = uuid::Uuid::new_v4().simple().to_string();
    // 同时挂 6-[0-9a-z] trace_id（base36(request_id 前 8 hex 截 31 bit)，可 grep 直达日志行）
    // 与完整 32-hex request_id（= proxy_log.id 主键，可从任一子日志行串回 proxy_log）。
    // 该请求生命周期内所有子 tracing 行自动携带两者。
    let trace_id = crate::logging::trace_id_from_request_id(&request_id);
    let span = tracing::info_span!("req", trace_id = %trace_id, request_id = %request_id);
    let response = handle_proxy_inner(state, req, request_id)
        .instrument(span)
        .await;
    track_response(response, guard)
}

/// 请求级中断兜底 guard：客户端断连 / 请求 future 被 axum drop（任一 .await 未完成返回）时，
/// 把仍卡在 status_code=0 的 proxy_log 行补写为终态 499（client closed request）。
/// 正常返回任意 Response（成功 / 各类错误 / 流式 200 占位）即视为「已交接」→ `disarm()` 解除，
/// 不触发兜底（流式终态由 StreamLogGuard 接管，非流式终态已在 DB 内非 0）。
/// Drop 内不可 await → tokio::spawn fire-and-forget 落库（与 StreamLogGuard 同款）。
struct RequestLogGuard {
    state: Arc<ProxyState>,
    id: String,
    start: std::time::Instant,
    armed: bool,
}

impl RequestLogGuard {
    fn disarm(&mut self) {
        self.armed = false;
    }
}

impl Drop for RequestLogGuard {
    fn drop(&mut self) {
        if !self.armed {
            return;
        }
        // 499 = client closed request（nginx 约定语义）：请求未达任何服务端终态即被中断。
        // finalize_incomplete_proxy_log 的 WHERE status_code=0 谓词保证仅翻卡死行，幂等安全。
        let state = self.state.clone();
        let id = self.id.clone();
        let duration_ms = self.start.elapsed().as_millis() as i32;
        // Drop 发生在 req span 仍 enter 状态（future drop 时 span 未 exit）→ spawn_traced
        // 在父线程读栈拿到 parent trace_id → 包 info_span 让子任务内 thread-local 栈正确。
        // 保留 Handle::try_current 守卫：Drop 路径可能在 runtime teardown 后触发（罕见），
        // 守卫避免无 runtime 时 spawn 静默丢失；spawn_traced 内 tokio::spawn 与 handle.spawn
        // 在 runtime 上下文内等价（tokio::spawn 即 Handle::current().spawn）。
        if let Ok(handle) = tokio::runtime::Handle::try_current() {
            use tracing::Instrument;
            let parent =
                crate::logging::current_trace_id().unwrap_or_else(crate::logging::gen_trace_id);
            let child = crate::logging::gen_child_id(&parent);
            let span = tracing::info_span!("spawn", name = %"reqlog_guard", trace_id = %child);
            handle.spawn(async move {
                if let Err(e) =
                    aidog_logs::finalize_incomplete_proxy_log(&state.db, &id, 499, duration_ms).await
                {
                    tracing::warn!(error = %e, id = %id, "finalize incomplete proxy log failed");
                }
            }.instrument(span));
        }
    }
}

async fn handle_proxy_inner(
    state: AxumState<Arc<ProxyState>>,
    req: Request,
    request_id: String,
) -> Response {
    // P1 CONNECT 隧道早期分流：authority-form URI（`host:port`）走 CONNECT handler，
    // 不破现有 /proxy AI 协议 path 路由。fallback 命中 CONNECT 时 request_id 已生成，
    // 直接复用；CONNECT handler 内部自管日志（upsert_connect_log，独立路径）。
    //
    // ponytail: CONNECT 分流前置于 guard + handle_proxy_core —— CONNECT 走独立日志路径
    // （upsert_connect_log），不经 RequestLogGuard 499 兜底（CONNECT 自管 spawn 内终态）。
    // 分流从 handle_proxy_core 顶部移到此处的关键原因：打破 handle_proxy_core ↔ handle_connect
    // 互递归（ST5 明文路径在 connect.rs::handle_connect spawn 内调 handle_proxy_core，若分流
    // 仍在 core 内则递归类型无法证 Send，tokio::spawn 拒绝）。
    if req.method() == axum::http::Method::CONNECT {
        // P2-D：复用 handle_proxy 已生成的 request_id（已挂 req span），传入 handle_connect
        // 使 CONNECT 子日志行串回 proxy_log.id（与 AI 路径同款 span 对齐）。
        return super::connect::handle_connect(state, req, request_id).await;
    }

    // WS 透传（ADR 0008 票 03）：GET + Upgrade: websocket 走独立处理（连接级字节泵，
    // 不进 RequestLogGuard 的 HTTP 请求生命周期——终态在 on_upgrade 收尾自管落库）。
    if super::ws::is_ws_upgrade(req.method(), req.headers()) {
        return super::ws::handle_ws_passthrough(state.0.clone(), req, request_id).await;
    }

    // 中断兜底 guard：core 未正常返回（客户端断连致 future drop）时 Drop 补写终态 499。
    let mut guard = RequestLogGuard {
        state: state.0.clone(),
        id: request_id.clone(),
        start: std::time::Instant::now(),
        armed: true,
    };
    let resp = handle_proxy_core(state, req, request_id, None).await;
    // 已正常返回 Response（含流式占位）→ 解除兜底：非流式终态已在 DB 非 0，流式由 StreamLogGuard 接管。
    guard.disarm();
    resp
}

pub(crate) async fn handle_proxy_core(
    AxumState(state): AxumState<Arc<ProxyState>>,
    mut req: Request,
    request_id: String,
    bound_group: Option<Group>,
) -> Response {
    let start = std::time::Instant::now();
    let created_at = aidog_db::now();

    // Load log settings once per request（从 ProxyState 缓存借，零 DB / serde 反序列化）
    let log_settings = state.settings_cache.read().await.log_settings.clone();

    // ── 初始化日志条目 ──（后续逐字段填充；非零默认值仅 id/created_at/updated_at）
    let (request_class, agent_type) = super::client_detect::claude_hint_headers(req.headers());
    let hints_ext = super::client_detect::claude_hint_ext(req.headers());
    let mut log = ProxyLog {
        id: request_id,
        created_at,
        updated_at: created_at,
        // 活请求头直读（不经落库后的 request_headers），不受 log_user_request 开关影响。
        client: super::client_detect::detect_client(req.headers()),
        user_agent: super::client_detect::raw_user_agent(req.headers()),
        request_class,
        agent_type,
        ..Default::default()
    };
    hints_ext.apply(&mut log);

    // ── 读取当前语言（用于错误消息翻译；从 ProxyState 缓存借） ──
    let lang = state.settings_cache.read().await.lang;

    // ── 分组密钥候选（ADR 0009）：透传平台声明的自定义通道 + 默认通道，consume 请求前取出 ──
    let custom_key_channels = load_custom_key_channels(&state.db).await;
    let custom_key_headers = custom_key_header_names(&custom_key_channels);
    let key_cands = key_candidates(req.headers(), req.uri().query(), &custom_key_channels);
    // X-Aidog-Group 显式选组（网关模式下优先于 token；MITM 隧道请求在 serve_plaintext 已剥头，
    // 故不会覆盖 CONNECT 绑定）；头本身入口即剥，不转发上游。
    let group_hint = super::endpoint::group_hint(req.headers());

    // ── 捕获请求头（自定义密钥通道头同敏感头脱敏）──
    log.request_headers = capture_request_headers(req.headers(), &custom_key_headers);
    let path = req.uri().path().to_string();
    tracing::info!(method = %req.method(), path = %path, "http request");

    // ── Claude Code 连接预热探测分流（必须在读 body / 首次 upsert_log 之前）──
    // 客户端启动对 base_url 发 `HEAD /api/hello`（base_url 带 /proxy 前缀 → `/proxy/api/hello`），
    // 无 Authorization → 走 resolve_group 必 404。
    // 新需求：探测也进入「请求记录」页（request_log 表），kind=test；仍不碰上游、不解析 body。
    if is_hello_endpoint(&path) {
        log.source_protocol = "test".into();
        log.request_url =
            build_url_from_host(req.headers(), req.uri()).unwrap_or_else(|| req.uri().to_string());
        log.status_code = 200;
        log.upstream_status_code = 200;
        log.user_response_headers = r#"{"content-type":"application/json"}"#.into();
        log.user_response_body = r#"{"service":"aidog","ok":true}"#.into();
        log.response_body = log.user_response_body.clone();
        log.done = true;
        log.duration_ms = start.elapsed().as_millis() as i32;
        // 探测落请求记录（request_log，独立于 proxy_log）；写失败只告警，不影响探测应答。
        if let Err(e) = aidog_logs::upsert_request_log(&state.db, log.clone()).await {
            tracing::warn!(error = %e, "hello probe: request_log 写入失败");
        }
        aidog_ctx::emit("proxy-log-updated", 0u64.into());
        return handle_root().await;
    }

    // ── 记录用户请求 URL（含 host 完整 url：scheme://host/path?query）──
    // origin-form URI（MITM 解密灌入 / reverse proxy）只有 path 段，须从 Host header 重构完整 url。
    // absolute-form（forward proxy `GET http://host/path`）req.uri() 本身含 scheme+host，build_url_from_host
    // 兼容（直接取 uri.scheme_str）；缺 Host header 时 fallback origin-form path-only 行为（不破坏旧日志）。
    // ?api_key=<group_key> 是鉴权通道（WS 客户端），query 值即凭证，落库前脱敏
    log.request_url = redact_api_key_query(
        &build_url_from_host(req.headers(), req.uri()).unwrap_or_else(|| req.uri().to_string()),
    );

    // ── 捕获原始请求量（用于 Claude Code 纯透传：未 redact 的真实 header / method / uri）──
    // 现有 log.request_headers 把 Authorization REDACT 了，不可用于透传，故在 into_parts 前取走原始量。
    // O3（perf-backend spec §2）：mem::take 移动而非 clone，省一次 HeaderMap 深拷贝。
    let orig_method = std::mem::take(req.method_mut());
    let orig_uri = std::mem::take(req.uri_mut());
    let mut orig_headers = std::mem::take(req.headers_mut());
    orig_headers.remove(super::endpoint::GROUP_HEADER);

    // ── 读取请求体 ──
    // 图片编辑（票 05）：官方单文件 <50MB，10MB 缺省装不下多参考图；放宽到 64MB
    //（官方 16 张 ×50MB 的理论上限不照收，防内存放大；超限走下方读体失败 400 路径）。
    let body_cap = if is_image_edit_endpoint(&path) { 64 * 1024 * 1024 } else { 10 * 1024 * 1024 };
    let (_parts, body) = req.into_parts();
    let bytes = match axum::body::to_bytes(body, body_cap).await {
        Ok(b) => b,
        Err(e) => {
            log.response_body = format!("read body error: {e}");
            log.status_code = 400;
            log.done = true;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(&state, &log, &log_settings).await;
            let mut r = (
                StatusCode::BAD_REQUEST,
                format!("{}: {e}", i18n::t(lang, ErrorKey::ReadBody)),
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };
    // OOM 止血：request_body 仅在 log_user_request 开启时克隆到 String（默认关 → 省一次全量拷贝）。
    // model 提取走下方 serde_json::from_slice(&bytes) 借用，不依赖此 String。
    log.request_body = if log_settings.log_user_request {
        String::from_utf8_lossy(&bytes).to_string()
    } else {
        String::new()
    };
    tracing::debug!(method = %orig_method, path = %path, body = %super::log_util::log_body_preview(&log.request_body), "inbound request body");

    // ── 单次解析 request body：提取 model + 缓存完整 JSON ──
    // ponytail: 最佳情况下只解析一次，但如果 JSON 无效，早期错误路径跳过完整解析
    let (raw_model, req_value_opt) = serde_json::from_slice::<Value>(&bytes)
        .ok()
        .map(|v| {
            let model = v
                .get("model")
                .and_then(|m| m.as_str())
                .map(String::from)
                .unwrap_or_default();
            (model, Some(v))
        })
        .unwrap_or_else(|| (String::new(), None));
    log.model = raw_model.clone();
    // 会话归组键（票 08）：与 log_user_request 开关无关——session_key 是元数据（如 model），
    // 从单次解析的 JSON + 原始 headers 派生。
    log.session_key = super::log::derive_session_key(req_value_opt.as_ref(), &orig_headers);

    // 带服务端网页工具的请求可能被网关代执行（不写代理日志，ADR 0012）：行在确定转发前不落库，
    // 转发 / 失败路径各自的 upsert 照常建行。
    let defer_log = super::web_takeover::has_web_server_tool(req_value_opt.as_ref());
    // Upsert #1: request received
    if !defer_log {
        upsert_log(&state, &log, &log_settings).await;
    }

    // ── 模型列表端点分流（必须在 resolve_group 之前）──
    // GET /v1/models | /models 永不 404：tokenless / 错 token 的模型发现探测此前在 resolve_group
    // 阶段就 404（晚于旧分流位置），故分流前置于 group 解析之前彻底消除 404 根因。不 relay 上游。
    // token 在这里只用来挑清单（认得出就报该分组真配的模型，认不出就报默认清单），不做准入。
    if orig_method == axum::http::Method::GET && is_models_endpoint(&path) {
        // 例外：透传分组（ADR 0008）原样转发上游，客户端拿上游真实模型列表。
        let group = match (&bound_group, &group_hint) {
            (Some(g), None) => Some((g.clone(), None)),
            _ => resolve_group(&state.db, &key_cands, group_hint.as_deref()).await,
        };
        // 探测端点不受客户端白名单约束（定组前、无 UA 语义），故 ClientGate::Off。
        if let Some((g, matched_key)) = group
            && let Ok(Some((platform, _))) = super::passthrough::passthrough_first_candidate(
                &state.db,
                &g,
                "",
                ClientGate::Off,
            )
            .await
        {
            log.group_key = g.group_key;
            return super::passthrough::handle_passthrough_platform(
                &state,
                &mut log,
                &log_settings,
                orig_method,
                orig_uri,
                orig_headers,
                bytes,
                &platform,
                matched_key.as_ref(),
                &custom_key_headers,
                start,
                lang,
            )
            .await;
        }
        return handle_models_list(&state, &mut log, &log_settings, &path, &key_cands, group_hint.as_deref(), start)
        .await;
    }

    // ── 查找分组 ──
    // CONNECT 层绑定的 group 优先（spec cc-sub-mitm D2）：MITM 明文请求的 Authorization 是
    // 订阅 OAuth Bearer（resolve_group 必落空），归属由隧道绑定注入；绑定仅出现在 AI API
    // 端点请求（serve_plaintext 归属注入门），非 API 流量仍走下方 resolve_group → fallback。
    let (group, matched_key) = match bound_group.filter(|_| group_hint.is_none()) {
        Some(g) => (g, None),
        None => {
            match resolve_group(&state.db, &key_cands, group_hint.as_deref()).await {
                Some((g, c)) => (g, c),
                None => {
                    // fallback 直通判定：MITM 解密的非 API 流量（Host ≠ 代理自身监听 host）
                    // 直通原 host 透明转发，落虚拟「未匹配」桶统计（不计费）。
                    // API 流量（错 token / 无 token 直连代理自身）仍 404，不旁路。
                    let host_header = orig_headers
                        .get(axum::http::header::HOST)
                        .and_then(|v| v.to_str().ok())
                        .unwrap_or("");
                    if should_fallback_passthrough(host_header, state.listen_addr.get().copied()) {
                        tracing::info!(host = %host_header, path = %path, "no matching group → fallback passthrough to orig host");
                        return forward_passthrough_to_orig_host(
                            &state,
                            &mut log,
                            &log_settings,
                            orig_method,
                            orig_uri,
                            orig_headers,
                            bytes,
                            start,
                            lang,
                        )
                        .await;
                    }
                    // 未匹配分组：没发生上游请求，回给客户端的内容记用户侧两列（上游侧留空），
                    // 这样「记录用户请求」开着就能看到完整的请求与 404 回应。
                    let body = match key_cands.first() {
                        // 候选值是凭证，回显/落库前脱敏（同 request_headers 的 REDACT 口径）
                        Some(c) => format!(
                            "no matching group for token '{}' or path '{}'",
                            redact_key(&c.key),
                            path
                        ),
                        None => i18n::t(lang, ErrorKey::NoMatchingGroup).to_string(),
                    };
                    log.user_response_headers =
                        r#"{"content-type":"text/plain; charset=utf-8"}"#.into();
                    log.user_response_body = body.clone();
                    log.status_code = 404;
                    log.done = true;
                    log.duration_ms = start.elapsed().as_millis() as i32;
                    upsert_log(&state, &log, &log_settings).await;
                    let mut r = (StatusCode::NOT_FOUND, body).into_response();
                    inject_trace_header(&mut r);
                    return r;
                }
            }
        }
    };

    // 自定义密钥通道头装的是分组密钥（ADR 0009 决策 4），后续任何转发都不得带给上游；
    // 透传平台的原位替换只用 matched_key，不再需要原头。
    for name in &custom_key_headers {
        orig_headers.remove(name.as_str());
    }

    // Upsert #2: group resolved
    log.group_key = group.group_key.clone();
    // Auto-detect source_protocol from request path (group no longer restricts inbound protocol)
    let source_protocol = detect_source_protocol(&path);
    log.source_protocol = source_protocol.wire_str();
    tracing::info!(group = %group.name, source_protocol = %log.source_protocol, model = %log.model, "group resolved");
    if !defer_log {
        upsert_log(&state, &log, &log_settings).await;
    }
    // 入站客户端识别（只看 UA）：此后所有选平台转发的路径共用同一闸门（客户端白名单）。
    let client_gate = ClientGate::On(super::client_detect::client_probe(&orig_headers));

    // ── 透传平台（ADR 0008）认领协议子端点：下方各分流按协议处理、不认识透传平台 ──
    // 生图 / 编辑（票 09）与 embeddings / rerank 同列：透传平台不识别协议，
    // 原样转发（model 不改写），不进 image 槽位分流。
    // 白名单拦下整组 → 直接 403/503，不得落回协议分支（那些分支各自有闸门，但此处先收口）。
    if is_responses_subendpoint(&path)
        || is_count_tokens_endpoint(&path)
        || is_decision_endpoint(&path)
        || is_embedding_endpoint(&path)
        || is_rerank_endpoint(&path)
        || is_image_endpoint(&path)
        || is_image_edit_endpoint(&path)
    {
        match super::passthrough::passthrough_first_candidate(&state.db, &group, &raw_model, client_gate.clone())
            .await
        {
            Ok(Some((platform, mut routing))) => {
                routing.eval_ms = Some(start.elapsed().as_millis() as i64);
                log.routing = Some(routing);
                return super::passthrough::handle_passthrough_platform(
                    &state,
                    &mut log,
                    &log_settings,
                    orig_method,
                    orig_uri,
                    orig_headers,
                    bytes,
                    &platform,
                    matched_key.as_ref(),
                    &custom_key_headers,
                    start,
                    lang,
                )
                .await;
            }
            Err(e) => {
                log.routing = Some(failed_routing(&e, start));
                return route_fail_response(&state, &mut log, &log_settings, &e.reason, start, lang).await;
            }
            Ok(None) => {}
        }
    }

    // ── Responses API 子端点分流（必须在 parse_incoming_request 之前）──
    // retrieve(GET /v1/responses/{id}) / cancel(POST .../{id}/cancel) / delete(DELETE .../{id})
    // / compact(POST /v1/responses/compact) / input_items(GET .../{id}/input_items)。
    // 这些是对某次 create 产生的上游 response 对象的操作，必须原样透传到上游 responses 平台
    // （body/path 不可经 chat 有损转换；GET/DELETE 空 body 进 chat parse 会 EOF 400）。
    // create（裸 /v1/responses，无尾段）不被拦，继续走下方 parse + same_protocol_passthrough（已 work）。
    if is_responses_subendpoint(&path) {
        return handle_responses_subendpoint(
            &state,
            &mut log,
            &log_settings,
            &group,
            &orig_method,
            &orig_headers,
            &bytes,
            &path,
            start,
            lang,
        )
        .await;
    }

    // ── Anthropic count_tokens 子端点分流（必须在 parse_incoming_request 之前）──
    // claude-cli 发实际对话前会 POST /v1/messages/count_tokens 预估 token 数。
    // 该 path 前缀匹配 /v1/messages，若不前置分流会被当普通 messages 转发，且出站
    // passthrough_api_path 写死 /v1/messages 吞掉 count_tokens 尾段 → 上游按 messages
    // 处理 count_tokens 形态 body 而崩溃（GLM 实测 500）。命中 → 透传优先 + 本地估算兜底。
    if is_count_tokens_endpoint(&path) {
        return handle_count_tokens(&state, &mut log, &log_settings, &group, &bytes, start, client_gate)
            .await;
    }

    // ── TypeSafe 决策请求分流（必须在 parse_incoming_request 之前）──
    // /v1/systemone 的 body 是 TypeSafe 官方格式（answers/usage），非任何 chat 协议，
    // 进 parse_incoming_request 必失败。决策请求原样转发仅改写 model（jev-decision-proxy §3.4），
    // 经 router 复用过滤 / 冷却 / 熔断（不照抄 responses.rs 绕过路由的做法）。
    if is_decision_endpoint(&path) {
        return handle_decision(
            &state,
            &mut log,
            &group,
            &bytes,
            super::call_scope::ReqCtx { log_settings: &log_settings, start, lang, client: client_gate },
        )
        .await;
    }

    // ── 向量化请求分流（必须在 parse_incoming_request 之前）──
    // /v1/embeddings 的 body 只有 input、没有 messages，进 parse_incoming_request 会本地 400。
    // 一律用平台 embedding 槽位模型，出站 /embeddings（aux_model.rs）。
    if is_embedding_endpoint(&path) {
        return super::aux_model::handle_aux_model(
            &super::aux_model::EMBEDDING,
            &state,
            &mut log,
            &group,
            &bytes,
            None,
            super::call_scope::ReqCtx { log_settings: &log_settings, start, lang, client: client_gate },
        )
        .await;
    }

    // ── 重排序请求分流（同上，body 为 query/documents，无 messages）──
    // 一律用平台 rerank 槽位模型，出站 /rerank（aux_model.rs）。
    if is_rerank_endpoint(&path) {
        return super::aux_model::handle_aux_model(
            &super::aux_model::RERANK,
            &state,
            &mut log,
            &group,
            &bytes,
            None,
            super::call_scope::ReqCtx { log_settings: &log_settings, start, lang, client: client_gate },
        )
        .await;
    }

    // ── 未实现的生图子端点：明确报不支持，不落聊天解析（那会报无关 messages/JSON 错误）──
    // /v1/images/variations（图变体）未实现：400 + blocked_reason 审计行。
    if is_image_variation_endpoint(&path) {
        log.blocked_by = "router".to_string();
        log.blocked_reason = "image_variations_unsupported".to_string();
        log.done = true;
        log.status_code = 400;
        let msg = i18n::t(lang, ErrorKey::ImageVariationsUnsupported).to_string();
        log.response_body = msg.clone();
        log.user_response_body = msg.clone();
        log.user_response_headers = r#"{"content-type":"text/plain"}"#.to_string();
        log.duration_ms = start.elapsed().as_millis() as i32;
        upsert_log(&state, &log, &log_settings).await;
        let mut r = (StatusCode::BAD_REQUEST, msg).into_response();
        inject_trace_header(&mut r);
        return r;
    }

    // ── 生图请求分流（生图-模型类型 票 04 / 05）──
    // /images/{generations,edits} 无 messages，进 parse_incoming_request 会本地 400。
    if is_image_endpoint(&path) || is_image_edit_endpoint(&path) {
        let spec = if is_image_edit_endpoint(&path) {
            &super::aux_model::IMAGE_EDITS
        } else {
            &super::aux_model::IMAGE
        };
        let ct = orig_headers
            .get(axum::http::header::CONTENT_TYPE)
            .and_then(|v| v.to_str().ok())
            .map(str::to_string);
        return super::aux_model::handle_aux_model(
            spec,
            &state,
            &mut log,
            &group,
            &bytes,
            ct.as_deref(),
            super::call_scope::ReqCtx { log_settings: &log_settings, start, lang, client: client_gate },
        )
        .await;
    }

    // ── 音频请求分流（issue #167，必须在 parse_incoming_request 之前）──
    // /v1/audio/{speech,transcriptions,translations}：模型名随请求直转（无专用槽），
    // 字符数 / 秒数经 SEARCH_UNITS_KEY 入计价链（speech 为 JSON 入站二进制出站，
    // transcriptions / translations 为 multipart 入站）。出站路径镜像入站端点名。
    if let Some(spec) = super::aux_model::audio_spec(&path) {
        let ct = orig_headers
            .get(axum::http::header::CONTENT_TYPE)
            .and_then(|v| v.to_str().ok())
            .map(|s| s.to_string());
        return super::aux_model::handle_aux_model(
            spec,
            &state,
            &mut log,
            &group,
            &bytes,
            ct.as_deref(),
            super::call_scope::ReqCtx { log_settings: &log_settings, start, lang, client: client_gate },
        )
        .await;
    }

    // ── 独立搜索/tools 端点分流（必须在 parse_incoming_request 之前）──
    // spec-独立搜索转发 语义 2：入站 path 精确命中某平台 tools_endpoints 声明 → 走独立转发
    // （tools.rs），不进聊天转发链。全库无声明 → is_tools_endpoint false，行为与现状一致
    //（语义 11 零回归）。
    if is_tools_endpoint(&path) {
        return handle_tools(
            &state,
            &mut log,
            &group,
            &bytes,
            &path,
            super::call_scope::ReqCtx { log_settings: &log_settings, start, lang, client: client_gate },
        )
            .await;
    }

    // ── 解析 ChatRequest（按入站协议解析） ──
    // ponytail: 复用上面已解析的 req_value_opt，避免重复 from_slice
    let parsed = match req_value_opt {
        Some(v) => adapter::parse_incoming_request(&source_protocol, &v, Some(&bytes))
            .map(|r| (v, r))
            .map_err(Some),
        None => Err(None),
    };
    // 解析失败（非 JSON / 不符合 path 推断的协议）：透传平台不依赖协议（ADR 0008），照样原样转发。
    if parsed.is_err() {
        match super::passthrough::passthrough_first_candidate(&state.db, &group, &raw_model, client_gate.clone())
            .await
        {
            Ok(Some((platform, mut routing))) => {
                routing.eval_ms = Some(start.elapsed().as_millis() as i64);
                log.routing = Some(routing);
                return super::passthrough::handle_passthrough_platform(
                    &state,
                    &mut log,
                    &log_settings,
                    orig_method,
                    orig_uri,
                    orig_headers,
                    bytes,
                    &platform,
                    matched_key.as_ref(),
                    &custom_key_headers,
                    start,
                    lang,
                )
                .await;
            }
            Err(e) => {
                log.routing = Some(failed_routing(&e, start));
                return route_fail_response(&state, &mut log, &log_settings, &e.reason, start, lang).await;
            }
            Ok(None) => {}
        }
    }
    let (req_value, mut chat_req) = match parsed {
        Ok(p) => p,
        Err(None) => {
            log.response_body = "parse request json error: invalid JSON".to_string();
            log.status_code = 400;
            log.done = true;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(&state, &log, &log_settings).await;
            let mut r = (
                StatusCode::BAD_REQUEST,
                format!("{}: {}", i18n::t(lang, ErrorKey::ParseJson), "invalid JSON"),
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
        Err(Some(e)) => {
            log.response_body = format!(
                "failed to parse request for protocol ({}): {e}",
                log.source_protocol
            );
            log.status_code = 400;
            log.done = true;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(&state, &log, &log_settings).await;
            let mut r = (
                StatusCode::BAD_REQUEST,
                i18n::t(lang, ErrorKey::ParseRequest),
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };

    let is_stream = chat_req.stream.unwrap_or(false);
    log.is_stream = is_stream;
    // gemini 入站的模型名在 URL path（`/v1beta/models/<model>:generateContent`）而非 body，
    // body 与 `from_gemini` 两处都取不到 → 路由拿到空模型名：模型映射不命中，且出站
    // `/v1beta/models/{model}:…` 的模型段为空。故 gemini 源从 path 兜底取模型（票 09）。
    let raw_model = if raw_model.is_empty() && matches!(source_protocol, Protocol::Gemini) {
        model_from_gemini_path(&path)
    } else {
        raw_model
    };
    let requested_model = if chat_req.model.is_empty() {
        raw_model
    } else {
        chat_req.model.clone()
    };
    log.model = requested_model.clone();
    // 路由按 `chat_req.model` 选候选（下方 select_candidates_gated），gemini 源此处仍为空，
    // 补齐后模型映射与出站 path 才拿得到模型名。其余协议 model 本就来自 body，此赋值等价空操作。
    if chat_req.model.is_empty() {
        chat_req.model = requested_model.clone();
    }

    // group 层命中的 inject/header_set 在此收集，路由后由 forward_attempt 写进上游请求头
    //（此处还没选定平台，谈不上"上游请求"）。
    let mut group_header_injects: Vec<(String, String)> = Vec::new();

    // ── 中间件入站规则（global/group 层，路由前）──
    // settings 读取 fail-open（异常 → Default 总开关 ON）；apply 内单条规则异常不阻断主链路。
    // 顺序：request_filter→sensitive_word→redaction→content_filter→dynamic_injection。
    {
        let mw_settings = state
            .settings_cache
            .read()
            .await
            .middleware_settings
            .clone();
        // request_headers 条件求值用 log.request_headers（已按 proxy_log 规则脱敏的
        // 请求头 JSON），规则可匹配 header 名/非敏感值，敏感头值脱敏（scheme 保留）不落明文。
        let outcome = state.middleware.apply_inbound(
            &mw_settings,
            &mut chat_req,
            Some(&group.group_key),
            Some(&log.request_headers),
            &mut group_header_injects,
        );
        match outcome {
            InboundOutcome::Blocked {
                blocked_by,
                blocked_reason,
            } => {
                return block_inbound(
                    &state,
                    log,
                    &log_settings,
                    lang,
                    blocked_by,
                    blocked_reason,
                    start,
                )
                .await;
            }
            // 观察模式命中（票 04）：请求照常转发、照常计费，只标审计列。
            InboundOutcome::Observed { blocked_by } => record_observed(&mut log, blocked_by),
            InboundOutcome::Continue => {}
        }
        // 成本预算闸门（票 06）：本自然月花费超预算 → 拒绝。无 budget_gate 规则时零查询。
        if let InboundOutcome::Blocked {
            blocked_by,
            blocked_reason,
        } = state
            .middleware
            .check_budget(
                &mw_settings,
                &state.db,
                &chat_req,
                // 路由还没发生 → 拿不到重映射后的上游模型名，只能用客户端请求名。
                // 口径说明见 aidog_middleware::budget 模块头。
                &chat_req.model,
                Some(&group.group_key),
                None,
                Some(&log.request_headers),
            )
            .await
        {
            return block_inbound(
                &state,
                log,
                &log_settings,
                lang,
                blocked_by,
                blocked_reason,
                start,
            )
            .await;
        }
    }

    // ── 路由选择有序候选平台列表（失败逐个重试）──
    // 调度上下文：scheduler(熔断+延迟+在途) / sticky(粘性绑定) / scheduling settings。
    let sched_settings = aidog_db::get_scheduling_settings(&state.db).await;
    // Sticky session 键：aidog 无 session_id 概念（见 design.md），用 group_key + 客户端稳定标识。
    // 稳定标识优先取 x-session-id / session_id header，缺省回退 user-agent；再缺省仅用 group_key。
    let sticky_key = Some(super::super::scheduling::sticky_session_key(
        &group.group_key,
        &orig_headers,
    ));
    let sched_ctx = ScheduleCtx {
        scheduler: &state.scheduler,
        sticky: &state.sticky,
        settings: &sched_settings,
        sticky_key,
        rate_body: Some(&req_value),
    };
    let candidate_set = match select_candidates_gated(
        &state.db,
        &group,
        &chat_req.model,
        Some(&sched_ctx),
        RequestKind::Chat,
        client_gate.clone(),
        // 插件平台候选仅非流式聊天放行（issue #267 per-request，按请求 wire 核验）；
        // 流式 / 其余类别保持 Unknown 拒绝。
        (!is_stream).then(|| source_protocol.clone()),
    )
    .await
    {
        Ok(c) => c,
        Err(e) => {
            log.routing = Some(failed_routing(&e, start));
            tracing::warn!(group = %group.name, model = %chat_req.model, error = %e, "route failed");
            // 整组所有候选被高峰禁用排除 → 落审计 proxy_log（blocked_by='router', blocked_reason='peak'）。
            // est_cost 保持 0（不计费）；status_code=503（照 route fail 现行错误响应，区别于 NoCandidate 的 400）。
            // 整组候选皆未知协议（票 06）→ 同样落审计（blocked_reason='unknown_protocol', 503）。
            // 聊天请求被请求类型维度整组剔除（组内只剩纯决策平台）→ 落审计 proxy_log
            //（blocked_by='router', blocked_reason='no_chat_platform', status_code=400，R7）。
            // 直通模型声明平台全不可用（直接模型转发）→ 同样落审计
            //（blocked_by='router', blocked_reason='direct_model_unavailable', 503）；
            // 全因额度窗口耗尽 → 429 + blocked_reason='quota_window_exhausted'（2026-11-17）。
            // 客户端白名单拦下候选（blocked_reason='client_not_allowed'）：全拦 403，与其他原因并存 503。
            // 放行集合保持聊天路径现状（issue #300 Q3-3 未拍板，审计字段口径不变），仅字面量改枚举 match。
            if matches!(
                e.reason,
                RouteFailReason::NoPlatformFor(NoPlatformKind::Chat)
                    | RouteFailReason::PeakDisabled
                    | RouteFailReason::RateLimit
                    | RouteFailReason::SlotDisabled
                    | RouteFailReason::QuotaExhausted(_)
                    | RouteFailReason::QuotaWindowExhausted
                    | RouteFailReason::UnknownProtocol
                    | RouteFailReason::DirectModelUnavailable
                    | RouteFailReason::ClientNotAllowed
                    | RouteFailReason::ClientNotAllowedMixed
            ) {
                return route_fail_response(&state, &mut log, &log_settings, &e.reason, start, lang).await;
            }
            let status = route_fallback_status(&e.reason);
            log.response_body = format!("route error: {}", e.reason);
            log.status_code = status.as_u16() as i32;
            log.done = true;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(&state, &log, &log_settings).await;
            let mut r = (
                status,
                format!("{}: {}", i18n::t(lang, ErrorKey::Route), e.reason),
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };

    // 票 01：路由决策快照随主记录落库（终态 upsert 前持续在 log 上，死站补记就地改写）。
    let mut routing = candidate_set.routing;
    routing.eval_ms = Some(start.elapsed().as_millis() as i64);
    log.routing = Some(routing);
    let candidates: Vec<RouteResult> = candidate_set.candidates;

    // ── Mock / ClaudeCode 透传：不参与重试（非目标），仅按首选候选终态处理。
    // 二者本地生成 / 1:1 relay，无候选切换语义；放在重试循环外避免 move-in-loop 与无意义重试。──
    {
        let first = &candidates[0];
        if matches!(first.platform.platform_type, Protocol::Mock) {
            log.actual_model = first.target_model.clone();
            log.platform_id = first.platform.id;
            log.target_protocol = format!("{:?}", first.platform.platform_type).to_lowercase();
            chat_req.model = first.target_model.clone();
            tracing::info!(platform = %first.platform.name, "mock platform intercept, generating local response");
            return handle_mock(
                state,
                log,
                &log_settings,
                &first.platform.extra,
                &chat_req,
                &req_value,
                &source_protocol,
                &requested_model,
                is_stream,
                start,
            )
            .await;
        }
        if matches!(first.platform.platform_type, Protocol::ClaudeCode) {
            log.platform_id = first.platform.id;
            tracing::info!(platform = %first.platform.name, base_url = %first.platform.base_url, "claude-code passthrough intercept (1:1 relay)");
            let base_url = first.platform.base_url.clone();
            return handle_passthrough(
                &state,
                &mut log,
                &log_settings,
                orig_method,
                orig_uri,
                orig_headers,
                bytes,
                &base_url,
                Some(&first.platform.extra),
                start,
                lang,
            )
            .await;
        }
        // ── Devin（Cognition）：stateful session API，接入走 handle_devin（不经 forward_attempt / wire 层）。
        // 重试循环外拦截（与 Mock / ClaudeCode 同层）：Devin 单 session 即终态，无候选切换语义。──
        if matches!(first.platform.platform_type, Protocol::Devin) {
            let platform = first.platform.clone();
            log.target_protocol = "devin".to_string();
            tracing::info!(platform = %platform.name, base_url = %platform.base_url, "devin session intercept (chat↔session)");
            return super::devin::handle_devin(
                state,
                log,
                &log_settings,
                &platform,
                &chat_req,
                &req_value,
                &source_protocol,
                &requested_model,
                is_stream,
                start,
                lang,
                &orig_headers,
            )
            .await;
        }
        // ── 透传平台（ADR 0008）：1:1 relay 到 base_url，仅认证头按平台配置重写。
        // 重试循环外拦截（与 Mock / ClaudeCode 同层）：候选已是透传平台时 wire 层无从转发。──
        if matches!(first.platform.platform_type, Protocol::Passthrough) {
            let platform = first.platform.clone();
            tracing::info!(platform = %platform.name, base_url = %platform.base_url, "passthrough platform intercept (1:1 relay + auth header injection)");
            return super::passthrough::handle_passthrough_platform(
                &state,
                &mut log,
                &log_settings,
                orig_method,
                orig_uri,
                orig_headers,
                bytes,
                &platform,
                matched_key.as_ref(),
                &custom_key_headers,
                start,
                lang,
            )
            .await;
        }
    }

    // ── 尝试编排（请求尝试-逐次重算）：每次上游调用前，按当前调度状态（熔断 / 降权 / 冷却 / 余额 /
    //   高峰禁用 / 路由模式）对未排除的「平台 + 模型」组合重排取第一。首次用上面已算好的排序；
    //   之后每次失败：服务类（401/402/403/429、服务 5xx、超时、连接失败）排除整个平台，
    //   模型类 / 未知类只排除该组合，失败组合本次请求内不再选。
    //   2xx → 成功；不可重试错误 / error_rule non-retryable → 立即回客户端；流式开始后不换。
    //   每次尝试均 record 进 attempts；最大尝试次数用尽或无组合可选 → 返回 503。
    let mut attempts: Vec<ProxyAttempt> = Vec::new();
    // 重排按客户端请求的模型名（forward 会把 chat_req.model 改写成上游目标模型）。
    let attempt_loop = attempt_plan::AttemptLoop::new(
        group.max_retries,
        RequestKind::Chat,
        &requested_model,
        client_gate.clone(),
        candidate_set.inputs.clone(),
        candidates,
    )
    .plugin_chat((!is_stream).then(|| source_protocol.clone()));

    // 网关代执行服务端网页工具：按本次尝试选中的平台判定，官方 Anthropic 原样转发（on_selected 钩子）。
    let web_tool = super::web_takeover::detect(&req_value).filter(|_| matches!(source_protocol, Protocol::Anthropic));
    // 非聊天公用的系统缺省超时（聊天「发一次」内部走「模型映射 > 分组 > 系统」链，不用这里的值）。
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
            &state,
            &group,
            &sched_ctx,
            attempt_plan::ScopeEnv {
                sched_settings: &sched_settings,
                proxy_client: &proxy_client,
                req_timeout,
                conn_timeout,
                start,
                log_settings: &log_settings,
                lang,
            },
            &mut log,
            &mut attempts,
            ChatSender {
                chat_req: &mut chat_req,
                req_value: &req_value,
                source_protocol: &source_protocol,
                requested_model: &requested_model,
                is_stream,
                orig_headers: &orig_headers,
                sched_settings: &sched_settings,
                group_header_injects: &group_header_injects,
                web_tool,
            },
        )
        .await
}

/// 聊天的「发一次」（票 299 Q2-1 A）：占位 / 额度闸门 / 记次 / 拼 `CallScope` 由
/// [`attempt_plan::AttemptLoop::run`] 统一装配；这里只做聊天专属三件事——
/// 选中后代答短路（Q2-4 A 钩子）、对选中组合发一次、成功名额持有到 body 结束（Q2-4 A 包装）。
/// 聊天三道 per-attempt 闸门（中间件 platform 拦截 / 成本预算 / 手动预算 402）留在
/// `forward_attempt_model` 组装链内（X-1 A，行为零变化）。
struct ChatSender<'a> {
    chat_req: &'a mut ChatRequest,
    req_value: &'a Value,
    source_protocol: &'a Protocol,
    requested_model: &'a str,
    is_stream: bool,
    orig_headers: &'a axum::http::HeaderMap,
    sched_settings: &'a super::models::SchedulingBreakerSettings,
    group_header_injects: &'a [(String, String)],
    web_tool: Option<super::web_takeover::WebTool>,
}

impl attempt_plan::AttemptSender for ChatSender<'_> {
    async fn send_once(
        &mut self,
        scope: &super::call_scope::CallScope<'_>,
        log: &mut ProxyLog,
        attempts: &mut Vec<ProxyAttempt>,
        rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
    ) -> AttemptOutcome {
        let mut switched = false;
        super::forward::forward_attempt_model(
            scope.state,
            log,
            attempts,
            scope.route.clone(),
            scope.candidate_total,
            scope.is_last_candidate,
            scope.attempt_start,
            scope.attempt_ts,
            scope.log_settings,
            scope.lang,
            scope.group,
            self.chat_req,
            self.req_value,
            self.source_protocol,
            self.requested_model,
            self.is_stream,
            self.orig_headers,
            self.sched_settings,
            scope.start,
            self.group_header_injects,
            scope.has_next_model,
            &mut switched,
            rate,
        )
        .await
    }

    async fn on_selected(
        &mut self,
        state: &Arc<ProxyState>,
        group: &Group,
        route: &RouteResult,
    ) -> Option<Response> {
        let wt = self.web_tool.as_ref()?;
        if super::web_takeover::takes_over(&route.platform.base_url) {
            return Some(
                super::web_takeover::respond(state, group, &route.platform.name, wt, self.req_value, self.requested_model, self.is_stream).await,
            );
        }
        None
    }

    fn rate_inputs(&self) -> attempt_plan::RateInputs<'_> {
        attempt_plan::RateInputs {
            requested_model: self.requested_model,
            req_value: self.req_value,
            label: "chat",
        }
    }

    fn wrap_outcome(
        &mut self,
        out: AttemptOutcome,
        rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
    ) -> AttemptOutcome {
        match (out, rate) {
            (AttemptOutcome::Respond(r), Some(a)) => {
                AttemptOutcome::Respond(crate::gateway::rate_limit::hold_until_body_done(r, a.clone()))
            }
            (out, _) => out,
        }
    }
}

/// 路由失败快照：补上路由耗时（路由画布 01）。
fn failed_routing(e: &RouteFail, start: std::time::Instant) -> aidog_db::models::RoutingSnapshot {
    let mut r = e.routing.clone();
    r.eval_ms = Some(start.elapsed().as_millis() as i64);
    r
}
