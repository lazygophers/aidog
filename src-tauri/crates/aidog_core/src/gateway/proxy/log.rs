use super::*;
use aidog_db::proxy_log_catalog;

/// Read proxy log settings from DB
pub(crate) async fn get_log_settings(db: &Db) -> ProxyLogSettings {
    aidog_db::get_setting(db, "proxy", "logging")
        .await
        .ok()
        .flatten()
        .and_then(|v| serde_json::from_value(v).ok())
        .unwrap_or_default()
}

/// 单 writer 有界队列消息（s1 异步日志）。热路径只构造 + 入队，落库逻辑全在 writer 侧
/// （见 `spawn_log_writer`），snapshot 读-改-写/remove 串行化于同一 consumer，消除竞态。
pub(crate) enum LogMsg {
    /// 渐进式/终态 upsert（原 upsert_log 全部落库逻辑，见 `process_upsert`）。
    /// `log` 是按需携带的副本（只含本节点可能要写库的大字段，见 `scoped_queue_log`）；
    /// 降级时大字段全空 + `log.body_omitted` 置位。`bytes` = 入队时核算的字节数，
    /// writer 出队即归还字节预算（`LOG_QUEUE_BYTE_BUDGET`）。
    Upsert {
        log: Box<ProxyLog>,
        settings: ProxyLogSettings,
        billing_identity: Option<(String, String)>,
        bytes: usize,
    },
    /// CONNECT 隧道一次性终态 INSERT（原 upsert_connect_log，见 `process_connect_log`）。
    /// `blocked_reason`：空串 = 普通盲转行；`MITM_OPAQUE_REASON` = 认证绑定的隧道未能解密
    /// （spec cc-sub-mitm D4：盲转保通 + est_cost=0 + mitm_opaque 标记）。
    Connect {
        id: String,
        group_key: String,
        /// 绑定 group 名（认证命中时）；空串 = 未绑定。
        group_name: String,
        platform_id: u64,
        request_url: String,
        status_code: i32,
        duration_ms: i32,
        blocked_reason: String,
        /// 双向透传字节数（client→upstream / upstream→client）；仅盲转路径统计。
        req_bytes: i64,
        resp_bytes: i64,
    },
    /// 测试用同步屏障：writer 处理到此消息即 ack，供测试在断言前等待此前所有入队消息落库
    /// 完成（FIFO 单 consumer 保证屏障之前的消息必已处理）。生产路径不发送。
    #[cfg(test)]
    Barrier(tokio::sync::oneshot::Sender<()>),
}

impl LogMsg {
    /// 入队时核算的字节数（writer 出队时归还字节预算用）。Connect 是纯元数据定长消息。
    pub(crate) fn queued_bytes(&self) -> usize {
        match self {
            LogMsg::Upsert { bytes, .. } => *bytes,
            LogMsg::Connect { .. } => CONNECT_MSG_BYTES,
            #[cfg(test)]
            LogMsg::Barrier(_) => 0,
        }
    }
}

/// CONNECT 隧道一次性终态消息的固定核算字节数（纯元数据，无 body 列内容）。
const CONNECT_MSG_BYTES: usize = 1024;

/// 终态判定（与 `process_upsert` 内 is_terminal 同判定）：O6 后所有投递一律非阻塞
/// `try_send`（超字节预算先降级为只含元数据），中间态与终态的差别只剩队满时的日志级别。
/// 票 06：终态 = status!=0 且 done 置位（流式 flush / 非流式终态 / 断连兜底），
/// 取代旧 `response_body != "[stream]"` 哨兵（中间态占位写已废）。
fn is_terminal_log(log: &ProxyLog) -> bool {
    log.status_code != 0 && log.done
}

/// 热路径入口：把日志投递进 `ProxyState.log_tx` 有界 mpsc 队列，构造 + 入队后立即返回，
/// 不 `.await` 任何 DB 操作（DB 写全部移入 `spawn_log_writer` 单 writer 串行处理）。
///
/// 背压（O6，spec §3 修法 2/3）：所有消息一律非阻塞 `try_send`，字节预算
/// （`LOG_QUEUE_BYTE_BUDGET`）超限先降级为只含元数据 + `body_omitted` 标记——
/// **代理永远不因写日志变慢**，代价是过载时部分日志只剩元数据（有标记可查，票 06 拍板接受）。
///
/// 携带（O6）：不再整行深拷贝 `ProxyLog` 进队列（200 并发 4776 份 ×0.66 MB 副本同时存活的
/// 内存峰值根因，spec §3 根因 1）——`scoped_queue_log` 按首写位掩码只携带本节点要写库的大字段。
pub(crate) async fn upsert_log(
    state: &Arc<ProxyState>,
    log: &ProxyLog,
    settings: &ProxyLogSettings,
) {
    queue_upsert_log(state, log, settings);
}

pub(crate) async fn queue_upsert_with_billing(
    state: &Arc<ProxyState>,
    log: &ProxyLog,
    settings: &ProxyLogSettings,
    billing_identity: Option<(String, String)>,
) {
    queue_upsert_inner(state, log, settings, billing_identity);
}

/// 同步非阻塞投递核心（O6，spec §3 修法 2）：`try_send` + 字节预算降级，无任何 `.await`，
/// **代理永远不因写日志变慢**。除 `upsert_log` 外，`StreamLogGuard::flush_with` 在 Drop 路径
/// （可能无 tokio runtime 上下文）也直调本函数——旧的「终态阻塞 send + 后台 spawn 等待」
/// 是 200 并发下 4776 份日志副本积压（2.9 GB）的根因（spec §3 根因 3），已整体移除。
///
/// 背压链（按序）：
/// 1. 字节预算超限 → 降级：清空本消息携带的大字段（只留元数据）+ 置 `body_omitted`，
///    该行日志详情页显示「正文已省略」（DB 列，migration 20261001-02；正文列保持空串，
///    不写占位文字——CLAUDE.md「Proxy 日志」段）。
/// 2. 降级后仍 try_send 失败（条数兜底上限满 / channel 关闭）→ 丢弃：中间态 debug、
///    终态 warn（终态丢弃会漏 stats_agg 聚合与 emit，只在字节预算 + 8192 条兜底全部
///    打满的极端持续过载下发生；降级后的元数据消息 ~2 KB，正常消费速率下到不了这里）。
///
/// O6 预算记账 + 非阻塞投递的公共尾部：fetch_add 预占 → try_send → 失败归还预算并回调
/// 各自的丢弃日志（upsert 与 connect 两条路径的 Full/Closed 文案不同，用闭包注入）。
fn try_send_log_msg(
    state: &Arc<ProxyState>,
    msg: LogMsg,
    on_full: impl FnOnce(),
    on_closed: impl FnOnce(),
) {
    let bytes = msg.queued_bytes();
    state
        .log_queue_bytes
        .fetch_add(bytes as u64, std::sync::atomic::Ordering::Relaxed);
    if let Err(e) = state.log_tx.try_send(msg) {
        // 发送失败：这条消息没进队列，归还预占的预算。
        state
            .log_queue_bytes
            .fetch_sub(bytes as u64, std::sync::atomic::Ordering::Relaxed);
        match e {
            tokio::sync::mpsc::error::TrySendError::Full(_) => on_full(),
            tokio::sync::mpsc::error::TrySendError::Closed(_) => on_closed(),
        }
    }
}

