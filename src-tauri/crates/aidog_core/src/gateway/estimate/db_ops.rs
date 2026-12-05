//! DB 集成：余额原子自减 / coding plan read-modify-write / 校准覆盖 / 请求后预估入口

use rusqlite::params;

use super::algo::{
    apply_tier_delta, balance_cost, calibrate_tier, glm_coding_plan_limit, glm_coding_points,
    should_calibrate,
};
use super::model::EstCodingPlan;
use crate::gateway::quota::PlatformQuota;
use aidog_db::{Db, now};

/// 读取平台校准状态（短持锁）
pub async fn read_estimate_state(db: &Db, platform_id: u64) -> Result<(i64, i64), String> {
    db.platform_write_conn()
        .call(move |conn| -> rusqlite::Result<(i64, i64)> {
            conn.query_row(
                "SELECT last_real_query_at, estimate_count FROM platform WHERE id = ?1",
                params![platform_id as i64],
                |r| Ok((r.get::<_, i64>(0)?, r.get::<_, i64>(1)?)),
            )
        })
        .await
        .map_err(|e| e.to_string())
}

/// 余额原子自减 + estimate_count+1（单条 SQL，闭包原子，无 read-modify-write 间隙）
pub use aidog_db::apply_balance_delta;

/// coding plan 预估：一次闭包内 SELECT→修改→UPDATE（read-modify-write 串行，避免并发覆盖）。
/// 同时 estimate_count+1。`requests` 是本次触发预估的请求数（正常 1；unit==prompt_count
/// 的 tier 按它扣，token 只喂 tokens 兜底口径）。
pub async fn apply_coding_plan_delta(
    db: &Db,
    platform_id: u64,
    platform_type: &str,
    requests: i64,
    usage_units: f64,
) -> Result<(), String> {
    apply_coding_plan_delta_at(db, platform_id, platform_type, requests, usage_units, now()).await
}

