use super::*;

#[test]
fn opencode_zen_fallback_user_key_wins() {
    assert_eq!(opencode_zen_fallback("$realkey", true), "$realkey");
    assert_eq!(opencode_zen_fallback("$realkey", false), "$realkey");
}

#[test]
fn opencode_zen_fallback_empty_zen_to_literal() {
    assert_eq!(opencode_zen_fallback("", true), "$opencode");
    assert_eq!(opencode_zen_fallback("   ", true), "$opencode");
}

#[test]
fn opencode_zen_fallback_non_zen_passthrough_empty() {
    assert_eq!(opencode_zen_fallback("", false), "");
}

// ── 透传分支不调 convert_request（结构性确认）──
// ClaudeCode 命中拦截分支后直接 return handle_passthrough，
// handle_passthrough 不引用 convert_request / build_upstream_headers / apply_client_headers。
#[test]
fn same_protocol_passthrough_condition() {
    // 入站 anthropic + 平台显式 anthropic 端点 → 透传
    let source = "anthropic";
    let matched: Option<super::Protocol> = Some(super::Protocol::Anthropic);
    let pass = matched
        .as_ref()
        .map(|p| format!("{:?}", p).to_lowercase() == source)
        .unwrap_or(false);
    assert!(pass, "exact-protocol endpoint must passthrough");

    // 入站 openai_responses 回退到 openai 端点 → 跨协议，不透传
    let source = "openai_responses";
    let matched: Option<super::Protocol> = Some(super::Protocol::OpenAI);
    let pass = matched
        .as_ref()
        .map(|p| format!("{:?}", p).to_lowercase() == source)
        .unwrap_or(false);
    assert!(
        !pass,
        "openai_responses→openai fallback must NOT passthrough (needs conversion)"
    );

    // 无匹配端点 → 不透传（走 convert_request 转 platform_type）
    let matched: Option<super::Protocol> = None;
    let pass = matched
        .as_ref()
        .map(|p| format!("{:?}", p).to_lowercase() == "openai")
        .unwrap_or(false);
    assert!(!pass, "no matched endpoint must NOT passthrough");
}