fn queue_upsert_inner(
    state: &Arc<ProxyState>,
    log: &ProxyLog,
    settings: &ProxyLogSettings,
    billing_identity: Option<(String, String)>,
) {
    let terminal = is_terminal_log(log);
    let mut msg_log = scoped_queue_log(state, log, settings, terminal);
    let mut bytes = queue_bytes(&msg_log);
    if state
        .log_queue_bytes
        .load(std::sync::atomic::Ordering::Relaxed)
        + bytes as u64
        > LOG_QUEUE_BYTE_BUDGET
    {
        strip_queue_bodies(&mut msg_log);
        msg_log.body_omitted = true;
        bytes = queue_bytes(&msg_log);
        tracing::warn!(
            id = %log.id,
            queued = state.log_queue_bytes.load(std::sync::atomic::Ordering::Relaxed),
            "log queue over byte budget, degraded to metadata-only (bodies omitted)"
        );
    }
    let msg = LogMsg::Upsert {
        log: Box::new(msg_log),
        settings: settings.clone(),
        billing_identity,
        bytes,
    };
    try_send_log_msg(
        state,
        msg,
        || {
            if terminal {
                tracing::warn!(id = %log.id, "log queue full, terminal log dropped (metadata included stats lost)");
            } else {
                tracing::debug!(id = %log.id, "log queue full, non-terminal log dropped (backpressure)");
            }
        },
        || tracing::debug!(id = %log.id, "log writer channel closed, log dropped"),
    );
}

pub(crate) fn queue_upsert_log(state: &Arc<ProxyState>, log: &ProxyLog, settings: &ProxyLogSettings) {
    queue_upsert_inner(state, log, settings, None);
}

/// O6 按需携带（spec §3 修法 1 + 内存根因 1）+ O9 终态携带：构造进队列的 ProxyLog 副本
/// ——**不做整行深拷贝**，只克隆「本节点可能要写库」的大字段，其余大字段置空串（不分配）。
///
/// **O9 携带规则：大字段只在终态（`status_code != 0 || done`，比 is_terminal_log 宽一档，
/// 覆盖路由失败等无 done 的错误行）携带**。中间态消息只带元数据——SQLite UPDATE 物理上
/// 整行重写（未改的大列照样搬运），早写 body 只会让后续每个中间态 UPDATE 都拖上 580 KB+；
/// 延迟到终态后行在终态前是 KB 级，物理大写恰一次（终态 UPDATE 首写全部非空大列，
/// writer 侧 `large_fields_first_write` 的位掩码去重逻辑原样兼容：中间态从未携带 →
/// 掩码恒 0 → 终态全部按首写绑定）。代价：请求进行中日志详情页看不到 body，
/// 终态落库后可见（V2 写放大复测 2026-10-01：4.14 → 待测 MB/请求）。
///
/// 两侧开关（log_user_request / log_upstream_request）关时对应侧不带——writer 侧 from_log
/// 反正会清空，带了白拷。元数据字段（token/cost/url/...）恒携带。
fn scoped_queue_log(
    _state: &Arc<ProxyState>,
    log: &ProxyLog,
    settings: &ProxyLogSettings,
    terminal: bool,
) -> ProxyLog {
    // O9：大字段携带门。比 is_terminal_log 宽一档（status!=0 即带）：无 done 的错误行
    // （路由失败 503 / 拦截 403 等一次性终写）也必须把 request body 落上。
    let carry_bodies = log.status_code != 0 || log.done || terminal;
    let carry_user = settings.log_user_request;
    let carry_up = settings.log_upstream_request;
    // 大字段清单与侧归属派生自 proxy_log_catalog（issue #56 票 02）：请求侧仅在
    // 侧开关开且非空时携带；响应侧 4 列终态强制携带（终态 UPDATE 强制覆盖写，
    // 即使值为空也要写），非终态仅非空携带。
    // issue #326 清单 2：基座只克隆元数据（大字段空串），保留字段再从源行补克隆——
    // 不再做整结构体深拷贝。
    let mut out = proxy_log_catalog::scoped_queue_base(log);
    for (name, side, response_side) in proxy_log_catalog::PROXY_LOG_CATALOG
        .iter()
        .filter_map(|c| c.large.map(|l| (c.name, c.side, l.1)))
    {
        let side_on = match side {
            proxy_log_catalog::Side::User => carry_user,
            proxy_log_catalog::Side::Upstream => carry_up,
            proxy_log_catalog::Side::Meta => false,
        };
        let Some(src) = proxy_log_catalog::proxy_log_raw_field(log, name) else {
            continue;
        };
        let keep = side_on && carry_bodies && ((response_side && terminal) || !src.is_empty());
        if keep
            && let Some(field) = proxy_log_catalog::proxy_log_raw_field_mut(&mut out, name)
        {
            *field = src.clone();
        }
    }
    out
}

/// 降级：清空队列消息携带的全部大字段（元数据保留）。`String::new()` 赋值释放原分配。
fn strip_queue_bodies(log: &mut ProxyLog) {
    for name in proxy_log_catalog::PROXY_LOG_CATALOG
        .iter()
        .filter_map(|c| c.large.map(|_| c.name))
    {
        if let Some(field) = proxy_log_catalog::proxy_log_raw_field_mut(log, name) {
            *field = String::new();
        }
    }
}

/// 队列消息核算字节数（O6 字节预算记账）。ponytail: 固定开销与 attempts 是粗估
/// （预算本就是近似上界，初始 256 MB 按 V3 调），大字段取精确 len。
fn queue_bytes(log: &ProxyLog) -> usize {
    const FIXED: usize = 2048; // 结构体 + 小字段 + channel 槽位摊销
    FIXED
        + log.request_headers.len()
        + log.request_body.len()
        + log.upstream_request_headers.len()
        + log.upstream_request_body.len()
        + log.response_body.len()
        + log.upstream_response_headers.len()
        + log.user_response_headers.len()
        + log.user_response_body.len()
        + log.field_trace.len()
        + log.attempts.len() * 128
}

