#![cfg(test)]
//! 计费解析（票 T4）：分档纯函数 + `(platform_code, model_id)` 四路径 + 高峰绝对价。
use super::*;
use crate::models::{ModelEntry, ResolvedPrice};
use crate::test_support::test_db;

fn base_price(source: &str) -> ResolvedPrice {
    ResolvedPrice {
        input_cost_per_token: 5e-6,
        output_cost_per_token: 3e-5,
        cache_read_input_token_cost: 5e-7,
        cache_write_input_token_cost: 0.0,
        cache_write_1h_input_token_cost: 0.0,
        source: source.to_string(),
    }
}

/// 落一条 model_entry：`pd` 既是 price_data 也提供 max_output_tokens 列。
async fn put_entry(
    db: &Db,
    platform: &str,
    model: &str,
    pd: &serde_json::Value,
    max_out: Option<i64>,
) {
    upsert_model_entries(
        db,
        vec![ModelEntry {
            platform_code: platform.to_string(),
            model_id: model.to_string(),
            display_name: String::new(),
            canonical_model: model.to_string(),
            family: String::new(),
            version: String::new(),
            predecessor: String::new(),
            capabilities: vec![],
            builtin_tools_excluded: vec![],
            max_input_tokens: None,
            max_output_tokens: max_out,
            context_window: None,
            official: true,
            price_data: pd.to_string(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
}

// ── 分档纯函数（从已删除的 model_price.rs 迁来，行为逐字不变）──

#[test]
fn apply_context_tier_selects_long_tier() {
    // OpenAI gpt-5.5: short in=5e-6/out=3e-5/cache=5e-7, long@272000 in=1e-5/out=4.5e-5/cache=1e-6
    let pd = serde_json::json!({
        "input": 5e-6,
        "output": 3e-5,
        "cache_read": 5e-7,
        "context_tiers": [{
            "min_tokens": 272000,
            "input": 1e-5,
            "output": 4.5e-5,
            "cache_read": 1e-6
        }]
    });
    // 短档: input < 272000 → base 不变 (无 +tier 后缀)
    let short = apply_context_tier(base_price("model_entry"), &pd, 100_000);
    assert_eq!(short.input_cost_per_token, 5e-6);
    assert_eq!(short.source, "model_entry");
    // 长档: input >= 272000 → tier 覆盖
    let long = apply_context_tier(base_price("model_entry"), &pd, 300_000);
    assert_eq!(long.input_cost_per_token, 1e-5);
    assert_eq!(long.output_cost_per_token, 4.5e-5);
    assert_eq!(long.cache_read_input_token_cost, 1e-6);
    assert_eq!(long.source, "model_entry+tier");
    // 边界: 恰好等于阈值 → long
    assert_eq!(
        apply_context_tier(base_price("model_entry"), &pd, 272_000).input_cost_per_token,
        1e-5
    );
}

#[test]
fn apply_context_tier_no_tier_passthrough() {
    // 无 context_tiers 字段 → base 不变
    let pd = serde_json::json!({"input": 2.5e-6});
    let r = apply_context_tier(base_price("model_entry"), &pd, 999_999_999);
    assert_eq!(r.input_cost_per_token, 5e-6);
    assert_eq!(r.source, "model_entry");
    // tiers 为空数组 → 同样不变
    let pd2 = serde_json::json!({"context_tiers": []});
    assert_eq!(
        apply_context_tier(base_price("model_entry"), &pd2, 999_999_999).source,
        "model_entry"
    );
}

#[test]
fn apply_context_tier_partial_override() {
    // 长档仅覆盖部分字段（如某些模型长档无 cache 价 → 继承 base cache）
    let pd = serde_json::json!({
        "context_tiers": [{
            "min_tokens": 272000,
            "input": 6e-5,
            "output": 2.7e-4
        }]
    });
    let r = apply_context_tier(base_price("model_entry"), &pd, 300_000);
    assert_eq!(r.input_cost_per_token, 6e-5);
    assert_eq!(r.output_cost_per_token, 2.7e-4);
    assert_eq!(r.cache_read_input_token_cost, 5e-7); // 继承 base
}

#[test]
fn apply_context_tier_overrides_dual_cache_write_tiers() {
    // 档内 cache_write / cache_write_1h（1h TTL 双档，Anthropic 官方 2× input 价）：
    // 非 null 才覆盖 base，缺档字段继承 base（overlay_prices 语义，spec B3）。
    let pd = serde_json::json!({
        "cache_write": 2.5e-6,
        "cache_write_1h": 3.125e-5,
        "context_tiers": [{
            "min_tokens": 272000,
            "input": 1e-5,
            "output": 4.5e-5,
            "cache_write": 1.25e-5,
            "cache_write_1h": 1.5625e-4
        }]
    });
    let base = base_price("model_entry");
    let short = apply_context_tier(base.clone(), &pd, 100_000);
    assert_eq!(short.cache_write_input_token_cost, 0.0, "短档继承 base（夹具 base 为 0），不吃档内价");
    assert_eq!(short.cache_write_1h_input_token_cost, 0.0); // 继承 base（夹具 base 为 0）
    let long = apply_context_tier(base, &pd, 300_000);
    assert_eq!(long.cache_write_input_token_cost, 1.25e-5, "长档 5m 档价覆盖");
    assert_eq!(long.cache_write_1h_input_token_cost, 1.5625e-4, "长档 1h 档价覆盖");
}

/// registry 里 glm-5-turbo 的真实形状：`price` 子树 + time_tiers（内嵌 context_tiers）。
fn glm_turbo_pd() -> serde_json::Value {
    serde_json::json!({
        "input": 6.944444444444444e-07,
        "output": 3.055555555555555e-06,
        "cache_read": 1.6666666666666665e-07,
        "time_tiers": [{
            "start_at": 1790784000,
            "input": 1.3888888888888888e-06,
            "output": 6.111111111111111e-06,
            "cache_read": 3.333333333333333e-07,
            "context_tiers": [{
                "min_tokens": 32768,
                "input": 1.9444444444444444e-06,
                "output": 7.222222222222222e-06,
                "cache_read": 5.0e-07
            }]
        }]
    })
}

#[test]
fn apply_tiers_time_hit_miss_and_nested_context() {
    let pd = glm_turbo_pd();
    let base = base_price("model_entry");
    // 命中 time 档 → 三价换成 time 条目的价 + `+time`
    let hit = apply_tiers(base.clone(), &pd, 100, 1790784000_i64 * 1000 + 1);
    assert_eq!(hit.input_cost_per_token, 1.3888888888888888e-06);
    assert_eq!(hit.cache_read_input_token_cost, 3.333333333333333e-07);
    assert_eq!(hit.source, "model_entry+time");
    // 未越过 start_at → 不变；now_ms <= 0 → 跳过 time_tiers
    assert_eq!(
        apply_tiers(base.clone(), &pd, 100, 1790784000_i64 * 1000 - 1).source,
        "model_entry"
    );
    assert_eq!(apply_tiers(base.clone(), &pd, 100, 0).source, "model_entry");
    // time 命中后 context 分档改读 time 条目内嵌的 context_tiers
    let long = apply_tiers(base, &pd, 40_000, 1790784000_i64 * 1000 + 1);
    assert_eq!(long.input_cost_per_token, 1.9444444444444444e-06);
    assert_eq!(long.source, "model_entry+time+tier");
}

// ── 四路径纯函数：peak 命中 / peak 未命中 / 条目无 peak / 条目缺失 ──

fn peak_pd() -> serde_json::Value {
    serde_json::json!({
        "price": {
            "input": 1.1e-6,
            "output": 4.2e-6,
            "cache_read": 1.1e-7,
            "peak": { "input": 3.3e-6, "output": 1.26e-5 }
        }
    })
}

#[test]
fn resolve_price_from_peak_hit_uses_absolute_price() {
    let pd = peak_pd();
    let r = resolve_price_from(Some(&pd), true, 3.0, 3.0, 0, 0);
    assert!(r.peak_applied, "命中窗口 + 条目带 peak → 绝对价生效");
    assert_eq!(r.price.input_cost_per_token, 3.3e-6);
    assert_eq!(r.price.output_cost_per_token, 1.26e-5);
    // peak 未写 cache 价 → 沿用同条目默认字段（票 T4 第 2 条）
    assert_eq!(r.price.cache_read_input_token_cost, 1.1e-7);
    assert_eq!(r.price.source, "model_entry+peak");
    // 绝对价已含涨价，调用方倍率被压成 1.0
    assert_eq!(r.multiplier(3.0), 1.0);
}

#[test]
fn resolve_price_from_peak_miss_uses_default_price() {
    let pd = peak_pd();
    let r = resolve_price_from(Some(&pd), false, 3.0, 3.0, 0, 0);
    assert!(!r.peak_applied);
    assert_eq!(r.price.input_cost_per_token, 1.1e-6);
    assert_eq!(r.price.source, "model_entry");
    assert_eq!(r.multiplier(3.0), 3.0, "非高峰绝对价 → 平台倍率原样生效");
}

#[test]
fn resolve_price_from_entry_without_peak_falls_back_to_multiplier() {
    // 条目无 peak 子树，即使命中窗口也走「默认价 × 平台倍率」
    let pd = serde_json::json!({"price": {"input": 1.1e-6, "output": 4.2e-6}});
    let r = resolve_price_from(Some(&pd), true, 3.0, 3.0, 0, 0);
    assert!(!r.peak_applied);
    assert_eq!(r.price.input_cost_per_token, 1.1e-6);
    assert_eq!(r.multiplier(2.0), 2.0);
}

#[test]
fn resolve_price_from_missing_entry_uses_settings_fallback() {
    let r = resolve_price_from(None, true, 3.0, 6.0, 0, 0);
    assert!(!r.peak_applied);
    assert_eq!(r.price.source, "fallback");
    assert!((r.price.input_cost_per_token - 3.0 / 1_000_000.0).abs() < 1e-12);
    assert!((r.price.output_cost_per_token - 6.0 / 1_000_000.0).abs() < 1e-12);
}

#[test]
fn resolve_price_from_zero_priced_entry_uses_fallback() {
    // 条目在但没有价格字段（如仅登记能力的模型）→ 与条目缺失同样落 fallback，不返回 0
    let pd = serde_json::json!({"price": {"input": 0, "output": 0}});
    let r = resolve_price_from(Some(&pd), false, 3.0, 6.0, 0, 0);
    assert_eq!(r.price.source, "fallback");
}

#[test]
fn resolve_price_from_free_entry_is_zero() {
    // 显式 free → 恒 0，不回落 fallback；高峰态也不覆盖
    let pd = serde_json::json!({"price": {"free": true, "input": 0, "output": 0}});
    let r = resolve_price_from(Some(&pd), true, 3.0, 6.0, 1000, 0);
    assert_eq!(r.price.source, "model_entry+free");
    assert!(!r.peak_applied);
    assert_eq!(r.price.input_cost_per_token, 0.0);
    assert_eq!(r.price.output_cost_per_token, 0.0);
    // free:false 等同未标注 → 全 0 价仍走 fallback
    let pd = serde_json::json!({"price": {"free": false, "input": 0, "output": 0}});
    assert_eq!(resolve_price_from(Some(&pd), false, 3.0, 6.0, 0, 0).price.source, "fallback");
}

#[test]
fn resolve_price_from_image_unit_bills_per_image() {
    // 票 registry-计费形状扩展 03：`unit:"image"` 同 `unit:"request"` 走按次单价，
    // est_cost = unit_price × 次数（chat 路径无图数，调用方 max(1) 计 1 次）。
    let pd = serde_json::json!({"price": {"currency": "USD", "unit": "image", "unit_price": 0.0025}});
    let r = resolve_price_from(Some(&pd), false, 3.0, 15.0, 1000, 0);
    assert_eq!(r.request_unit_price, Some(0.0025), "按图单价 USD/张");
    assert_eq!(r.price.input_cost_per_token, 0.0, "按图条目 token 价全 0，不吃 fallback");
    assert_eq!(r.price.output_cost_per_token, 0.0);
    assert_eq!(r.price.source, "model_entry+image");
    assert!(!r.peak_applied, "按次价不走 peak");
}

#[test]
fn resolve_price_from_mp_unit_bills_per_megapixel() {
    // `unit:"mp"`（百万像素，$/MP，FLUX 2 系列）同 image 走按次单价，
    // est_cost = unit_price × MP 数（chat 路径无像素数，调用方 max(1) 计 1 MP）。
    let pd = serde_json::json!({"price": {"currency": "USD", "unit": "mp", "unit_price": 0.03}});
    let r = resolve_price_from(Some(&pd), false, 3.0, 15.0, 1000, 0);
    assert_eq!(r.request_unit_price, Some(0.03), "百万像素单价 USD/MP");
    assert_eq!(r.price.input_cost_per_token, 0.0, "按 MP 条目 token 价全 0，不吃 fallback");
    assert_eq!(r.price.output_cost_per_token, 0.0);
    assert_eq!(r.price.source, "model_entry+mp");
    assert!(!r.peak_applied, "按 MP 价不走 peak");
}

#[test]
fn resolve_price_from_char_unit_sets_kilo_divisor() {
    // issue 157：`unit:"char"`（TTS，$ / 1K chars）——resolve 层区分按量单位，
    // unit_basis=Counted{divisor:1000}，billing 层按「字符数 ÷ 1000 × unit_price」计费。
    let pd = serde_json::json!({"price": {"currency": "USD", "unit": "char", "unit_price": 0.015}});
    let r = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 0);
    assert_eq!(r.request_unit_price, Some(0.015), "char 单价 USD/1K 字符");
    assert_eq!(r.unit_basis, UnitBasis::Counted { divisor: 1000.0 }, "char 基数 1K 字符");
    assert_eq!(r.price.input_cost_per_token, 0.0, "按量条目 token 价全 0，不吃 fallback");
    assert_eq!(r.price.output_cost_per_token, 0.0);
    assert_eq!(r.price.source, "model_entry+char");
    assert!(!r.peak_applied, "按量价不走 peak");
}

#[test]
fn resolve_price_from_second_unit_sets_second_divisor() {
    // issue 157：`unit:"second"`（$/sec）——unit_basis=Counted{divisor:1}（无 K 级基数），
    // billing 层按「秒数 × unit_price」计费。
    let pd = serde_json::json!({"price": {"currency": "USD", "unit": "second", "unit_price": 0.0025}});
    let r = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 0);
    assert_eq!(r.request_unit_price, Some(0.0025), "second 单价 USD/秒");
    assert_eq!(r.unit_basis, UnitBasis::Counted { divisor: 1.0 }, "second 无 K 级基数");
    assert_eq!(r.price.source, "model_entry+second");
}

/// issue 157：`PriceResolution::request_fee` 计数语义 —— request/image/mp（PerRequest）
/// 缺计数按 1 次估（#156 rerank 回归）；char（÷1000）/ second（÷1）按实际计数，
/// 缺计数 → 0（不兜底成一次的价格，不可估算记 0）。
#[test]
fn request_fee_count_units_need_count_others_default_one() {
    let char_pd = serde_json::json!({"price": {"unit": "char", "unit_price": 0.015}});
    let second_pd = serde_json::json!({"price": {"unit": "second", "unit_price": 0.0025}});
    let request_pd = serde_json::json!({"price": {"unit": "request", "unit_price": 0.1}});
    let char = resolve_price_from(Some(&char_pd), false, 3.0, 15.0, 0, 0);
    let second = resolve_price_from(Some(&second_pd), false, 3.0, 15.0, 0, 0);
    let request = resolve_price_from(Some(&request_pd), false, 3.0, 15.0, 0, 0);

    // PerRequest（rerank 回归，#156 语义不变）
    assert_eq!(request.request_fee(0), 0.1, "request 缺计数按 1 次估");
    assert_eq!(request.request_fee(-5), 0.1, "负数计数视为缺失，按 1 次估");
    assert!((request.request_fee(3) - 0.3).abs() < 1e-12, "request 有计数照乘");
    // Counted：有计数按 `units ÷ divisor × unit_price`
    assert!(
        (char.request_fee(10000) - 0.15).abs() < 1e-12,
        "char：1 万字符 ÷ 1000 × $0.015 = $0.15"
    );
    assert!(
        (second.request_fee(30) - 0.075).abs() < 1e-12,
        "second：30 秒 × $0.0025 = $0.075"
    );
    // Counted：缺计数 → 0（不可估算）
    assert_eq!(char.request_fee(0), 0.0, "char 无计数 → 0（不可估算）");
    assert_eq!(second.request_fee(0), 0.0, "second 无计数 → 0（不可估算）");
    // 条目非按次计价 → 恒 0
    let token_pd = serde_json::json!({"price": {"input": 3.0, "output": 15.0}});
    let token = resolve_price_from(Some(&token_pd), false, 3.0, 15.0, 1000, 0);
    assert_eq!(token.request_fee(100), 0.0, "token 条目无按次单价 → 0");
}

#[test]
fn time_tiers_switches_per_call_price_at_start_at() {
    // stepfun stepaudio-3-asr-max 真实形状：按次条目（CNY ¥/秒）time_tiers 定时切价，
    // 档内 `unit_price` 覆盖顶层，币种换算照走 currency=CNY。
    let pd = serde_json::json!({"price": {
        "currency": "CNY",
        "unit": "second",
        "unit_price": 0.000778,
        "time_tiers": [{ "start_at": 1794844800_i64, "unit_price": 0.00208333 }]
    }});
    let r_before = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 1794844800_i64 * 1000 - 1);
    assert_eq!(
        r_before.request_unit_price,
        Some(0.000778 / crate::price_resolve::CNY_PER_USD),
        "生效前用顶层价（CNY 换算 USD）"
    );
    let r_after = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 1794844800_i64 * 1000 + 1);
    assert_eq!(
        r_after.request_unit_price,
        Some(0.00208333 / crate::price_resolve::CNY_PER_USD),
        "生效后切到 time 档价"
    );
    assert_eq!(r_after.price.source, "model_entry+second+time");
    // now_ms <= 0 = 无时间上下文 → 顶层价
    let r_none = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 0);
    assert_eq!(r_none.request_unit_price, Some(0.000778 / crate::price_resolve::CNY_PER_USD));
    assert_eq!(r_none.price.source, "model_entry+second");
}