// ── coding-plan 平台端点选择：anthropic 入站不得落到非 coding endpoint(coding key→401) ──
#[test]
fn select_endpoint_coding_plan_exclusivity() {
    use super::super::models::{PlatformEndpoint, Protocol};
    use super::select_endpoint_for_protocol as sel;
    let ep = |proto: Protocol, url: &str, cp: bool| PlatformEndpoint {
        protocol: proto,
        protocol_raw: None,
        base_url: url.to_string(),
        client_type: "claude_code".to_string(),
        coding_plan: cp,
    };

    // ── Kimi coding plan：唯一 openai coding endpoint，anthropic 入站须选 coding(转换) ──
    let kimi_cp = vec![ep(Protocol::OpenAI, "https://api.kimi.com/coding/v1", true)];
    let m = sel(&kimi_cp, &Protocol::Anthropic)
        .expect("anthropic inbound must resolve to coding endpoint");
    assert_eq!(m.base_url, "https://api.kimi.com/coding/v1");
    assert!(
        m.coding_plan,
        "selected endpoint must be the coding endpoint"
    );
    // openai 入站同样落 coding endpoint
    let m = sel(&kimi_cp, &Protocol::OpenAI).unwrap();
    assert!(m.coding_plan);

    // ── Kimi 跨 host 防 401（核心约束）：openai coding host=api.kimi.com，
    //    anthropic endpoint host=api.moonshot.cn（cp=false，需另一把常规 key）。
    //    两 host 不同 → 加固后**不采纳**该 anthropic 端点，anthropic 入站回退 openai coding 转换。
    //    coding key 绝不打到 moonshot.cn（否则 401 连累整个平台 auto_disabled）。 ──
    let kimi_cp_legacy = vec![
        ep(Protocol::OpenAI, "https://api.kimi.com/coding/v1", true),
        ep(
            Protocol::Anthropic,
            "https://api.moonshot.cn/anthropic",
            false,
        ),
    ];
    let m = sel(&kimi_cp_legacy, &Protocol::Anthropic).unwrap();
    assert_eq!(
        m.base_url, "https://api.kimi.com/coding/v1",
        "anthropic inbound on coding platform must NOT pick the cross-host non-coding anthropic endpoint"
    );
    assert!(m.coding_plan);

    // ── 非 coding-plan 平台(GLM 常规双端点)：anthropic 入站正常选 anthropic endpoint(行为不变) ──
    let glm = vec![
        ep(
            Protocol::OpenAI,
            "https://open.bigmodel.cn/api/paas/v4",
            false,
        ),
        ep(
            Protocol::Anthropic,
            "https://open.bigmodel.cn/api/anthropic",
            false,
        ),
    ];
    let m = sel(&glm, &Protocol::Anthropic).unwrap();
    assert_eq!(m.base_url, "https://open.bigmodel.cn/api/anthropic");
    assert!(!m.coding_plan);
    // openai 入站选 openai endpoint
    let m = sel(&glm, &Protocol::OpenAI).unwrap();
    assert_eq!(m.base_url, "https://open.bigmodel.cn/api/paas/v4");

    // ── GLM Coding Plan(openai coding cp=true + anthropic cp=true，同 host)：「同协议优先于转换」──
    // anthropic(Claude Code)入站 → 选 anthropic coding 端点原协议直发，不得回退 openai coding 转换。
    let glm_cp = vec![
        ep(
            Protocol::OpenAI,
            "https://open.bigmodel.cn/api/coding/paas/v4",
            true,
        ),
        ep(
            Protocol::Anthropic,
            "https://open.bigmodel.cn/api/anthropic",
            true,
        ),
    ];
    let m = sel(&glm_cp, &Protocol::Anthropic)
        .expect("anthropic inbound must resolve to the anthropic coding endpoint");
    assert_eq!(
        m.base_url, "https://open.bigmodel.cn/api/anthropic",
        "GLM coding plan: anthropic inbound must use anthropic coding endpoint (no openai conversion)"
    );
    assert!(
        m.coding_plan,
        "selected endpoint must be the coding endpoint"
    );
    // openai 入站仍选 openai coding 端点
    let m = sel(&glm_cp, &Protocol::OpenAI).unwrap();
    assert_eq!(m.base_url, "https://open.bigmodel.cn/api/coding/paas/v4");
    assert!(m.coding_plan);

    // ── GLM 形态（真实 DB 数据）：openai coding cp=true + anthropic cp=FALSE，同 host ──
    // 加固后：anthropic 入站凭「与 openai coding 端点同 host(open.bigmodel.cn)、同一把 key 通用」
    // 采纳该 cp=false anthropic 端点原协议直发，**无需 migration 把它标 cp=true**。
    let glm_cp_real = vec![
        ep(
            Protocol::OpenAI,
            "https://open.bigmodel.cn/api/coding/paas/v4",
            true,
        ),
        ep(
            Protocol::Anthropic,
            "https://open.bigmodel.cn/api/anthropic",
            false,
        ),
    ];
    let m = sel(&glm_cp_real, &Protocol::Anthropic)
        .expect("anthropic inbound must resolve to the same-host anthropic endpoint");
    assert_eq!(
        m.base_url, "https://open.bigmodel.cn/api/anthropic",
        "GLM (anthropic ep cp=false, same host): anthropic inbound must use anthropic endpoint, no conversion"
    );
    // openai 入站仍走 openai coding 端点
    let m = sel(&glm_cp_real, &Protocol::OpenAI).unwrap();
    assert_eq!(m.base_url, "https://open.bigmodel.cn/api/coding/paas/v4");
    assert!(m.coding_plan);

    // ── 非 coding-plan：openai_responses 无 Responses endpoint → 回退 openai(行为不变) ──
    let openai_only = vec![ep(Protocol::OpenAI, "https://api.deepseek.com/v1", false)];
    let m = sel(&openai_only, &Protocol::OpenAIResponses).unwrap();
    assert_eq!(m.base_url, "https://api.deepseek.com/v1");
    // 跨协议回退扩展：gemini 入站现在回退到 openai endpoint（而非 None）
    let m = sel(&openai_only, &Protocol::Gemini).expect("gemini must fallback to openai");
    assert_eq!(m.base_url, "https://api.deepseek.com/v1");
}