/// 单 writer 后台任务：串行消费 `rx`，逐条落库。保序（单 consumer FIFO）替代原「caller 串行
/// `.await`」；snapshot 读-改-写 + 终态 remove 全在本任务的处理函数内完成，消除多请求并发
/// diff 同一 id 快照的竞态。`start_proxy` 启动时 spawn，与 `ProxyState` 同生命周期。
///
/// ponytail: 关机 drain 走「等 rx 自然排空」这条设计允许的简化路径——writer 持有自己的
/// `Arc<ProxyState>` 克隆，`proxy_stop` abort 的只是 axum serve 任务，本 writer 不受影响，
/// 继续消费所有已入队消息直至队列见底再空闲等待；仅在整进程被杀（非 graceful）时会连同
/// buffer 中未处理的终态一起丢失（与旧同步实现下"写到一半被杀"的既有风险同级，未劣化）。
/// 如未来需要严格保证 graceful proxy_stop 也不丢日志，可加 oneshot shutdown 信号 + `rx.close()`
/// 显式 drain-then-join，再由 commands_proxy::proxy_stop 触发。
pub(crate) fn spawn_log_writer(
    state: Arc<ProxyState>,
    mut rx: tokio::sync::mpsc::Receiver<LogMsg>,
) -> tokio::task::JoinHandle<()> {
    crate::logging::spawn_traced("log_writer", async move {
        while let Some(msg) = rx.recv().await {
            // 出队即归还字节预算（处理前扣——DB 写慢时不占用预算额度）。
            state.log_queue_bytes.fetch_sub(
                msg.queued_bytes() as u64,
                std::sync::atomic::Ordering::Relaxed,
            );
            match msg {
                LogMsg::Upsert { log, settings, billing_identity, .. } => {
                    process_upsert(&state, &log, &settings, billing_identity.as_ref()).await
                }
                LogMsg::Connect {
                    id,
                    group_key,
                    group_name,
                    platform_id,
                    request_url,
                    status_code,
                    duration_ms,
                    blocked_reason,
                    req_bytes,
                    resp_bytes,
                } => {
                    process_connect_log(
                        &state,
                        id,
                        group_key,
                        group_name,
                        platform_id,
                        request_url,
                        status_code,
                        duration_ms,
                        blocked_reason,
                        req_bytes,
                        resp_bytes,
                    )
                    .await;
                }
                #[cfg(test)]
                LogMsg::Barrier(ack) => {
                    let _ = ack.send(());
                }
            }
        }
        tracing::info!("log writer: channel closed (all senders dropped), exiting");
    })
}

/// 测试专用：等待此前所有已入队消息被 writer 处理完（FIFO 屏障），供断言前同步。
#[cfg(test)]
pub(crate) async fn flush_log_queue(state: &Arc<ProxyState>) {
    let (ack_tx, ack_rx) = tokio::sync::oneshot::channel();
    if state.log_tx.send(LogMsg::Barrier(ack_tx)).await.is_ok() {
        let _ = ack_rx.await;
    }
}

/// 快照里 body_omitted 是否已置位（无快照 = 首节点，恒 false）。
fn prev_sticky_body_omitted(state: &Arc<ProxyState>, id: &str) -> bool {
    state
        .log_snapshots
        .get(id)
        .is_some_and(|r| r.body_omitted != 0)
}

