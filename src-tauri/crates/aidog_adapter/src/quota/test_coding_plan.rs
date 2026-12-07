//! Coding plan 族等价测试（quota-scripts T4）：glm / kimi / minimax 系 registry 脚本 +
//! 本地 axum stub，逐平台断言 PlatformQuota 字段级一致。ISO 毫秒格式以 t3a 实测样例为准：
//! 1750000000000 → `2025-06-15T15:06:40+00:00`，1750000000123 → `2025-06-15T15:06:40.123+00:00`。
//! 同族协议正文拷贝（glm 4 份 / kimi 2 份 / minimax cn 2 份），各代码点独立跑防漂移。
use super::script::{CustomQueryCtx, run_custom_query};
use super::test_stub::{spawn_capture, spawn_stub};
use aidog_db::registry;

/// 脚本一律从全部插件包合成的文档取（纯函数，不碰全局缓存）。
fn script_for(code: &str) -> String {
    registry::quota_scripts_in(aidog_db::test_support::package_presets(), code)
        .unwrap_or_default()
        .into_iter()
        .next()
        .map(|v| v.script)
        .unwrap_or_else(|| panic!("registry {code} 无 quota 脚本"))
}

fn retarget(script: &str, host: &str, stub: &str) -> String {
    let out = script.replace(host, stub);
    assert!(out != *script, "脚本未含 host 常量 {host}，retarget 失效");
    out
}

async fn run(script: &str, base_url: &str) -> crate::quota::PlatformQuota {
    run_custom_query(
        None,
        CustomQueryCtx {
            base_url: base_url.to_string(),
            api_key: "sk-test".into(),
            extra: String::new(),
            protocol_code: String::new(),
        },
        script,
        0,
    )
    .await
}

/// glm 族脚本（open.bigmodel.cn / api.z.ai 两个 host 常量都改指 stub）。
async fn glm_stub(code: &str, status: u16, body: &'static str) -> crate::quota::PlatformQuota {
    let stub = spawn_stub(status, body).await;
    let s = retarget(&script_for(code), "https://open.bigmodel.cn", &stub);
    let s = retarget(&s, "https://api.z.ai", &stub);
    run(&s, &stub).await
}

// ── glm（zhipu）────────────────────────────────────────────

#[tokio::test]
async fn glm_all_family_codes_classify_units_and_level() {
    for code in ["glm", "glm_en", "glm_coding", "glm_coding_en"] {
        let q = glm_stub(
            code,
            200,
            r#"{"success":true,"data":{"level":"Max","limits":[
                {"type":"TOKENS_LIMIT","unit":3,"percentage":42.0,"nextResetTime":1750000000000},
                {"type":"TOKENS_LIMIT","unit":6,"percentage":80.0,"nextResetTime":1750000000123},
                {"type":"TIME_LIMIT","percentage":10.0,"usage":"5","remaining":"2","nextResetTime":1750000000000}
            ]}}"#,
        )
        .await;
        assert!(q.success, "{code}: {:?}", q.error);
        let cp = q.coding_plan.as_ref().unwrap();
        assert_eq!(cp.level.as_deref(), Some("Max"));
        let t = &cp.tiers;
        assert_eq!(t.len(), 3, "{code}");
        // 输出固定顺序 five_hour, weekly_limit, mcp_monthly
        assert_eq!(t[0].name, "five_hour");
        assert!((t[0].utilization - 42.0).abs() < 1e-9);
        assert_eq!(t[0].resets_at.as_deref(), Some("2025-06-15T15:06:40+00:00"));
        assert!(
            t[0].limit.is_none() && t[0].remaining.is_none(),
            "five_hour 恒不带绝对量"
        );
        assert_eq!(t[1].name, "weekly_limit");
        assert_eq!(
            t[1].resets_at.as_deref(),
            Some("2025-06-15T15:06:40.123+00:00")
        );
        assert_eq!(t[2].name, "mcp_monthly");
        assert!((t[2].utilization - 10.0).abs() < 1e-9);
        // mcp 绝对量 parse_f64 字符串双兼容
        assert_eq!(t[2].limit, Some(5.0));
        assert_eq!(t[2].remaining, Some(2.0));
    }
}