// ── endpoint_host：scheme/端口/路径/userinfo/大小写 边界 ──
#[test]
fn endpoint_host_extraction() {
    use super::endpoint_host as host;
    assert_eq!(
        host("https://open.bigmodel.cn/api/anthropic").as_deref(),
        Some("open.bigmodel.cn")
    );
    assert_eq!(
        host("https://open.bigmodel.cn/api/coding/paas/v4").as_deref(),
        Some("open.bigmodel.cn")
    );
    // 端口被剥离
    assert_eq!(
        host("http://localhost:8080/v1").as_deref(),
        Some("localhost")
    );
    // 大小写归一
    assert_eq!(
        host("https://API.Kimi.COM/coding/v1").as_deref(),
        Some("api.kimi.com")
    );
    // userinfo 被剥离
    assert_eq!(
        host("https://user:pass@api.moonshot.cn/anthropic").as_deref(),
        Some("api.moonshot.cn")
    );
    // 无 scheme 也能取 host
    assert_eq!(
        host("api.moonshot.cn/anthropic").as_deref(),
        Some("api.moonshot.cn")
    );
    // 跨 host 判定：GLM 同 host，Kimi 异 host
    assert_eq!(
        host("https://open.bigmodel.cn/api/coding/paas/v4"),
        host("https://open.bigmodel.cn/api/anthropic")
    );
    assert_ne!(
        host("https://api.kimi.com/coding/v1"),
        host("https://api.moonshot.cn/anthropic")
    );
    // 空 / 不可解析 → None（保守，不视为同 host）
    assert_eq!(host(""), None);
    assert_eq!(host("https://"), None);
}

// ── UA → 透传协议推断：claude-cli→anthropic / codex→openai_responses / 其它→None ──
#[test]
fn infer_passthrough_protocol_from_ua_mapping() {
    use super::infer_passthrough_protocol_from_ua as infer;
    // Claude Code 家族（全部含 claude-cli 前缀）
    assert_eq!(
        infer("claude-cli/1.0.117 (external, cli)"),
        Some(Protocol::Anthropic)
    );
    assert_eq!(
        infer("claude-cli/1.0.117 (external, claude-vscode, agent-sdk/0.1.30)"),
        Some(Protocol::Anthropic)
    );
    // Codex 家族（codex_cli_rs / Codex/ / codex desktop / codex-vscode；大小写不敏感）
    assert_eq!(
        infer("codex_cli_rs/0.38.0 (MacOS; arm64) Terminal"),
        Some(Protocol::OpenAIResponses)
    );
    assert_eq!(infer("Codex/0.38.0"), Some(Protocol::OpenAIResponses));
    assert_eq!(
        infer("codex desktop/0.38.0"),
        Some(Protocol::OpenAIResponses)
    );
    assert_eq!(
        infer("codex-vscode/0.38.0"),
        Some(Protocol::OpenAIResponses)
    );
    // 不识别（Cursor / Windsurf / gemini-cli / 未知 / 空）→ None
    assert_eq!(infer("Cursor/0.50.7"), None);
    assert_eq!(infer("Windsurf/1.5.0"), None);
    assert_eq!(infer("gemini-cli/0.1.0"), None);
    assert_eq!(infer("curl/8.0"), None);
    assert_eq!(infer(""), None);
}

// ── UA 透传三级回退分支判定（镜像插入点逻辑：matched_ep==None 时按 UA 推断）──
// 级别 1：UA 命中 + 平台有该协议 endpoint → 透传 wire = UA 协议。
// 级别 2：UA 命中 + 平台无该协议 endpoint → 回退（不透传）。
// 级别 3：UA 不识别 → 回退（不透传）。
#[test]
fn ua_passthrough_three_level_fallback() {
    use super::infer_passthrough_protocol_from_ua as infer;
    // 模拟平台端点协议集合
    let try_passthrough =
        |ua: &str, platform_protos: &[Protocol], source_matched: bool| -> Option<Protocol> {
            // path 已被支持（source_matched=true）→ 不介入
            if source_matched {
                return None;
            }
            // matched_ep == None → 尝试 UA 推断
            let p = infer(ua)?;
            // 平台需确有该协议 endpoint
            if platform_protos.contains(&p) {
                Some(p)
            } else {
                None
            }
        };
    // 级别 1：codex UA + 平台有 openai_responses → 透传该协议
    assert_eq!(
        try_passthrough(
            "codex_cli_rs/0.38.0",
            &[Protocol::OpenAIResponses, Protocol::Anthropic],
            false
        ),
        Some(Protocol::OpenAIResponses)
    );
    // 级别 1：claude-cli + 平台有 anthropic → 透传 anthropic
    assert_eq!(
        try_passthrough(
            "claude-cli/1.0.117 (external, cli)",
            &[Protocol::Anthropic],
            false
        ),
        Some(Protocol::Anthropic)
    );
    // 级别 2：codex UA 但平台只有 openai（无 openai_responses）→ 回退
    assert_eq!(
        try_passthrough(
            "codex_cli_rs/0.38.0",
            &[Protocol::OpenAI, Protocol::Anthropic],
            false
        ),
        None
    );
    // 级别 3：UA 不识别 → 回退
    assert_eq!(
        try_passthrough(
            "Cursor/0.50.7",
            &[Protocol::Anthropic, Protocol::OpenAIResponses],
            false
        ),
        None
    );
    // 级别 0：path 已被平台支持（source_matched）→ 不介入，UA 不参与
    assert_eq!(
        try_passthrough("codex_cli_rs/0.38.0", &[Protocol::OpenAIResponses], true),
        None
    );
}