/// upsert 落库主逻辑（原 upsert_log 函数体，现只在 `spawn_log_writer` 内单 writer 串行调用）。
/// 语义不变：Respects ProxyLogSettings: 元数据恒落库（无总开关，2026-10-22 移除 enabled）；
/// if user/upstream recording disabled, clears those fields before writing.
pub(crate) async fn process_upsert(
    state: &Arc<ProxyState>,
    log: &ProxyLog,
    settings: &ProxyLogSettings,
    billing_identity: Option<&(String, String)>,
) {
    // ── 聚合统计写入（解耦于原始信息开关）──
    // 仅终态请求计入
    // （status!=0 且 done 置位，与下方 is_terminal 同判定，避免中间节点重复计）。
    // est_cost：log 已带则用；否则就地走 calc_est_cost 回退链。
    // 失败非致命：warn 不中断请求。eff_pid 回溯在 upsert_stats_agg 的 SQL 内做。
    //
    // 去重：upsert_log 在单个请求生命周期内被多次调用（insert + 多次 update + 流式 flush），
    // 终态后每次调用 gate 仍为真。HashSet::insert 返回 false 表示该 id 已聚合过 → 跳过，
    // 保证每请求只 +1 一次（id 在 remove_log_snapshot 清理，见下）。
    // count_tokens 子端点（/v1/messages/count_tokens）是纯计数调用、不发生推理，不该计入
    // stats_agg 聚合/总统计（否则 Stats 页/托盘成本虚高，实测占全库 17.6%）。
    // proxy_log 单行照旧保留 input_tokens + est_cost（供单行审计可见），仅聚合路径跳过。
    // 识别复用 request_url 判定，避免加列迁移；与 is_count_tokens_endpoint 同款尾段匹配。
    let is_count_tokens = is_count_tokens_endpoint(&log.request_url);
    let first_agg =
        log.status_code != 0 && log.done && !is_count_tokens && agg_mark_first(state, &log.id);

    // est_cost 统一计算（两分支复用，避免重复 get_platform + calc_est_cost 调用）。
    // 结果存局部变量，first_agg 分支用值，日志写入分支用 Option（后续覆盖）。
    //
    // ponytail: 仅在终态（status_code != 0）计算 cost。upsert_log 单请求生命周期被调 40+ 次
    // （见 mod.rs 注释），中间态（status=0 / 流式聚合中）每次重复 get_platform + calc_est_cost
    // 是 CPU/DB 浪费 —— 中间态的 est_cost 列写入会被后续 upsert 覆盖，最终值由终态 upsert 决定；
    // first_agg 也仅在 status_code != 0 时触发，二者天然对齐。无终态 upsert 的请求（被 abort）
    // 由 RequestLogGuard Drop 兜底写 status=499，仍会命中此分支计算。统计正确性不变。
    let has_usage = log.input_tokens > 0 || log.output_tokens > 0 || !log.tool_call_counts.is_empty();
    // 请求私有计价身份（issue #277）：插件上游 2xx 但转换失败改写 502 时，上游已实际计费，
    // 带身份的终态不再受 status==200 门控；身份由 finish_nonstream 从路由快照钉死传入，
    // 查价不再回读 DB 平台类型（并发改动漂移防护）。
    let may_have_plugin_fee = billing_identity.is_some() || (log.done && log.status_code == 200 && !log.is_stream && log.fee_state.is_some());
    let est_cost_value = if log.est_cost == 0.0
        && (has_usage || may_have_plugin_fee)
        && log.status_code != 0
    {
        let model_name = if log.actual_model.is_empty() {
            log.model.clone()
        } else {
            log.actual_model.clone()
        };
        let platform = aidog_db::get_platform(&state.db, log.platform_id)
            .await
            .ok()
            .flatten();
        // 插件平台（issue #267）：platform_type 落 Unknown 但原始 code 已计价注册，
        // 查价用原始插件 code，不得以 wire（"unknown"）取代——否则恒 0 / fallback。
        let platform_type = if let Some((code, _)) = billing_identity {
            code.clone()
        } else {
            match platform.as_ref().map(|p| &p.platform_type) {
                Some(t) if !matches!(t, Protocol::Unknown) => t.wire_str(),
                Some(_) => raw_plugin_type(&state.db, log.platform_id).await.unwrap_or_default(),
                None => String::new(),
            }
        };
        let plugin_fee = billing_identity.is_some() || (may_have_plugin_fee && !platform_type.is_empty()
            && platform.as_ref().is_some_and(|platform| platform.platform_type == Protocol::Unknown));
        let model_name = if let Some((_, model)) = billing_identity {
            model.clone()
        } else if plugin_fee {
            log.attempts.last().and_then(|attempt| attempt.model.as_deref())
                .filter(|model| !model.is_empty()).unwrap_or(&model_name).to_string()
        } else {
            model_name
        };
        if !has_usage && !plugin_fee {
            None
        } else {
            Some(crate::gateway::billing::calc_est_cost(
                &state.db,
                &model_name,
                &platform_type,
                platform.as_ref().map_or("", |p| p.extra.as_str()),
                log.input_tokens,
                log.output_tokens,
                log.cache_tokens,
                log.cache_write_tokens,
                log.cache_write_1h_tokens,
                log.platform_id as i64,
                log.created_at,
                // 票 16 B2/B3：按次计数经内存 ProxyLog 透传（不落列），计价并加进 est_cost。
                &log.tool_call_counts,
            )
            .await)
        }
    } else {
        None
    };

    if first_agg {
        let cost = est_cost_value.unwrap_or(log.est_cost);
        let agg_input = aidog_stats::StatsAggInput {
            created_at: log.created_at,
            model: if log.actual_model.is_empty() {
                log.model.clone()
            } else {
                log.actual_model.clone()
            },
            group_key: log.group_key.clone(),
            platform_id: log.platform_id as i64,
            client: log.client.clone(),
            req_model: log.model.clone(),
            request_class: log.request_class.clone(),
            status_code: log.status_code,
            input_tokens: log.input_tokens as i64,
            output_tokens: log.output_tokens as i64,
            cache_tokens: log.cache_tokens as i64,
            est_cost: cost,
            duration_ms: log.duration_ms as i64,
        };
        if let Err(e) = aidog_stats::upsert_stats_agg(&state.db, agg_input).await {
            tracing::warn!(error = %e, "stats_agg upsert failed (non-fatal)");
        }

        // (A) 最终日志汇总条：每请求仅一条（复用 agg_mark_first 的一次性 gate，绝不重复）。
        // request_id = proxy_log.id（完整 32-hex，可串回 proxy_log / req span 的 request_id 字段）。
        // 同时作为 notification 渲染上下文的 vars 口径来源（request_id 唯一 key + status + tokens + cost）。
        tracing::info!(
            target: "final",
            request_id = %log.id,
            status = log.status_code,
            input_tokens = log.input_tokens,
            output_tokens = log.output_tokens,
            cache_tokens = log.cache_tokens,
            est_cost = cost,
            duration_ms = log.duration_ms,
            "request final"
        );
        // 票 07：生图费用状态可见标记（known 不标；estimated / unknown / incomplete 各一条，
        // `+unestimable` 先例——只进日志，不落列、不改落库列集）。
        if let Some(state) = log.fee_state.as_deref().filter(|s| *s != "known") {
            tracing::info!(
                target: "final",
                request_id = %log.id,
                fee_state = state,
                est_cost = cost,
                "image fee state marker"
            );
        }
    }

    // 按 settings 就地脱敏构造入库列快照（仅克隆受影响 String 字段，不再 clone 整 ProxyLog 结构）。
    let strip_user = !settings.log_user_request;
    let strip_upstream = !settings.log_upstream_request;
    let mut cols = aidog_logs::ProxyLogColumns::from_log(log, strip_user, strip_upstream);

    // est_cost 复用上方计算结果（避免重复 get_platform + calc_est_cost）。
    if let Some(cost) = est_cost_value {
        cols.est_cost = cost;
    }

    let id = cols.id.clone();
    let platform_id = log.platform_id;
    // 终态判定：有真实 HTTP 状态(status!=0) 且 done 置位（票 06：显式终态列，
    // 取代旧 `response_body != "[stream]"` 哨兵例外——哨兵删除后无此特例）。
    // 覆盖流式请求在 flush 前就出错(如 502)的分支，避免快照泄漏。
    let is_terminal = cols.status_code != 0 && cols.done != 0;

    // 「正文已省略」单调 sticky：快照里已置位（更早节点降级过）则本节点也置位——
    // changed_since 据此把 1 写回 DB，不随后续未降级节点回落（宁可多报，见列 doc）。
    if prev_sticky_body_omitted(state, &id) {
        cols.body_omitted = 1;
    }

    // 取上一快照决定 INSERT(首节点) 还是 部分列 UPDATE(后续节点)。
    // DashMap 分片 get 返回 Ref（持读锁），.map(|r| r.clone()) 释锁后返回克隆，避免持锁跨 await。
    let prev = state.log_snapshots.get(&id).map(|r| r.clone());
    let write_ok = match prev {
        None => {
            // 首节点：建行。成功后存快照供后续 diff。
            let ok = aidog_logs::insert_proxy_log_columns(&state.db, cols.clone())
                .await
                .is_ok();
            if ok {
                // OOM 止血：快照表只留 meta（清空 body/headers 大字段），N 并发不累积大 String。
                // 首写位掩码（O1）：INSERT 绑定全部列，非空大字段视作已写，空字段留待首写。
                let mask = cols.nonempty_raw_mask();
                let mut snap = cols.into_snapshot_meta();
                snap.raw_written_mask = mask;
                state.log_snapshots.insert(id.clone(), snap);
            }
            ok
        }
        Some(prev) => {
            // 后续节点：仅 UPDATE 变化列 + 未写过的大字段（O1 正文只写首尾）；成功后刷新快照。
            match aidog_logs::update_proxy_log_columns(&state.db, cols.clone(), &prev).await {
                Ok(mask) => {
                    let mut snap = cols.into_snapshot_meta();
                    snap.raw_written_mask = mask;
                    state.log_snapshots.insert(id.clone(), snap);
                    true
                }
                Err(_) => false,
            }
        }
    };

    // 终态写完移除快照，防 in-flight map 无限增长（流式占位写除外，由 guard 显式移除）。
    if is_terminal {
        remove_log_snapshot(state, &id);
    }

    // ponytail: emit 节流 —— 仅终态触发前端 + 托盘事件，中间态 upsert（占位写 / 无 status 的
    // 流式中间 chunk）静默写库。upsert_log 单请求生命周期被调用 40+ 次（见 mod.rs 注释），
    // emit 从 40+ 次/请求 降到 1-2 次/请求（终态后少数重复调用）。前端 listener 各自 debounce
    // 兜底，丢失中间态刷新对 UI 无感（用户关心的是请求结束后的累计值）。
    if write_ok && is_terminal {
        let final_cost = est_cost_value.unwrap_or(log.est_cost);
        emit_log_events(state, platform_id, final_cost, Some(log));
    }
}

