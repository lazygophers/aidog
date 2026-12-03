use super::*;

/// 透传分支差异项（两 caller 各自设置后调 relay_passthrough 共享骨架）。
/// ponytail: 抽公共 relay 骨架消除 ~150 行双写漂移；StreamLogGuard 配置在此类型下游
/// relay_passthrough 内单点设，禁 caller 重复设 guard.record_*（曾致 flush 跳过 user_response_body 回写 bug）。
pub(crate) struct PassthroughOpts<'a> {
    /// 写入 log.source_protocol / log.target_protocol。
    /// - handle_passthrough: "claude_code"
    /// - forward_passthrough_to_orig_host: "passthrough_unmatched"
    pub protocol_tag: &'static str,
    /// 是否提取 usage（非流式 extract_usage / 流式 feed_sse_usage）。
    /// handle=true（claude_code 订阅需 token 落库）；forward=false（普通浏览流量 cost=0，token 无意义）。
    pub extract_usage: bool,
    /// 是否剥 Proxy-* headers（Proxy-Authorization / Proxy-Connection / Proxy-Authenticate）。
    /// handle=false（CC 订阅客户端不发代理协商头）；forward=true（MITM 解密灌入可能携带代理协商头）。
    pub strip_proxy_headers: bool,
    /// 流式上游 chunk error 时合成 anthropic `message_stop` 干净收尾。
    /// handle=true（wire=anthropic，避免 CC "error decoding response body"）；forward=false（普通流量空收尾）。
    pub stream_error_msg_stop: bool,
    /// 流式静默超 `IDLE_PING_INTERVAL` 时自发 anthropic ping 帧。
    /// handle=true（wire=anthropic，上游若长思考期间不发 ping，客户端 300s 静默即 abort）；
    /// forward=false（普通浏览流量不是 SSE，插帧只会污染响应体）。
    /// 转换分支的同一兜底在 `finish.rs::finish_stream`，两处共用 `stream::with_idle_ping`。
    pub idle_ping: bool,
    /// 剥入站认证头（authorization / x-api-key / api-key / x-goog-api-key）。
    /// 透传平台专用（ADR 0008：认证完全由平台配置接管，客户端带来的 key 一律不外泄）；
    /// 其余透传分支 false（claude_code 客户端自带 OAuth，须原样转发）。
    pub strip_inbound_auth: bool,
    /// 注入的认证头 `(头名, 已填 key 的值)`。日志记录时该头值脱敏（scheme 保留、key 置 [REDACTED]）。
    /// 透传平台专用；api_key 为空时 None（只剥不注，strip_inbound_auth 仍生效）。
    pub auth_inject: Option<(String, String)>,
    /// 透传平台（platform_id, 名称）：Some 时本次转发记一条真实 ProxyAttempt（路由画布据此连响应）；
    /// 无平台的直通 / claude_code 订阅透传为 None（不属于平台路由）。
    pub attempt_platform: Option<(u64, String)>,
    /// 透传平台行 extra JSON（issue #64 T04：出站按平台归属判定代理）；无平台分支
    /// （未匹配直通）为 None（非平台归属）。
    pub platform_extra: Option<&'a str>,
}

/// 透传平台一次转发的 attempt 快照（连接失败 status=0；否则为上游状态码，非 2xx 附 `HTTP n`）。
fn push_passthrough_attempt(log: &mut ProxyLog, opts: &PassthroughOpts<'_>, status_code: i32, error: String, ts: i64, start: std::time::Instant) {
    let Some((platform_id, platform_name)) = &opts.attempt_platform else { return };
    let ms = start.elapsed().as_millis() as i64;
    log.attempts.push(ProxyAttempt {
        platform_id: *platform_id,
        platform_name: platform_name.clone(),
        status_code,
        error,
        duration_ms: ms,
        ts,
        ttfb_ms: (status_code != 0).then_some(ms),
        ..Default::default()
    });
}

/// Claude Code 订阅平台纯透传：把客户端原始请求 1:1 relay 到 base_url，原样返回响应，记 proxy_log。
/// 不做任何协议 / header / 认证转换；客户端自带订阅 OAuth header。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn handle_passthrough(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    orig_method: axum::http::Method,
    orig_uri: axum::http::Uri,
    orig_headers: axum::http::HeaderMap,
    bytes: axum::body::Bytes,
    base_url: &str,
    platform_extra: Option<&str>,
    start: std::time::Instant,
    lang: Lang,
) -> Response {
    // 目标 URL = base_url(host 根) + 客户端原始 path(+query)
    let url = build_passthrough_url(base_url, &orig_uri);
    let opts = PassthroughOpts {
        protocol_tag: "claude_code",
        extract_usage: true,
        strip_proxy_headers: false,
        stream_error_msg_stop: true,
        idle_ping: true,
        strip_inbound_auth: false,
        auth_inject: None,
        attempt_platform: None,
        // claude_code 订阅透传出站同样按该平台开关判定（issue #64：平台开关覆盖该平台全部出站）。
        platform_extra,
    };
    relay_passthrough(
        state,
        log,
        log_settings,
        url,
        orig_method,
        orig_headers,
        bytes,
        start,
        lang,
        &opts,
    )
    .await
}

/// 日志列 `upstream_request_headers` 的装配（透传形态：redact authorization + 用户自定义
/// 认证头）：`log_upstream_request` 关 → 空串且 redact 循环整段跳过（strip_raw_sides 本就
/// 清该列，短路只省 CPU，不改入库语义；开关开着时行为与原逐条循环一致）。
pub(crate) fn passthrough_request_headers_json_for_log(
    headers: &reqwest::header::HeaderMap,
    auth_inject: Option<&(String, String)>,
    log_upstream_request: bool,
) -> String {
    if !log_upstream_request {
        return String::new();
    }
    let mut h = serde_json::Map::new();
    for (k, v) in headers {
        let name = k.as_str();
        let custom_auth = auth_inject
            .is_some_and(|(n, _)| name.eq_ignore_ascii_case(n));
        if is_sensitive_log_header(name) || custom_auth {
            h.insert(
                name.to_string(),
                Value::String(redact_log_header_value(v.to_str().unwrap_or(""))),
            );
        } else if let Ok(s) = v.to_str() {
            h.insert(name.to_string(), Value::String(s.to_string()));
        }
    }
    Value::Object(h).to_string()
}