#[tokio::test]
async fn glm_unclassified_fill_and_mcp_zero_percent() {
    // unit 3 占 five_hour；无 unit 6 → unclassified（None-first 再升序）填 weekly
    let q = glm_stub(
        "glm",
        200,
        r#"{"data":{"level":"pro","limits":[
            {"type":"TOKENS_LIMIT","unit":3,"percentage":10.0,"nextResetTime":100},
            {"type":"TOKENS_LIMIT","unit":9,"percentage":11.0},
            {"type":"TOKENS_LIMIT","unit":4,"percentage":12.0,"nextResetTime":50},
            {"type":"TIME_LIMIT","percentage":0.0,"usage":0,"remaining":0}
        ]}}"#,
    )
    .await;
    assert!(q.success, "{:?}", q.error);
    let t = &q.coding_plan.unwrap().tiers;
    assert_eq!(t.len(), 3);
    assert_eq!(t[0].name, "five_hour");
    assert_eq!(
        t[0].resets_at.as_deref(),
        Some("1970-01-01T00:00:00.100+00:00")
    );
    assert_eq!(t[1].name, "weekly_limit");
    // None-first：unit=9 无 reset 排前占 weekly
    assert_eq!(t[1].utilization, 11.0);
    assert_eq!(t[2].name, "mcp_monthly");
    assert_eq!(t[2].utilization, 0.0);
    assert!(
        t[2].limit.is_none() && t[2].remaining.is_none(),
        "≤0 绝对量不带"
    );
}

