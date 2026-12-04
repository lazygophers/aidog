use crate::gateway;
use gateway::models::*;
use serde::Serialize;
use serde_json::Value;
use std::sync::Arc;

/// fetch-models 失败的结构化错误。前端按 `kind` 分流：
/// - `Auth`(401/403) → 鉴权问题，立即 break 回退链 + 鉴权专用文案
/// - `NotFound`(404) → 端点不存在，continue 试下一协议
/// - `Other`(其余) → 网络错 / 5xx 等，continue 试下一协议
///
/// tag="kind" 内部表示：`{"kind":"Auth","code":401,"message":"..."}`。
/// Tauri command Err 走 serde_json 序列化，enum 需 derive(Serialize)。
#[derive(Debug, Serialize)]
#[serde(tag = "kind")]
pub enum FetchModelsError {
    Auth { code: u16, message: String },
    NotFound { code: u16, message: String },
    Other { code: u16, message: String },
}

impl FetchModelsError {
    /// 按 HTTP status code 映射变体。0 = 无 status（网络错 / 读 body 失败等）。
    fn from_status(code: u16, message: impl Into<String>) -> Self {
        let message = message.into();
        match code {
            401 | 403 => FetchModelsError::Auth { code, message },
            404 => FetchModelsError::NotFound { code, message },
            _ => FetchModelsError::Other { code, message },
        }
    }
}

/// 镜像实发头（与 apply_client_headers 同一 simulation 配置，api_key 全脱敏）。
/// GET 无 body，剔 build_upstream_headers 固定塞的 Content-Type。UA 一并入日志。
fn models_request_headers_log(client_type: &ClientType, protocol: &Protocol) -> String {
    let empty = axum::http::HeaderMap::new();
    let map: serde_json::Map<String, serde_json::Value> = gateway::proxy::build_upstream_headers(
        client_type,
        protocol,
        "",
        &empty,
    )
    .into_iter()
    .filter(|(k, _)| !k.eq_ignore_ascii_case("content-type"))
    .map(|(k, v)| (k, serde_json::Value::String(v)))
    .collect();
    serde_json::Value::Object(map).to_string()
}

fn models_response_headers_log(headers: &reqwest::header::HeaderMap) -> String {
    let values = headers
        .iter()
        .filter_map(|(name, value)| {
            value.to_str().ok().map(|value| {
                (
                    name.as_str().to_string(),
                    serde_json::Value::String(
                        if matches!(
                            name.as_str().to_ascii_lowercase().as_str(),
                            "authorization"
                                | "api-key"
                                | "x-api-key"
                                | "x-goog-api-key"
                                | "cookie"
                                | "set-cookie"
                        ) {
                            "[REDACTED]".to_string()
                        } else {
                            value.to_string()
                        },
                    ),
                )
            })
        })
        .collect::<serde_json::Map<_, _>>();
    serde_json::Value::Object(values).to_string()
}

fn redact_models_url(url: &str) -> String {
    let Ok(mut parsed) = reqwest::Url::parse(url) else {
        return url
            .split_once('?')
            .map_or_else(|| url.to_string(), |(base, _)| format!("{base}?[REDACTED]"));
    };
    if parsed.query().is_none() {
        return parsed.to_string();
    }
    let pairs: Vec<(String, String)> = parsed
        .query_pairs()
        .map(|(name, value)| {
            let lower = name.to_ascii_lowercase();
            let sensitive = lower.contains("key")
                || lower.contains("token")
                || lower.contains("secret")
                || lower.contains("password")
                || lower.contains("signature");
            (
                name.into_owned(),
                if sensitive {
                    "[REDACTED]".into()
                } else {
                    value.into_owned()
                },
            )
        })
        .collect();
    parsed.query_pairs_mut().clear().extend_pairs(pairs);
    parsed.to_string()
}

/// 多行 api_key（创建态批量输入 `k1\nk2`）→ 取首行并 trim。
/// 整串塞 header 会被 reqwest 以 illegal header value 拒掉（「builder error」）。
fn first_api_key(api_key: &str) -> &str {
    api_key.lines().next().unwrap_or("").trim()
}