/// 终态写入成功后统一触发前端 + 托盘刷新事件（`process_upsert` 终态分支与
/// `process_connect_log` CONNECT 一次性终态共用同一 idiom——CONNECT 本身就是单次终态写入，
/// 天然满足与上方相同的 gate 语义；消费侧 `app_setup.rs` 对 `"tray-refresh"` 事件统一做
/// 200ms trailing debounce，对所有来源一视同仁，此处不重复造节流机制，只负责发出事件）。
///
/// 实测数据（s4 proxy-hotpath-buffers，一次性临时计数埋点跑 mock 流后已移除，非估算）：
/// 模拟单请求生命周期 40 次 `upsert_log`（1 insert + 38 流式中间 chunk + 1 终态）+ 5 次
/// CONNECT 隧道完成，共 45 次落库路径调用，仅本函数被触发 6 次（1 终态 upsert + 5 connect）
/// ——emit/托盘重建频次降至请求量的 6/45 ≈ 13.3%（降幅 86.7%）。`is_terminal_log` 的 gate
/// 语义见下方 `emit_gate_pass_rate_across_request_lifecycle` 测试（用真实 `is_terminal_log`
/// 判定逐条计数，避免跨测试共享 static 计数器在默认并行 `cargo test` 下的 flaky 风险）。
fn emit_log_events(
    _state: &Arc<ProxyState>,
    platform_id: u64,
    final_cost: f64,
    log: Option<&ProxyLog>,
) {
    aidog_ctx::emit("proxy-log-updated", platform_id.into());
    aidog_ctx::emit_unit("tray-refresh");
    // 会话级终态事件（统一 WS 通道 `sessions` topic，/api/events SSE 同广播源可见）。
    // session_key 为空的行（CONNECT 隧道 / 未派生会话）不发。与上面两个事件同一处调用，
    // 频次口径不变（每终态请求 1-2 次），broadcast send 非阻塞，不改热路径时序。
    if let Some(payload) = log.and_then(|l| session_event_payload(l, final_cost)) {
        aidog_ctx::emit("sessions", payload);
    }
}

/// `sessions` topic 事件载荷：`None` = session_key 为空（CONNECT / 未派生会话），不发。
fn session_event_payload(l: &ProxyLog, final_cost: f64) -> Option<serde_json::Value> {
    (!l.session_key.is_empty()).then(|| {
        serde_json::json!({
            "session_key": l.session_key,
            "group_key": l.group_key,
            "client": l.client,
            "session_id": l.session_id,
            "input_tokens": l.input_tokens,
            "output_tokens": l.output_tokens,
            "cache_tokens": l.cache_tokens,
            "est_cost": final_cost,
            "ts": l.created_at,
            "request_id": l.id,
        })
    })
}

#[cfg(test)]
mod test_sessions_emit {
    use super::*;

    #[test]
    fn sessions_payload_skips_empty_session_key() {
        let mut l = ProxyLog { session_key: String::new(), ..Default::default() };
        assert!(session_event_payload(&l, 0.0).is_none(), "空 session_key 不发事件");
        l.session_key = "sess-1".into();
        l.group_key = "g".into();
        l.client = "claude_code".into();
        l.session_id = "sid-9".into();
        l.input_tokens = 10;
        l.output_tokens = 20;
        l.cache_tokens = 30;
        l.created_at = 1234;
        let v = session_event_payload(&l, 1.5).expect("有 session_key 应发事件");
        assert_eq!(v["session_key"], "sess-1");
        assert_eq!(v["group_key"], "g");
        assert_eq!(v["client"], "claude_code");
        assert_eq!(v["session_id"], "sid-9");
        assert_eq!(v["input_tokens"], 10);
        assert_eq!(v["output_tokens"], 20);
        assert_eq!(v["cache_tokens"], 30);
        assert_eq!(v["est_cost"], 1.5);
        assert_eq!(v["ts"], 1234);
    }
}

/// 移除某请求 id 的列快照（终态写入后调用，防止 in-flight 快照 map 无限增长）。
/// 流式 guard 终态 flush / 非流式终态返回前调用。重复调用安全（不存在即 no-op）。
/// 注意：不在此清 agg_done——终态 upsert_log 会被反复调用（remove 后下次 prev=None 又走终态），
/// 在此清会破坏去重；agg_done 自带 FIFO 容量上限，无需按请求清理。
pub(crate) fn remove_log_snapshot(state: &Arc<ProxyState>, id: &str) {
    state.log_snapshots.remove(id);
}

/// 观察模式命中的审计标记（`proxy_log.blocked_reason` 的固定机读值，票 04）。
/// 与真实拦截区分：真拦截的 reason 是规则描述/`matched middleware rule`，本值恒为 `observe`。
/// 日志页「观察模式命中」筛选按此值等值匹配（`ProxyLogFilter::observed`）。
pub(crate) const OBSERVE_REASON: &str = "observe";

/// 中间件观察模式命中：只标审计列，**不改状态码、不改 est_cost**（请求照常转发照常计费）。
/// 多个挂载点（group 层 / platform 层）先后命中时追加，不覆盖。
pub(crate) fn record_observed(log: &mut ProxyLog, blocked_by: String) {
    tracing::info!(blocked_by = %blocked_by, "middleware inbound: observe-mode hit, request continues");
    if log.blocked_by.is_empty() {
        log.blocked_by = blocked_by;
    } else {
        log.blocked_by = format!("{}; {}", log.blocked_by, blocked_by);
    }
    log.blocked_reason = OBSERVE_REASON.to_string();
}