#[tokio::test]
async fn glm_error_paths() {
    // success=false → error = msg
    let q = glm_stub("glm", 200, r#"{"success":false,"msg":"quota denied"}"#).await;
    assert!(!q.success);
    assert_eq!(q.error.as_deref(), Some("quota denied"));
    // msg 缺省 Unknown
    let q2 = glm_stub("glm", 200, r#"{"success":false}"#).await;
    assert_eq!(q2.error.as_deref(), Some("Unknown"));
    // data 键缺失
    let q3 = glm_stub("glm", 200, r#"{"success":true}"#).await;
    assert_eq!(q3.error.as_deref(), Some("Missing data field"));
    // data:null / 非对象 → 空 tiers 仍 success（serde Null 语义）
    let q4 = glm_stub("glm", 200, r#"{"success":true,"data":null}"#).await;
    assert!(q4.success, "{:?}", q4.error);
    assert!(q4.coding_plan.unwrap().tiers.is_empty());
    // body 为 JSON null → 缺 data 键 → Missing data field
    let q5 = glm_stub("glm", 200, "null").await;
    assert_eq!(q5.error.as_deref(), Some("Missing data field"));
}

#[tokio::test]
async fn glm_bare_authorization_header() {
    // glm 不加 Bearer 前缀（Rust 原实现裸 Authorization），capture stub 断言
    let (stub, log) = spawn_capture(vec![(
        "/api/monitor/usage/quota/limit",
        200,
        r#"{"data":{"level":null,"limits":[]}}"#,
    )])
    .await;
    let s = retarget(&script_for("glm"), "https://open.bigmodel.cn", &stub);
    let s = retarget(&s, "https://api.z.ai", &stub);
    let q = run(&s, &stub).await;
    assert!(q.success, "{:?}", q.error);
    let log = log.lock().unwrap();
    assert_eq!(log.len(), 1);
    assert_eq!(log[0].path, "/api/monitor/usage/quota/limit");
    assert_eq!(
        log[0].authorization, "sk-test",
        "glm 裸 Authorization 不加 Bearer"
    );
}

// ── kimi / kimi_coding ────────────────────────────────────

async fn kimi_run(code: &str, body: &'static str) -> crate::quota::PlatformQuota {
    let stub = spawn_stub(200, body).await;
    let s = retarget(&script_for(code), "https://api.kimi.com", &stub);
    run(&s, &stub).await
}

#[tokio::test]
async fn kimi_five_hour_and_weekly_formulas() {
    for code in ["kimi", "kimi_coding"] {
        let q = kimi_run(
            code,
            r#"{"limits":[{"detail":{"limit":100,"remaining":40,"resetTime":1750000000000}},
                 {"detail":{"limit":0,"remaining":0,"resetTime":"2026-01-01T00:00:00Z"}}],
                "usage":{"limit":200,"remaining":50,"resetTime":null}}"#,
        )
        .await;
        assert!(q.success, "{code}: {:?}", q.error);
        let cp = q.coding_plan.as_ref().unwrap();
        assert_eq!(cp.level, None, "kimi level 恒 null");
        let t = &cp.tiers;
        assert_eq!(t.len(), 3, "{code}");
        let first = &t[0];
        assert_eq!(first.name, "five_hour");
        assert!((first.utilization - 60.0).abs() < 1e-9, "(100-40)/100");
        assert_eq!(first.limit, Some(100.0), "暴露绝对 limit");
        assert_eq!(first.remaining, Some(40.0));
        assert_eq!(
            first.resets_at.as_deref(),
            Some("2025-06-15T15:06:40+00:00")
        );
        // limit=0 → 除零保护 util=0；字符串 resetTime 原样透传
        let second = &t[1];
        assert_eq!(second.utilization, 0.0);
        assert_eq!(second.resets_at.as_deref(), Some("2026-01-01T00:00:00Z"));
        let weekly = &t[2];
        assert_eq!(weekly.name, "weekly_limit");
        assert!((weekly.utilization - 75.0).abs() < 1e-9);
        assert_eq!(weekly.resets_at, None);
        assert_eq!(weekly.limit, Some(200.0));
    }
}

#[tokio::test]
async fn kimi_default_bucket_and_null_usage() {
    // detail:null → 缺省桶 limit=1.0 remaining=0.0（util=100，= Rust unwrap_or(1.0)）；
    // usage:null（键存在值 null）→ 默认桶 weekly
    let q = kimi_run("kimi", r#"{"limits":[{"detail":null}],"usage":null}"#).await;
    assert!(q.success, "{:?}", q.error);
    let t = &q.coding_plan.unwrap().tiers;
    assert_eq!(t.len(), 2);
    assert_eq!(t[0].limit, Some(1.0));
    assert_eq!(t[0].remaining, Some(0.0));
    assert!(
        (t[0].utilization - 100.0).abs() < 1e-9,
        "缺省 1.0/0.0 → 已用满"
    );
    assert_eq!(t[1].name, "weekly_limit");
    assert_eq!(t[1].limit, Some(1.0));

    // usage 键缺失 → 只有 five_hour 桶
    let q2 = kimi_run("kimi", r#"{"limits":[]}"#).await;
    assert!(q2.coding_plan.unwrap().tiers.is_empty());
}

// ── minimax / minimax_coding / minimax_en ─────────────────

async fn minimax_run(code: &str, host: &str, body: &'static str) -> crate::quota::PlatformQuota {
    let stub = spawn_stub(200, body).await;
    let s = retarget(&script_for(code), host, &stub);
    run(&s, &stub).await
}

#[tokio::test]
async fn minimax_general_bucket_counts() {
    for (code, host) in [
        ("minimax", "https://api.minimaxi.com"),
        ("minimax_coding", "https://api.minimax.cn"),
        ("minimax_en", "https://api.minimax.io"),
    ] {
        let q = minimax_run(
            code,
            host,
            r#"{"base_resp":{"status_code":0},
                "model_remains":[{"model_name":"general",
                    "current_interval_remaining_percent":70.5,"end_time":1750000000123,
                    "current_weekly_status":1,"current_weekly_remaining_percent":25.0,
                    "weekly_end_time":1750000000000,
                    "current_weekly_total_count":200,"current_weekly_usage_count":50}]}"#,
        )
        .await;
        assert!(q.success, "{code}: {:?}", q.error);
        let t = &q.coding_plan.as_ref().unwrap().tiers;
        assert_eq!(t.len(), 2, "{code}");
        assert_eq!(t[0].name, "five_hour");
        assert!((t[0].utilization - 29.5).abs() < 1e-9, "100-70.5");
        assert_eq!(
            t[0].resets_at.as_deref(),
            Some("2025-06-15T15:06:40.123+00:00")
        );
        assert_eq!(t[1].name, "weekly_limit");
        assert!((t[1].utilization - 75.0).abs() < 1e-9);
        assert_eq!(t[1].limit, Some(200.0), "次数型带绝对 limit");
        assert_eq!(t[1].remaining, Some(150.0));
    }
}

#[tokio::test]
async fn minimax_weekly_status_and_token_type() {
    // status=0 → 跳过 weekly（回归：旧行为不建桶）
    let q = minimax_run(
        "minimax",
        "https://api.minimaxi.com",
        r#"{"model_remains":[{"model_name":"general",
            "current_interval_remaining_percent":80.0,
            "current_weekly_status":0,"current_weekly_remaining_percent":10.0}]}"#,
    )
    .await;
    let t = &q.coding_plan.unwrap().tiers;
    assert_eq!(t.len(), 1);
    assert_eq!(t[0].name, "five_hour");

    // status=2 → 已用满仍显示；token 型（无 counts）→ limit/remaining null
    let q2 = minimax_run(
        "minimax",
        "https://api.minimaxi.com",
        r#"{"model_remains":[{"model_name":"general",
            "current_interval_remaining_percent":80.0,
            "current_weekly_status":2,"current_weekly_remaining_percent":0.0}]}"#,
    )
    .await;
    let t2 = &q2.coding_plan.unwrap().tiers;
    assert_eq!(t2.len(), 2);
    assert!((t2[1].utilization - 100.0).abs() < 1e-9);
    assert!(t2[1].limit.is_none() && t2[1].remaining.is_none());
}