crate::tauri_command! {
pub async fn platform_fetch_models(
    protocol: Protocol,
    base_url: String,
    api_key: String,
    proxy_enabled: Option<bool>) -> Result<Vec<String>, FetchModelsError> {
    let db = aidog_ctx::db();
    tracing::debug!(command = "platform_fetch_models", protocol = ?protocol, base_url = %base_url, api_key = "[REDACTED]", "command invoked");
    let db_arc = Arc::new(db.clone());
    // issue #64 T04：创建态拉模型按表单「使用代理」开关判定出站——Some(v) = 平台归属；
    // None（旧前端不传参）= 非平台归属，读「其它请求使用代理」（行为兼容）。
    let settings = gateway::http_client::load_proxy_client_settings(&db_arc).await;
    let use_proxy = gateway::http_client::should_use_proxy(
        &settings,
        match proxy_enabled {
            Some(v) => {
                gateway::http_client::ProxyAttribution::Platform(
                    gateway::http_client::ProxySwitch::from_flag(Some(v)),
                )
            }
            None => gateway::http_client::ProxyAttribution::NonPlatform,
        },
    );
    let client = gateway::http_client::build_http_client(&settings, 30, 10, use_proxy).await;
    fetch_model_ids(db, client, &protocol, &base_url, &api_key).await
}
}