/// 中间件入站拦截：写审计日志（blocked_by/blocked_reason，不计费）并立即返回 403。
/// 参照现有 parse 错误返回模式；body 为结构化 JSON，便于客户端识别拦截。
#[allow(clippy::too_many_arguments)]
pub(crate) async fn block_inbound(
    state: &Arc<ProxyState>,
    mut log: ProxyLog,
    log_settings: &ProxyLogSettings,
    lang: Lang,
    blocked_by: String,
    blocked_reason: String,
    start: std::time::Instant,
) -> Response {
    let body = serde_json::json!({
        "error": {
            "type": "middleware_blocked",
            "message": i18n::t(lang, ErrorKey::MiddlewareBlocked),
            "blocked_by": blocked_by,
            "blocked_reason": blocked_reason,
        }
    })
    .to_string();
    tracing::warn!(blocked_by = %blocked_by, reason = %blocked_reason, "middleware inbound: request blocked (403)");
    log.status_code = 403;
    log.done = true;
    log.blocked_by = blocked_by;
    log.blocked_reason = blocked_reason;
    log.response_body = body.clone();
    log.user_response_body = body.clone();
    log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
    log.duration_ms = start.elapsed().as_millis() as i32;
    // est_cost 保持 0（不计费）；不调用 spawn_estimate。
    upsert_log(state, &log, log_settings).await;
    let mut r = (
        StatusCode::FORBIDDEN,
        [(axum::http::header::CONTENT_TYPE, "application/json")],
        body,
    )
        .into_response();
    inject_trace_header(&mut r);
    r
}

/// 隐私脱敏 fail-closed 拦截（票 02）：503 + `blocked_reason='privacy_scrub_unavailable'`，
/// 落 proxy_log（est_cost=0 不计费，不 spawn_estimate），不转发。仿 block_inbound 形状。
pub(crate) async fn block_privacy_fail_closed(
    state: &Arc<ProxyState>,
    mut log: ProxyLog,
    log_settings: &ProxyLogSettings,
    lang: Lang,
    start: std::time::Instant,
) -> Response {
    let blocked_reason = "privacy_scrub_unavailable".to_string();
    let body = serde_json::json!({
        "error": {
            "type": "privacy_scrub_unavailable",
            "message": i18n::t(lang, ErrorKey::MiddlewareBlocked),
        }
    })
    .to_string();
    tracing::warn!(reason = %blocked_reason, "privacy scrub fail-closed: request blocked (503)");
    log.status_code = 503;
    log.done = true;
    log.blocked_by = "router".to_string();
    log.blocked_reason = blocked_reason;
    log.response_body = body.clone();
    log.user_response_body = body.clone();
    log.user_response_headers = r#"{"content-type":"application/json"}"#.to_string();
    log.duration_ms = start.elapsed().as_millis() as i32;
    upsert_log(state, &log, log_settings).await;
    let mut r = (
        StatusCode::SERVICE_UNAVAILABLE,
        [(axum::http::header::CONTENT_TYPE, "application/json")],
        body,
    )
        .into_response();
    inject_trace_header(&mut r);
    r
}

/// 插件平台原始 code（issue #267）：platform_type 枚举外的 DB 原值，查价身份用。
async fn raw_plugin_type(db: &Db, id: u64) -> Option<String> {
    aidog_db::platform_raw_type(db, id)
        .await
        .ok()
        .flatten()
        .map(aidog_db::decode_platform_type)
}

/// 聊天内 `server_tool_use` 按次费（USD）：与 calc_est_cost 同走 `tools_cost`，供余额扣减。
pub(crate) fn chat_tool_cost_usd(platform_type: &Protocol, counts: &[(String, i64)]) -> f64 {
    if counts.is_empty() {
        return 0.0;
    }
    let refs: Vec<(&str, i64)> = counts.iter().map(|(k, n)| (k.as_str(), *n)).collect();
    crate::gateway::billing::tools_cost(
        crate::gateway::billing::default_tools_pricing(&platform_type.wire_str()).as_ref(),
        &refs,
    )
}

/// 在后台 tokio::spawn 中执行请求驱动的 quota 预估（不阻塞响应）。
/// 余额平台扣金额 / coding plan 平台更新利用率，并按阈值触发真查校准。
/// platform_type 传入 serde rename 裸名（如 "deepseek"），供 resolve_price 查 pricing key。
#[allow(clippy::too_many_arguments)]
pub(crate) fn spawn_estimate(
    state: &Arc<ProxyState>,
    platform_id: u64,
    platform_type: &Protocol,
    quota_base_url: String,
    api_key: String,
    model: String,
    extra: String,
    input_tokens: i32,
    output_tokens: i32,
    cache_tokens: i32,
    cache_write_tokens: i32,
    cache_write_1h_tokens: i32,
    is_coding_plan: bool,
    created_at_ms: i64,
    tool_cost_usd: f64,
    // 按次计量次数（rerank：search_units；embedding/chat 路径 0）。> 0 时纯按次请求不被跳过。
    request_units: i64,
    // 额度窗口执行范围（2026-11-16 拍板）：聊天 + aux true；搜索转发 tools false（豁免）。
    count_quota_windows: bool,
    // 请求私有计价身份（issue #277）：Some((插件原始 code, 路由模型)) = 用请求钉死的身份查价，
    // 不回读 DB；None = 旧路径（插件平台回读 raw_plugin_type）。
    billing_identity: Option<(String, String)>,
    span: tracing::Span,
) {
    // 跳过判定在 estimate_after_request 内部、价格解析之后（评审 R1）：纯 token 计价
    // 条目上游缺 usage（token 全 0）→ 不扣不刷托盘；按次计价条目 token 全 0 仍按 1 次
    // 扣 request_fee，chat 不漏扣。同步段无法拿价格解析，不再提前 return。
    let is_plugin = matches!(platform_type, Protocol::Unknown) || billing_identity.is_some();
    let ptype_default = platform_type.wire_str();
    let db = state.db.clone();
    tokio::spawn(
        async move {
            // 插件平台（issue #267）：余额扣减查价同样用原始插件 code，不以 wire 取代；
            // 请求私有身份（issue #277）优先于 DB 回读（转换失败 502 / 并发改动漂移防护）。
            let ptype = if let Some((code, _)) = &billing_identity {
                code.clone()
            } else if is_plugin {
                raw_plugin_type(&db, platform_id)
                    .await
                    .unwrap_or(ptype_default)
            } else {
                ptype_default
            };
            let model = billing_identity
                .and_then(|(_, model)| (!model.is_empty()).then_some(model))
                .unwrap_or(model);
            let processed = super::estimate::estimate_after_request(
                &db,
                platform_id,
                &ptype,
                &quota_base_url,
                &api_key,
                &model,
                &extra,
                input_tokens as i64,
                output_tokens as i64,
                cache_tokens as i64,
                cache_write_tokens as i64,
                cache_write_1h_tokens as i64,
                is_coding_plan,
                created_at_ms,
                tool_cost_usd,
                request_units,
                count_quota_windows,
            )
            .await;
            // 预估更新后通知主线程刷新托盘（emit 事件，避免后台线程直接操作 tray）
            if processed {
                aidog_ctx::emit_unit("tray-refresh");
            }
        }
        .instrument(span),
    );
}