#[test]
fn unit_tiers_default_to_first_tier_without_request_param() {
    // `unit_tiers`（镜像 context_tiers）：转发/计费链拿不到图像尺寸/分辨率参数 →
    // 缺参兜底 = 第一档（registry 档位顺序即官方顺序）。
    let pd = serde_json::json!({"price": {
        "currency": "USD",
        "unit": "image",
        "unit_price": 0.05,
        "unit_tiers": [
            { "tier": "720p", "unit_price": 0.1395 },
            { "tier": "1080p", "unit_price": 0.2479 }
        ]
    }});
    let r = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 0);
    assert_eq!(r.request_unit_price, Some(0.1395), "缺参按第一档计费");
    assert_eq!(r.price.source, "model_entry+image");
}

#[test]
fn time_tier_unit_price_overrides_unit_tiers_default() {
    // 优先级：time 档 unit_price > unit_tiers 第一档 > 顶层 unit_price。
    let pd = serde_json::json!({"price": {
        "currency": "USD",
        "unit": "second",
        "unit_price": 0.1,
        "unit_tiers": [{ "tier": "720p", "unit_price": 0.2 }],
        "time_tiers": [{ "start_at": 1794844800_i64, "unit_price": 0.3 }]
    }});
    let r = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 1794844800_i64 * 1000 + 1);
    assert_eq!(r.request_unit_price, Some(0.3), "time 档价最高优先");
    assert_eq!(r.price.source, "model_entry+second+time");
    // 未命中 time 档 → unit_tiers 第一档压过顶层
    let r_miss = resolve_price_from(Some(&pd), false, 3.0, 15.0, 0, 1794844800_i64 * 1000 - 1);
    assert_eq!(r_miss.request_unit_price, Some(0.2));
}