/// `platform_fetch_models` 与 `plugin_refresh_models`（#279）共用的拉取体：按协议拼
/// /models URL 拉取并解析 `data[].id`（升序）。client 由调用方按各自代理归属构造。
pub(crate) async fn fetch_model_ids(
    db: &aidog_db::Db,
    client: reqwest::Client,
    protocol: &Protocol,
    base_url: &str,
    api_key: &str,
) -> Result<Vec<String>, FetchModelsError> {
    let start = std::time::Instant::now();
    let request_id = uuid::Uuid::new_v4().simple().to_string();
    let created_at = aidog_db::now();
    let target_protocol = format!("{protocol:?}").to_lowercase();
    // 客户端模拟（2026-10-04）：client_type 按协议派生（anthropic→claude_code、openai 系→
    // codex_tui，registry::derive_client_type 与 proxy 端点缺省派生同源），UA + auth 全套
    // 走 client-types.json simulation —— 用 openai base_url 拉模型列表就模拟 openai 客户端。
    // protocol 是平台别名（newapi/deepseek/...），走平台级派生而非协议级。
    let client_type =
        aidog_db::registry::derive_client_type_for_platform(aidog_db::registry::PlatformCode(
            &protocol.wire_str(),
        ));

    // fetch-models 日志构造器（复用 model_test 标记模式：source_protocol 约定串 + platform_id=0）
    let make_log = |upstream_status: i32,
                    user_status: i32,
                    response_headers: &str,
                    body: &str,
                    log_url: &str|
     -> gateway::models::ProxyLog {
        gateway::models::ProxyLog {
            id: request_id.clone(),
            target_protocol: target_protocol.clone(),
            request_headers: r#"{"source":"fetch-models"}"#.into(),
            upstream_request_headers: models_request_headers_log(&client_type, protocol),
            response_body: body.into(),
            request_url: "/fetch-models".into(),
            upstream_request_url: redact_models_url(log_url),
            upstream_response_headers: response_headers.into(),
            upstream_status_code: upstream_status,
            user_response_body: body.into(),
            status_code: user_status,
            duration_ms: start.elapsed().as_millis() as i32,
            created_at,
            updated_at: created_at,
            ..Default::default()
        }
        .out_of_band("[fetch-models]", "fetch-models")
        // 不经代理出站 body 构造 seam，无字段留痕（票 10）。
    };

    // Mock / Claude Code 透传平台无真实上游模型列表，不拉取模型
    if matches!(protocol, Protocol::Mock | Protocol::ClaudeCode) {
        return Ok(Vec::new());
    }

    // URL + 鉴权与 proxy.rs models 端点 relay 单一事实源（build_models_url / apply_models_auth）。
    // 创建态批量 key 时 api_key 是多行文本（`k1\nk2`）——整串塞 header 会被 reqwest
    // 以 illegal header value 拒掉（症状「fetch models: builder error」）。取首行 +
    // trim：拉模型列表用第一个 key 探测即可（单 key 行为不变）。
    let api_key = first_api_key(api_key).to_string();

    // OpenCode Zen：api_key 留空时注入 $opencode（与 proxy 路径一致；/v1/models 无 auth 亦可）。
    let is_zen = gateway::proxy::is_opencode_zen(protocol, base_url, None);
    let api_key = gateway::proxy::opencode_zen_fallback(&api_key, is_zen);
    let url = gateway::proxy::build_models_url(protocol, base_url);
    let rb = gateway::proxy::apply_client_headers(client.get(&url), &client_type, protocol, &api_key);
    tracing::info!(method = "GET", url = %url, "fetch models request");
    let resp = match rb.send().await {
        Ok(r) => r,
        Err(e) => {
            tracing::error!("fetch models request failed: {e}");
            if let Err(le) = aidog_logs::upsert_request_log(
                db,
                make_log(0, 502, "{}", &format!("upstream error: {e}"), &url),
            )
            .await
            {
                tracing::warn!(command = "platform_fetch_models", error = %le, "persist fetch-models log failed");
            }
            return Err(FetchModelsError::from_status(
                0,
                format!("fetch models: {e}"),
            ));
        }
    };
    let status = resp.status();
    let response_headers = models_response_headers_log(resp.headers());
    let body = match resp.text().await {
        Ok(body) => body,
        Err(e) => {
            tracing::error!(url = %url, "read body failed: {e}");
            if let Err(le) = aidog_logs::upsert_request_log(
                db,
                make_log(
                    status.as_u16() as i32,
                    502,
                    &response_headers,
                    &format!("read body: {e}"),
                    &url,
                ),
            )
            .await
            {
                tracing::warn!(command = "platform_fetch_models", error = %le, "persist fetch-models log failed");
            }
            return Err(FetchModelsError::from_status(0, format!("read body: {e}")));
        }
    };
    tracing::info!(url = %url, %status, "fetch models response status");
    tracing::debug!(url = %url, body = %gateway::log_util::log_body_preview(&body), "fetch models response body");
    // 记录 fetch-models 请求到 proxy_log（成功响应，保留原文便于排查）
    let upstream_status = status.as_u16() as i32;
    if let Err(le) =
        aidog_logs::upsert_request_log(db, make_log(upstream_status, upstream_status, &response_headers, &body, &url))
            .await
    {
        tracing::warn!(command = "platform_fetch_models", error = %le, "persist fetch-models log failed");
    }
    // 🔴 status code 参与控制流：非 2xx 按 code 映射错误变体（401/403 → Auth, 404 → NotFound, 其余 → Other）。
    // 之前 401 错误体 {"error":{...}} 是合法 JSON，解析「成功」但无 data → unwrap_or_default() 返空 Vec，
    // 与 404 表现完全相同，用户无法区分鉴权失败与端点不存在。这里把 status 透传给前端做分流。
    if !status.is_success() {
        let code = status.as_u16();
        tracing::warn!(url = %url, %code, "fetch models non-success status");
        return Err(FetchModelsError::from_status(code, body));
    }
    let resp: Value = serde_json::from_str::<Value>(&body).map_err(|e| {
        tracing::error!(
            "parse response failed: {e}, body={}",
            &body[..body.len().min(500)]
        );
        FetchModelsError::from_status(status.as_u16(), format!("parse response: {e}"))
    })?;

    // 解析 {"data": [{"id": "..."}, ...]} 格式。
    // 严格校验（#279 审查打回项 1）：data 缺失、缺 id、id 非字符串任一出现 → 整次失败，
    // 不 filter_map 静默丢——部分保存会让「格式异常旧行保留」的验收失效。
    let arr = resp
        .get("data")
        .and_then(|d| d.as_array())
        .ok_or_else(|| {
            FetchModelsError::from_status(status.as_u16(), "response is not a models list (missing data array)")
        })?;
    let mut models: Vec<String> = Vec::with_capacity(arr.len());
    for item in arr {
        let id = item
            .get("id")
            .and_then(|v| v.as_str())
            .ok_or_else(|| FetchModelsError::from_status(status.as_u16(), "model entry missing string id"))?;
        models.push(id.to_string());
    }
    models.sort();

    Ok(models)
}

crate::tauri_command! {
/// #279 从插件平台刷新模型清单：按获准端点（preset endpoints.default 首条）拉取并
/// 校验（非空且唯一），成功后事务内原子替换该平台 sideload 模型行；任一步失败
/// 不写库，已保存模型原样保留。未安装（无 active 平台条目）的平台拒绝刷新。
pub async fn plugin_refresh_models(platform_code: String) -> Result<Vec<String>, FetchModelsError> {
    let db = aidog_ctx::db();
    plugin_refresh_models_inner(db, platform_code).await
}
}