async fn apply_coding_plan_delta_at(
    db: &Db,
    platform_id: u64,
    platform_type: &str,
    requests: i64,
    usage_units: f64,
    at_ms: i64,
) -> Result<(), String> {
    let platform_type = platform_type.to_string();
    db.platform_write_conn()
        .call(move |conn| -> rusqlite::Result<()> {
            let (json, extra): (String, String) = conn.query_row(
                "SELECT est_coding_plan, extra FROM platform WHERE id = ?1",
                params![platform_id as i64],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )?;
            let mut plan = EstCodingPlan::from_json(&json);
            if platform_type == "qianfan_coding" {
                for anchor in super::anchors::default_plan_quota_anchors(&platform_type) {
                    if !plan.tiers.iter().any(|tier| tier.name == anchor.name) {
                        plan.tiers.push(anchor);
                    }
                }
                plan = super::calendar::current_plan(&plan.to_json(), &extra, true, now());
            }
            for tier in plan.tiers.iter_mut() {
                if platform_type == "qianfan_coding" && !tier.reset_mode.is_empty() {
                    let date = serde_json::from_str::<serde_json::Value>(&extra).ok();
                    let subscription = date.as_ref().and_then(|v| v.get("subscription_start_date")).and_then(|v| v.as_str());
                    if super::calendar::bounds(&tier.name, subscription, at_ms) != Some((tier.window_start, tier.window_end)) {
                        continue;
                    }
                }
                if platform_type == "glm_coding" {
                    if let Some(limit) = plan.level.as_deref().and_then(|level| {
                        glm_coding_plan_limit(level, &tier.name)
                    }) {
                        tier.unit = "glm_points".to_string();
                        tier.has_base = true;
                        tier.limit = limit;
                        apply_tier_delta(tier, requests, usage_units);
                    }
                } else {
                    apply_tier_delta(tier, requests, usage_units);
                }
            }
            conn.execute(
                "UPDATE platform SET est_coding_plan = ?1, estimate_count = estimate_count + 1 WHERE id = ?2",
                params![plan.to_json(), platform_id as i64],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())?;
    db.invalidate_group_details_cache();
    Ok(())
}

/// 速率限制快照落库（覆盖写，只保留最新一条）。与 coding plan 预估无关，不碰
/// `estimate_count`：它是「离上次真查多久」的计数器，速率限制不走真查那条链。
pub async fn write_rate_limit(db: &Db, platform_id: u64, rl: &super::RateLimit) {
    let json = rl.to_json();
    if json.is_empty() {
        return;
    }
    let r = db
        .platform_write_conn()
        .call(move |conn| -> rusqlite::Result<()> {
            conn.execute(
                "UPDATE platform SET rate_limit = ?1 WHERE id = ?2",
                params![json, platform_id as i64],
            )?;
            Ok(())
        })
        .await;
    if let Err(e) = r {
        tracing::warn!(platform_id, error = %e, "write_rate_limit failed");
        return;
    }
    db.invalidate_group_details_cache();
}

/// 订阅窗口用量（`anthropic-ratelimit-unified-*` 响应头）落进 `est_coding_plan` 的对应 tier
/// （与真查校准同一存储，卡片 `computeQuotaDisplay` 直接读）。一次闭包内 read-modify-write；
/// 利用率与窗口起点都没变 → 不 UPDATE（节流，返回 false）。不碰 last_real_query_at /
/// estimate_count：这是被动观测，不是真查，校准节奏不受影响。
pub async fn write_unified_tiers(
    db: &Db,
    platform_id: u64,
    tiers: &[super::UnifiedTier],
    now_ms: i64,
) -> bool {
    if tiers.is_empty() {
        return false;
    }
    let tiers = tiers.to_vec();
    let r = db
        .platform_write_conn()
        .call(move |conn| -> rusqlite::Result<bool> {
            let json: String = conn.query_row(
                "SELECT est_coding_plan FROM platform WHERE id = ?1",
                params![platform_id as i64],
                |r| r.get(0),
            )?;
            let mut plan = EstCodingPlan::from_json(&json);
            let mut changed = false;
            for t in &tiers {
                let prev = plan
                    .tiers
                    .iter()
                    .find(|p| p.name == t.name)
                    .cloned()
                    .unwrap_or_default();
                let resets = t.resets_at_ms.map(|ms| ms.to_string());
                let unit = if prev.unit.is_empty() {
                    "tokens"
                } else {
                    prev.unit.as_str()
                };
                let new = calibrate_tier(
                    &prev,
                    t.name,
                    t.utilization_pct,
                    false,
                    None,
                    resets.as_deref(),
                    now_ms,
                    unit,
                );
                if (new.est_utilization - prev.est_utilization).abs() < 1e-9
                    && new.window_start == prev.window_start
                    && plan.tiers.iter().any(|p| p.name == t.name)
                {
                    continue;
                }
                changed = true;
                match plan.tiers.iter_mut().find(|p| p.name == t.name) {
                    Some(slot) => *slot = new,
                    None => plan.tiers.push(new),
                }
            }
            if changed {
                conn.execute(
                    "UPDATE platform SET est_coding_plan = ?1 WHERE id = ?2",
                    params![plan.to_json(), platform_id as i64],
                )?;
            }
            Ok(changed)
        })
        .await;
    match r {
        Ok(true) => {
            db.invalidate_group_details_cache();
            aidog_ctx::emit("proxy-log-updated", platform_id.into());
            true
        }
        Ok(false) => false,
        Err(e) => {
            tracing::warn!(platform_id, error = %e, "write_unified_tiers failed");
            false
        }
    }
}

/// 静态锚点播种（spec B2）：无查询 API 平台（bailian_coding）用 registry `plan_quotas`
/// 的绝对额度作 has_base 锚点。仅当 est_coding_plan 为空时写（幂等，不覆盖已有预估/校准）。
pub async fn seed_plan_anchor_if_empty(db: &Db, platform_id: u64, protocol: &str) -> bool {
    let anchors = super::anchors::default_plan_quota_anchors(protocol);
    if anchors.is_empty() {
        return false;
    }
    let json: String = db
        .platform_write_conn()
        .call(move |conn| -> rusqlite::Result<String> {
            Ok(conn
                .query_row(
                    "SELECT est_coding_plan FROM platform WHERE id = ?1",
                    params![platform_id as i64],
                    |r| r.get(0),
                )
                .unwrap_or_default())
        })
        .await
        .unwrap_or_default();
    if !EstCodingPlan::from_json(&json).tiers.is_empty() {
        return false;
    }
    let plan = EstCodingPlan {
        tiers: anchors,
        level: None,
    };
    // 锚点是官方公布的静态额度，不是真查结果：不带 manual CAS 守卫（issue #383 只守真查回写）。
    write_real_quota_inner(db, platform_id, 0.0, &plan.to_json(), now(), false)
        .await
        .unwrap_or(false)
}

/// 校准覆盖（短写）：用真值覆盖 est_balance_remaining + est_coding_plan，
/// 重置 last_real_query_at + estimate_count。coding plan 在闭包外已拟合好。
/// 返回是否实际写入。带 manual CAS 守卫（issue #383）：探针在途期间用户把额度来源
/// 切成手动并保存后，返回的真值不再覆盖手动预算（单条条件 UPDATE，原子无 TOCTOU 窗口）。
pub async fn write_real_quota(
    db: &Db,
    platform_id: u64,
    est_balance: f64,
    est_coding_plan_json: &str,
    now_ms: i64,
) -> Result<bool, String> {
    write_real_quota_inner(db, platform_id, est_balance, est_coding_plan_json, now_ms, true).await
}

/// [`write_real_quota`] 的本体。`guard_manual=false` 供静态锚点播种（spec B2）等
/// 非真查回写路径复用，语义与守卫前完全一致。
async fn write_real_quota_inner(
    db: &Db,
    platform_id: u64,
    est_balance: f64,
    est_coding_plan_json: &str,
    now_ms: i64,
    guard_manual: bool,
) -> Result<bool, String> {
    let est_coding_plan_json = est_coding_plan_json.to_string();
    let sql = if guard_manual {
        "UPDATE platform SET est_balance_remaining = ?1, est_coding_plan = ?2, last_real_query_at = ?3, estimate_count = 0 WHERE id = ?4 AND quota_source != 'manual'"
    } else {
        "UPDATE platform SET est_balance_remaining = ?1, est_coding_plan = ?2, last_real_query_at = ?3, estimate_count = 0 WHERE id = ?4"
    };
    let written = db
        .platform_write_conn()
        .call(move |conn| -> rusqlite::Result<usize> {
            conn.execute(sql, params![est_balance, est_coding_plan_json, now_ms, platform_id as i64])
        })
        .await
        .map_err(|e| e.to_string())?;
    if written == 0 {
        tracing::info!(
            platform_id,
            "write_real_quota skipped: quota_source switched to manual before write-back"
        );
        return Ok(false);
    }
    db.invalidate_group_details_cache();
    Ok(true)
}

/// 根据真查结果 + 上一窗口预估状态，构造校准后的 est_coding_plan JSON（纯计算 + 一次短读拿 prev）。
pub fn build_calibrated_coding_plan(
    prev: &EstCodingPlan,
    quota: &PlatformQuota,
    platform_type: &str,
) -> EstCodingPlan {
    let cp = match &quota.coding_plan {
        Some(c) => c,
        None => return EstCodingPlan::default(),
    };
    let tiers = cp
        .tiers
        .iter()
        .map(|t| {
            let glm_limit = (platform_type == "glm_coding")
                .then_some(cp.level.as_deref())
                .flatten()
                .and_then(|level| glm_coding_plan_limit(level, &t.name));
            let has_base = glm_limit.is_some() || t.limit.is_some();
            let limit = glm_limit.or(t.limit);
            let unit = if glm_limit.is_some() {
                "glm_points"
            } else {
                t.unit.as_deref().unwrap_or("tokens")
            };
            let prev_tier = prev
                .tiers
                .iter()
                .find(|p| p.name == t.name)
                .cloned()
                .unwrap_or_default();
            calibrate_tier(
                &prev_tier,
                &t.name,
                t.utilization,
                has_base,
                limit,
                t.resets_at.as_deref(),
                now(),
                // unit 透传（spec B1）：脚本声明 prompt_count/mcp_time/tokens，
                // 缺失 = tokens 兜底；GLM Coding Plan 使用官方积分基数。
                unit,
            )
        })
        .collect();
    EstCodingPlan {
        tiers,
        level: cp.level.clone(),
    }
}

/// 把真查判定写入调度器的额度冷却（Unknown 不动；Available 解除；Exhausted 覆盖到截止）。
pub fn apply_quota_verdict(
    scheduler: &crate::gateway::scheduling::SchedulerState,
    platform_id: u64,
    verdict: super::algo::QuotaVerdict,
) {
    use super::algo::QuotaVerdict;
    match verdict {
        QuotaVerdict::Unknown => {}
        QuotaVerdict::Available => scheduler.set_quota_verdict_exact(platform_id, 0),
        QuotaVerdict::Exhausted { until_ms } => {
            scheduler.set_quota_verdict_exact(platform_id, until_ms)
        }
    }
}

/// 用一次真查结果对齐 est（严格覆盖）：est_balance/est_coding_plan = 真实值，
/// 重置 last_real_query_at + estimate_count，并（方案 B）拟合 coef。
/// 供 GUI 手动真查 + 冷启动初始化复用——确保真查发生时 est 立即严格对齐真实，
/// 避免 raw CodingPlanInfo JSON 直写 est_coding_plan（字段 utilization≠est_utilization）导致 est 显 0/偏差。
/// 一次短读拿 prev coding plan（用于拟合）→ 锁外纯计算 → write_real_quota 短持锁覆盖。
pub async fn calibrate_from_quota(db: &Db, platform_id: u64, quota: &PlatformQuota) {
    calibrate_from_quota_with(db, platform_id, quota, crate::gateway::scheduling::global()).await
}

/// [`calibrate_from_quota`] 的可注入 scheduler 版本（测试传自己的实例，不碰进程级全局）。
pub async fn calibrate_from_quota_with(
    db: &Db,
    platform_id: u64,
    quota: &PlatformQuota,
    scheduler: Option<std::sync::Arc<crate::gateway::scheduling::SchedulerState>>,
) {
    if !quota.success {
        tracing::warn!(platform_id, error = ?quota.error, "calibrate_from_quota skipped: upstream quota query failed, keeping estimates");
        return;
    }
    // 额度冷却只认真查返回值（quota 参数），不看估算外推；手动刷新 / 自动校准 / 冷启动 / 重置定时
    // 全部汇入本函数，故此处是唯一判定挂点。调度器未启动（代理从未运行）→ 无冷却可写。
    if let Some(s) = scheduler {
        let verdict = super::algo::quota_verdict(quota, now());
        apply_quota_verdict(&s, platform_id, verdict);
        // 用完 → 起退避真查链（同平台至多一条）；恢复 → 链终止、退避归零。
        if BACKOFF_CHAINS.on_verdict(platform_id, verdict) {
            spawn_backoff_chain(db.clone(), platform_id);
        }
    }
    let (prev_json, platform_type): (String, String) = db
        .platform_write_conn()
        .call(move |conn| -> rusqlite::Result<(String, String)> {
            Ok(conn
                .query_row(
                    "SELECT est_coding_plan, platform_type FROM platform WHERE id = ?1",
                    params![platform_id as i64],
                    |r| Ok((r.get(0)?, r.get(1)?)),
                )
                .unwrap_or_default())
        })
        .await
        .unwrap_or_default();
    let prev = EstCodingPlan::from_json(&prev_json);
    // 套餐 / 余额只看真查结果，不看调用方的端点标记（请求后校准传的端点标记对 Codex 等平台为 false，
    // 曾因此清空套餐）。真查成功但两者都没返回：保留库里已有套餐，不覆盖。
    let is_coding_plan = quota.coding_plan.is_some();
    if !is_coding_plan && quota.balance.is_none() && !prev_json.is_empty() {
        return;
    }
    let est_balance = if is_coding_plan {
        0.0
    } else {
        quota.balance.as_ref().map(|b| b.remaining).unwrap_or(0.0)
    };
    let coding_json = if is_coding_plan {
        build_calibrated_coding_plan(&prev, quota, &platform_type).to_json()
    } else {
        prev_json
    };
    let result = write_real_quota(db, platform_id, est_balance, &coding_json, now()).await;
    if !is_coding_plan && let Some(b) = &quota.balance {
        record_balance_currency(db, platform_id, &b.currency).await;
    }
    if matches!(result, Ok(true)) {
        // 校准改写了 est_balance / est_coding_plan：复用 proxy-log-updated 通知前端停留页面
        // 轻刷（各页 refreshStats 合并派生字段）。校准全在后台 spawn（阈值触发 / 重置时刻 /
        // 冷启动），此刻没有代理日志终态写入；不复用则 UI 要等下一次请求终态才看到新余额。
        aidog_ctx::emit("proxy-log-updated", platform_id.into());
    }
    // chart-engine T4 / #34：真实余额查询成功 → 顺手落一条 quota_snapshot（事件式，无定时器）。
    // coding plan 无按量余额（est_balance 强制 0），不落快照避免趋势被 0 污染。
    if !is_coding_plan
        && let Some(b) = &quota.balance
        && let Err(e) = aidog_stats::insert_quota_snapshot(db, platform_id, b.remaining).await
    {
        tracing::warn!(platform_id, error = %e, "insert quota snapshot failed");
    }
    // 订阅消耗曲线分档改版：coding plan 各档位结构化落 quota_tier_snapshot
    // （UNIQUE(platform, tier, unit, queried_at) 幂等），供详情页逐档剩余%轨迹。
    if let Some(plan) = &quota.coding_plan {
        let rows = plan
            .tiers
            .iter()
            .map(|t| aidog_stats::TierSnapshot {
                name: t.name.clone(),
                unit: t.unit.clone().unwrap_or_else(|| "tokens".into()),
                utilization: t.utilization,
                limit: t.limit,
                remaining: t.remaining,
                resets_at: t.resets_at.clone(),
                queried_at: quota.queried_at,
            })
            .collect();
        if let Err(e) = aidog_stats::insert_tier_snapshots(db, platform_id, rows).await {
            tracing::warn!(platform_id, error = %e, "insert tier snapshots failed");
        }
    }
    tracing::info!(platform_id, is_coding_plan, coding_json_len = coding_json.len(), result = ?result, "calibrate_from_quota done");
    schedule_reset_refresh(db, platform_id, quota).await;
}

/// 活跃的额度退避真查链。内存态：重启后冷启动真查若仍用完会重新起链。
static BACKOFF_CHAINS: std::sync::LazyLock<super::backoff::BackoffChains> =
    std::sync::LazyLock::new(Default::default);

/// 起退避真查链：每次到点走 `calibrate_from_quota` 同一入口（不受请求后 5 分钟校准节流约束），
/// 恢复 / 平台删除即终止；进程退出时任务随运行时结束。
fn spawn_backoff_chain(db: Db, platform_id: u64) {
    use super::backoff::{Probe, run_chain};
    let Some(generation) = BACKOFF_CHAINS.generation(platform_id) else {
        return;
    };
    tokio::spawn(async move {
        run_chain(
            &BACKOFF_CHAINS,
            platform_id,
            generation,
            |ms| tokio::time::sleep(std::time::Duration::from_millis(ms as u64)),
            || async {
                let Ok(Some(p)) = aidog_db::get_platform(&db, platform_id).await else {
                    return Probe::Gone;
                };
                let quota = crate::gateway::quota::query_quota(
                    Some(&std::sync::Arc::new(db.clone())),
                    &p.base_url,
                    &p.api_key,
                    platform_id as i64,
                )
                .await;
                calibrate_from_quota(&db, platform_id, &quota).await;
                if BACKOFF_CHAINS.is_active(platform_id) {
                    Probe::Exhausted
                } else {
                    Probe::Recovered
                }
            },
        )
        .await;
    });
}

/// 每请求触发的校准尝试时刻（platform_id → unix ms）。校准失败不写库（保留预估），
/// 若不记尝试时刻，`should_calibrate` 每个请求都成立 → 每请求多打一次必败的上游真查
/// （2026-09-30 实测某平台 1 小时 741 次 403）。成功后清除，按 DB 状态恢复常规节奏。
static CALIBRATE_ATTEMPT: std::sync::OnceLock<
    std::sync::Mutex<std::collections::HashMap<u64, i64>>,
> = std::sync::OnceLock::new();

/// 距上次尝试不足 `CALIBRATE_INTERVAL_MS` → false（进行中或刚失败，退避）；否则记下本次尝试。
fn claim_calibration_attempt(platform_id: u64, now_ms: i64) -> bool {
    let map = CALIBRATE_ATTEMPT.get_or_init(Default::default);
    let Ok(mut g) = map.lock() else { return false };
    if let Some(&last) = g.get(&platform_id)
        && now_ms - last < super::model::CALIBRATE_INTERVAL_MS
    {
        return false;
    }
    g.insert(platform_id, now_ms);
    true
}

fn clear_calibration_attempt(platform_id: u64) {
    if let Some(map) = CALIBRATE_ATTEMPT.get()
        && let Ok(mut g) = map.lock()
    {
        g.remove(&platform_id);
    }
}

/// 已排定的重置刷新（platform_id → 目标时刻 unix ms）。同一平台同一时刻只排一次定时。
/// 内存态：进程重启即空，由冷启动真查重新排（见 `cold_start_init_estimates`）。
static RESET_REFRESH: std::sync::OnceLock<std::sync::Mutex<std::collections::HashMap<u64, i64>>> =
    std::sync::OnceLock::new();

/// 排入去重表：已有一个「未到点且时刻相差 <60s」的定时 → 返回 false（不重复排）。
fn claim_refresh_slot(platform_id: u64, at_ms: i64, now_ms: i64) -> bool {
    let map = RESET_REFRESH.get_or_init(Default::default);
    let Ok(mut g) = map.lock() else { return false };
    if let Some(&existing) = g.get(&platform_id)
        && existing > now_ms
        && (existing - at_ms).abs() < 60_000
    {
        return false;
    }
    g.insert(platform_id, at_ms);
    true
}

/// coding plan 各档 `resets_at` 里最早的一个「足够靠后的未来时刻」（unix ms）。
/// 30s 下限防抖：上游返回过去/临界时刻时不排（否则真查→再排→再真查自激）。
/// 24h 上限与 `parse_quota_reset_at` 同口径：更远的时刻由下次真查再排。
fn earliest_reset_ms(quota: &PlatformQuota, now_ms: i64) -> Option<i64> {
    quota
        .coding_plan
        .as_ref()?
        .tiers
        .iter()
        .filter_map(|t| super::algo::parse_resets_to_ms(t.resets_at.as_deref()?))
        .filter(|&ms| ms > now_ms + 30_000 && ms < now_ms + 24 * 3_600_000)
        .min()
}

/// coding plan 窗口重置时刻主动真查（不等下一个请求、不等 429）。
/// 真查结果里每档带 `resets_at` → 排到最早那个时刻；到点刷新回来又带下一窗口的
/// `resets_at` → 自续，无需周期轮询。非 coding plan（余额平台）无 `resets_at` → 不排。
async fn schedule_reset_refresh(db: &Db, platform_id: u64, quota: &PlatformQuota) {
    let Some(at_ms) = earliest_reset_ms(quota, now()) else {
        return;
    };
    let Ok(Some(p)) = aidog_db::get_platform(db, platform_id).await else {
        return;
    };
    spawn_refresh_at(
        std::sync::Arc::new(db.clone()),
        platform_id,
        p.base_url,
        p.api_key,
        at_ms,
    );
}

/// 配额重置时刻主动真查一次并校准（不等下一个请求）。
///
/// 冷却期内平台不被调度 → 没有请求驱动的校准，`est_coding_plan` 会一直停在耗尽值。
/// 排一个定时任务到重置时刻（+2s 让上游窗口确实翻篇），真查回来即对齐真实额度并刷托盘。
/// coding plan / 余额平台由真查结果自身判定（`coding_plan.is_some()`，同 persist_quota_to_db）。
/// 内存态：进程重启丢失该定时，冷启动真查会重新排（`cold_start_init_estimates`）。
/// 同平台同时刻去重（`claim_refresh_slot`）：429 冷却与真查自续可能排到同一时刻，只留一个。
pub fn spawn_refresh_at(
    db: std::sync::Arc<Db>,
    platform_id: u64,
    base_url: String,
    api_key: String,
    at_ms: i64,
) {
    if !claim_refresh_slot(platform_id, at_ms, now()) {
        return;
    }
    let delay_ms = (at_ms - now()).max(0) as u64 + 2_000;
    tokio::spawn(async move {
        tokio::time::sleep(std::time::Duration::from_millis(delay_ms)).await;
        let quota =
            crate::gateway::quota::query_quota(Some(&db), &base_url, &api_key, platform_id as i64)
                .await;
        calibrate_from_quota(&db, platform_id, &quota).await;
        aidog_ctx::emit_unit("tray-refresh");
        tracing::info!(platform_id, "quota refreshed at upstream reset time");
    });
}

/// 后台校准编排：锁外 await query_quota → 锁内覆盖。失败保留预估（不重置）。
/// query_quota 按平台行协议路由 registry 脚本（quota-scripts T4）：newapi 两步查询 /
/// devin ACU / 11 平台族统一覆盖（旧行为缺口：devin 未特判 → base_url 启发式打不中
/// → "Unsupported"，现随统一脚本路径顺带消除）。
async fn run_calibration(db: &Db, platform_id: u64, base_url: &str, api_key: &str) {
    // 锁外 async 真查（构造 Arc<Db> 供 http_client 读系统代理设置）
    let db_arc = std::sync::Arc::new(db.clone());
    let quota =
        crate::gateway::quota::query_quota(Some(&db_arc), base_url, api_key, platform_id as i64)
            .await;
    // 失败时 calibrate_from_quota 自身 early-return（保留预估值，不重置计数/时间）；
    // 重试节奏由 CALIBRATE_ATTEMPT 退避，成功才清除。
    if quota.success {
        clear_calibration_attempt(platform_id);
    }
    calibrate_from_quota(db, platform_id, &quota).await;
}

/// 配额预测告警提前量（分钟）：距耗尽不足该值时告警。spec 预置规则默认 30（票 02 可由规则覆盖）。
const FORECAST_THRESHOLD_MIN: f64 = 30.0;

/// 已发射过预测告警的窗口（(platform_id, tier name) → window_start）。
/// 每窗口每档只发一次（票 01 频控；发送前登记，发送失败不补发——宁漏勿扰）。
static FORECAST_SENT: std::sync::OnceLock<
    std::sync::Mutex<std::collections::HashMap<(u64, String), i64>>,
> = std::sync::OnceLock::new();

fn claim_forecast_window(platform_id: u64, tier: &str, window_start: i64) -> bool {
    let map = FORECAST_SENT.get_or_init(Default::default);
    let Ok(mut g) = map.lock() else { return false };
    match g.get(&(platform_id, tier.to_string())) {
        Some(&ws) if ws == window_start => false,
        _ => {
            g.insert((platform_id, tier.to_string()), window_start);
            true
        }
    }
}

/// 配额耗尽预测（通知体系票 01）：读平台 est_coding_plan，逐档算距耗尽分钟数，
/// ≤ 阈值且本窗口未发过 → 旁路发 quota_exhaust_forecast（频控内建）。
async fn maybe_emit_quota_forecast(db: &Db, platform_id: u64, platform_type: &str) {
    let pid = platform_id;
    let json: String = db
        .platform_write_conn()
        .call(move |conn| -> rusqlite::Result<String> {
            Ok(conn
                .query_row(
                    "SELECT est_coding_plan FROM platform WHERE id = ?1",
                    params![pid as i64],
                    |r| r.get(0),
                )
                .unwrap_or_default())
        })
        .await
        .unwrap_or_default();
    let plan = EstCodingPlan::from_json(&json);
    for t in &plan.tiers {
        if let Some(mins) =
            super::algo::minutes_to_exhaust(t.est_utilization, t.window_start, now())
            && mins <= FORECAST_THRESHOLD_MIN
            && claim_forecast_window(platform_id, &t.name, t.window_start)
        {
            let mut vars = std::collections::HashMap::new();
            vars.insert("platform".to_string(), platform_type.to_string());
            vars.insert("platform_id".to_string(), platform_id.to_string());
            vars.insert("tier".to_string(), t.name.clone());
            vars.insert("minutes".to_string(), format!("{}", mins.round() as i64));
            aidog_notification::semantic::emit(
                &std::sync::Arc::new(db.clone()),
                aidog_ctx::try_ctx(),
                "quota_exhaust_forecast",
                vars,
            )
            .await;
        }
    }
}

// 平台余额币种（真查 `BalanceInfo.currency`）落 setting（scope=BALANCE_CCY_SCOPE，key=平台 id），供余额扣减与显示换算。
// 余额预估链费用统一先算 USD（price_resolve 出口币种），平台余额是 CNY 就乘 `CNY_PER_USD` 再扣。
use aidog_db::currency::BALANCE_CCY_SCOPE;

/// 真查成功后记下余额币种；值未变不写（set_setting 会失效整份 settings 缓存）。
/// shortcut: 仅识别 USD / CNY，其它币种按 USD 直扣（单位不符），出现新币种时在此加汇率。
async fn record_balance_currency(db: &Db, platform_id: u64, currency: &str) {
    let ccy = currency.trim().to_uppercase();
    if ccy.is_empty() {
        return;
    }
    if ccy != "USD" && ccy != "CNY" {
        tracing::warn!(platform_id, currency = %ccy, "unsupported balance currency; balance deducted as USD");
    }
    let key = platform_id.to_string();
    if let Ok(Some(serde_json::Value::String(old))) =
        aidog_db::get_setting(db, BALANCE_CCY_SCOPE, &key).await
        && old == ccy
    {
        return;
    }
    let _ = aidog_db::set_setting(
        db,
        aidog_db::models::SetSettingInput {
            scope: BALANCE_CCY_SCOPE.to_string(),
            key,
            value: serde_json::Value::String(ccy),
        },
    )
    .await;
}

/// USD → 平台余额币种的乘数：CNY ×`CNY_PER_USD`；USD / 其它 → 1。
/// 余额币种未记录（升级后到首次真查前）回落 `fallback_cny`（本次所用价格条目是否 CNY 计价）：
/// 升级前余额按条目原币种直扣，CNY 计价即视作 CNY 余额，精确恢复换算前行为。
/// shortcut: 回落只看模型条目币种（取不到按次费条目币种时视 USD），首次真查后即用真实币种；
/// 要消除窗口期误差得在升级迁移里主动查一次余额币种。
async fn balance_fx(db: &Db, platform_id: u64, fallback_cny: bool) -> f64 {
    match aidog_db::get_setting(db, BALANCE_CCY_SCOPE, &platform_id.to_string()).await {
        Ok(Some(serde_json::Value::String(c))) => {
            if c == "CNY" {
                aidog_db::CNY_PER_USD
            } else {
                1.0
            }
        }
        _ if fallback_cny => aidog_db::CNY_PER_USD,
        _ => 1.0,
    }
}

/// 单次请求后的预估入口（在 proxy 后台 tokio::spawn 中调用）。
/// - 余额平台（非 coding plan）：扣金额。
/// - coding plan 平台：更新 utilization。
/// - 命中校准阈值 → 触发真查覆盖（锁外 await）。
/// - 返回是否实际处理（无任何可扣项且条目非按次计价时跳过，返回 false）。
#[allow(clippy::too_many_arguments)]
pub async fn estimate_after_request(
    db: &Db,
    platform_id: u64,
    platform_type: &str,
    base_url: &str,
    api_key: &str,
    model: &str,
    extra: &str,
    input_tokens: i64,
    output_tokens: i64,
    cache_tokens: i64,
    cache_write_tokens: i64,
    cache_write_1h_tokens: i64,
    is_coding_plan: bool,
    created_at_ms: i64,
    // 按次工具费（USD，tools_cost 已换算；不乘 peak 倍率——官方按次价无峰谷差，见 billing.rs tools_cost 注释）。
    tool_cost_usd: f64,
    // 按次计量次数（rerank：search_units；embedding/chat 路径 0 = 缺次数按 1 次估，同 billing.rs）。
    request_units: i64,
    // 额度窗口执行范围（2026-11-16 拍板，照限频占位先例）：聊天 + 向量化/重排序 true；
    // 搜索转发（tools）false——不因额度窗口计数（次数窗口在转发前按尝试计数，不经此处）。
    count_quota_windows: bool,
) -> bool {
    // 判峰时刻与 calc_est_cost 同源：用请求发起时刻（created_at_ms），不用完成后的 now()
    // —— 跨峰边界请求（17:59 发 18:05 完）此前两套口径对不上。缺时间戳（0）才退 now()。
    let at_ms = if created_at_ms > 0 {
        created_at_ms
    } else {
        now()
    };
    // peak 窗口先算：`is_peak` 决定条目里的 peak 绝对价是否生效（票 T4）。
    // 与 calc_est_cost（proxy/log.rs → billing.rs）同一口径，估算链此前漏乘（既存 bug）。
    let windows = crate::gateway::peak::peak_for(extra, platform_type);
    let is_peak = crate::gateway::peak::is_in_peak_window(&windows, at_ms, model);
    // fallback 价与 billing 同源（PriceSyncSettings）：此前硬传 0.0，无条目模型扣恒 0、
    // 同一请求 est_cost 却按默认价记账，余额与日志两套账（审计发现 7）。
    let sync_settings = crate::gateway::price_sync::get_sync_settings(db).await;
    // resolve_price 单次解析，余额扣减（balance delta）与手动预算 est_cost 复用同一结果
    // （同一 (platform_type, model, input_tokens)，结果等价），避免对余额平台重复解析两次。
    let resolved = aidog_db::resolve_price(
        db,
        platform_type,
        model,
        sync_settings.fallback_input_price,
        sync_settings.fallback_output_price,
        input_tokens,
        at_ms,
        is_peak,
    )
    .await
    .ok();
    // 高峰绝对价已含涨价 → 倍率压成 1.0，否则乘平台 peak 倍率（避免双重计价）。
    let raw_mult = crate::gateway::peak::resolve_multiplier(&windows, at_ms, model);
    let peak_mult = resolved
        .as_ref()
        .map_or(raw_mult, |r| r.multiplier(raw_mult));
    let source_cny = resolved.as_ref().is_some_and(|r| r.source_cny);
    // 条目 `price.unit` 按次/按量计价：费 = `request_fee(request_units)`（与 billing.rs 同口径：
    // request 类缺计数按 1 次/请求；char/second 缺计数 → 0 不扣减，issue 157）。
    let request_fee = resolved
        .as_ref()
        .map_or(0.0, |r| r.request_fee(request_units));
    let resolved_price = resolved.map(|r| r.price);

    // 跳过判定（原在 spawn_estimate 同步段，评审 R1 移入价格解析之后）：上游缺 usage
    // （token 全 0，含 cache_write / cache_write_1h——issue 60：仅有缓存写入的请求此前被
    // 整条跳过）且无按次费 / 按次计量次数时，纯 token 计价条目无任何可扣项 → 跳过
    // （含校准）；按次计价条目 request_unit_price 存在 → 仍按 1 次扣 request_fee，
    // chat 缺 usage 不再漏扣。
    // char/second 缺计数：request_fee=0 → 走跳过（余额/预算路径无 `+unestimable` 标记是
    // 有意为之——该标记只进日志 `price_source`，扣 0 本身已表达不可估算）。
    // 额度窗口平台不跳过（复核③ fail-open 收口，2026-11-17）：配了 enabled 窗口时仍走
    // 记账链（record_usage 按实传用量结算，缺 usage 就是 0，不虚构）；没配窗口的平台
    // 维持跳过（省写入）。
    let quota_window_platform =
        count_quota_windows && crate::gateway::quota_window::has_enabled_windows(extra);
    if !quota_window_platform
        && !(is_coding_plan && platform_type == "qianfan_coding")
        && input_tokens <= 0
        && output_tokens <= 0
        && cache_tokens <= 0
        && cache_write_tokens <= 0
        && cache_write_1h_tokens <= 0
        && tool_cost_usd <= 0.0
        && request_units <= 0
        && request_fee <= 0.0
    {
        return false;
    }

    // 1. 增量预估
    if is_coding_plan {
        // GLM 套餐按官方模型系数、缓存命中量和时段折算积分；其它平台沿用原 token 总量。
        let total = (input_tokens
            + output_tokens
            + cache_tokens
            + cache_write_tokens
            + cache_write_1h_tokens) as f64;
        let usage_units = glm_coding_points(
            platform_type,
            model,
            input_tokens,
            output_tokens,
            cache_tokens,
            cache_write_tokens,
            at_ms,
        )
        .unwrap_or(total);
        let _ =
            apply_coding_plan_delta_at(db, platform_id, platform_type, 1, usage_units, at_ms).await;
        // 通知体系票 01：配额预测（只在 coding plan 平台——按量平台无窗口耗尽语义）。
        maybe_emit_quota_forecast(db, platform_id, platform_type).await;
    } else if resolved_price.is_some() || tool_cost_usd > 0.0 {
        // 按量平台扣金额：token 费（×peak）+ 按次费，USD 合计后一处换算成余额币种。
        let token_usd = resolved_price.as_ref().map_or(0.0, |price| {
            balance_cost(
                input_tokens,
                output_tokens,
                cache_tokens,
                cache_write_tokens,
                cache_write_1h_tokens,
                price.input_cost_per_token,
                price.output_cost_per_token,
                price.cache_read_input_token_cost,
                price.cache_write_input_token_cost,
                price.cache_write_1h_input_token_cost,
            ) * peak_mult
        });
        let cost = (token_usd + tool_cost_usd + request_fee)
            * balance_fx(db, platform_id, source_cny).await;
        let _ = apply_balance_delta(db, platform_id, cost).await;
    }

    // 1b. 手动预算扣减（独立于上游 quota 的并行机制；无 manual_budgets 则 no-op）。
    //     est_cost 走 resolve_price（与按量平台一致，含默认价回退）；token 扣总 token。
    //     额度窗口（extra.quota_windows 执行）同口径复用同一 est_cost / 总 token：
    //     token 窗口计 cache（读+写）在内，金额窗口按 est_cost；次数窗口不经此处。
    {
        // token 总量含 cache_write 两个桶（issue 60：1h 桶此前丢失）
        let total_tokens = (input_tokens
            + output_tokens
            + cache_tokens
            + cache_write_tokens
            + cache_write_1h_tokens) as f64;
        let est_cost = resolved_price
            .as_ref()
            .map(|price| {
                balance_cost(
                    input_tokens,
                    output_tokens,
                    cache_tokens,
                    cache_write_tokens,
                    cache_write_1h_tokens,
                    price.input_cost_per_token,
                    price.output_cost_per_token,
                    price.cache_read_input_token_cost,
                    price.cache_write_input_token_cost,
                    price.cache_write_1h_input_token_cost,
                ) * peak_mult
            })
            .unwrap_or(0.0)
            + tool_cost_usd
            + request_fee;
        let _ = crate::gateway::manual_budget::apply_manual_budgets(
            db,
            platform_id,
            est_cost,
            total_tokens,
            now(),
        )
        .await;
        if count_quota_windows {
            let _ = crate::gateway::quota_window::record_usage(
                db,
                platform_id,
                extra,
                total_tokens,
                est_cost,
                now(),
            )
            .await;
        }
    }

    // 2. 校准判定（短读，锁外 await）
    if let Ok((last_real, count)) = read_estimate_state(db, platform_id).await
        && should_calibrate(now(), last_real, count)
        && claim_calibration_attempt(platform_id, now())
    {
        run_calibration(db, platform_id, base_url, api_key).await;
    }
    true
}

#[cfg(test)]
#[path = "test_db_ops.rs"]
mod test_db_ops;