// ── DB 路径 ──

#[tokio::test]
async fn price_selection_prefers_platform_then_official() {
    let db = test_db().await;
    let priced = serde_json::json!({"price": {"input": 0.000002}});
    let empty = serde_json::json!({"price": {"input": 0, "output": 0}});
    let free = serde_json::json!({"price": {"free": true}});
    put_entry(&db, "official-test", "price-test-model", &priced, None).await;
    put_entry(&db, "magpie", "provider/price-test-model", &empty, None).await;
    let r = resolve_price(&db, "magpie", "provider/price-test-model", 3.0, 3.0, 0, 0, false).await.unwrap();
    assert_eq!(r.price.input_cost_per_token, 0.000002);
    assert_eq!(r.price.source, "official_entry");
    put_entry(&db, "magpie", "provider/price-test-model", &free, None).await;
    let r = resolve_price(&db, "magpie", "provider/price-test-model", 3.0, 3.0, 0, 0, false).await.unwrap();
    assert_eq!(r.price.source, "model_entry+free");
    let r = resolve_price(&db, "magpie", "group/price-test-model", 3.0, 3.0, 0, 0, false).await.unwrap();
    assert_eq!(r.price.source, "fallback");
}

#[tokio::test]
async fn plugin_platform_prices_remain_scoped_to_platform_code() {
    let db = test_db().await;
    let first = serde_json::json!({"price": {"input": 0.000002}});
    let second = serde_json::json!({"price": {"input": 0.000007}});
    put_entry(&db, "example/first", "shared-plugin-model", &first, None).await;
    put_entry(&db, "example/second", "shared-plugin-model", &second, None).await;

    let a = resolve_price(&db, "example/first", "shared-plugin-model", 3.0, 3.0, 0, 0, false).await.unwrap();
    let b = resolve_price(&db, "example/second", "shared-plugin-model", 3.0, 3.0, 0, 0, false).await.unwrap();
    assert_eq!(a.price.input_cost_per_token, 0.000002);
    assert_eq!(b.price.input_cost_per_token, 0.000007);
    assert_eq!(a.price.source, "model_entry");
    assert_eq!(b.price.source, "model_entry");
}