#[tokio::test]
async fn minimax_base_resp_errors_and_empty_remains() {
    // base_resp 非 0 → API error 文案
    let q = minimax_run(
        "minimax",
        "https://api.minimaxi.com",
        r#"{"base_resp":{"status_code":1001,"status_msg":"invalid key"}}"#,
    )
    .await;
    assert!(!q.success);
    assert_eq!(
        q.error.as_deref(),
        Some("API error (code 1001): invalid key")
    );

    // msg 缺省 Unknown
    let q2 = minimax_run(
        "minimax",
        "https://api.minimaxi.com",
        r#"{"base_resp":{"status_code":5}}"#,
    )
    .await;
    assert_eq!(q2.error.as_deref(), Some("API error (code 5): Unknown"));

    // 无 general / 空 model_remains → success 空 tiers 不 panic
    let q3 = minimax_run(
        "minimax",
        "https://api.minimaxi.com",
        r#"{"model_remains":[{"model_name":"abab"}]}"#,
    )
    .await;
    assert!(q3.success, "{:?}", q3.error);
    assert!(q3.coding_plan.unwrap().tiers.is_empty());

    let q4 = minimax_run(
        "minimax_en",
        "https://api.minimax.io",
        r#"{"model_remains":[]}"#,
    )
    .await;
    assert!(q4.success);
    assert!(q4.coding_plan.unwrap().tiers.is_empty());
}

// ── commandcode（4 端点链：whoami → credits / subscriptions → summary）──

const CC_SUBS_BODY: &str = r#"{"data":{"planId":"individual-pro","status":"active",
    "currentPeriodStart":"2026-11-01T00:00:00Z","currentPeriodEnd":"2026-12-01T00:00:00Z"}}"#;
const CC_SUMMARY_BODY: &str = r#"{"totalCost":12.5,"totalCount":100,"periodBasis":"billing-period"}"#;