// ── 透传 model remap：仅 patch model 字段，messages/tools 结构原样保留 ──

// ── bugfix: s2-bug1-target-protocol ──
// endpoint 匹配失败时，target_protocol 必须落 5 协议之一。
// 当平台类型为非 wire protocol（sensenova/glm/kimi 等）且 endpoints 为空时，
// select_endpoint_for_protocol 返回 None，fallback 到 platform_type 会导致 target_protocol 落库为平台名。
#[test]
fn select_endpoint_empty_endpoints_fallback_to_invalid_platform_type() {
    use super::super::models::{PlatformEndpoint, Protocol};
    use super::select_endpoint_for_protocol as sel;

    // 空 endpoints → None（任何 source_protocol）
    let empty: Vec<PlatformEndpoint> = vec![];
    assert!(sel(&empty, &Protocol::Anthropic).is_none());
    assert!(sel(&empty, &Protocol::OpenAI).is_none());
    assert!(sel(&empty, &Protocol::Gemini).is_none());

    // 跨协议回退扩展：anthropic/gemini 入站 + 仅 openai endpoint → 回退 openai（而非 None）
    let only_openai = vec![PlatformEndpoint {
        protocol: Protocol::OpenAI,
        protocol_raw: None,
        base_url: "https://api.example.com/v1".to_string(),
        client_type: "codex_tui".to_string(),
        coding_plan: false,
    }];
    let m = sel(&only_openai, &Protocol::Anthropic).expect("anthropic must fallback to openai");
    assert_eq!(m.protocol, Protocol::OpenAI);
    let m = sel(&only_openai, &Protocol::Gemini).expect("gemini must fallback to openai");
    assert_eq!(m.protocol, Protocol::OpenAI);

    // ─── 验收：endpoint 匹配失败时 target_protocol 不得落平台名 ───
    // sensenova 平台类型不是有效的 wire protocol，不能作为 target_protocol
    let sensenova_type = Protocol::SenseNova;
    let is_valid = |p: &Protocol| -> bool {
        matches!(
            p,
            Protocol::Anthropic
                | Protocol::OpenAI
                | Protocol::OpenAIResponses
                | Protocol::OpenAICompletions
                | Protocol::Gemini
        )
    };
    assert!(
        !is_valid(&sensenova_type),
        "SenseNova must not be a valid wire protocol"
    );

    // glm、kimi 等平台类型同样无效
    assert!(!is_valid(&Protocol::Glm));
    assert!(!is_valid(&Protocol::Kimi));
    assert!(!is_valid(&Protocol::MiniMax));

    // 5 个 wire protocol 有效
    assert!(is_valid(&Protocol::Anthropic));
    assert!(is_valid(&Protocol::OpenAI));
    assert!(is_valid(&Protocol::OpenAIResponses));
    assert!(is_valid(&Protocol::OpenAICompletions));
    assert!(is_valid(&Protocol::Gemini));
}