#[tokio::test]
async fn resolve_price_reads_platform_scoped_entry() {
    let db = test_db().await;
    let cheap = serde_json::json!({"input_cost_per_token": 1e-6, "output_cost_per_token": 2e-6});
    let dear = serde_json::json!({"input_cost_per_token": 9e-6, "output_cost_per_token": 9e-6});
    put_entry(&db, "openai", "shared-model", &cheap, None).await;
    put_entry(&db, "anthropic", "shared-model", &dear, None).await;

    // 同一 model_id 在两个平台是两条独立价格，按 platform_code 取
    let a = resolve_price(&db, "openai", "shared-model", 99.0, 99.0, 0, 0, false)
        .await
        .unwrap();
    assert_eq!(a.price.input_cost_per_token, 1e-6);
    let b = resolve_price(&db, "anthropic", "shared-model", 99.0, 99.0, 0, 0, false)
        .await
        .unwrap();
    assert_eq!(b.price.input_cost_per_token, 9e-6);
    // 该平台没有这条模型 → 借用别的平台的条目（票 13-A），source 可区分
    let miss = resolve_price(&db, "glm", "shared-model", 3.0, 3.0, 0, 0, false)
        .await
        .unwrap();
    assert_eq!(miss.price.source, "official_entry");
    assert_eq!(
        miss.price.input_cost_per_token, 9e-6,
        "official 优先，其次 platform_code 字典序"
    );
    // 哪个平台都没有 → 才轮到 settings fallback
    let none = resolve_price(&db, "glm", "no-such-model-anywhere", 3.0, 3.0, 0, 0, false)
        .await
        .unwrap();
    assert_eq!(none.price.source, "fallback");
}

