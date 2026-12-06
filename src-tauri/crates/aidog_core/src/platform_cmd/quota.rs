use crate::gateway;
use aidog_db::{self as db, Db};
use std::collections::HashMap;
use std::sync::Arc;

use gateway::quota::PlatformQuota;

crate::tauri_command! {
/// 返回某平台全部配额档位查询快照，按查询时间升序。
pub async fn platform_quota_tier_snapshots(
    platform_id: u64) -> Result<Vec<aidog_db::models::QuotaTierSnapshot>, String> {
    aidog_stats::tier_snapshots(aidog_ctx::db(), platform_id).await
}
}

crate::tauri_command! {
pub async fn platform_magpie_quota_names(
    base_url: String, api_key: String) -> Result<Vec<String>, String> {
    let db = Arc::new(aidog_ctx::db().clone());
    gateway::quota::discover_magpie_quota_names(Some(&db), &base_url, &api_key).await
}
}

crate::tauri_command! {
pub async fn platform_query_quota(
    base_url: String, api_key: String,
    platform_id: Option<u64>, draft_requires: Option<HashMap<String, String>>) -> Result<PlatformQuota, String> {
    quota_command_adapter(
        aidog_ctx::db(),
        "platform_query_quota",
        &base_url,
        &api_key,
        QuotaQueryKind::Auto(draft_requires.as_ref()),
        platform_id,
        true,
    )
    .await
}
}

crate::tauri_command! {
/// New API 专用余额查询（两步：先查 token quota 类型，再按需查用户余额）
pub async fn platform_query_quota_newapi(
    base_url: String, api_key: String, extra: String,
    platform_id: Option<u64>) -> Result<PlatformQuota, String> {
    quota_command_adapter(
        aidog_ctx::db(),
        "platform_query_quota_newapi",
        &base_url,
        &api_key,
        QuotaQueryKind::NewApi(&extra),
        platform_id,
        false,
    )
    .await
}
}

crate::tauri_command! {
/// Devin 用量查询（ACU 数，est_cost 记 ACU 不折 $）。
/// extra 需含 `{"devin":{"org_id":"<id>"}}`，缺 org_id → 失败 PlatformQuota。
pub async fn platform_query_quota_devin(
    base_url: String, api_key: String, extra: String,
    platform_id: Option<u64>) -> Result<PlatformQuota, String> {
    quota_command_adapter(
        aidog_ctx::db(),
        "platform_query_quota_devin",
        &base_url,
        &api_key,
        QuotaQueryKind::Devin(&extra),
        platform_id,
        false,
    )
    .await
}
}