// ── 跨协议回退扩展（endpoint-cross-protocol-fallback task s1）──
#[test]
fn select_endpoint_cross_protocol_fallback() {
    use super::super::models::{PlatformEndpoint, Protocol};
    use super::select_endpoint_for_protocol as sel;
    let ep = |proto: Protocol, url: &str, cp: bool| PlatformEndpoint {
        protocol: proto,
        protocol_raw: None,
        base_url: url.to_string(),
        client_type: "claude_code".to_string(),
        coding_plan: cp,
    };

    // 1. anthropic 入站 + 仅 [openai] endpoint → 回退 openai endpoint（核心新行为）
    let openai_only = vec![ep(Protocol::OpenAI, "https://api.sensenova.com/v1", false)];
    let m = sel(&openai_only, &Protocol::Anthropic)
        .expect("anthropic inbound with only openai endpoint must fallback to openai");
    assert_eq!(m.protocol, Protocol::OpenAI);
    assert_eq!(m.base_url, "https://api.sensenova.com/v1");

    // 2. gemini 入站 + 仅 [openai] endpoint → 回退 openai
    let m = sel(&openai_only, &Protocol::Gemini)
        .expect("gemini inbound with only openai endpoint must fallback to openai");
    assert_eq!(m.protocol, Protocol::OpenAI);

    // 3. openai_completions 入站 + 仅 [openai] endpoint → 回退 openai
    let m = sel(&openai_only, &Protocol::OpenAICompletions)
        .expect("openai_completions inbound with only openai endpoint must fallback to openai");
    assert_eq!(m.protocol, Protocol::OpenAI);

    // 4. coding 平台(has coding_plan=true ep) + anthropic 入站无 anthropic coding ep → 走步骤 2 openai coding, 不落非 coding
    let kimi_cp = vec![ep(Protocol::OpenAI, "https://api.kimi.com/coding/v1", true)];
    let m = sel(&kimi_cp, &Protocol::Anthropic)
        .expect("anthropic inbound on coding platform must fallback to openai coding endpoint");
    assert_eq!(m.base_url, "https://api.kimi.com/coding/v1");
    assert!(
        m.coding_plan,
        "selected endpoint must be coding (401 protection)"
    );

    // 5. 同协议 endpoint 存在 → 直发不转换（现有行为回归）
    let multi = vec![
        ep(
            Protocol::Anthropic,
            "https://api.example.com/anthropic",
            false,
        ),
        ep(Protocol::OpenAI, "https://api.example.com/v1", false),
    ];
    let m = sel(&multi, &Protocol::Anthropic).unwrap();
    assert_eq!(m.protocol, Protocol::Anthropic);
    assert_eq!(m.base_url, "https://api.example.com/anthropic");

    // 6. openai_responses 入站 + 仅 [openai] endpoint → 回退 openai（现有行为回归, 验泛化未破坏）
    let m = sel(&openai_only, &Protocol::OpenAIResponses)
        .expect("openai_responses inbound with only openai endpoint must fallback to openai");
    assert_eq!(m.protocol, Protocol::OpenAI);

    // 7. 无任何 endpoint → None（边界）
    let empty: Vec<PlatformEndpoint> = vec![];
    assert!(
        sel(&empty, &Protocol::Anthropic).is_none(),
        "empty endpoints must return None"
    );
    assert!(sel(&empty, &Protocol::OpenAI).is_none());
    assert!(sel(&empty, &Protocol::Gemini).is_none());
}

/// 入站协议识别：带 /v1 与裸端点（客户端 base_url 已含版本段）等价。
#[test]
fn detect_source_protocol_bare_endpoint_without_v1() {
    use super::super::models::Protocol;
    use super::detect_source_protocol as d;

    // 带 /v1（既有行为，不回归）
    assert_eq!(d("/proxy/v1/messages"), Protocol::Anthropic);
    assert_eq!(d("/proxy/v1/chat/completions"), Protocol::OpenAI);
    assert_eq!(d("/proxy/v1/responses"), Protocol::OpenAIResponses);
    assert_eq!(d("/proxy/v1/models"), Protocol::OpenAI);
    assert_eq!(
        d("/v1beta/models/gemini-pro:generateContent"),
        Protocol::Gemini
    );

    // 裸端点（本次修复：省略 /v1 的 OpenAI 兼容客户端）
    assert_eq!(d("/proxy/chat/completions"), Protocol::OpenAI);
    assert_eq!(d("/chat/completions"), Protocol::OpenAI);
    assert_eq!(d("/proxy/responses"), Protocol::OpenAIResponses);
    assert_eq!(d("/proxy/embeddings"), Protocol::OpenAI);
    assert_eq!(d("/proxy/v1/rerank"), Protocol::OpenAI);
    assert_eq!(d("/v2/rerank"), Protocol::OpenAI);
    assert_eq!(d("/proxy/messages"), Protocol::Anthropic);

    // 例外：裸 /models 保持 anthropic（handle_models_list 依赖）
    assert_eq!(d("/proxy/models"), Protocol::Anthropic);

    // 未知路径仍回退 anthropic
    assert_eq!(d("/proxy/foo/bar"), Protocol::Anthropic);
}