/// 透传共享骨架：URL → http client → headers → send → resp headers → 非流式 relay / 流式 StreamLogGuard。
///
/// ponytail: 抽自 handle_passthrough / forward_passthrough_to_orig_host 的高重合度（~95%）骨架，
/// 差异项由 opts 携带；StreamLogGuard.record_upstream_body / record_client_body 单点设于此处
/// （消除两 caller 各写一遍的双写漂移 —— 曾因 forward 误设 false 致 user_response_body 永空 bug，memory symmetric-body-cap）。
///
/// caller 在调本骨架前已完成：URL 构造（base+path 或 Host header 重构）/ 虚拟桶标记（forward）/ 缺 Host 400 兜底（forward）。
#[allow(clippy::too_many_arguments)]
async fn relay_passthrough(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    url: String,
    orig_method: axum::http::Method,
    orig_headers: axum::http::HeaderMap,
    bytes: axum::body::Bytes,
    start: std::time::Instant,
    lang: Lang,
    opts: &PassthroughOpts<'_>,
) -> Response {
    log.source_protocol = opts.protocol_tag.to_string();
    log.target_protocol = opts.protocol_tag.to_string();
    // url 可能带密钥 query 参数（客户端 ?api_key= 或原位替换写回的平台 key），落库前脱敏
    log.upstream_request_url = redact_api_key_query(&url);

    // 解析超时（系统级；透传无 group/model mapping 覆盖）—— system_timeout + proxy_client 一次缓存借齐
    let (system_timeout, proxy_client) = {
        let c = state.settings_cache.read().await;
        (c.system_timeout.clone(), c.proxy_client.clone())
    };
    // passthrough 透明 relay：禁用总超时——reqwest .timeout 覆盖「连接→响应头→body 全部读完」，
    // 会砍断长 SSE 流（thinking/tool_use body 读取 > request_timeout_secs）致无 message_stop → 客户端
    // JSON Parse error / 内容残缺。透传语义上不替客户端施加任意 body 超时；connect_timeout 仍保护连接期，
    // 客户端自有超时兜底，上游真断由 stream-error-graceful-passthrough 合成 message_stop 兜底。
    let req_timeout = 0u64;
    let conn_timeout = if system_timeout.connect_timeout_secs > 0 {
        system_timeout.connect_timeout_secs
    } else {
        10
    };
    // 透传出站归属：平台分支带 extra（读 `extra.proxy_enabled`，issue #64 T04；
    // 空白 extra = 平台缺省直连，不回落 others_enabled——review 需求轴 3）；
    // 无平台分支（claude_code 订阅透传 / 未匹配直通）= 非平台归属（读「其它请求使用代理」）。
    // 判定收口 scoped_use_proxy（review 判断项 1，与 build_http_client_scoped 同源）。
    let use_proxy = super::http_client::scoped_use_proxy(&proxy_client, opts.platform_extra);
    let client = super::http_client::build_http_client(&proxy_client, req_timeout, conn_timeout, use_proxy)
        .await;

    // 原样转发 header，剔除 hop-by-hop（Host / Content-Length 由 reqwest 按目标 URL + body 重设）；
    // forward 分支额外剥 Proxy-* 协商头（避免上游收到代理协商头）。
    let mut fwd_headers = passthrough_headers(&orig_headers);
    if opts.strip_proxy_headers {
        for name in &[
            "proxy-authorization",
            "proxy-connection",
            "proxy-authenticate",
        ] {
            fwd_headers.remove(*name);
        }
    }
    // 透传平台认证接管（ADR 0008）：剥入站认证头 + 注入平台配置的认证头。
    // 注入头名不在 SENSITIVE_AUTH_HEADERS 固定清单内（用户可自定义），下方日志记录对其单独 redact。
    if opts.strip_inbound_auth {
        apply_platform_auth_headers(&mut fwd_headers, &opts.auth_inject);
    }
    // 记录上游请求头（透传 redact authorization + 用户自定义认证头名；开关关时整段短路）
    log.upstream_request_headers = passthrough_request_headers_json_for_log(
        &fwd_headers,
        opts.auth_inject.as_ref(),
        log_settings.log_upstream_request,
    );
    log.upstream_request_body = String::from_utf8_lossy(&bytes).to_string();
    tracing::info!(method = %orig_method, url = %log.upstream_request_url, tag = %opts.protocol_tag, "passthrough upstream request");
    tracing::debug!(method = %orig_method, url = %log.upstream_request_url, body = %super::log_util::log_body_preview(&log.upstream_request_body), "passthrough upstream request body");

    let method = match reqwest::Method::from_bytes(orig_method.as_str().as_bytes()) {
        Ok(m) => m,
        Err(_) => {
            if opts.protocol_tag == "claude_code" {
                reqwest::Method::POST
            } else {
                reqwest::Method::GET
            }
        }
    };
    let mut req_builder = client.request(method, &url).body(bytes.to_vec());
    req_builder = req_builder.headers(fwd_headers);

    let attempt_ts = aidog_db::now();
    let resp = match req_builder.send().await {
        Ok(r) => r,
        Err(e) => {
            push_passthrough_attempt(log, opts, 0, format!("{e}"), attempt_ts, start);
            tracing::error!(url = %log.upstream_request_url, error = %e, duration_ms = start.elapsed().as_millis() as i64, tag = %opts.protocol_tag, "passthrough upstream request failed (502)");
            log.response_body = format!("upstream error: {e}");
            log.status_code = 502;
            log.done = true;
            log.user_response_body = format!("{}: {e}", i18n::t(lang, ErrorKey::Upstream));
            log.user_response_headers = r#"{"content-type":"text/plain"}"#.to_string();
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(state, log, log_settings).await;
            let mut r = (
                StatusCode::BAD_GATEWAY,
                format!("{}: {e}", i18n::t(lang, ErrorKey::Upstream)),
            )
                .into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };

    let status = resp.status();
    log.upstream_status_code = status.as_u16() as i32;
    push_passthrough_attempt(
        log, opts, status.as_u16() as i32,
        if status.is_success() { String::new() } else { format!("HTTP {}", status.as_u16()) },
        attempt_ts, start,
    );
    tracing::info!(url = %log.upstream_request_url, status = status.as_u16(), duration_ms = start.elapsed().as_millis() as i64, tag = %opts.protocol_tag, "passthrough upstream responded");

    // 捕获上游响应头（原样照搬给客户端；日志镜像 h 的装配受 log_upstream_request 开关控制，
    // 开关关时跳过 insert 与序列化，strip_raw_sides 本就清该列）
    let mut resp_header_map = axum::http::HeaderMap::new();
    {
        let mut h = serde_json::Map::new();
        for (k, v) in resp.headers() {
            if log_settings.log_upstream_request
                && let Ok(s) = v.to_str()
            {
                h.insert(k.to_string(), Value::String(s.to_string()));
            }
            // 剔除必剔 + hop-by-hop（长度/传输编码由 axum 按 body 重设），与转换路径同一条黑名单。
            // 这里原先只手写了 content-length / transfer-encoding / connection 三项，漏了
            // **content-encoding** —— reqwest 开着 gzip/brotli/deflate/zstd feature 且没调
            // `.no_gzip()`，`bytes_stream()` 吐出来的已经是解压后的字节；再把上游的
            // `content-encoding: gzip` 原样转给客户端，客户端会拿明文去 gunzip 而失败。
            // 转换路径的 RESP_HEADER_BLACKLIST 第一项就是它，注释写着「解压/长度/传输编码失真」。
            let name = k.as_str();
            if RESP_HEADER_BLACKLIST
                .iter()
                .any(|b| name.eq_ignore_ascii_case(b))
            {
                continue;
            }
            if let (Ok(hn), Ok(hv)) = (
                axum::http::HeaderName::from_bytes(k.as_str().as_bytes()),
                axum::http::HeaderValue::from_bytes(v.as_bytes()),
            ) {
                resp_header_map.insert(hn, hv);
            }
        }
        log.upstream_response_headers = if log_settings.log_upstream_request {
            Value::Object(h).to_string()
        } else {
            String::new()
        };
    }

    let content_type = resp
        .headers()
        .get(reqwest::header::CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();
    let is_stream = content_type.contains("text/event-stream")
        || resp
            .headers()
            .get(reqwest::header::TRANSFER_ENCODING)
            .and_then(|v| v.to_str().ok())
            .map(|s| s.contains("chunked"))
            .unwrap_or(false);

    let resp_status = StatusCode::from_u16(status.as_u16()).unwrap_or(StatusCode::BAD_GATEWAY);

    // ── 非流式：原样 relay bytes ──
    if !is_stream {
        return relay_passthrough_nonstream(
            state,
            log,
            log_settings,
            resp,
            status,
            resp_status,
            resp_header_map,
            start,
            opts,
        )
        .await;
    }

    relay_passthrough_stream(
        state,
        log,
        log_settings,
        opts,
        resp,
        status,
        resp_status,
        resp_header_map,
        start,
    )
    .await
}

/// 默认模型清单：registry 里官方渠道（`anthropic` + `openai` + `typesafe`）的模型 id，按平台目录顺序去重。
///
/// 取代原先硬编码的 `STATIC_MODEL_IDS`：registry（`src-tauri/defaults/registry/`）是模型数据的
/// **唯一真值源**（见 CLAUDE.md），代码里再抄一份必然腐化——实测 2026-09-21，那份清单最后核对于
/// 2026-07-08，`claude-opus-5` 与 `claude-fable-5-1` 两个当期旗舰都不在里面。改成从 registry 读之后
/// 清单跟着远程同步自动更新，不再需要人工核对。
///
/// DB 整表空时 `list_model_entries` 内部回落 bundled，故本函数在未同步的新装机上同样有内容。
pub(crate) async fn default_model_ids(db: &Db) -> Vec<String> {
    let mut seen = std::collections::HashSet::new();
    let mut out: Vec<String> = Vec::new();
    for code in ["anthropic", "openai", "typesafe"] {
        let Ok(entries) = aidog_db::list_model_entries(db, Some(code)).await else {
            continue;
        };
        for e in entries {
            if seen.insert(e.model_id.clone()) {
                out.push(e.model_id);
            }
        }
    }
    out
}

/// 合并出一个分组的候选模型名：`model_mappings` 的源模型名 + 各平台配着的模型槽位（调用方传入含时段档的模型配置全集），
/// 按出现顺序去重、剔空。纯函数，`/models` 端点与 pi 配置同步共用同一口径
/// （`sync_settings::pi_model_candidates` 在本函数结果为空时才套用它自己的兜底清单）。
///
/// 不含平台的 `available_models`：那是平台的全量目录（OpenRouter 有几百条），不是这个分组会路由到的
/// 模型集，混进来只会把发现列表淹掉。
pub(crate) fn merge_group_model_names(
    mappings: &[aidog_db::models::ModelMapping],
    platform_models: &[aidog_db::models::PlatformModels],
) -> Vec<String> {
    let mut seen = std::collections::HashSet::new();
    mappings
        .iter()
        .map(|m| m.source_model.trim().to_string())
        .chain(platform_models.iter().flat_map(|m| m.all_values()))
        .filter(|m| !m.is_empty())
        .filter(|m| seen.insert(m.clone()))
        .collect()
}

/// 带 group token 时的模型清单：该分组真正配着的模型（见 `merge_group_model_names`）∪ 各平台直通模型。
///
/// 返回 `None` 表示「没有 token / token 认不出分组 / 该分组一个模型都没配」，调用方回落默认清单。
async fn group_model_ids(
    db: &Db,
    candidates: &[KeyCandidate],
    hint: Option<&str>,
) -> Option<Vec<String>> {
    let (group, _) = resolve_group(db, candidates, hint).await?;
    let detail = aidog_db::get_group_detail(db, group.id).await.ok()??;
    let platform_models: Vec<aidog_db::models::PlatformModels> = detail
        .platforms
        .iter()
        .flat_map(|gp| crate::gateway::time_windows::model_configs(&gp.platform.models, &gp.platform.extra))
        .collect();
    let mut out = merge_group_model_names(&detail.group.model_mappings, &platform_models);
    // 并上各平台 extra.direct_models（直通模型）：Claude Code 网关模型发现要「分类槽位 ∪ 直通」。
    for m in detail
        .platforms
        .iter()
        .flat_map(|gp| aidog_db::models::PlatformExtra::parse(&gp.platform.extra).direct_models)
    {
        let m = m.trim().to_string();
        if !m.is_empty() && !out.contains(&m) {
            out.push(m);
        }
    }
    (!out.is_empty()).then_some(out)
}

/// canonical_model → 最大上下文（`max_input_tokens` 优先，缺失回落 `context_window`）。
/// 同名模型多平台条目取最大值。纯函数，便于单测。
pub(crate) fn build_context_map(
    entries: &[aidog_db::models::ModelEntry],
) -> std::collections::HashMap<String, i64> {
    let mut map: std::collections::HashMap<String, i64> = std::collections::HashMap::new();
    for e in entries {
        let Some(ctx) = e.max_input_tokens.or(e.context_window) else {
            continue;
        };
        // 两个键都收：canonical_model 供默认清单命中，platform 真实请求名（model_id）供分组清单命中
        // ——分组里配的是 glm-4.7 这类平台自家名字，只按 canonical 索引会全部落空。
        for key in [&e.canonical_model, &e.model_id] {
            match map.get_mut(key) {
                Some(v) => *v = (*v).max(ctx),
                None => {
                    map.insert(key.clone(), ctx);
                }
            }
        }
    }
    map
}

/// 按入站协议构造静态模型列表 JSON（纯函数，便于单测，免起 HTTP / DB）。
/// `ctx_map` = [`build_context_map`] 产物；命中时每模型附 `max_input_tokens`（= 模型最大上下文，
/// 字段名对齐 Anthropic Models API），客户端（Claude Code / Codex）据此按模型真实上下文
/// 决定自动压缩时机，替代已移除的手动压缩窗口配置。未命中不附该键。
/// - openai（`/v1/models` 等含 `/v1/`）→ `{"object":"list","data":[{"id","object","created","owned_by"}]}`
/// - gemini（`/v1beta/models`）→ `{"models":[{"name":"models/<id>","displayName",...}]}`
/// - 其余（含 `/proxy/models` 裸路径回退 anthropic）→
///   `{"data":[{"type","id","display_name","created_at"}],"has_more":false,"first_id","last_id"}`
pub(crate) fn build_models_json(
    proto: &Protocol,
    ids: &[String],
    ctx_map: &std::collections::HashMap<String, i64>,
) -> Value {
    // 命中才附键：未登记的模型不带 max_input_tokens，客户端回落自家默认。
    let ctx_of = |id: &str| ctx_map.get(id).copied();
    if *proto == Protocol::Gemini {
        let models: Vec<Value> = ids
            .iter()
            .map(|id| {
                serde_json::json!({
                    "name": format!("models/{id}"),
                    "version": "1",
                    "displayName": id,
                    "supportedGenerationMethods": ["generateContent", "countTokens"],
                })
            })
            .collect();
        serde_json::json!({ "models": models })
    } else if *proto == Protocol::OpenAI {
        let data: Vec<Value> = ids
            .iter()
            .map(|id| {
                let mut m = serde_json::json!({
                    "id": id,
                    "object": "model",
                    "created": 0,
                    "owned_by": "aidog",
                });
                if let Some(n) = ctx_of(id) {
                    m["max_input_tokens"] = n.into();
                }
                m
            })
            .collect();
        serde_json::json!({ "object": "list", "data": data })
    } else {
        let data: Vec<Value> = ids
            .iter()
            .map(|id| {
                let mut m = serde_json::json!({
                    "type": "model",
                    "id": id,
                    "display_name": id,
                    "created_at": "2026-01-01T00:00:00Z",
                });
                if let Some(n) = ctx_of(id) {
                    m["max_input_tokens"] = n.into();
                }
                m
            })
            .collect();
        let first = ids.first().map(String::as_str).unwrap_or("");
        let last = ids.last().map(String::as_str).unwrap_or("");
        serde_json::json!({
            "data": data,
            "has_more": false,
            "first_id": first,
            "last_id": last,
        })
    }
}

/// `GET /models` | `/v1/models`：返回模型发现列表，按请求 path 的协议格式化
/// （含 `/v1/` → openai，裸 `/proxy/models` → anthropic）。仍写 proxy_log(status=200)。
///
/// 清单来源两级：
/// 1. 带 group token（客户端做模型发现时本来就会带）→ 该分组真正配着的模型（`group_model_ids`）；
/// 2. 没带 / 认不出 / 该分组没配模型 → registry 派生的默认清单（`default_model_ids`）。
///
/// v0.1.6 的裁决「不依赖 group / token、tokenless 探测不 404」仍然成立 —— 没 token 只是换一份清单，
/// 不会 404，也不 relay 上游。2026-09-21 起第 1 级是新增的：原先无论谁问都回同一份硬编码清单，
/// 既跟用户实际配的平台无关，又靠人工月级核对（已腐化）。
pub(crate) async fn handle_models_list(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    path: &str,
    candidates: &[KeyCandidate],
    hint: Option<&str>,
    start: std::time::Instant,
) -> Response {
    let proto = detect_source_protocol(path);
    // 每模型附最大上下文（registry canonical 匹配，DB 空 → bundled 兜底在 list_model_entries 内）。
    // 查询失败 best-effort：不带上下文照常返回列表，不让 /models 探测因 DB 抖动 5xx。
    let ctx_map = aidog_db::list_model_entries(&state.db, None)
        .await
        .map(|entries| build_context_map(&entries))
        .unwrap_or_default();
    let ids = match group_model_ids(&state.db, candidates, hint).await {
        Some(v) => v,
        None => default_model_ids(&state.db).await,
    };
    let body = build_models_json(&proto, &ids, &ctx_map);
    let body_str = body.to_string();

    log.source_protocol = proto.wire_str();
    log.status_code = 200;
    log.done = true;
    log.response_body = body_str.clone();
    log.user_response_body = body_str.clone();
    log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
    log.duration_ms = start.elapsed().as_millis() as i32;
    upsert_log(state, log, log_settings).await;

    let mut response = (StatusCode::OK, body_str).into_response();
    response.headers_mut().insert(
        axum::http::header::CONTENT_TYPE,
        axum::http::HeaderValue::from_static("application/json"),
    );
    inject_trace_header(&mut response);
    response
}

/// 剥客户端请求的字面挂载前缀 `/proxy`（段边界匹配）：`/proxy`→`/`、`/proxy/health`→`/health`。
/// 其余（无前缀、`/proxyfoo` 这类相似前缀）原样。两条透传出站路径（平台 base_url / 回落原 host）
/// 共用；特判分流（models / hello / responses / count_tokens）按客户端原 path 判定，不走本函数。
pub(crate) fn strip_proxy_mount(pq: &str) -> &str {
    match pq.strip_prefix("/proxy") {
        Some("") => "/",
        Some(rest) if rest.starts_with('/') => rest,
        _ => pq,
    }
}

/// 透传目标 URL 拼接：base_url(去尾斜杠) + 客户端原始 path(+query)，拼前剥挂载前缀（票 01）。
pub(crate) fn build_passthrough_url(base_url: &str, uri: &axum::http::Uri) -> String {
    let base = base_url.trim_end_matches('/');
    let pq = uri
        .path_and_query()
        .map(|pq| strip_proxy_mount(pq.as_str()))
        .unwrap_or_else(|| uri.path());
    format!("{}{}", base, pq)
}

/// 透传平台认证头配置的缺省值（ADR 0008）：`Authorization: Bearer {key}`。
pub(crate) const DEFAULT_AUTH_HEADER: &str = "Authorization";
pub(crate) const DEFAULT_AUTH_TEMPLATE: &str = "Bearer {key}";

/// 解析 `platform.extra` 的认证配置 → 注入头 `(名, 已填 key 值)`（纯函数）。
///
/// extra JSON 的 `auth_header` / `auth_template` 两键缺省 `Authorization` / `Bearer {key}`，
/// 解析失败 / 值为空同样回落缺省。api_key 为空 → None（调用方仍剥入站认证头，只剥不注）。
pub(crate) fn parse_passthrough_auth(extra: &str, api_key: &str) -> Option<(String, String)> {
    if api_key.trim().is_empty() {
        return None;
    }
    let cfg: Value = serde_json::from_str(extra).unwrap_or(Value::Null);
    let header = cfg
        .get("auth_header")
        .and_then(|v| v.as_str())
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or(DEFAULT_AUTH_HEADER)
        .to_string();
    let template = cfg
        .get("auth_template")
        .and_then(|v| v.as_str())
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or(DEFAULT_AUTH_TEMPLATE)
        .to_string();
    Some((header, template.replace("{key}", api_key)))
}

/// 剥入站认证头 + 注入平台配置的认证头（纯函数，`relay_passthrough` 内消费）。
///
/// api_key 空时 `inject=None`：四个入站认证头照剥，不注入（客户端 group key 绝不外泄上游）。
/// 注入头名/值非法（含控制字符等）时跳过注入并 warn（已剥的头不再恢复）。
pub(crate) fn apply_platform_auth_headers(
    fwd: &mut reqwest::header::HeaderMap,
    inject: &Option<(String, String)>,
) {
    for name in ["authorization", "x-api-key", "api-key", "x-goog-api-key"] {
        fwd.remove(name);
    }
    let Some((header, value)) = inject else {
        return;
    };
    match (
        reqwest::header::HeaderName::from_bytes(header.as_bytes()),
        reqwest::header::HeaderValue::from_str(value),
    ) {
        (Ok(hn), Ok(hv)) => {
            fwd.insert(hn, hv);
        }
        _ => {
            tracing::warn!(header = %header, "passthrough platform: invalid auth header name/value, injection skipped");
        }
    }
}

/// 透传平台转发 base：endpoints 里第一条非空 base_url，缺省回落 platform.base_url
/// （passthrough 平台 endpoints_locked，实际配置落在 base_url 字段）。
pub(crate) fn passthrough_base_url(platform: &super::models::Platform) -> String {
    platform
        .endpoints
        .iter()
        .map(|ep| ep.base_url.trim())
        .find(|b| !b.is_empty())
        .unwrap_or(platform.base_url.trim())
        .to_string()
}

/// 透传平台（Protocol::Passthrough，ADR 0008）：客户端原始请求 1:1 relay 到平台 base_url，
/// 仅认证头按平台配置重写（剥入站认证头 + 注入 `extra.auth_header: auth_template({key})`）。
/// 不识别协议不转换（wire 未知 → 不合成 message_stop / 不插 anthropic ping）；
/// usage 尽力解析（复用 relay 的 extract_usage / feed_sse_usage），解析不出 tokens=0 落库。
/// 透传不是上游协议，没有统一的官方契约：字段、默认值、思考、工具、多媒体、system、
/// max_tokens 上限、usage（含缓存）、错误及流结束标记均取决于用户选择的上游，未证实。
/// 请求与响应不做协议转换；usage 提取仅用于日志，不改写响应（ADR 0008，2026-11-28 核对）。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn handle_passthrough_platform(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    orig_method: axum::http::Method,
    orig_uri: axum::http::Uri,
    mut orig_headers: axum::http::HeaderMap,
    bytes: axum::body::Bytes,
    platform: &super::models::Platform,
    matched_key: Option<&KeyCandidate>,
    custom_key_headers: &[String],
    start: std::time::Instant,
    lang: Lang,
) -> Response {
    log.platform_id = platform.id;
    let (url, auth_inject) = passthrough_outbound_auth(
        platform,
        &build_passthrough_url(&passthrough_base_url(platform), &orig_uri),
        matched_key,
        custom_key_headers,
        &mut orig_headers,
    );
    let opts = PassthroughOpts {
        protocol_tag: "passthrough",
        extract_usage: true,
        strip_proxy_headers: false,
        stream_error_msg_stop: false, // wire 未知，空收尾（不合成 anthropic message_stop）
        idle_ping: false,             // 同理：非 anthropic SSE 插 ping 帧只会污染响应体
        strip_inbound_auth: true,
        auth_inject,
        attempt_platform: Some((platform.id, platform.name.clone())),
        platform_extra: Some(platform.extra.as_str()),
    };
    relay_passthrough(
        state,
        log,
        log_settings,
        url,
        orig_method,
        orig_headers,
        bytes,
        start,
        lang,
        &opts,
    )
    .await
}

/// 透传出站认证（ADR 0009 决策 3/4）：剥自定义密钥通道头与 URL 里的密钥参数；平台没显式
/// 配置认证头且已知定组通道时原位替换（header 通道返回同名注入头，query 通道写回 URL），
/// 否则按平台配置注入。返回 (上游 url, 注入头)；默认四个认证头由 `apply_platform_auth_headers` 剥。
pub(crate) fn passthrough_outbound_auth(
    platform: &super::models::Platform,
    url: &str,
    matched_key: Option<&KeyCandidate>,
    custom_key_headers: &[String],
    headers: &mut axum::http::HeaderMap,
) -> (String, Option<(String, String)>) {
    for name in custom_key_headers {
        headers.remove(name.as_str());
    }
    let explicit = !super::endpoint::custom_key_channels(std::slice::from_ref(&platform.extra))
        .is_empty();
    let in_place = matched_key.filter(|_| !explicit && !platform.api_key.trim().is_empty());
    let set_query = match in_place.map(|c| &c.channel) {
        Some(KeyChannel::Query(name)) => Some((*name, platform.api_key.as_str())),
        _ => None,
    };
    let url = rewrite_key_query(url, set_query);
    let inject = match in_place {
        Some(KeyCandidate {
            channel: KeyChannel::Header(name),
            prefix,
            suffix,
            ..
        }) => Some((name.clone(), format!("{prefix}{}{suffix}", platform.api_key))),
        Some(_) => None,
        None => parse_passthrough_auth(&platform.extra, &platform.api_key),
    };
    (url, inject)
}

/// 剥 URL 里的密钥 query 参数（`api_key` / `key`），`set` 给定时追加 `name=<编码值>`。
/// 其余参数字节原样保留（不经 Url 重编码）。纯函数。
pub(crate) fn rewrite_key_query(url: &str, set: Option<(&str, &str)>) -> String {
    let (base, query) = url.split_once('?').unwrap_or((url, ""));
    let mut pairs: Vec<String> = query
        .split('&')
        .filter(|p| !p.is_empty())
        .filter(|p| !super::endpoint::KEY_QUERY_PARAMS.contains(&p.split('=').next().unwrap_or("")))
        .map(str::to_string)
        .collect();
    if let Some((name, value)) = set {
        let encoded: String = url::form_urlencoded::byte_serialize(value.as_bytes()).collect();
        pairs.push(format!("{name}={encoded}"));
    }
    if pairs.is_empty() {
        base.to_string()
    } else {
        format!("{base}?{}", pairs.join("&"))
    }
}

/// 分组首选候选是透传平台时返回它，否则 None（调用方照原路径处理）。
/// 透传不识别协议（ADR 0008）：body 解析失败、协议子端点分流这些按协议走的分支，
/// 先用本函数问一次路由，透传分组直接原样转发。仅在这些非常规路径上调用，正常请求不多查一次路由。
/// 客户端白名单（ADR 0008 修订）：`client` 为 `On` 时透传平台同样受约束；整组被白名单拦下
/// 返回 `Err(client_not_allowed[_mixed])`，调用方须走 `route_fail_response`（不得落回协议分支，
/// 否则会绕过白名单）。其余路由失败仍是 `Ok(None)`（照原路径处理）。
pub(crate) async fn passthrough_first_candidate(
    db: &Db,
    group: &Group,
    model: &str,
    client: ClientGate,
) -> Result<Option<(super::models::Platform, aidog_db::models::RoutingSnapshot)>, RouteFail> {
    // 只有分组首选是透传平台时才由本函数收口白名单；其余分组交回调用方的协议分支（各自有闸门）。
    let first_is_passthrough = select_candidates_gated(db, group, model, None, RequestKind::Chat, ClientGate::Off, false)
        .await
        .ok()
        .and_then(|s| s.candidates.into_iter().next())
        .is_some_and(|c| matches!(c.platform.platform_type, Protocol::Passthrough));
    if !first_is_passthrough {
        return Ok(None);
    }
    match select_candidates_gated(db, group, model, None, RequestKind::Chat, client, false).await {
        Ok(set) => Ok(set
            .candidates
            .into_iter()
            .next()
            .map(|c| c.platform)
            .filter(|p| matches!(p.platform_type, Protocol::Passthrough))
            .map(|p| (p, set.routing))),
        Err(e) if matches!(e.reason, RouteFailReason::ClientNotAllowed | RouteFailReason::ClientNotAllowedMixed) => Err(e),
        Err(_) => Ok(None),
    }
}

/// 从 Host header + URI 重构完整 url（`scheme://host/path?query`）。
///
/// 用途：origin-form URI（MITM 解密灌入 / reverse proxy）的 `req.uri()` 只含 path 段，
/// 落 `proxy_log.request_url` / `upstream_request_url` 时缺 host 不可读，须从 Host header 重构。
/// absolute-form（forward proxy `GET http://host/path`）的 uri 自带 scheme+host，本函数仍兼容
/// （优先取 uri.scheme_str，fallback "https"）。
///
/// 返回 None：缺 Host header / Host 非可见 ASCII（调用方 fallback 到 `uri.to_string()` path-only 行为）。
/// ponytail: 抽公共 helper 消除 handler.rs / forward_passthrough_to_orig_host 双份 host 重构。
pub(crate) fn build_url_from_host(
    headers: &axum::http::HeaderMap,
    uri: &axum::http::Uri,
) -> Option<String> {
    let pq = uri.path_and_query().map(|pq| pq.as_str()).unwrap_or("/");
    build_url_from_host_pq(headers, uri.scheme_str(), pq)
}

/// scheme/pq 显式版：回落原 host 出站拼 URL 前剥挂载前缀（票 01）；
/// 日志侧 request_url（handler.rs）保留客户端原样，不走剥离。
pub(crate) fn build_url_from_host_pq(
    headers: &axum::http::HeaderMap,
    scheme: Option<&str>,
    pq: &str,
) -> Option<String> {
    let host = headers.get(axum::http::header::HOST)?.to_str().ok()?.trim();
    if host.is_empty() {
        return None;
    }
    Some(format!("{}://{host}{pq}", scheme.unwrap_or("https")))
}

/// 虚拟「未匹配」桶 group_key（proxy_log.group_key + stats_agg_hourly 聚合键）。
/// 不入 groups 表；前端 Groups 页只读卡片识别此 key 渲染虚拟桶。
pub(crate) const UNMATCHED_GROUP_KEY: &str = "未匹配";

/// MITM 解密的非 API 流量未匹配分组时，直通原 host 透明转发。
/// - URL：`https://{orig Host}{orig path}?{query}`（CONNECT target = orig Host，TLS 由 reqwest 自带 webpki 验证）。
/// - 透传 method/headers/body，剥 proxy-only headers（Proxy-Authorization / Proxy-Connection / Proxy-Authenticate）。
/// - proxy_log 落虚拟桶：`group_key="未匹配"` + `platform_id=0` + `cost=0`（不计费），保留 url/status/duration/model 元数据。
/// - 上游错误（TLS / 超时）→ 返 502 + 落 proxy_log 终态。
///
/// ponytail: 复用 relay_passthrough 共享骨架（与 handle_passthrough 同源，~95% 同构），仅设差异 opts；
/// 此处保留虚拟桶标记 + Host header URL 重构 + 缺 Host 400 兜底（forward 独有，不入共享骨架）。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn forward_passthrough_to_orig_host(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    orig_method: axum::http::Method,
    orig_uri: axum::http::Uri,
    orig_headers: axum::http::HeaderMap,
    bytes: axum::body::Bytes,
    start: std::time::Instant,
    lang: Lang,
) -> Response {
    // 虚拟桶标记：group_key/platform_id/cost 全部归零位（cost=0 不计费由 est_cost 默认 0.0 保证）。
    log.group_key = UNMATCHED_GROUP_KEY.to_string();

    // 目标 URL = {scheme}://{Host header}{path}?{query}，复用 build_url_from_host_pq helper（与
    // handler.rs request_url 重构同源；出站在拼 URL 前剥挂载前缀，日志侧保留原样）。
    // scheme 自适应：absolute-form 保留原 scheme 透传，
    // MITM 解密灌入（无 scheme，明文 Request URI 仅 path 段）默认 https 保持原行为。
    let orig_pq = orig_uri
        .path_and_query()
        .map(|pq| pq.as_str())
        .unwrap_or("/");
    let Some(url) = build_url_from_host_pq(&orig_headers, orig_uri.scheme_str(), strip_proxy_mount(orig_pq)) else {
        // 缺 Host header / 非可见 ASCII → 400（fallback 直通无目标 host 无法转发）。
        log.response_body = "passthrough unmatched: missing Host header".to_string();
        log.status_code = 400;
        log.done = true;
        log.duration_ms = start.elapsed().as_millis() as i32;
        upsert_log(state, log, log_settings).await;
        let mut r = (StatusCode::BAD_REQUEST, "missing Host header").into_response();
        inject_trace_header(&mut r);
        return r;
    };

    let opts = PassthroughOpts {
        protocol_tag: "passthrough_unmatched",
        extract_usage: false,         // 普通浏览流量 cost=0，token 无意义
        strip_proxy_headers: true,    // MITM 解密灌入可能携带代理协商头
        stream_error_msg_stop: false, // 非 anthropic wire，空收尾即可
        idle_ping: false,             // 同理：普通浏览流量不是 SSE，不插 ping 帧
        strip_inbound_auth: false,
        auth_inject: None,
        attempt_platform: None,
        platform_extra: None,
    };
    relay_passthrough(
        state,
        log,
        log_settings,
        url,
        orig_method,
        orig_headers,
        bytes,
        start,
        lang,
        &opts,
    )
    .await
}