/// 查询分派：三个命令各调不同 gateway 入口。不用闭包注入——`FnOnce(&Arc<Db>) -> Fut`
/// 返回的 Future 借用闭包入参，生命周期过不了编译；枚举静态分派无此问题。
enum QuotaQueryKind<'a> {
    /// base_url 启发式 + 行协议脚本路由（`query_quota`）
    Auto(Option<&'a HashMap<String, String>>),
    /// New API 两步查询，携带 extra
    NewApi(&'a str),
    /// Devin ACU 查询，携带 extra（需含 org_id）
    Devin(&'a str),
}

/// 三个 quota 查询命令共用的薄 adapter（票 architecture-deepening #10）：
/// 取 db → debug 日志（api_key 恒 `[REDACTED]`）→ 分派查询 → info 结果日志 →
/// 成功才 persist → 原样返回 `Ok(q)`。日志/persist/返回路径只此一份。
///
/// `tiers_in_result_log`：`platform_query_quota` 的 info 日志带 `tiers` 不带 `command`，
/// newapi / devin 带 `command` 不带 `tiers`——收敛前即如此，原样保留不归一。
async fn quota_command_adapter(
    db: &Db,
    command: &'static str,
    base_url: &str,
    api_key: &str,
    kind: QuotaQueryKind<'_>,
    platform_id: Option<u64>,
    tiers_in_result_log: bool,
) -> Result<PlatformQuota, String> {
    let exe = std::env::current_exe().map_err(|_| "quota worker unavailable".to_string())?;
    quota_command_adapter_with_worker(db, command, base_url, api_key, kind, platform_id, tiers_in_result_log, &exe).await
}

/// E2E 专用接缝（kernel 集成测试注入 aidog-kernel 作 worker 进程）：与
/// [`quota_command_adapter`] 同一条来源分派链，正式代码不调用。
#[doc(hidden)]
pub async fn quota_command_for_e2e(
    db: &Db,
    base_url: &str,
    api_key: &str,
    platform_id: u64,
    worker_exe: &std::path::Path,
) -> Result<PlatformQuota, String> {
    quota_command_adapter_with_worker(
        db, "platform_query_quota", base_url, api_key,
        QuotaQueryKind::Auto(None), Some(platform_id), true, worker_exe,
    ).await
}

/// 来源分派（手动命令与冷启动后台共用）：既有来源优先——平台带既有额度脚本
/// 来源（物化列 / 自定义脚本 / registry 变体）走脚本路径原语义；NewApi / Devin
/// 显式入口永不走插件；仅无既有脚本来源且平台 code 带活动插件 quota 合同时
/// 才走插件合同（插件合同即该平台的额度来源选择）。插件错误直返不回落。
// 手动命令与冷启动后台共用入口，参数全活，数量是接口形状非膨胀。
#[allow(clippy::too_many_arguments)]
async fn quota_command_adapter_with_worker(
    db: &Db,
    command: &'static str,
    base_url: &str,
    api_key: &str,
    kind: QuotaQueryKind<'_>,
    platform_id: Option<u64>,
    tiers_in_result_log: bool,
    worker_exe: &std::path::Path,
) -> Result<PlatformQuota, String> {
    tracing::debug!(command, platform_id = ?platform_id, base_url = %base_url, api_key = "[REDACTED]", "command invoked");
    let db_arc = Arc::new(db.clone());
    let pid = platform_id.unwrap_or(0) as i64;
    let use_plugin = if matches!(&kind, QuotaQueryKind::Auto(_)) {
        match platform_id {
            Some(id) if id != 0 => match db::get_platform(db, id).await {
                Ok(Some(platform)) => auto_query_uses_plugin(db, &platform).await,
                _ => false,
            },
            _ => false,
        }
    } else {
        false
    };
    let plugin_quota = if use_plugin {
        plugin_saved_quota_with_worker(&db_arc, platform_id, api_key, worker_exe).await?
    } else {
        None
    };
    let q = match plugin_quota {
        Some(quota) => quota,
        None => match kind {
            QuotaQueryKind::Auto(draft_requires) => {
                gateway::quota::query_quota_with_draft_requires(
                    Some(&db_arc), base_url, api_key, pid, draft_requires,
                ).await
            }
            QuotaQueryKind::NewApi(extra) => {
                gateway::quota::query_quota_newapi(Some(&db_arc), base_url, api_key, extra, pid).await
            }
            QuotaQueryKind::Devin(extra) => {
                gateway::quota::query_quota_devin(Some(&db_arc), base_url, api_key, extra, pid).await
            }
        },
    };
    if tiers_in_result_log {
        tracing::info!(platform_id = ?platform_id, success = q.success, tiers = ?q.coding_plan.as_ref().map(|c| c.tiers.len()), "quota query result");
    } else {
        tracing::info!(command, platform_id = ?platform_id, success = q.success, "quota query result");
    }
    if q.success {
        persist_quota_to_db(db, platform_id, &q).await;
    }
    Ok(q)
}

/// worker 进程可注入（kernel E2E 测试传 aidog-kernel；正式路径由
/// quota_command_adapter 传 current_exe）。
async fn plugin_saved_quota_with_worker(
    db: &Arc<Db>, platform_id: Option<u64>, credential: &str, worker_exe: &std::path::Path,
) -> Result<Option<PlatformQuota>, String> {
    let Some(id) = platform_id.filter(|id| *id != 0) else { return Ok(None) };
    let Some(platform) = db::get_platform(db, id).await? else { return Ok(None) };
    let Some(code) = db::platform_raw_type(db, id).await?.map(db::decode_platform_type) else { return Ok(None) };
    let Some((entry_id, json)) = db::active_plugin_manifest(db, code.to_string()).await? else {
        return Ok(None);
    };
    let manifest = aidog_plugin::parse_package_manifest(&json).map_err(|e| e.to_string())?;
    let entry = manifest.entries.into_iter().find(|entry| {
        entry.id == entry_id && entry.code == code && entry.kind == aidog_plugin::EntryKind::Platform
    }).ok_or("active plugin platform entry missing")?;
    let Some(contract) = entry.quota else { return Ok(None) };
    let handle = tokio::runtime::Handle::current();
    let db = Arc::clone(db);
    let extra = platform.extra;
    let credential = credential.to_owned();
    let worker_exe = worker_exe.to_path_buf();
    let result = tokio::task::spawn_blocking(move || {
        let host = aidog_plugin::HostRegistry::new().register("quota_http", move |args: &[serde_json::Value], cancel: &aidog_plugin::CancelToken| {
            if args.len() != 3 { return Err("invalid quota request".into()); }
            // 超时后新回调直接拒绝；在途回调执行窗口绑定总 deadline，到点中断出站。
            if cancel.is_cancelled() { return Err("quota worker cancelled".into()); }
            let index = args[0].as_u64().and_then(|n| usize::try_from(n).ok()).ok_or("invalid quota endpoint")?;
            let method = args[1].as_str().ok_or("invalid quota method")?;
            let body = args[2].as_str().ok_or("invalid quota body")?;
            let budget = cancel.remaining().unwrap_or(std::time::Duration::from_secs(30));
            let bytes = handle.block_on(async {
                tokio::time::timeout(budget, gateway::quota::plugin_quota_http(
                    &db, &extra, &contract.endpoints, index, method, body.as_bytes(), &credential,
                )).await.map_err(|_| "quota worker cancelled".to_string())?
            })?;
            let text = String::from_utf8(bytes).map_err(|_| "invalid quota response")?;
            Ok(serde_json::Value::String(text))
        });
        let request = aidog_plugin::worker::WorkerRequest {
            script: contract.script,
            input: serde_json::Value::Null,
            instruction_budget: None,
            wall_clock_ms: Some(35_000),
        };
        aidog_plugin::worker::run_in_worker_with_host(&worker_exe, &request, &host)
            .map_err(|_| "quota worker failed".to_string())
    }).await.map_err(|_| "quota worker failed".to_string())??;
    serde_json::from_value(result).map(Some).map_err(|_| "invalid quota result".into())
}

/// 平台 code 是否带活动插件 quota 合同（来源判定的插件半边）。
async fn plugin_quota_contract_active(db: &Db, code: &str) -> Result<bool, String> {
    let Some((entry_id, json)) = db::active_plugin_manifest(db, code.to_string()).await? else {
        return Ok(false);
    };
    let manifest = aidog_plugin::parse_package_manifest(&json).map_err(|e| e.to_string())?;
    Ok(manifest.entries.into_iter().any(|entry| {
        entry.id == entry_id && entry.code == code && entry.kind == aidog_plugin::EntryKind::Platform && entry.quota.is_some()
    }))
}

/// Auto 真查是否走插件合同（手动命令与冷启动后台共用的单一来源判定）：
/// 无既有脚本来源（物化列 / 自定义脚本 / registry 变体）且平台 code 带
/// 活动插件 quota 合同。既有脚本来源优先原语义，不被插件抢占。
async fn auto_query_uses_plugin(db: &Db, platform: &gateway::models::Platform) -> bool {
    !db::is_manual_quota_source(&platform.quota_source)
        && db::registry::resolve_quota_script(
        &platform.platform_type.wire_str(),
        &platform.extra,
        &platform.quota_script,
    )
    .is_none()
        && match db::platform_raw_type(db, platform.id).await {
            Ok(Some(raw)) => plugin_quota_contract_active(db, &db::decode_platform_type(raw)).await.unwrap_or(false),
            _ => false,
        }
}

/// 将 quota 真查结果写回 platform 表，并作为一次「校准」严格对齐 est = 真实。
/// 走 estimate::calibrate_from_quota：est_coding_plan 写入正确的 EstCodingPlan 形态
/// （est_utilization=真实 util、util_at_last_real=真实、tokens_since_real=0、拟合 coef），
/// 并重置 last_real_query_at + estimate_count。
/// 这修复了旧路径直写 raw CodingPlanInfo JSON（字段 utilization≠est_utilization）→ tray est 显 0/偏差大的根因，
/// 同时保证「真查发生时 est 立即对齐真实」。
pub(crate) async fn persist_quota_to_db(db: &Db, platform_id: Option<u64>, q: &PlatformQuota) {
    let Some(pid) = platform_id else { return };
    gateway::estimate::calibrate_from_quota(db, pid, q).await;
}

/// 冷启动同时真查的平台数上限（出站并发，避免启动瞬间 N 个 HTTP）。
const COLD_START_CONCURRENCY: usize = 4;

/// 冷启动 est 初始化：对**所有启用、带 key、且有 quota 查询脚本**的平台后台真查一次并校准。
/// 两件事一起解决：
/// ① est 冷启动即有值——不再只覆盖 tray 平台，Groups 卡片 / Home 汇总（只读 est，自身不发
///    真查）打开就有余额，不必手点刷新按钮；
/// ② 重排 coding plan 的窗口重置定时——`spawn_refresh_at` 是内存态，进程重启即丢，
///    这里真查一次由 `calibrate_from_quota` 顺带排回下一个 `resets_at`。
/// 不阻塞：分批 spawn（每批 COLD_START_CONCURRENCY 个并发），每平台失败即跳过。
/// 真查完成后发 tray-refresh，让主线程刷新托盘显示。
pub async fn cold_start_init_estimates() {
    let db_state = aidog_ctx::db();
    let Ok(list) = db::list_platforms(db_state).await else {
        return;
    };
    // 无查询脚本但 registry 带 plan_quotas 的平台（spec B2，bailian_coding）：
    // 播种静态锚点（幂等，仅 est 为空时写），纯本地 per-request 预估，无需真查。
    // 插件合同平台不播锚点：其真查走插件合同（下方 targets）。
    for p in list.iter().filter(|p| p.enabled && !has_quota_script(p)) {
        if auto_query_uses_plugin(db_state, p).await {
            continue;
        }
        let _ = gateway::estimate::seed_plan_anchor_if_empty(
            db_state,
            p.id,
            &p.platform_type.wire_str(),
        )
        .await;
    }
    // 10 分钟内刚真查过的跳过：连续重启不重复轰上游（est 仍新鲜，定时由下次校准补排）。
    // 真查目标 = 既有脚本来源或插件合同平台；来源判定与手动命令共用 auto_query_uses_plugin
    // 的插件半边（plugin_quota_contract_active），手动/后台不分叉。
    let fresh_before = db::now() - 10 * 60_000;
    let mut targets: Vec<gateway::models::Platform> = Vec::new();
    for p in list
        .into_iter()
        .filter(|p| p.enabled && !p.api_key.trim().is_empty() && p.last_real_query_at < fresh_before)
    {
        if has_quota_script(&p)
            || auto_query_uses_plugin(db_state, &p).await
        {
            targets.push(p);
        }
    }
    for batch in targets.chunks(COLD_START_CONCURRENCY) {
        let tasks: Vec<_> = batch
            .iter()
            .cloned()
            .map(|p| {
                tokio::spawn(async move {
                    let db = aidog_ctx::db();
                    let Ok(q) = quota_command_adapter(
                        db, "cold_start_init_estimates", &p.base_url, &p.api_key,
                        QuotaQueryKind::Auto(None), Some(p.id), true,
                    ).await else { return };
                    if !q.success {
                        return;
                    }
                    aidog_ctx::emit_unit("tray-refresh");
                })
            })
            .collect();
        for t in tasks {
            let _ = t.await;
        }
    }
}

/// 该平台能否查 quota：与前端 `platformHasQuotaScript` 同口径——物化列 / 自定义脚本 /
/// 行协议的 registry 变体任一命中即可查。无脚本的平台不发无谓出站（也不落错误日志）。
fn has_quota_script(p: &gateway::models::Platform) -> bool {
    // manual 配额方式（quota-ia spec §2）：脚本侧整体不生效，视同无脚本——
    // 刷新循环跳过、种子锚点照播（plan_quotas 与 source 无关）。
    !db::is_manual_quota_source(&p.quota_source)
        && db::registry::resolve_quota_script(
            &p.platform_type.wire_str(),
            &p.extra,
            &p.quota_script,
        )
        .is_some()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn manifest_json(code: &str, entry_id: &str) -> String {
        serde_json::json!({
            "id": format!("{code}-pkg"), "name": code, "version": "1.0.0",
            "author": "test", "description": "test package",
            "engines": { "aidog": ">=0.1.0" },
            "permissions": [],
            "entries": [{ "id": entry_id, "kind": "platform", "version": "1.0.0",
                "code": code,
                "preset": { "endpoints": { "default": [ { "protocol": "openai", "base_url": "https://127.0.0.1:1/api" } ] },
                    "name": { "zh-Hans": code, "en-US": code } },
                "models": [ { "model_id": "m", "price": { "input": 1.0, "output": 2.0 } } ],
                "quota": { "script": "return {}", "endpoints": ["https://127.0.0.1:1/quota"] } }]
        }).to_string()
    }

    async fn install_test_package(db: &Db, code: &str, entry_id: &str) {
        aidog_db::install_plugin_package(db, aidog_db::PluginPackageInstall {
            package: aidog_db::PluginPackageRow {
                id: format!("{code}-pkg"), version: "1.0.0".into(), official: false,
                trusted_author_fp: String::new(), enabled: true,
                manifest_json: manifest_json(code, entry_id),
                installed_at: db::now(), updated_at: db::now(),
                install_source: "sideload".into(),
            },
            entries: vec![aidog_db::PluginEntryRow {
                package_id: format!("{code}-pkg"), entry_id: entry_id.into(),
                kind: "platform".into(), status: "active".into(),
                code: code.into(), r#type: String::new(), config_json: "{}".into(),
            }],
            presets: vec![], models: vec![],
        }).await.unwrap();
    }

    async fn create_test_platform(db: &Db, code: &str, extra: &str) -> u64 {
        let platform = db::create_platform(db, db::models::CreatePlatform {
            name: code.into(),
            platform_type: db::models::PlatformTypeIn(db::models::Protocol::Unknown, Some(code.into())),
            base_url: "://invalid".into(),
            api_key: "secret".into(),
            extra: extra.into(),
            models: None,
            available_models: None,
            endpoints: None,
            manual_budgets: None,
            auto_group: Some(false),
            join_group_ids: None,
            expires_at: None,
            quota_source: Some("auto".into()),
        }).await.unwrap();
        platform.id
    }

    /// 优先级锁定：既有脚本来源优先于插件合同。脚本路径失败只产出
    /// Ok(success=false)；若被插件抢占，测试 exe 无 --script-worker 入口，
    /// adapter 会以 Err 失败——Err/Ok 即路径判据。
    #[tokio::test]
    async fn script_source_wins_over_plugin_contract() {
        let db = aidog_db::test_support::test_db().await;
        install_test_package(&db, "plugscript", "plugscript-entry").await;
        let id = create_test_platform(&db, "plugscript",
            r#"{"quota_custom_script":"return { success: false }"}"#).await;
        let q = quota_command_adapter(&db, "platform_query_quota", "://invalid", "secret",
            QuotaQueryKind::Auto(None), Some(id), true).await.unwrap();
        assert!(!q.success);
    }

    /// 无既有脚本来源 → 插件合同被选中，不存在的 worker 返回错误。
    #[tokio::test]
    async fn plugin_contract_used_when_no_script_source() {
        let db = aidog_db::test_support::test_db().await;
        install_test_package(&db, "plugonly", "plugonly-entry").await;
        let id = create_test_platform(&db, "plugonly", "{}").await;
        let platform = db::get_platform(&db, id).await.unwrap().unwrap();
        assert!(auto_query_uses_plugin(&db, &platform).await);
        let err = quota_command_adapter_with_worker(&db, "platform_query_quota", "://invalid", "secret",
            QuotaQueryKind::Auto(None), Some(id), true, std::path::Path::new("nonexistent-worker")).await.unwrap_err();
        assert!(err.contains("quota worker"), "{err}");
    }

    /// NewApi / Devin 显式入口永不走插件合同（原语义不变）。
    #[tokio::test]
    async fn explicit_newapi_entry_never_uses_plugin() {
        let db = aidog_db::test_support::test_db().await;
        install_test_package(&db, "plugnewapi", "plugnewapi-entry").await;
        let id = create_test_platform(&db, "plugnewapi", "{}").await;
        let q = quota_command_adapter(&db, "platform_query_quota_newapi", "://invalid", "secret",
            QuotaQueryKind::NewApi("{}"), Some(id), false).await.unwrap();
        assert!(!q.success);
    }

    #[tokio::test]
    async fn plugin_quota_skips_unsaved_platforms() {
        let db = Arc::new(aidog_db::test_support::test_db().await);
        let no_worker = std::path::Path::new("nonexistent-worker");
        assert!(plugin_saved_quota_with_worker(&db, None, "secret", no_worker).await.unwrap().is_none());
        assert!(plugin_saved_quota_with_worker(&db, Some(0), "secret", no_worker).await.unwrap().is_none());
        assert!(plugin_saved_quota_with_worker(&db, Some(999999), "secret", no_worker).await.unwrap().is_none());
    }

    #[tokio::test]
    async fn adapter_preserves_query_failures_for_all_three_commands() {
        let db = aidog_db::test_support::test_db().await;
        for (command, kind, tiers) in [
            ("platform_query_quota", QuotaQueryKind::Auto(None), true),
            (
                "platform_query_quota_newapi",
                QuotaQueryKind::NewApi("{}"),
                false,
            ),
            (
                "platform_query_quota_devin",
                QuotaQueryKind::Devin("{}"),
                false,
            ),
        ] {
            // Invalid URL prevents network IO even if a script tries to send a request.
            let q = quota_command_adapter(&db, command, "://invalid", "", kind, None, tiers)
                .await
                .expect("query failures remain Ok(PlatformQuota)");
            assert!(!q.success, "{command}");
            assert!(q.error.is_some(), "{command}");
            assert!(q.balance.is_none(), "{command}");
            assert!(q.coding_plan.is_none(), "{command}");
        }
    }
}