/// 票 09：gemini 模型名只在 URL path 里，各形态都要取到，且方法段不混进模型名。
#[test]
fn model_from_gemini_path_extracts_model_segment() {
    use super::model_from_gemini_path as m;
    assert_eq!(
        m("/v1beta/models/gemini-2.5-pro:generateContent"),
        "gemini-2.5-pro"
    );
    assert_eq!(
        m("/v1beta/models/gemini-2.5-pro:streamGenerateContent"),
        "gemini-2.5-pro"
    );
    assert_eq!(
        m("/proxy/v1beta/models/gemini-1.5-flash:countTokens"),
        "gemini-1.5-flash"
    );
    // 无方法段 / 非 gemini 路径
    assert_eq!(m("/v1beta/models/gemini-2.5-pro"), "gemini-2.5-pro");
    assert_eq!(m("/v1/messages"), "");
}

#[test]
fn decision_endpoint_matches_systemone_suffix_variants() {
    assert!(is_decision_endpoint("/v1/systemone"));
    assert!(is_decision_endpoint("/proxy/v1/systemone"));
    assert!(is_decision_endpoint("/proxy/v1/systemone/"));
    assert!(is_decision_endpoint("/anything/systemone"));
    assert!(!is_decision_endpoint("/v1/systemone/extra"));
    assert!(!is_decision_endpoint("/v1/messages"));
}

#[test]
fn decision_endpoint_prefers_typesafe_then_openai_family() {
    use super::super::models::{PlatformEndpoint, Protocol};
    let ep = |protocol| PlatformEndpoint {
        protocol,
        protocol_raw: None,
        base_url: "https://example.invalid/v1".into(),
        client_type: "default".into(),
        coding_plan: false,
    };
    let endpoints = vec![ep(Protocol::OpenAI), ep(Protocol::TypeSafe)];
    assert_eq!(
        select_endpoint_for_decision(&endpoints).unwrap().protocol,
        Protocol::TypeSafe
    );
    let endpoints = vec![ep(Protocol::OpenAIResponses), ep(Protocol::OpenAI)];
    assert_eq!(
        select_endpoint_for_decision(&endpoints).unwrap().protocol,
        Protocol::OpenAI
    );
}

// ── query 参数鉴权（ADR 0008 决策 3）：`?api_key=<group_name>` 提取 ──

#[test]
fn query_param_api_key_extracts_and_decodes() {
    // 基本提取
    assert_eq!(
        query_param("api_key=mygroup", "api_key"),
        Some("mygroup".to_string())
    );
    // 多参数（前 / 后位置都能取）
    assert_eq!(
        query_param("foo=1&api_key=g1&bar=2", "api_key"),
        Some("g1".to_string())
    );
    // 百分号解码（含保留字符）
    assert_eq!(
        query_param("api_key=my%20group%2Fkey", "api_key"),
        Some("my group/key".to_string())
    );
    // `+` → 空格（表单编码兼容）
    assert_eq!(query_param("api_key=a+b", "api_key"), Some("a b".to_string()));
}

#[test]
fn query_param_api_key_absent_or_empty_returns_none() {
    assert_eq!(query_param("", "api_key"), None);
    assert_eq!(query_param("foo=1&bar=2", "api_key"), None);
    // 空 / 纯空白值 → None（不产出空 token 破坏 header 优先链）
    assert_eq!(query_param("api_key=", "api_key"), None);
    assert_eq!(query_param("api_key=%20%20", "api_key"), None);
    // 同名多次出现取第一份（与常见服务端行为一致）
    assert_eq!(
        query_param("api_key=first&api_key=second", "api_key"),
        Some("first".to_string())
    );
    // 非法 % 序列原样保留（解码尽力而为，匹配不上 resolve_group 自然 404）
    assert_eq!(query_param("api_key=100%zz", "api_key"), Some("100%zz".to_string()));
    // 尾部截断的 %（i+3 越界）不 panic、不丢字符
    assert_eq!(query_param("api_key=a%2", "api_key"), Some("a%2".to_string()));
}

// ── ADR 0009：密钥通道候选 ──