/// 判定请求 path（已含 group/proxy 前缀）是否为模型列表端点。
/// strip 任意前缀后尾段为 `/v1/models` | `/models` | `/v1beta/models`（gemini）→ true。
/// gemini 深层路径（`/v1beta/models/<model>:generateContent` 等）不以 `/models` 结尾，不受影响。
pub(crate) fn is_models_endpoint(path: &str) -> bool {
    let p = path.trim_end_matches('/');
    p.ends_with("/v1/models") || p.ends_with("/models")
}

/// 拼 `base_url + api_path`，并消掉重复的版本段。
///
/// url-construction-rule 说 base_url 已含版本前缀，但 anthropic 系 api_path 自带 `/v1`
/// （`passthrough_api_path` / `build_models_url` / count_tokens 都写死）。两者相遇 —— 例如
/// newapi 聚合站 base_url `https://api.cometapi.com/v1` 接 `/v1/messages/count_tokens` ——
/// 就拼出 `/v1/v1/...`，上游 404。故：api_path 首段与 base_url 末段同名时只保留一份。
/// 官方 anthropic（base_url 无 `/v1`）与 openai 兼容（api_path 不以版本段起头）行为不变。
pub fn join_upstream_path(base_url: &str, api_path: &str) -> String {
    let base = base_url.trim_end_matches('/');
    let first_seg = api_path
        .trim_start_matches('/')
        .split('/')
        .next()
        .unwrap_or("");
    if !first_seg.is_empty()
        && base.rsplit('/').next() == Some(first_seg)
        && let Some(rest) = api_path.strip_prefix(&format!("/{first_seg}"))
    {
        return format!("{base}{rest}");
    }
    format!("{base}{api_path}")
}