/// 上游响应头里的速率限制余量落库（后台，不阻塞响应）。
/// 与 [`spawn_estimate`] 分开：那边无 token 就跳过，而速率限制头在 429 / 失败响应上
/// 恰恰最有价值，不能跟着一起跳过。认不出任何厂商的头 → 不写库（不把「没有」记成 0）。
pub(crate) fn spawn_rate_limit(
    state: &Arc<ProxyState>,
    platform_id: u64,
    headers: &axum::http::HeaderMap,
    span: tracing::Span,
) {
    let rl = super::estimate::parse_rate_limit(headers, aidog_db::now());
    // 订阅窗口用量（anthropic-ratelimit-unified-*）：同走后台写，更新卡片读的 est_coding_plan。
    let unified = super::estimate::parse_unified_tiers(headers);
    if rl.is_none() && unified.is_empty() {
        return;
    }
    let db = state.db.clone();
    tokio::spawn(
        async move {
            if let Some(rl) = rl {
                super::estimate::write_rate_limit(&db, platform_id, &rl).await;
            }
            super::estimate::write_unified_tiers(&db, platform_id, &unified, aidog_db::now()).await;
        }
        .instrument(span),
    );
}

/// 盲转不透明标记（spec cc-sub-mitm D4）：CONNECT 认证绑定了 group 但隧道未能解密
/// （白名单未命中 / MITM 降级 / CA 未启用），字节盲转保通。proxy_log 落
// mitm_opaque 常量真值源在 aidog_logs（读侧 count_mitm_opaque 同值共用），此处重导出。
pub(crate) use aidog_logs::MITM_OPAQUE_REASON;

/// P1 CONNECT 隧道元数据写入：独立路径，**不走 upsert_log**。
///
/// 原因：upsert_log 会触发 `upsert_stats_agg`（污染今日统计 — 隧道不计费，token=0）+
/// calc_est_cost（0 token 无意义）+ log_snapshots 渐进式 diff（隧道一次性终态，无中间节点）。
/// 本函数直接构造 `ProxyLogColumns`（全空 body / 0 token / 0 cost）→ insert_proxy_log_columns
/// 落一行（元数据恒记录，无总开关）。
///
/// 热路径入口：一次性终态入队（同 upsert_log 终态分支——队满阻塞等待腾位，不丢），不 `.await`
/// 落库；实际 INSERT 移入 `process_connect_log`（`spawn_log_writer` 单 writer 串行执行）。
/// ponytail: 8 参数是隧道一次性终态上下文（同 spawn_blind_relay 先例），allow too_many_arguments。
#[allow(clippy::too_many_arguments)]
/// CONNECT 隧道的 proxy_log 记账上下文：request_id / platform_id / conn_group_key /
/// start + blocked_reason（空串 = 普通盲转行；`MITM_OPAQUE_REASON` =
/// 认证绑定但未解密的盲转行），spawn_blind_relay → blind_relay_after_connect →
/// handle_mitm → upsert_connect_log 一路同传（替代六层散参）。
#[derive(Clone)]
pub(crate) struct ConnectLogCtx {
    pub(crate) request_id: String,
    pub(crate) platform_id: u64,
    pub(crate) conn_group_key: String,
    pub(crate) start: std::time::Instant,
    /// 与 proxy_log.blocked_reason 列同名同义。
    pub(crate) blocked_reason: &'static str,
    /// 绑定 group 名（认证命中时）；空串 = 未绑定。mitm_log 观测行消费。
    pub(crate) group_name: String,
    /// 双向透传字节数（bridge_bidir 落终态时回填）。
    pub(crate) req_bytes: i64,
    pub(crate) resp_bytes: i64,
}

impl ConnectLogCtx {
    /// 终态无字节盲转发生（TCP 失败 / TLS 握手失败 / 隧道未建立即断）→ 不标 mitm_opaque。
    pub(crate) fn no_opaque(&self) -> Self {
        Self {
            blocked_reason: "",
            ..self.clone()
        }
    }

    /// 写一行 CONNECT 终态（200 = 隧道建立成功 / 502 = 上游失败 / 499 = upgrade 断）。
    pub(crate) async fn log_terminal(
        &self,
        state: &Arc<ProxyState>,
        request_url: String,
        status_code: i32,
    ) {
        upsert_connect_log(
            state,
            self,
            request_url,
            status_code,
            self.start.elapsed().as_millis() as i32,
        )
        .await;
    }
}

pub(crate) async fn upsert_connect_log(
    state: &Arc<ProxyState>,
    ctx: &ConnectLogCtx,
    request_url: String,
    status_code: i32,
    duration_ms: i32,
) {
    let msg = LogMsg::Connect {
        id: ctx.request_id.clone(),
        group_key: ctx.conn_group_key.clone(),
        group_name: ctx.group_name.clone(),
        platform_id: ctx.platform_id,
        request_url,
        status_code,
        duration_ms,
        blocked_reason: ctx.blocked_reason.to_string(),
        req_bytes: ctx.req_bytes,
        resp_bytes: ctx.resp_bytes,
    };
    // O6 非阻塞投递：Connect 消息本就只含元数据（无 body 列内容，无可降级项），队满即丢 + warn
    //（同 upsert_log 背压链第 2 档；正常消费速率下到不了这里）。
    try_send_log_msg(
        state,
        msg,
        || tracing::warn!(id = %ctx.request_id, "log queue full, connect log dropped"),
        || tracing::warn!(id = %ctx.request_id, "log writer channel closed, connect log dropped"),
    );
}