async fn cc_run(
    credits_body: &'static str,
) -> (
    crate::quota::PlatformQuota,
    std::sync::Arc<std::sync::Mutex<Vec<super::test_stub::Recorded>>>,
) {
    let (stub, log) = spawn_capture(vec![
        ("/alpha/whoami", 200, r#"{"org":{"id":"org_1","login":"u"}}"#),
        ("/alpha/billing/credits", 200, credits_body),
        ("/alpha/billing/subscriptions", 200, CC_SUBS_BODY),
        ("/alpha/usage/summary", 200, CC_SUMMARY_BODY),
    ])
    .await;
    let s = retarget(
        &script_for("commandcode"),
        "https://api.commandcode.ai",
        &stub,
    );
    let q = run(&s, &stub).await;
    (q, log)
}

#[tokio::test]
async fn commandcode_windows_balance_and_chain() {
    // 真实形状（2026-11-21 实测）：windowLimits 在 credits 响应顶层，与 credits 键平级；
    // planId 只在 subscriptions.data.planId，credits.credits 内无 planId
    let (q, log) = cc_run(
        r#"{"credits":{"belowThreshold":false,"creditThreshold":0.5,"monthlyCredits":25,
            "purchasedCredits":5,"freeCredits":2},
            "windowLimits":{"limited":true,"exceeded":null,
                "fiveHour":{"used":10,"cap":40,"exceeded":false,"resetAt":1750000000000},
                "weekly":{"used":70,"cap":200,"exceeded":false,"resetAt":1750000000123}},
            "sandboxAccess":true,"sandboxMinutes":0}"#,
    )
    .await;
    assert!(q.success, "{:?}", q.error);
    let cp = q.coding_plan.as_ref().unwrap();
    assert_eq!(cp.level.as_deref(), Some("individual-pro"));
    let t = &cp.tiers;
    assert_eq!(t.len(), 3);
    assert_eq!(t[0].name, "five_hour");
    assert!((t[0].utilization - 25.0).abs() < 1e-9, "used/cap = 10/40");
    assert_eq!(t[0].limit, Some(40.0));
    assert_eq!(t[0].remaining, Some(30.0));
    assert_eq!(
        t[0].resets_at.as_deref(),
        Some("2025-06-15T15:06:40+00:00"),
        "resetAt epoch ms → ISO"
    );
    assert_eq!(t[1].name, "weekly_limit");
    assert!((t[1].utilization - 35.0).abs() < 1e-9, "70/200");
    assert_eq!(
        t[1].resets_at.as_deref(),
        Some("2025-06-15T15:06:40.123+00:00")
    );
    // 月档对齐官方 CLI projectUsageView：monthlyCredits 是剩余额度，
    // 池 = max(套餐额度 individual-pro=30, 剩余 25) + 购买 5 + 免费 2 = 37，
    // 用量 = (37 − 32)/37；resets_at = subscriptions.data.currentPeriodEnd；
    // monthlyCredits 缺字段不输出
    assert_eq!(t[2].name, "monthly");
    assert!((t[2].utilization - 500.0 / 37.0).abs() < 1e-9, "(37−32)/37");
    assert_eq!(t[2].limit, Some(37.0));
    assert_eq!(t[2].remaining, Some(32.0));
    assert_eq!(
        t[2].resets_at.as_deref(),
        Some("2026-12-01T00:00:00Z"),
        "currentPeriodEnd ISO 字符串原样透传"
    );
    // 余额 = monthly + purchased + free；used = summary.totalCost；total = remaining + used
    let b = q.balance.as_ref().unwrap();
    assert!((b.remaining - 32.0).abs() < 1e-9);
    assert!((b.used.unwrap() - 12.5).abs() < 1e-9);
    assert!((b.total.unwrap() - 44.5).abs() < 1e-9);
    assert_eq!(b.currency, "USD");
    assert!(b.is_valid);
    // 链路顺序 + 参数透传 + Bearer
    let log = log.lock().unwrap();
    assert_eq!(log.len(), 4);
    assert_eq!(log[0].path, "/alpha/whoami?limits=1");
    assert!(log[1].path.starts_with("/alpha/billing/credits?orgId=org_1"));
    assert!(
        log[2]
            .path
            .starts_with("/alpha/billing/subscriptions?orgId=org_1")
    );
    assert!(
        log[3]
            .path
            .starts_with("/alpha/usage/summary?orgId=org_1&since=2026-11-01"),
        "summary 带 since=currentPeriodStart"
    );
    for r in log.iter() {
        assert_eq!(r.authorization, "Bearer sk-test");
    }
}