fn hm(pairs: &[(&str, &str)]) -> axum::http::HeaderMap {
    let mut h = axum::http::HeaderMap::new();
    for (k, v) in pairs {
        h.append(
            axum::http::HeaderName::from_bytes(k.as_bytes()).unwrap(),
            v.parse().unwrap(),
        );
    }
    h
}

#[test]
fn key_candidates_follow_adr_0009_order() {
    let custom = vec![("x-token".to_string(), "Token {key}".to_string())];
    let h = hm(&[
        ("x-goog-api-key", "g5"),
        ("api-key", "g4"),
        ("x-api-key", "g3"),
        ("authorization", "Bearer g2"),
        ("x-token", "token g1"),
    ]);
    let keys: Vec<String> = key_candidates(&h, Some("key=g7&api_key=g6"), &custom)
        .into_iter()
        .map(|c| c.key)
        .collect();
    assert_eq!(keys, ["g1", "Bearer g2", "g2", "g3", "g4", "g5", "g6", "g7"]);
}

#[test]
fn key_candidates_keep_channel_and_wrapper_for_in_place_replacement() {
    let custom = vec![("x-token".to_string(), "Token {key}".to_string())];
    let c = key_candidates(&hm(&[("x-token", "token g1")]), None, &custom);
    assert_eq!(
        c,
        [KeyCandidate {
            key: "g1".into(),
            channel: KeyChannel::Header("x-token".into()),
            prefix: "token ".into(),
            suffix: String::new(),
        }]
    );
    let c = key_candidates(&hm(&[("authorization", "Key g2")]), None, &[]);
    assert_eq!(c[1].prefix, "Key ");
    assert_eq!(c[1].key, "g2");
    let c = key_candidates(&hm(&[]), Some("key=g3"), &[]);
    assert_eq!(c[0].channel, KeyChannel::Query("key"));
}

#[test]
fn key_candidates_skip_empty_and_non_matching_template() {
    let custom = vec![("x-token".to_string(), "Token {key}".to_string())];
    let h = hm(&[("x-token", "Basic g1"), ("x-api-key", "  "), ("authorization", "Bearer ")]);
    let keys: Vec<String> = key_candidates(&h, Some("api_key="), &custom)
        .into_iter()
        .map(|c| c.key)
        .collect();
    assert_eq!(keys, ["Bearer"], "模板不匹配 / 空值都不产出");
}

#[test]
fn custom_key_channels_only_from_explicit_auth_config() {
    let extras = [
        String::new(),
        r#"{"other":1}"#.to_string(),
        r#"{"auth_header":"X-Token"}"#.to_string(),
        r#"{"auth_template":"Key {key}"}"#.to_string(),
        r#"{"auth_header":"X-A","auth_template":"no placeholder"}"#.to_string(),
    ];
    assert_eq!(
        custom_key_channels(&extras),
        [
            ("x-token".to_string(), "Bearer {key}".to_string()),
            ("authorization".to_string(), "Key {key}".to_string()),
        ]
    );
}

#[test]
fn custom_key_header_names_exclude_default_channels() {
    let custom = [
        ("x-token".to_string(), "{key}".to_string()),
        ("authorization".to_string(), "Key {key}".to_string()),
        ("x-token".to_string(), "T {key}".to_string()),
        ("api-key".to_string(), "{key}".to_string()),
    ];
    assert_eq!(custom_key_header_names(&custom), ["x-token"]);
}

#[test]
fn group_hint_trims_and_ignores_blank() {
    let mut h = axum::http::HeaderMap::new();
    assert_eq!(endpoint::group_hint(&h), None);
    h.insert("x-aidog-group", "  g1 ".parse().unwrap());
    assert_eq!(endpoint::group_hint(&h).as_deref(), Some("g1"));
    h.insert("X-Aidog-Group", "   ".parse().unwrap());
    assert_eq!(endpoint::group_hint(&h), None);
}