/// 按平台协议构造上游模型列表端点 URL（遵 url-construction-rule：base_url 已含版本前缀，仅 trim 尾 `/` + 端点后缀，禁额外拼版本）。
/// 三类后缀：Anthropic → `/v1/models`（base_url 通常不含 /v1，含则由 `join_upstream_path` 去重）；
/// Bailian → `/compatible-mode/v1/models`；
/// 其余 OpenAI 兼容（含 glm `.../api/paas/v4`、openai `.../v1`）→ `/models`。
/// 与 lib.rs `platform_fetch_models` 单一事实源，避免按协议拉 /models 的 URL 构造重复腐化。
pub fn build_models_url(protocol: &Protocol, base_url: &str) -> String {
    let base = base_url.trim_end_matches('/');
    match protocol {
        Protocol::Anthropic => join_upstream_path(base, "/v1/models"),
        Protocol::Bailian => format!("{base}/compatible-mode/v1/models"),
        _ => format!("{base}/models"),
    }
}

#[cfg(test)]
#[path = "test_passthrough.rs"]
mod test_passthrough;

/// 阶段 fn：透传非流式 relay——usage 提取 + 双侧 gate 落库 + 原样回 bytes。
#[allow(clippy::too_many_arguments)]
async fn relay_passthrough_nonstream(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    resp: reqwest::Response,
    status: reqwest::StatusCode,
    resp_status: axum::http::StatusCode,
    resp_header_map: axum::http::HeaderMap,
    start: std::time::Instant,
    opts: &PassthroughOpts<'_>,
) -> Response {
    // body 读取失败（读一半上游断连）不能吞成 200 空 body——转换路径有 is_nonstream_body_valid
    // 闸，透传路径此前无等价闸，客户端拿到「成功」的空回答且日志无错（审计发现 14）。
    let body = match resp.bytes().await {
        Ok(b) => b,
        Err(e) => {
            tracing::error!(error = %e, duration_ms = start.elapsed().as_millis() as i64, tag = %opts.protocol_tag, "passthrough nonstream body read failed (502)");
            log.response_body = format!("upstream error: {e}");
            log.status_code = 502;
            log.done = true;
            log.duration_ms = start.elapsed().as_millis() as i32;
            upsert_log(state, log, log_settings).await;
            let mut r = (StatusCode::BAD_GATEWAY, format!("upstream error: {e}")).into_response();
            inject_trace_header(&mut r);
            return r;
        }
    };
    // record gate（与流式分支 guard 对称）：上游/客户端 body 各自受对应开关控制，
    // 开启时走 cap_nonstream_body 截断 + 落库（对齐 NONSTREAM_BODY_MAX_BYTES 16MB）。
    let record_upstream_body = log_settings.log_upstream_request;
    let record_client_body = log_settings.log_user_request;
    log.status_code = status.as_u16() as i32;
    log.done = true;
    log.duration_ms = start.elapsed().as_millis() as i32;
    if opts.extract_usage {
        // usage 借用：lossy 不经 to_string 中转
        let (input_tokens, output_tokens, cache_tokens, cache_write_tokens, cache_write_1h, _tool_counts) =
            extract_usage(String::from_utf8_lossy(&body).as_ref());
        log.input_tokens = input_tokens;
        log.output_tokens = output_tokens;
        log.cache_tokens = cache_tokens;
        log.cache_write_tokens = cache_write_tokens;
        log.cache_write_1h_tokens = cache_write_1h;
    }
    // 透传：upstream body == client body（无协议转换），仍按侧 gate 落库
    log.response_body = if record_upstream_body {
        cap_nonstream_body(&body)
    } else {
        String::new()
    };
    log.user_response_body = if record_client_body {
        cap_nonstream_body(&body)
    } else {
        String::new()
    };
    log.user_response_headers = log.upstream_response_headers.clone();
    upsert_log(state, log, log_settings).await;

    let mut response = (resp_status, body.to_vec()).into_response();
    *response.headers_mut() = resp_header_map;
    inject_trace_header(&mut response);
    response
}

