//! 中间件「试一试」：把样例文本包成单条 user 消息，走与生产透传路径同一组引擎函数
//! （`apply_middleware_body` 固定 mask → `apply_reversible_mask_body` 可还原 mask → 还原）。

use aidog_db::models::{MiddlewareRule, MiddlewareSettings, MiddlewareTryHit, MiddlewareTryResult};
use aidog_middleware::{placeholder::restore, MiddlewareEngine};
use serde_json::json;

use super::middleware_body::{apply_middleware_body, apply_reversible_mask_body};
use crate::gateway::models::Protocol;

/// 命中规则 = 按优先级逐条累加规则后输出发生变化的那条（归因到「这条规则让文本变了」）。
pub(crate) fn try_run(
    rules: Vec<MiddlewareRule>,
    settings: &MiddlewareSettings,
    text: &str,
) -> Result<MiddlewareTryResult, String> {
    let mut hits = Vec::new();
    let mut hit_details = Vec::new();
    let mut unmatched = Vec::new();
    let mut prev = text.to_string();
    for i in 1..=rules.len() {
        let (masked, _) = run_once(rules[..i].to_vec(), settings, text)?;
        if masked != prev {
            hits.push(rules[i - 1].name.clone());
            hit_details.push(MiddlewareTryHit { rule: rules[i - 1].name.clone(), count: changed_pieces(&prev, &masked) });
            prev = masked;
        } else if settings.enabled && rules[i - 1].enabled {
            unmatched.push(rules[i - 1].name.clone());
        }
    }
    let (masked, restored) = run_once(rules, settings, text)?;
    Ok(MiddlewareTryResult { masked, hits, restored, hit_details, unmatched })
}

/// 两段文本按空白分词后「after 里不属于最长公共子序列的词数」，最少 1（文本确实变了）。
/// 词数超 2000 时不做 O(n*m) 比对，直接记 1。
fn changed_pieces(before: &str, after: &str) -> i64 {
    let a: Vec<&str> = before.split_whitespace().collect();
    let b: Vec<&str> = after.split_whitespace().collect();
    if a.len() > 2000 || b.len() > 2000 {
        return 1;
    }
    let mut dp = vec![vec![0usize; b.len() + 1]; a.len() + 1];
    for i in 1..=a.len() {
        for j in 1..=b.len() {
            dp[i][j] = if a[i - 1] == b[j - 1] { dp[i - 1][j - 1] + 1 } else { dp[i - 1][j].max(dp[i][j - 1]) };
        }
    }
    ((b.len() - dp[a.len()][b.len()]) as i64).max(1)
}

fn run_once(
    rules: Vec<MiddlewareRule>,
    settings: &MiddlewareSettings,
    text: &str,
) -> Result<(String, String), String> {
    let engine = MiddlewareEngine::new();
    engine.rebuild_from_rules(rules);
    let wire = Protocol::Anthropic;
    let mut body = json!({"messages": [{"role": "user", "content": text}]});
    apply_middleware_body(&engine, settings, &mut body, &wire, "", None, 0, None);
    let map = apply_reversible_mask_body(&engine, settings, &mut body, &wire, "", None, 0, None)?;
    let masked = body["messages"][0]["content"].as_str().unwrap_or(text).to_string();
    let restored = restore(&masked, &map);
    Ok((masked, restored))
}

#[cfg(test)]
#[path = "test_middleware_try.rs"]
mod test_middleware_try;