/// 刷新主体（db 注入点，测试直调）。
pub(crate) async fn plugin_refresh_models_inner(
    db: &aidog_db::Db,
    platform_code: String,
) -> Result<Vec<String>, FetchModelsError> {
    // 后端过滤：未安装 / 停用的插件平台不提供刷新（前端按端点协议隐藏入口，此处兜底）。
    let active = aidog_db::active_plugin_manifest(db, platform_code.clone())
        .await
        .map_err(|e| FetchModelsError::from_status(0, e))?;
    if active.is_none() {
        return Err(FetchModelsError::NotFound {
            code: 0,
            message: format!("plugin platform not installed: {platform_code}"),
        });
    }
    // 包级停用（#363 停用只翻 plugin_package.enabled，plugin_entry.status 仍为 'active'，
    // 上一条检查拦不住）→ 同样拒绝刷新。
    let disabled = aidog_db::disabled_package_platform_codes(db)
        .await
        .map_err(|e| FetchModelsError::from_status(0, e))?;
    if disabled.iter().any(|code| code == &platform_code) {
        return Err(FetchModelsError::NotFound {
            code: 0,
            message: format!("plugin platform disabled: {platform_code}"),
        });
    }
    // 获准端点约束：只向插件 preset 申报的端点发送查询。
    let preset = aidog_db::select_platform_presets(db)
        .await
        .map_err(|e| FetchModelsError::from_status(0, e))?
        .into_iter()
        .find(|p| p.code == platform_code);
    let Some(preset) = preset else {
        return Err(FetchModelsError::NotFound {
            code: 0,
            message: format!("plugin platform preset missing: {platform_code}"),
        });
    };
    let (protocol, base_url) = approved_endpoint(&preset.preset_data)?;
    // 用户平台行的 api_key（解密）与代理开关；尚未创建平台配置时匿名、缺省直连。
    let (api_key, extra) = aidog_db::platform_auth_for_code(db, platform_code.clone())
        .await
        .map_err(|e| FetchModelsError::from_status(0, e))?
        .unwrap_or_default();
    let db_arc = std::sync::Arc::new(db.clone());
    let settings = gateway::http_client::load_proxy_client_settings(&db_arc).await;
    let use_proxy = gateway::http_client::should_use_proxy(
        &settings,
        gateway::http_client::ProxyAttribution::Platform(
            gateway::http_client::ProxySwitch::from_extra(&extra),
        ),
    );
    let client = gateway::http_client::build_http_client(&settings, 30, 10, use_proxy).await;
    let models = fetch_model_ids(db, client, &protocol, &base_url, &api_key).await?;
    let models = validate_refresh_ids(&models)?;
    aidog_db::replace_sideload_model_entries(db, platform_code, models.clone())
        .await
        .map_err(|e| FetchModelsError::from_status(0, format!("save models: {e}")))?;
    Ok(models)
}

/// 获准端点：preset 的 endpoints.default 首条 → (protocol, base_url)。
/// 宿主协议词表外（Unknown）或 mock / claude_code 端点不支持模型发现。
fn approved_endpoint(preset_data: &str) -> Result<(Protocol, String), FetchModelsError> {
    let fail = |m: String| FetchModelsError::from_status(0, m);
    let doc: serde_json::Value =
        serde_json::from_str(preset_data).map_err(|e| fail(format!("preset parse: {e}")))?;
    let endpoint = &doc["endpoints"]["default"][0];
    let protocol_raw = endpoint["protocol"].as_str().unwrap_or_default().trim();
    let base_url = endpoint["base_url"]
        .as_str()
        .unwrap_or_default()
        .trim()
        .to_string();
    if protocol_raw.is_empty() || base_url.is_empty() {
        return Err(fail("preset endpoint missing protocol or base_url".into()));
    }
    let protocol = Protocol::from_db_str(protocol_raw);
    if matches!(
        protocol,
        Protocol::Unknown | Protocol::Mock | Protocol::ClaudeCode
    ) {
        return Err(fail(format!(
            "protocol not supported for model discovery: {protocol_raw}"
        )));
    }
    Ok((protocol, base_url))
}

/// 刷新结果校验：模型 ID 非空且唯一；空清单、空 ID、重复 ID 一律失败（保留已保存模型）。
fn validate_refresh_ids(models: &[String]) -> Result<Vec<String>, FetchModelsError> {
    if models.is_empty() {
        return Err(FetchModelsError::from_status(
            0,
            "upstream returned no models",
        ));
    }
    let mut seen = std::collections::HashSet::new();
    for id in models {
        if id.trim().is_empty() {
            return Err(FetchModelsError::from_status(
                0,
                "upstream returned an empty model id",
            ));
        }
        if !seen.insert(id.as_str()) {
            return Err(FetchModelsError::from_status(
                0,
                format!("duplicate model id: {id}"),
            ));
        }
    }
    Ok(models.to_vec())
}