/// 票 13-A 的失败场景本体：registry 里 `models/` 目录为空的中转镜像平台
/// （claude_code / packycode / aihubmix …）请求官方模型名，必须拿到官方价而不是 fallback 单价。
#[tokio::test]
async fn mirror_platform_borrows_official_price() {
    let db = test_db().await;
    let official = serde_json::json!({
        "input_cost_per_token": 3e-6,
        "output_cost_per_token": 1.5e-5,
        "max_output_tokens": 64000
    });
    put_entry(
        &db,
        "anthropic",
        "claude-sonnet-4-5",
        &official,
        Some(64000),
    )
    .await;

    let r = resolve_price(
        &db,
        "claude_code",
        "claude-sonnet-4-5",
        3.0,
        3.0,
        0,
        0,
        false,
    )
    .await
    .unwrap();
    assert_eq!(
        r.price.output_cost_per_token, 1.5e-5,
        "1M 输出 = $15，不是 fallback 的 $3"
    );
    assert_eq!(r.price.source, "official_entry");
    // 票 13-B：同一条回退层让出站 max_tokens 裁剪对这些平台重新生效
    assert_eq!(
        model_max_output_tokens(&db, "claude_code", "claude-sonnet-4-5")
            .await
            .unwrap(),
        Some(64000)
    );
}

