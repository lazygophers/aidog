//! 搜索设置页的管理命令：手动刷新 searx.space 公共实例列表（用户点按钮才拉，不自动、不定时）。
use aidog_search::{SearchSource, search_sources as all_sources};
use aidog_search::searx_space::{SEARX_INSTANCES_URL, SearxInstance, fetch_searx_instances};

crate::tauri_command! {
    /// 拉一次 searx.space 实例列表（健康实例，按耗时升序），供设置页多选。
    pub async fn search_searx_instances() -> Result<Vec<SearxInstance>, String> {
        fetch_searx_instances(SEARX_INSTANCES_URL).await
    }
}

crate::tauri_command! {
    /// 单实例可用性探测（用户点行内「测试」时调用，AiDog 从不自动探测）：
    /// GET `<url>/search?q=aidog&format=json`，2xx 且响应为 JSON 才算可用，回耗时秒。
    pub async fn search_searx_test(url: String) -> Result<f64, String> {
        aidog_search::searx_space::probe_instance(&url).await
    }
}

crate::tauri_command! {
    /// 搜索来源清单（key 服务 + 免 key 引擎）的唯一真值源，前端只读；显示名走 i18n `tools.source.<id>`。
    pub async fn search_sources() -> Result<Vec<SearchSource>, String> {
        Ok(all_sources())
    }
}

/// 搜索来源近 7 天命中率 / 耗时（`search_source_stats` 返回项）。
#[derive(Debug, Clone, PartialEq, serde::Serialize)]
pub struct SearchSourceStat {
    pub id: String,
    /// 近 7 天该来源被调用的次数（`tool_log.engines` 里出现的条数）。
    pub calls_7d: i64,
    /// 命中率 = 无错误且返回条数 > 0 的次数 / 调用次数；无调用 = null。
    pub hit_rate_7d: Option<f64>,
    /// 成功调用（无错误）耗时中位数，毫秒；无成功调用 = null。
    pub p50_ms: Option<i64>,
}

/// 纯函数：把若干行 `tool_log.engines` JSON（`[{engine,count,latency_ms,error}]`）按来源汇总。
/// 解析失败的行跳过；`ids` 里每个来源都出一项（没调用过的为 0 / null）。
pub fn compute_source_stats(rows: &[String], ids: &[String]) -> Vec<SearchSourceStat> {
    use std::collections::HashMap;
    #[derive(Default)]
    struct Acc {
        calls: i64,
        hits: i64,
        lat: Vec<i64>,
    }
    let mut acc: HashMap<String, Acc> = HashMap::new();
    for row in rows {
        let Ok(serde_json::Value::Array(items)) = serde_json::from_str::<serde_json::Value>(row) else { continue };
        for it in items {
            let Some(id) = it.get("engine").and_then(|v| v.as_str()) else { continue };
            let a = acc.entry(id.to_string()).or_default();
            a.calls += 1;
            let failed = it.get("error").and_then(|v| v.as_str()).is_some_and(|e| !e.is_empty());
            if !failed {
                if it.get("count").and_then(|v| v.as_i64()).unwrap_or(0) > 0 {
                    a.hits += 1;
                }
                if let Some(ms) = it.get("latency_ms").and_then(|v| v.as_i64()) {
                    a.lat.push(ms);
                }
            }
        }
    }
    ids.iter()
        .map(|id| {
            let mut a = acc.remove(id).unwrap_or_default();
            a.lat.sort_unstable();
            SearchSourceStat {
                id: id.clone(),
                calls_7d: a.calls,
                hit_rate_7d: (a.calls > 0).then(|| a.hits as f64 / a.calls as f64),
                p50_ms: a.lat.get(a.lat.len().saturating_sub(1) / 2).copied().filter(|_| !a.lat.is_empty()),
            }
        })
        .collect()
}

crate::tauri_command! {
    /// 各搜索来源近 7 天命中率与耗时中位数（读 tool_log 的 web_search 行），按 `search_sources` 顺序。
    pub async fn search_source_stats() -> Result<Vec<SearchSourceStat>, String> {
        let since = aidog_db::now() - 7 * 24 * 3600 * 1000;
        let rows = aidog_db::tool_log_engine_rows_since(aidog_ctx::db(), since).await?;
        let ids: Vec<String> = all_sources().into_iter().map(|s| s.id).collect();
        Ok(compute_source_stats(&rows, &ids))
    }
}

#[cfg(test)]
mod test_source_stats {
    use super::*;

    fn ids() -> Vec<String> {
        vec!["tavily".into(), "bing".into(), "idle".into()]
    }

    #[test]
    fn hit_rate_counts_nonempty_success_and_p50_uses_success_latency() {
        let rows = vec![
            r#"[{"engine":"tavily","count":5,"latency_ms":100,"error":""},{"engine":"bing","count":0,"latency_ms":300,"error":""}]"#.to_string(),
            r#"[{"engine":"tavily","count":3,"latency_ms":300,"error":""},{"engine":"bing","count":0,"latency_ms":9000,"error":"timeout"}]"#.to_string(),
            r#"[{"engine":"tavily","count":0,"latency_ms":200,"error":""}]"#.to_string(),
            "not json".to_string(),
        ];
        let s = compute_source_stats(&rows, &ids());
        assert_eq!(s.len(), 3);
        assert_eq!(s[0], SearchSourceStat { id: "tavily".into(), calls_7d: 3, hit_rate_7d: Some(2.0 / 3.0), p50_ms: Some(200) });
        // bing：2 次调用，0 命中；失败那次不计入耗时。
        assert_eq!(s[1].calls_7d, 2);
        assert_eq!(s[1].hit_rate_7d, Some(0.0));
        assert_eq!(s[1].p50_ms, Some(300));
        // 没调用过：计数 0、其余 null。
        assert_eq!(s[2], SearchSourceStat { id: "idle".into(), calls_7d: 0, hit_rate_7d: None, p50_ms: None });
    }

    #[tokio::test]
    async fn db_rows_only_include_recent_web_search() {
        let (db, _d) = aidog_db::test_support::three_file_db().await;
        let now = aidog_db::now();
        for (tool, at, eng) in [
            ("web_search", now, r#"[{"engine":"tavily","count":1,"latency_ms":10,"error":""}]"#),
            ("web_search", now - 8 * 24 * 3600 * 1000, r#"[{"engine":"old","count":1,"latency_ms":1,"error":""}]"#),
            ("web_fetch", now, r#"[{"engine":"fetch","count":1,"latency_ms":1,"error":""}]"#),
        ] {
            db.call_proxy_log_traced(None, std::panic::Location::caller(), move |c| {
                c.execute(
                    "INSERT INTO tool_log (created_at, tool, trigger, group_name, platform, query, result_count, engines, duration_ms, success, error, result) \
                     VALUES (?1, ?2, 'mcp', '', '', '', 1, ?3, 1, 1, '', '')",
                    rusqlite::params![at, tool, eng],
                )
            })
            .await
            .unwrap();
        }
        let rows = aidog_db::tool_log_engine_rows_since(&db, now - 7 * 24 * 3600 * 1000).await.unwrap();
        assert_eq!(rows.len(), 1);
        assert!(rows[0].contains("tavily"));
    }
}