/// 阶段 fn：透传流式 relay——StreamLogGuard + chunk 旁路聚合 + idle ping + 中间态 upsert。
#[allow(clippy::too_many_arguments)]
async fn relay_passthrough_stream(
    state: &Arc<ProxyState>,
    log: &mut ProxyLog,
    log_settings: &ProxyLogSettings,
    opts: &PassthroughOpts<'_>,
    resp: reqwest::Response,
    status: reqwest::StatusCode,
    resp_status: axum::http::StatusCode,
    resp_header_map: axum::http::HeaderMap,
    start: std::time::Instant,
) -> Response {
    // ── 流式：原样透传 SSE bytes，不解析不转换；旁路累计 token + 聚合 body，[DONE]/断连回写 ──
    log.is_stream = true;
    log.status_code = status.as_u16() as i32;

    let agg = Arc::new(StreamAggregator::new());
    let est_fired = Arc::new(std::sync::atomic::AtomicBool::new(false));
    let req_span = tracing::Span::current();

    // ── StreamLogGuard 配置单点：record_upstream_body / record_client_body 在此一处设（双写漂移
    //   曾致 forward 误设 false，flush 跳过 user_response_body 回写 bug；memory symmetric-body-cap）。──
    // 透传原样 relay：response_body == user_response_body == 上游 SSE 原文。
    // OOM 止血：response_body(上游) 受 log_upstream_request 同侧控制（与 finish.rs 一致）；
    // user_response_body 受 log_user_request 控制。
    let record_upstream_body = log_settings.log_upstream_request;
    let record_client_body = log_settings.log_user_request;
    // 透传分支无协议转换 → user_response_body 复用 upstream 原文（不单独聚合 client_body）。
    // 闭包把上游 chunk 同步 push 进 client_body，flush 即从 client_body 写 user_response_body。
    // 故 guard.record_client_body 必须 == record_client_body（禁写 false，否则 flush 跳过 user_response_body）。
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
        // 透传分支历史上不做请求驱动预估，保持现状
        est: None,
        rate: None,
        cache_key: None,
    };

    // 提前 copy 到局部，避免 opts 引用逃逸进 'static stream 闭包（E0521）。
    let stream_error_msg_stop = opts.stream_error_msg_stop;
    let idle_ping = opts.idle_ping;
    let extract_usage = opts.extract_usage;
    let proto_tag = opts.protocol_tag;
    // stream_error_msg_stop：handle (wire=anthropic) 合成 message_stop 干净收尾，避免 CC
    //   "error decoding response body"；forward (普通浏览流量) 空 chunk 收尾。
    // guard 被 move 进闭包；stream 被 Drop（含客户端断连）时 guard.drop 触发兜底 flush。
    // 上游流自然耗尽哨兵（同 finish.rs::finish_stream）：Stream 返 None 时置 exhausted 位，
    // 使 Drop 兜底 flush 区分「上游读完」与「客户端断连」。恒返 Ready(None)，不产 item。
    let agg_end = agg.clone();
    let upstream_stream = resp
        .bytes_stream()
        .chain(futures::stream::poll_fn(move |_| {
            agg_end.mark_exhausted();
            std::task::Poll::Ready(None)
        }));
    let stream = upstream_stream.map(move |chunk_result| {
        let chunk = match chunk_result {
            Ok(c) => c,
            Err(e) => {
                // 终态标记：上游掐断 → flush 回写 502，禁再记 200 成功。
                guard.agg.mark_upstream_err();
                if stream_error_msg_stop {
                    tracing::warn!(error = %e, tag = %proto_tag, "passthrough upstream stream chunk error; closing gracefully with message_stop");
                    return Ok::<_, std::io::Error>(Bytes::from(
                        "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
                    ));
                } else {
                    tracing::warn!(error = %e, tag = %proto_tag, "passthrough upstream stream chunk error; closing");
                    return Ok::<_, std::io::Error>(Bytes::new());
                }
            }
        };
        // 旁路累积上游 SSE 原文（受对应侧开关控制；push_upstream 内部 O(1) 判断是否已达
        // STREAM_BODY_MAX_BYTES 上限，达上限后跳过不再增长）
        if record_upstream_body {
            guard.agg.push_upstream(&chunk);
        }
        // 透传 user_response_body == upstream 原文：受 log_user_request 控制时同步聚合到 client_body
        if record_client_body {
            guard.agg.push_client(&chunk);
        }
        // 尽力从 SSE data 累计 usage（仅 extract_usage 分支需 token 入库；forward 跳过节省开销，
        // cost=0 无需 token，且普通浏览流量 SSE 极少 feed_sse_usage 走通）。
        if extract_usage {
            // 跨 chunk 行重组：data: 行被切到两个 chunk 时逐 chunk .lines() 会丢 usage。
            let text = String::from_utf8_lossy(&chunk);
            guard.agg.feed_sse_usage(&text);
            guard.flush_if_done(&text);
        }
        Ok::<_, std::io::Error>(chunk)
    });

    // 静默兜底：wire=anthropic 时给下行流包一层自发 ping（上游自己发 ping 则永不触发）。
    let stream = if idle_ping {
        futures::future::Either::Left(with_idle_ping(
            stream,
            ANTHROPIC_PING_FRAME,
            IDLE_PING_INTERVAL,
        ))
    } else {
        futures::future::Either::Right(stream)
    };
    let body = Body::from_stream(stream);

    // 返回 stream 前的中间态 upsert（票 06：占位哨兵已废，done=false 标记流进行中，
    // 最终态由 guard.flush（[DONE]/断连）置 done 回写）。
    log.duration_ms = start.elapsed().as_millis() as i32;
    log.user_response_headers = log.upstream_response_headers.clone();
    upsert_log(state, log, log_settings).await;

    let mut response = (resp_status, body).into_response();
    *response.headers_mut() = resp_header_map;
    inject_trace_header(&mut response);
    response
}