#[tokio::test]
async fn commandcode_error_paths() {
    // 缺省形态：无 windowLimits / monthlyCredits 键缺失 → 月档不输出，其余空 tiers；level 仍取 subs planId
    let (q, _) = cc_run(r#"{"credits":{"purchasedCredits":0,"freeCredits":0}}"#).await;
    assert!(q.success, "{:?}", q.error);
    let cp = q.coding_plan.unwrap();
    assert!(cp.tiers.is_empty());
    assert_eq!(cp.level.as_deref(), Some("individual-pro"));
    let b = q.balance.as_ref().unwrap();
    assert_eq!(b.remaining, 0.0);
    assert_eq!(b.used.unwrap(), 12.5, "used = summary.totalCost");
    assert_eq!(b.total, Some(12.5));

    // 401 → http.get 抛 HTTP 401，脚本透传
    let (stub, _) = spawn_capture(vec![(
        "/alpha/whoami",
        401,
        r#"{"success":false,"error":{"code":"UNAUTHORIZED"}}"#,
    )])
    .await;
    let s = retarget(
        &script_for("commandcode"),
        "https://api.commandcode.ai",
        &stub,
    );
    let q3 = run(&s, &stub).await;
    assert!(!q3.success);
    assert!(
        q3.error.as_deref().unwrap_or("").starts_with("HTTP 401"),
        "401 → error 透传: {:?}",
        q3.error
    );
}

#[tokio::test]
async fn commandcode_org_null_personal_account() {
    // 个人账号 whoami org:null（实锤 2026-11-21 request_log）：不带 orgId 照常取数，对齐官方 CLI
    let (stub, log) = spawn_capture(vec![
        (
            "/alpha/whoami",
            200,
            r#"{"success":true,"user":{"id":"u1","userName":"tester"},"org":null}"#,
        ),
        ("/alpha/billing/credits", 200, r#"{"credits":{"monthlyCredits":20,"purchasedCredits":0,"freeCredits":0}}"#),
        ("/alpha/billing/subscriptions", 200, CC_SUBS_BODY),
        ("/alpha/usage/summary", 200, CC_SUMMARY_BODY),
    ])
    .await;
    let s = retarget(
        &script_for("commandcode"),
        "https://api.commandcode.ai",
        &stub,
    );
    let q = run(&s, &stub).await;
    assert!(q.success, "{:?}", q.error);
    let l = log.lock().unwrap();
    assert_eq!(l[0].path, "/alpha/whoami?limits=1");
    assert_eq!(l[1].path, "/alpha/billing/credits", "org:null 不带 orgId 参数");
    assert_eq!(l[2].path, "/alpha/billing/subscriptions");
    assert_eq!(
        l[3].path, "/alpha/usage/summary?since=2026-11-01T00%3A00%3A00Z",
        "summary 只带 since"
    );
    let b = q.balance.as_ref().unwrap();
    assert_eq!(b.remaining, 20.0);
    assert_eq!(b.used.unwrap(), 12.5);
    assert_eq!(b.total, Some(32.5));
    // 月档 org:null 照常输出：池 = max(individual-pro 30, 剩余 20) = 30，用量 = (30−20)/30
    let t = &q.coding_plan.as_ref().unwrap().tiers;
    assert_eq!(t.len(), 1);
    assert_eq!(t[0].name, "monthly");
    assert!((t[0].utilization - 100.0 / 3.0).abs() < 1e-9, "(30−20)/30");
    assert_eq!(t[0].limit, Some(30.0));
    assert_eq!(t[0].remaining, Some(20.0));
    assert_eq!(t[0].resets_at.as_deref(), Some("2026-12-01T00:00:00Z"));
    assert_eq!(
        q.coding_plan.as_ref().unwrap().level.as_deref(),
        Some("individual-pro"),
        "org:null 时 level 仍取 subscriptions.data.planId"
    );
}

// ═══ 合并自 aidog_adapter/src/quota/test_dispatch.rs（原 super = crate::quota） ═══
#[cfg(test)]
mod merged_from_dispatch {
//! query_quota 入口 dispatcher 覆盖：空 key / 不支持平台 早退分支。
//! provider 具体查询走 registry 脚本内固定 host，无法 stub（需真实网络），故仅覆盖
//! 可达的 host 路由判定早退。脚本等价断言见 test_balance / test_coding_plan /
//! test_special_scripts（stub + host retarget）。
use crate::quota::*;
use aidog_db::models::{CreatePlatform, Protocol};

#[tokio::test]
async fn draft_magpie_account_is_used_without_persisting_platform_settings() {
    let _cache = aidog_db::test_support::all_packages_cache().await;
    let (db, _temp_dir) = aidog_db::test_support::three_file_db().await;
    let (stub, requests) = crate::quota::test_stub::spawn_capture(vec![
        ("/", 200, r#"{"data":[{"name":"draft-account","kind":"balance","balance":"12 USD"}]}"#),
    ])
    .await;
    let platform = aidog_db::create_platform(
        &db,
        CreatePlatform {
            name: "Magpie test".into(),
            platform_type: Protocol::Magpie.into(),
            base_url: stub.clone(),
            api_key: "test-key".into(),
            extra: r#"{"magpie_name":"saved-account"}"#.into(),
            models: None,
            available_models: None,
            endpoints: None,
            manual_budgets: None,
            auto_group: Some(false),
            join_group_ids: None,
            expires_at: None,
            quota_source: None,
        },
    )
    .await
    .unwrap();
    let draft = HashMap::from([("magpie_name".into(), "draft-account".into())]);

    let result = query_quota_with_draft_requires(
        Some(&Arc::new(db.clone())),
        &stub,
        "test-key",
        platform.id as i64,
        Some(&draft),
    )
    .await;

    assert!(result.success, "{:?}", result.error);
    assert_eq!(requests.lock().unwrap()[0].path, "/v1/magpie/quotas?kept=1");
    let saved = aidog_db::get_platform(&db, platform.id).await.unwrap().unwrap();
    let extra: serde_json::Value = serde_json::from_str(&saved.extra).unwrap();
    assert_eq!(extra["magpie_name"], "saved-account");
}

#[tokio::test]
async fn empty_api_key_errors() {
    let q = query_quota(None, "https://api.deepseek.com", "  ", 0).await;
    assert!(!q.success);
    assert!(q.error.as_deref().unwrap().contains("API key"));
}

#[tokio::test]
async fn unsupported_platform_errors() {
    let q = query_quota(None, "https://unknown.example.com/v1", "sk-x", 0).await;
    assert!(!q.success);
    assert!(q.error.as_deref().unwrap().contains("Unsupported"));
}

#[tokio::test]
async fn query_quota_for_unsupported_protocol_falls_back_to_heuristic() {
    use aidog_db::models::Protocol;
    // 无 quota 脚本的协议 → 回落 base_url 启发式 → 无命中关键词 → Unsupported
    let q = query_quota_for(
        None,
        &Protocol::OpenAI,
        "https://unknown.example.com/v1",
        "sk-x",
        0,
    )
    .await;
    assert!(!q.success);
    assert!(q.error.as_deref().unwrap().contains("Unsupported"));
}
}