// ── supported_protocols 约束端点选择（4dbbc7c4：OSS 模型被打到 commandcode anthropic 端点 400）──
#[test]
fn select_endpoint_for_model_respects_supported_protocols() {
    use super::super::models::{PlatformEndpoint, Protocol};
    use super::select_endpoint_for_model as sel_model;
    use super::select_endpoint_for_protocol as sel;
    let ep = |proto: Protocol, url: &str| PlatformEndpoint {
        protocol: proto,
        protocol_raw: None,
        base_url: url.to_string(),
        client_type: "default".to_string(),
        coding_plan: false,
    };

    // commandcode 形状：anthropic + openai 双端点，deepseek 只支持 openai 系（registry 实数据）
    let sup = aidog_db::test_support::package_supported_protocols("commandcode", "deepseek/deepseek-v4-flash")
        .expect("commandcode 包实数据应有该条目");
    assert!(!sup.contains(&Protocol::Anthropic));
    let cc = vec![
        ep(Protocol::Anthropic, "https://api.commandcode.ai/provider/v1"),
        ep(Protocol::OpenAI, "https://api.commandcode.ai/provider/v1"),
    ];
    // 无约束版选 anthropic（同协议直发）——bug 现状
    assert_eq!(
        sel(&cc, &Protocol::Anthropic).unwrap().protocol,
        Protocol::Anthropic
    );
    // 模型约束版改选 openai 端点（converter 跨协议转换出站）
    assert_eq!(
        sel_model(&cc, &Protocol::Anthropic, &sup).unwrap().protocol,
        Protocol::OpenAI
    );

    // 模型支持集含 anthropic（如 claude 条目）：行为与无约束版一致
    let claude_sup =
        aidog_db::test_support::package_supported_protocols("commandcode", "claude-sonnet-5-5").unwrap();
    assert!(claude_sup.contains(&Protocol::Anthropic));
    assert_eq!(
        sel_model(&cc, &Protocol::Anthropic, &claude_sup).unwrap().protocol,
        Protocol::Anthropic
    );
}

// ── 决策 / 向量端点选择消费 supported_protocols（第二轮审查缺口 1，4dbbc7c4 同族）──
#[test]
fn select_endpoint_for_decision_model_respects_supported_protocols() {
    use super::super::models::{PlatformEndpoint, Protocol};
    use super::select_endpoint_for_decision_model as sel;
    let ep = |proto: Protocol, url: &str| PlatformEndpoint {
        protocol: proto,
        protocol_raw: None,
        base_url: url.to_string(),
        client_type: "default".to_string(),
        coding_plan: false,
    };
    // 平台 typesafe + openai 双端点；模型只支持 openai → 约束版选 openai（旧码硬序选 typesafe）
    let eps = vec![ep(Protocol::TypeSafe, "https://x/v1"), ep(Protocol::OpenAI, "https://x/v1")];
    assert_eq!(
        sel(&eps, &[Protocol::OpenAI]).unwrap().protocol,
        Protocol::OpenAI,
        "模型只支持 openai 时决策端点须落 openai，不得按硬序打 typesafe"
    );
    // 模型支持 typesafe：硬序首位不变
    assert_eq!(sel(&eps, &[Protocol::TypeSafe]).unwrap().protocol, Protocol::TypeSafe);
    // 无数据（空集）：全回落硬序 typesafe（零行为变更）
    assert_eq!(sel(&eps, &[]).unwrap().protocol, Protocol::TypeSafe);
    // 子集无匹配：回落全量（理论可达兜底）
    assert_eq!(sel(&eps, &[Protocol::Anthropic]).unwrap().protocol, Protocol::TypeSafe);
}

#[test]
fn select_endpoint_for_openai_family_model_respects_supported_protocols() {
    use super::super::models::{PlatformEndpoint, Protocol};
    use super::select_endpoint_for_openai_family_model as sel;
    let ep = |proto: Protocol, url: &str| PlatformEndpoint {
        protocol: proto,
        protocol_raw: None,
        base_url: url.to_string(),
        client_type: "default".to_string(),
        coding_plan: false,
    };
    // 平台 openai + openai_completions；模型只支持 completions → 旧码抓 openai（400），约束版选 completions
    let eps = vec![
        ep(Protocol::OpenAI, "https://x/v1"),
        ep(Protocol::OpenAICompletions, "https://x/legacy/v1"),
    ];
    assert_eq!(
        sel(&eps, &[Protocol::OpenAICompletions]).unwrap().protocol,
        Protocol::OpenAICompletions,
        "模型只支持 completions 时向量端点须落 completions，不得按硬序抓 openai"
    );
    // 无数据：全回落 openai
    assert_eq!(sel(&eps, &[]).unwrap().protocol, Protocol::OpenAI);
    // 子集无匹配：回落 openai
    assert_eq!(sel(&eps, &[Protocol::Anthropic]).unwrap().protocol, Protocol::OpenAI);
}