#[tokio::test]
async fn resolve_price_falls_back_to_bundled_when_db_empty() {
    let db = test_db().await;
    // DB 未同步 → get_model_entry 回落编译期 registry，而非直接掉进 settings fallback
    let r = resolve_price(&db, "glm_coding", "glm-5.2", 3.0, 3.0, 0, 0, false)
        .await
        .unwrap();
    assert_ne!(
        r.price.source, "fallback",
        "DB 未同步时应命中 bundled registry 兜底"
    );
    assert!(r.price.input_cost_per_token > 0.0);
}

#[tokio::test]
async fn model_max_output_tokens_column_then_json_then_none() {
    let db = test_db().await;
    // 列有值 → 用列
    put_entry(&db, "openai", "a", &serde_json::json!({}), Some(4096)).await;
    assert_eq!(
        model_max_output_tokens(&db, "openai", "a").await.unwrap(),
        Some(4096)
    );
    // 列 NULL → 回退 price_data JSON
    put_entry(
        &db,
        "openai",
        "b",
        &serde_json::json!({"max_output_tokens": 1234}),
        None,
    )
    .await;
    assert_eq!(
        model_max_output_tokens(&db, "openai", "b").await.unwrap(),
        Some(1234)
    );
    // 哪个平台都没有该 model_id → None（不裁剪）
    assert_eq!(
        model_max_output_tokens(&db, "openai", "no-such-model-anywhere")
            .await
            .unwrap(),
        None
    );
    // 平台不匹配 → 借用其它平台的上限（票 13-B），不再恒 None
    assert_eq!(
        model_max_output_tokens(&db, "anthropic", "a")
            .await
            .unwrap(),
        Some(4096)
    );
}