/// connect log 落库主逻辑（原 upsert_connect_log 函数体，现只在 writer 内单 writer 串行调用）。
///
/// 字段语义（PRD 锁）:
/// - `source_protocol`/`target_protocol` = `"http-connect"`（Logs 页区分隧道请求）
/// - `platform_id` = host 命中平台 else 0；=0（非 AI 隧道）不写 proxy_log，只写 mitm_log
/// - `request_url` = CONNECT target（`host:port`）
/// - `status_code` = 200（隧道建立成功）/ 502（上游连不上）/ 499（客户端断）
/// - tokens/cost = 0（P1 不解析 body）
/// - `blocked_reason` = `MITM_OPAQUE_REASON`（认证绑定 + 盲转未解密）或空串（普通盲转）
#[allow(clippy::too_many_arguments)]
async fn process_connect_log(
    state: &Arc<ProxyState>,
    id: String,
    group_key: String,
    group_name: String,
    platform_id: u64,
    request_url: String,
    status_code: i32,
    duration_ms: i32,
    blocked_reason: String,
    req_bytes: i64,
    resp_bytes: i64,
) {
    let now = aidog_db::now();
    // 是否认证绑定的盲转（mitm_opaque）——cols move 掉 blocked_reason 前先取。
    let is_opaque = blocked_reason == aidog_logs::MITM_OPAQUE_REASON;
    // 传过字节的隧道（含非认证盲转）都要有观测行；早断（TCP/TLS 失败，0 字节）维持原行为。
    let want_mitm_row = is_opaque || req_bytes + resp_bytes > 0;
    // ponytail: host 从 request_url（"host:port"）剥端口，IPv6 字面量不处理——CONNECT 目标
    // 几乎恒为域名/IPv4，真出现时 host 记原样可用。先取（下面 cols move 掉 request_url）。
    let host = if want_mitm_row {
        request_url
            .rsplit_once(':')
            .map(|(h, _)| h)
            .unwrap_or(&request_url)
            .to_string()
    } else {
        String::new()
    };
    let cols = aidog_logs::ProxyLogColumns {
        id,
        group_key,
        model: String::new(),
        actual_model: String::new(),
        source_protocol: "http-connect".to_string(),
        target_protocol: "http-connect".to_string(),
        platform_id: platform_id as i64,
        request_headers: String::new(),
        request_body: String::new(),
        upstream_request_headers: String::new(),
        upstream_request_body: String::new(),
        response_body: String::new(),
        request_url,
        upstream_request_url: String::new(),
        upstream_response_headers: String::new(),
        upstream_status_code: 0,
        routing: String::new(),
        client: String::new(),
        user_agent: String::new(),
        user_response_headers: String::new(),
        user_response_body: String::new(),
        status_code,
        duration_ms,
        input_tokens: 0,
        output_tokens: 0,
        cache_tokens: 0,
        cache_write_1h_tokens: 0,
        cache_write_tokens: 0,
        est_cost: 0.0,
        is_stream: 0,
        attempts: String::new(),
        retry_count: 0,
        blocked_by: String::new(),
        blocked_reason,
        created_at: now,
        updated_at: now,
        deleted_at: 0,
        done: 1,
        // CONNECT 隧道日志不经出站 body 构造 seam，无字段留痕（票 10）。
        field_trace: String::new(),
        // 一次性终态 INSERT，无后续节点，位掩码无消费方（O1）。
        raw_written_mask: 0,
        // CONNECT 隧道不携带 body 列内容，无降级一说（O6）。
        body_omitted: 0,
        // CONNECT 隧道无会话归组（无 JSON body 可派生）。
        session_key: String::new(),
        request_class: String::new(),
        agent_type: String::new(),
        prompt_id: String::new(),
        session_id: String::new(),
        agent_id: String::new(),
        parent_agent_id: String::new(),
        compaction: String::new(),
        context_compacted: String::new(),
        prev_tool_durations: String::new(),
        // CONNECT 隧道非生图路径，无费用状态。
        fee_state: String::new(),
        up_bytes: req_bytes,
        down_bytes: resp_bytes,
    };
    // 只有 AI 隧道（host 命中平台）进代理日志；非 AI 隧道只留 mitm_log 观测行。
    if platform_id != 0
        && let Err(e) = aidog_logs::insert_proxy_log_columns(&state.db, cols).await
    {
        tracing::warn!(error = %e, "connect log insert failed (non-fatal)");
        return;
    }
    // 传过字节的隧道补一行 mitm_log 观测行（decrypted=false / body 恒空），
    // MITM 观测页才能看到全部走代理的请求；0 字节早断（502/499）不产生行（opaque 仍保留原行为）。
    if want_mitm_row {
        let row = aidog_logs::MitmLogInsert {
            group_name,
            host,
            path: String::new(),
            status_code,
            req_bytes,
            resp_bytes,
            decrypted: false,
            request_body: String::new(),
            response_body: String::new(),
            created_at: now,
        };
        if let Err(e) = aidog_logs::insert_mitm_log(&state.db, row).await {
            tracing::warn!(error = %e, "mitm opaque mitm_log insert failed (non-fatal)");
        }
    }
    // 通知前端 Platforms/Stats 刷新（platform_id 可能为 0，前端按需处理）。CONNECT 一次性终态
    // 写入，复用与 `process_upsert` 终态分支相同的 emit idiom（s4 proxy-hotpath-buffers）。
    // CONNECT 隧道无会话上下文：log=None，不发 sessions 事件。
    emit_log_events(state, platform_id, 0.0, None);
}

/// 入站请求派生会话归组键（magpie 票 08 / spec D4）。规则：
/// ① anthropic `metadata.user_id` 内 `session_<uuid>`（Claude Code 形如
///    `user_<x>_account__session_<uuid>`）→ 取 session UUID；
/// ② openai 系启发式：body `session_id` / body `metadata.session_id`；
/// ③ header `x-session-id`。
/// 取不到 = 空串（不参与聚合）。字符串值统一截 256 字符上限，防畸形超长值撑大行。
pub fn derive_session_key(
    req_body: Option<&serde_json::Value>,
    headers: &axum::http::HeaderMap,
) -> String {
    const MAX_CHARS: usize = aidog_db::models::USER_AGENT_MAX_CHARS;
    let cap = |s: &str| s.chars().take(MAX_CHARS).collect::<String>();
    if let Some(body) = req_body {
        // ① anthropic：metadata.user_id 里的 session UUID（取 `session_` 后连续 uuid 字符，
        //    遇非 hex/连字符字符即止——兼容 uuid 后还有后缀的形态）
        if let Some(uid) = body.pointer("/metadata/user_id").and_then(|v| v.as_str())
            && let Some(pos) = uid.rfind("session_")
        {
            let tail = &uid[pos + "session_".len()..];
            let uuid: String = tail
                .chars()
                .take_while(|c| c.is_ascii_hexdigit() || *c == '-')
                .collect();
            if !uuid.is_empty() {
                return uuid;
            }
        }
        // ② openai 系启发式：body session_id / metadata.session_id（非字符串 / 空串跳过）
        for ptr in ["/session_id", "/metadata/session_id"] {
            if let Some(s) = body.pointer(ptr).and_then(|v| v.as_str())
                && !s.is_empty()
            {
                return cap(s);
            }
        }
    }
    // ③ header x-session-id
    headers
        .get("x-session-id")
        .and_then(|v| v.to_str().ok())
        .filter(|s| !s.is_empty())
        .map(cap)
        .unwrap_or_default()
}

#[cfg(test)]
#[path = "test_log.rs"]
mod test_log;

#[cfg(test)]
#[path = "test_session_key.rs"]
mod test_session_key;