#[cfg(test)]
#[path = "test_model_fetch.rs"]
mod test_model_fetch;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn models_request_log_headers_match_protocol_without_credentials() {
        let ct_anthropic = aidog_db::registry::derive_client_type_for_platform(
            aidog_db::registry::PlatformCode("anthropic"),
        );
        let anthropic = models_request_headers_log(&ct_anthropic, &Protocol::Anthropic);
        assert!(anthropic.contains("x-api-key"));
        assert!(anthropic.contains("anthropic-version"));
        assert!(anthropic.contains("claude-cli/"));
        assert!(anthropic.contains("[REDACTED]"));

        let ct_openai =
            aidog_db::registry::derive_client_type_for_platform(aidog_db::registry::PlatformCode(
                "openai",
            ));
        let openai = models_request_headers_log(&ct_openai, &Protocol::OpenAI);
        assert!(openai.to_lowercase().contains("authorization"));
        assert!(openai.contains("api-key"));
        assert!(openai.contains("codex-tui/"));
        assert!(openai.contains("[REDACTED]"));
        // GET 无 body，不该带 Content-Type
        assert!(!openai.to_lowercase().contains("content-type"));

        let mut response = reqwest::header::HeaderMap::new();
        response.insert("content-type", "application/json".parse().unwrap());
        response.insert("set-cookie", "credential".parse().unwrap());
        let response = models_response_headers_log(&response);
        assert!(response.contains("content-type"));
        assert!(response.contains("[REDACTED]"));
        assert!(!response.contains("credential"));

        let url = redact_models_url("https://example.invalid/models?api_key=credential&region=eu");
        assert!(url.contains("region=eu"));
        assert!(!url.contains("credential"));
    }

    #[test]
    fn first_api_key_takes_first_line_and_trims() {
        assert_eq!(first_api_key("k1\nk2"), "k1");
        assert_eq!(first_api_key("  k1  \n k2"), "k1");
        assert_eq!(first_api_key("solo"), "solo");
        assert_eq!(first_api_key("  "), "");
        assert_eq!(first_api_key(""), "");
    }

    #[test]
    fn single_line_key_produces_legal_header_multiline_does_not() {
        // 症状复现：多行值是非法 header value（reqwest builder error 的来源）。
        let req = reqwest::Client::new()
            .get("https://example.invalid/v1/models")
            .header("Authorization", format!("Bearer {}", first_api_key("k1\nk2")));
        assert!(req.build().is_ok(), "first line must build a legal header");
        let bad = reqwest::Client::new()
            .get("https://example.invalid/v1/models")
            .header("Authorization", "Bearer k1\nk2");
        assert!(bad.build().is_err(), "raw multiline key is the reported bug");
    }

    #[test]
    fn auth_variant_for_401_403() {
        let e = FetchModelsError::from_status(401, "bad key");
        match e {
            FetchModelsError::Auth { code, message } => {
                assert_eq!(code, 401);
                assert_eq!(message, "bad key");
            }
            other => panic!("expected Auth, got {other:?}"),
        }
        assert!(matches!(
            FetchModelsError::from_status(403, "forbidden"),
            FetchModelsError::Auth { .. }
        ));
    }

    #[test]
    fn notfound_variant_for_404() {
        let e = FetchModelsError::from_status(404, "no route");
        match e {
            FetchModelsError::NotFound { code, message } => {
                assert_eq!(code, 404);
                assert_eq!(message, "no route");
            }
            other => panic!("expected NotFound, got {other:?}"),
        }
    }

    #[test]
    fn other_variant_for_rest_including_zero() {
        assert!(matches!(
            FetchModelsError::from_status(500, "boom"),
            FetchModelsError::Other { .. }
        ));
        assert!(matches!(
            FetchModelsError::from_status(0, "network"),
            FetchModelsError::Other { .. }
        ));
    }

    #[test]
    fn serialize_tag_kind_for_frontend_dispatch() {
        let e = FetchModelsError::Auth {
            code: 401,
            message: "invalid".into(),
        };
        let v = serde_json::to_value(&e).unwrap();
        assert_eq!(v["kind"], "Auth");
        assert_eq!(v["code"], 401);
        assert_eq!(v["message"], "invalid");
    }
}