// ── 旧形状（价格平铺顶层）读取层归一化：2026-08-30 price 收归迁移的兼容层 ──

#[test]
fn legacy_price_into_migrates_flat_shape() {
    // 旧形状：单价平铺 + peak/context_tiers/time_tiers 旧键名 + default_price 死字段
    let mut doc = serde_json::json!({
        "model_id": "m",
        "input_cost_per_token": 1e-6,
        "output_cost_per_token": 2e-6,
        "default_price": {"input_cost_per_token": 1e-6, "cache_read_input_token_cost": 0.0},
        "peak": {"input_cost_per_token": 3e-6},
        "context_tiers": [{"min_tokens": 8192, "input_cost_per_token": 5e-6, "output_cost_per_token": 6e-6}],
        "time_tiers": [{
            "start_at": 100,
            "input_cost_per_token": 7e-6,
            "output_cost_per_token": 8e-6,
            "context_tiers": [{"min_tokens": 4096, "input_cost_per_token": 9e-6, "output_cost_per_token": 1e-5}]
        }]
    });
    assert!(legacy_price_into(&mut doc));
    let price = &doc["price"];
    assert_eq!(price["input"], 1e-6);
    assert_eq!(price["output"], 2e-6);
    assert_eq!(
        price["cache_read"], 0.0,
        "default_price 仅补 price 缺失位（显式 0 保留）"
    );
    assert_eq!(price["peak"]["input"], 3e-6);
    assert_eq!(price["context_tiers"][0]["min_tokens"], 8192);
    assert_eq!(price["context_tiers"][0]["input"], 5e-6);
    assert_eq!(price["time_tiers"][0]["start_at"], 100);
    assert_eq!(price["time_tiers"][0]["context_tiers"][0]["input"], 9e-6);
    // 旧键清空
    for k in [
        "input_cost_per_token",
        "output_cost_per_token",
        "default_price",
        "peak",
        "context_tiers",
        "time_tiers",
    ] {
        assert!(doc.get(k).is_none(), "{k} 应已移除");
    }
    assert_eq!(doc["model_id"], "m", "非价格字段不动");
    // 新形状 no-op
    assert!(!legacy_price_into(&mut doc));
}

#[tokio::test]
async fn db_legacy_row_bills_and_displays_through_normalization() {
    let db = test_db().await;
    // DB 行保持旧形状（用户未重同步）：计费与 UI 出口各自归一化
    let legacy = serde_json::json!({
        "input_cost_per_token": 1e-6,
        "output_cost_per_token": 2e-6,
        "peak": {"input_cost_per_token": 4e-6, "output_cost_per_token": 8e-6}
    });
    put_entry(&db, "oldplatform", "legacy-model", &legacy, None).await;
    let r = resolve_price(&db, "oldplatform", "legacy-model", 3.0, 3.0, 0, 0, true)
        .await
        .unwrap();
    assert!(r.peak_applied, "旧形状 peak 也要命中");
    assert_eq!(r.price.input_cost_per_token, 4e-6);
    // UI 出口：get_model_entry 返回的 price_data 已是 price 子树（前端只认新形状）
    let e = get_model_entry(&db, "oldplatform", "legacy-model")
        .await
        .unwrap()
        .unwrap();
    let pd: serde_json::Value = serde_json::from_str(&e.price_data).unwrap();
    assert!(
        pd["price"]["input"].is_number(),
        "展示层拿到的应是归一化后的 price 子树"
    );
}

// ---- price.currency = CNY → USD 换算（单一入口 resolve_price_from） ----

fn cny_pd() -> serde_json::Value {
    serde_json::json!({"price": {
        "currency": "CNY", "input": 6.6675e-6, "output": 1.3335e-5, "cache_read": 6.6675e-7,
        "peak": {"input": 1.3335e-5, "output": 2.667e-5},
        "context_tiers": [{"min_tokens": 1000, "input": 3.33375e-5, "output": 6.6675e-5}],
        "time_tiers": [{"start_at": 1000, "input": 2.0e-5, "output": 4.0e-5}]
    }})
}

fn close(a: f64, b: f64) -> bool {
    (a - b).abs() < 1e-15
}

#[test]
fn cny_entry_divides_by_rate() {
    let r = resolve_price_from(Some(&cny_pd()), false, 3.0, 3.0, 0, 0);
    assert!(close(r.price.input_cost_per_token, 1e-6));
    assert!(close(r.price.output_cost_per_token, 2e-6));
    assert!(close(r.price.cache_read_input_token_cost, 1e-7));
}

#[test]
fn usd_and_missing_currency_unchanged() {
    for pd in [
        serde_json::json!({"price": {"currency": "USD", "input": 1e-6, "output": 2e-6}}),
        serde_json::json!({"price": {"input": 1e-6, "output": 2e-6}}),
    ] {
        let r = resolve_price_from(Some(&pd), false, 3.0, 3.0, 0, 0);
        assert_eq!(r.price.input_cost_per_token, 1e-6);
        assert_eq!(r.price.output_cost_per_token, 2e-6);
    }
}

#[test]
fn cny_peak_absolute_price_converted() {
    let r = resolve_price_from(Some(&cny_pd()), true, 3.0, 3.0, 0, 0);
    assert!(r.peak_applied);
    assert!(close(r.price.input_cost_per_token, 2e-6));
    assert!(close(r.price.output_cost_per_token, 4e-6));
}

#[test]
fn cny_context_and_time_tiers_converted() {
    let ctx = resolve_price_from(Some(&cny_pd()), false, 3.0, 3.0, 2000, 0);
    assert!(close(ctx.price.input_cost_per_token, 5e-6));
    let time = resolve_price_from(Some(&cny_pd()), false, 3.0, 3.0, 0, 2_000_000);
    assert!(close(time.price.input_cost_per_token, 2.0e-5 / CNY_PER_USD));
}

#[test]
fn cny_fallback_not_converted() {
    // 无价 CNY 条目 → fallback（USD），不再除汇率
    let pd = serde_json::json!({"price": {"currency": "CNY"}});
    let r = resolve_price_from(Some(&pd), false, 3.0, 6.0, 0, 0);
    assert_eq!(r.price.source, "fallback");
    assert_eq!(r.price.input_cost_per_token, 3.0 / 1_000_000.0);
    let none = resolve_price_from(None, false, 3.0, 6.0, 0, 0);
    assert_eq!(none.price.input_cost_per_token, 3.0 / 1_000_000.0);
}
