//! 逐次重算的尝试编排（请求尝试-逐次重算 票 02）：每次上游调用前，按当前调度状态对
//! 「尚未排除的（平台，模型）组合」重排取第一；失败按错误类排除——模型类 / 未知类只排除该组合（pair），
//! 服务类排除整个平台。失败组合在本次请求内不再选。
//!
//! 聊天、向量化 / 重排序、决策、搜索四类请求的循环共用 [`AttemptLoop`]（票 02 聊天、票 03 其余三类）。

use super::*;
use std::future::Future;
use std::time::Duration;
use std::collections::HashSet;

/// 本次请求内已排除的平台 / 组合。
#[derive(Default)]
pub(crate) struct Exclusions {
    platforms: HashSet<u64>,
    pairs: HashSet<(u64, String)>,
}

impl Exclusions {
    pub(crate) fn add(&mut self, scope: ExcludeScope, platform_id: u64, model: &str) {
        match scope {
            ExcludeScope::Platform => {
                self.platforms.insert(platform_id);
            }
            ExcludeScope::Pair => {
                self.pairs.insert((platform_id, model.to_string()));
            }
        }
    }

    /// 剔除已排除的平台，并把每个候选的模型链里已排除的模型去掉（链首随之顺延）；链空则整个候选丢弃。
    pub(crate) fn apply(&self, cands: Vec<RouteResult>) -> Vec<RouteResult> {
        cands
            .into_iter()
            .filter_map(|mut c| {
                let pid = c.platform.id;
                if self.platforms.contains(&pid) {
                    return None;
                }
                if self.pairs.is_empty() {
                    return Some(c);
                }
                let mut chain: Vec<String> = std::iter::once(std::mem::take(&mut c.target_model))
                    .chain(std::mem::take(&mut c.fallback_models))
                    .filter(|m| !self.pairs.contains(&(pid, m.clone())))
                    .collect();
                if chain.is_empty() {
                    return None;
                }
                c.target_model = chain.remove(0);
                c.fallback_models = chain;
                Some(c)
            })
            .collect()
    }
}

/// 下一次调用的选择：单个（平台，模型）组合 + 之后是否还有备选。
pub(crate) struct Pick {
    /// `fallback_models` 已清空：一次调用只发一个模型。
    pub route: RouteResult,
    /// 本平台当前排序下是否还有下一个模型。
    pub model_alt: bool,
    /// 当前排序里的候选数（日志用）。
    pub candidate_total: usize,
}

/// 从（已应用排除的）排序结果里取第一个 base_url 未判死的候选；被判死的补记进快照。
pub(crate) fn pick_first(
    cands: Vec<RouteResult>,
    dead_base_urls: &HashSet<String>,
    log: &mut ProxyLog,
) -> Option<Pick> {
    let mut live = Vec::with_capacity(cands.len());
    for c in cands {
        if dead_base_urls.contains(&c.platform.base_url) {
            tracing::warn!(
                platform = %c.platform.name, base_url = %c.platform.base_url,
                "same-base_url sibling already failed to connect this request, skipping (R3)"
            );
            if let Some(r) = log.routing.as_mut() {
                r.mark_dead_upstream(c.platform.id);
            }
        } else {
            live.push(c);
        }
    }
    let candidate_total = live.len();
    let mut route = live.into_iter().next()?;
    let model_alt = !route.fallback_models.is_empty();
    route.fallback_models.clear();
    Some(Pick { route, model_alt, candidate_total })
}

/// 把刚失败的一次调用折进排除集：范围取自最后一条尝试记录的 `exclusion`，缺省按平台（传输错误 / 超时 /
/// 连接失败 / 限频占位失败等服务类）；缺省时把范围回写进记录，日志详情据此显示。
pub(crate) fn record_exclusion(
    excl: &mut Exclusions,
    attempts: &mut [ProxyAttempt],
    platform_id: u64,
    model: &str,
) {
    let scope = match attempts.last_mut() {
        Some(a) => *a.exclusion.get_or_insert(ExcludeScope::Platform),
        None => ExcludeScope::Platform,
    };
    excl.add(scope, platform_id, model);
}

/// 重排器：每请求稳定的读库输入（票 08 [`RouteInputs`]）首次重排时读一次库，之后各次
/// 重排复用（一次请求一次读库）。健康排序键 / 成功计数不缓存——逐次重排现读（顺序锁
/// `planner_rerank_caches_platforms_and_recomputes_health_each_time`）。
#[derive(Default)]
pub(crate) struct AttemptPlanner {
    inputs: Option<RouteInputs>,
    /// 最近一次重排里是否有平台因限频被路由层挡掉（终态 503 据此沿用限频审计标记）。
    pub(crate) saw_rate_limit: bool,
    /// 最近一次重排里限频 / 冷却挡掉的候选最早可放行时刻（Unix 毫秒），429 的 `Retry-After` 取它。
    pub(crate) retry_at_ms: Option<i64>,
    /// 最近一次重排里是否有平台因额度窗口耗尽被挡（终态 429 据此沿用额度审计标记）。
    pub(crate) saw_quota_window: bool,
}

impl AttemptPlanner {
    /// 以当前调度状态（`ctx`）重新排序；Err = 没有可选组合（路由失败原因 / 读库失败）。
    pub(crate) async fn rerank(
        &mut self,
        db: &Db,
        group: &Group,
        source_model: &str,
        ctx: &ScheduleCtx<'_>,
        kind: RequestKind<'_>,
        client: ClientGate,
    ) -> Result<Vec<RouteResult>, String> {
        if self.inputs.is_none() {
            self.inputs = Some(RouteInputs::load(db, group, kind).await.map_err(|e| e.to_string())?);
        }
        let inputs = self.inputs.clone().expect("inputs loaded above");
        select_candidates_preloaded(db, group, Some(inputs), source_model, Some(ctx), kind, client)
            .await
            .map(|s| {
                self.saw_rate_limit = s.routing.entries.iter().any(|e| e.reason == aidog_db::models::RouteReason::RateLimited);
                self.saw_quota_window = s.routing.entries.iter().any(|e| e.reason == aidog_db::models::RouteReason::QuotaWindowExhausted);
                self.retry_at_ms = s.routing.retry_at_ms();
                s.candidates
            })
            .map_err(|e| {
                if e.starts_with(crate::gateway::quota_window::QUOTA_BLOCKED_REASON) {
                    self.saw_quota_window = true;
                }
                self.retry_at_ms = e.routing.retry_at_ms();
                e.to_string()
            })
    }
}

/// 一次请求的尝试循环状态（四类请求共用）：每次调用前 [`next`](Self::next) 按当前调度状态重排取第一，
/// 失败后 [`failed`](Self::failed) 按错误类折进排除集。上游调用计数归 `budget`。
pub(crate) struct AttemptLoop<'k> {
    budget: CallBudget,
    kind: RequestKind<'k>,
    source_model: String,
    client: ClientGate,
    excl: Exclusions,
    planner: AttemptPlanner,
    first: Option<Vec<RouteResult>>,
    /// 本次请求内已 connect 失败的 base_url（R3：站级事实，同站兄弟条目直接跳过）。
    dead_base_urls: HashSet<String>,
    /// 当前这次选择：(平台 id, 模型, base_url)。
    cur: Option<(u64, String, String)>,
    /// 当前尝试轮（从 1 起）。
    round: u32,
    /// 开新一轮前的等待。
    pub(crate) wait: Duration,
}

/// 候选全排除后开新一轮前的等待（测试默认 0，免真实 sleep）。
pub(crate) const ROUND_WAIT: Duration = Duration::from_secs(1);

impl<'k> AttemptLoop<'k> {
    /// `first` = 请求入口已算好的首次排序；之后每次尝试重排。
    pub(crate) fn new(max_attempts: u32, kind: RequestKind<'k>, source_model: &str, client: ClientGate, first: Vec<RouteResult>) -> Self {
        Self {
            budget: CallBudget::new(max_attempts),
            kind,
            source_model: source_model.to_string(),
            client,
            excl: Exclusions::default(),
            planner: AttemptPlanner::default(),
            first: Some(first),
            dead_base_urls: HashSet::new(),
            cur: None,
            round: 1,
            wait: if cfg!(test) { Duration::ZERO } else { ROUND_WAIT },
        }
    }

    /// 下一次尝试的选择；None = 次数用尽 / 配置原因无组合可选 / 轮数用尽（调用方落终态 503）。
    /// 无可选组合但原因不是配置（失败排除、熔断 / 冷却 / 限频暂时挡掉）时，开新一轮：等 [`wait`](Self::wait)、
    /// 清空失败排除与已死 base_url 集，从全部候选重来（`attempts_len` = 目前已记的尝试条数，记进轮起点）。
    pub(crate) async fn next(
        &mut self,
        db: &Db,
        group: &Group,
        ctx: &ScheduleCtx<'_>,
        log: &mut ProxyLog,
        attempts_len: usize,
    ) -> Option<Pick> {
        let mut rate_limited = false;
        let mut quota_window = false;
        loop {
            if self.budget.exhausted() {
                return None;
            }
            let ranked = match self.first.take() {
                Some(c) => c,
                None => match self.planner.rerank(db, group, &self.source_model, ctx, self.kind, self.client.clone()).await {
                    Ok(c) => c,
                    Err(e) => {
                        rate_limited |= e == "rate_limit";
                        quota_window |= e.starts_with(crate::gateway::quota_window::QUOTA_BLOCKED_REASON);
                        if is_config_empty(&e) || !self.new_round(log, attempts_len).await {
                            // 重排时剩余候选全被限频 / 额度窗口挡掉：终态沿用对应审计标记（429 + Retry-After）
                            if rate_limited {
                                mark_rate_limited(log);
                                note_retry_at(log, self.planner.retry_at_ms);
                            } else if quota_window {
                                mark_quota_window(log);
                                note_retry_at(log, self.planner.retry_at_ms);
                            }
                            return None;
                        }
                        continue;
                    }
                },
            };
            if let Some(pick) = pick_first(self.excl.apply(ranked), &self.dead_base_urls, log) {
                self.cur = Some((pick.route.platform.id, pick.route.target_model.clone(), pick.route.platform.base_url.clone()));
                return Some(pick);
            }
            // 重排时有平台被限频 / 额度窗口挡掉、其余都已排除：终态沿用对应审计标记
            rate_limited |= self.planner.saw_rate_limit;
            quota_window |= self.planner.saw_quota_window;
            if !self.new_round(log, attempts_len).await {
                if rate_limited {
                    mark_rate_limited(log);
                    note_retry_at(log, self.planner.retry_at_ms);
                } else if quota_window {
                    mark_quota_window(log);
                    note_retry_at(log, self.planner.retry_at_ms);
                }
                return None;
            }
        }
    }

    /// 开新一轮：总轮数 ≤ 最大尝试次数（空轮也计，防空转）。
    async fn new_round(&mut self, log: &mut ProxyLog, attempts_len: usize) -> bool {
        if self.round as usize >= self.budget.max() {
            return false;
        }
        if !self.wait.is_zero() {
            tokio::time::sleep(self.wait).await;
        }
        self.excl = Exclusions::default();
        self.dead_base_urls.clear();
        self.round += 1;
        if let Some(r) = log.routing.as_mut() {
            r.round_starts.get_or_insert_with(Default::default).push(attempts_len as u32);
        }
        true
    }

    /// 候选耗尽或尝试次数用尽时，统一写入 503 终态与已记录的尝试。
    pub(crate) async fn exhausted(
        state: &Arc<ProxyState>,
        log: &mut ProxyLog,
        attempts: &mut Vec<ProxyAttempt>,
        start: std::time::Instant,
        log_settings: &ProxyLogSettings,
        lang: Lang,
    ) -> Response {
        let status = exhausted_status(log);
        log.status_code = status.as_u16() as i32;
        log.done = true;
        let err_body = format!("{}: all candidates exhausted", i18n::t(lang, ErrorKey::Upstream));
        log.response_body = "all candidates exhausted".to_string();
        log.user_response_body = err_body.clone();
        log.user_response_headers = r#"{"content-type":"text/plain"}"#.to_string();
        log.duration_ms = start.elapsed().as_millis() as i32;
        log.retry_count = aidog_db::models::retry_count_of(attempts);
        log.attempts = std::mem::take(attempts);
        upsert_log(state, log, log_settings).await;
        let mut response = (status, err_body).into_response();
        add_retry_after(&mut response, log);
        inject_trace_header(&mut response);
        response
    }

    /// 本次选择失败（`Next`）：折进排除集；`connect_failed` 把 base_url 记为已死。
    pub(crate) fn failed(&mut self, attempts: &mut [ProxyAttempt], connect_failed: bool) {
        if let Some((platform_id, model, base_url)) = self.cur.take() {
            if connect_failed {
                self.dead_base_urls.insert(base_url);
            }
            record_exclusion(&mut self.excl, attempts, platform_id, &model);
        }
    }

    /// 记一次上游调用（限频占位等不发请求的跳过不计）；返回 true = 配额内最后一次。
    fn begin_call(&mut self, log: &mut ProxyLog, attempts: &[ProxyAttempt], platform_id: u64) -> bool {
        let tried: Vec<u64> = attempts.iter().map(|a| a.platform_id).chain([platform_id]).collect();
        self.budget.begin_call_untried(log, &tried)
    }

    /// 跑完整一次尝试编排（票 299）：取候选 → 类别豁免表（Q2-2）→ 占位 / 额度闸门 → 记次 →
    /// 拼 [`call_scope::CallScope`] → 交 sender 发一次 → 成功钩子包装（Q2-4）→ 失败折进排除集。
    /// Respond / 选中后代答短路（on_selected）直接返回；候选耗尽落统一终态。
    #[allow(clippy::too_many_arguments)] // state/group/ctx/env/log/attempts/sender 各司其职，硬收会造新包装
    pub(crate) async fn run<S: AttemptSender>(
        mut self,
        state: &Arc<ProxyState>,
        group: &Group,
        ctx: &ScheduleCtx<'_>,
        env: ScopeEnv<'_>,
        log: &mut ProxyLog,
        attempts: &mut Vec<ProxyAttempt>,
        mut sender: S,
    ) -> Response {
        let mut rate_slot = RateSlot::default();
        let (occupy_rate, gate_quota) = gates(&self.kind);
        while let Some(pick) = self.next(&state.db, group, ctx, log, attempts.len()).await {
            // 选中后、占位与记次前短路（聊天：网关代执行网页工具，代答不计次不占名额）。
            if let Some(r) = sender.on_selected(state, group, &pick.route).await {
                return r;
            }
            let attempt_start = std::time::Instant::now();
            let attempt_ts = aidog_db::now();
            // 平台限频占位（extra.rate_limits）：占位失败不发请求（不计次数），按服务类排除。
            let rate = if occupy_rate {
                let ri = sender.rate_inputs();
                match rate_slot.enter(
                    state,
                    log,
                    attempts,
                    RateSlotCtx {
                        route: &pick.route,
                        requested_model: ri.requested_model,
                        req_value: ri.req_value,
                        model_alt: pick.model_alt,
                        label: ri.label,
                    },
                ) {
                    Ok(access) => access,
                    Err(()) => {
                        self.failed(attempts, false);
                        continue;
                    }
                }
            } else {
                None
            };
            // 额度窗口闸门（extra.quota_windows 执行）：超限不发上游请求（不计调用次数），排除整个平台。
            if gate_quota
                && !crate::gateway::quota_window::gate_attempt(
                    &state.db,
                    log,
                    attempts,
                    &pick.route.platform,
                    &pick.route.target_model,
                    pick.model_alt,
                )
                .await
            {
                self.failed(attempts, false);
                continue;
            }
            let capped = self.begin_call(log, attempts, pick.route.platform.id);
            let scope = super::call_scope::CallScope {
                state,
                group,
                route: &pick.route,
                log_settings: env.log_settings,
                lang: env.lang,
                start: env.start,
                attempt_start,
                attempt_ts,
                is_last_candidate: capped,
                candidate_total: pick.candidate_total,
                has_next_model: sender.has_next_model(pick.model_alt, capped),
                breaker_th: super::scheduling::BreakerThresholds::resolve(
                    env.sched_settings,
                    &pick.route.platform,
                    group.routing_mode,
                ),
                proxy_client: env.proxy_client,
                req_timeout: env.req_timeout,
                conn_timeout: env.conn_timeout,
            };
            let out = sender.send_once(&scope, log, attempts, &rate).await;
            match sender.wrap_outcome(out, &rate) {
                AttemptOutcome::Respond(r) => return r,
                AttemptOutcome::Next { connect_failed } => self.failed(attempts, connect_failed),
            }
        }
        Self::exhausted(state, log, attempts, env.start, env.log_settings, env.lang).await
    }
}

/// 构建每尝试 [`super::call_scope::CallScope`] 的请求级常量（设置缓存请求入口一次读齐）。
/// 聊天的超时链（模型映射 > 分组 > 系统）在 `send_upstream` 内另走 `timeout.rs::resolve_timeout`，
/// 不用 `req_timeout` / `conn_timeout`（Q2-3：两套规则首版都保留）。
pub(crate) struct ScopeEnv<'a> {
    pub(crate) sched_settings: &'a super::models::SchedulingBreakerSettings,
    pub(crate) proxy_client: &'a super::models::ProxyClientSettings,
    pub(crate) req_timeout: u64,
    pub(crate) conn_timeout: u64,
    /// 请求入口时刻（终态与记账耗时起算）。
    pub(crate) start: std::time::Instant,
    pub(crate) log_settings: &'a ProxyLogSettings,
    pub(crate) lang: Lang,
}

/// 请求类别的一类请求把「对选中（平台，模型）发一次」交给编排（票 299 Q2-1 A）：
/// 占位 / 闸门 / 记次 / 拼 `CallScope` 由 [`AttemptLoop::run`] 统一装配，实现只发一次上游调用。
pub(crate) trait AttemptSender {
    /// 发一次：`scope` 已含本次尝试的全部装配（记次后的 `is_last_candidate` 等）；
    /// `rate` = 本次平台限频占位（聊天成功响应据此把名额持有到 body 结束）。
    fn send_once(
        &mut self,
        scope: &super::call_scope::CallScope<'_>,
        log: &mut ProxyLog,
        attempts: &mut Vec<ProxyAttempt>,
        rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
    ) -> impl Future<Output = AttemptOutcome> + Send;

    /// 选中后、占位与记次前的短路（聊天：网关代执行网页工具，ADR 0012）。缺省无短路。
    fn on_selected(
        &mut self,
        _state: &Arc<ProxyState>,
        _group: &Group,
        _route: &RouteResult,
    ) -> impl Future<Output = Option<Response>> + Send {
        async fn none_response() -> Option<Response> {
            None
        }
        none_response()
    }

    /// 成功响应包装（聊天：`hold_until_body_done` 把限频名额持有到 body 结束，Q2-4 A）。
    fn wrap_outcome(
        &mut self,
        out: AttemptOutcome,
        _rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
    ) -> AttemptOutcome {
        out
    }

    /// 链上是否还有下一个模型（tools 请求无模型链，恒 false）。缺省 = 有备选且未到最后一次。
    fn has_next_model(&self, model_alt: bool, capped: bool) -> bool {
        model_alt && !capped
    }

    /// 限频占位上下文的请求侧三元组；只有占位种类（见 [`gates`]）会被调用到真实值。
    fn rate_inputs(&self) -> RateInputs<'_> {
        const NULL: Value = Value::Null;
        RateInputs { requested_model: "", req_value: &NULL, label: "" }
    }
}

/// [`AttemptSender::rate_inputs`] 的请求侧三元组（占位种类各自提供）。
pub(crate) struct RateInputs<'a> {
    pub(crate) requested_model: &'a str,
    pub(crate) req_value: &'a Value,
    pub(crate) label: &'a str,
}

/// 请求类别的装配表（票 299 Q2-2 A）：限频占位与额度窗口闸门只对聊天 + aux 族生效；
/// 决策 / 搜索不占名额、不过额度窗口是有意豁免（CLAUDE.md「限频占位范围」，2026-11-13 拍板）。
fn gates(kind: &RequestKind<'_>) -> (bool, bool) {
    let exempt = matches!(kind, RequestKind::Decision | RequestKind::Tools(_));
    (!exempt, !exempt)
}

/// 无可选组合的原因是否由配置造成（槽位关闭 / 平台禁用 / 客户端白名单 / 高峰禁用 / 未知协议 / 无该类请求的平台）：
/// 等多久都不会变，立即终态；其余（熔断 / 冷却 / 限频 / 额度 / 失败排除）都是暂时的，值得开新一轮。
/// 取值是 `router/candidates.rs` 阶段 5 的 `RouteFail.reason` 字面量。
pub(crate) fn is_config_empty(reason: &str) -> bool {
    matches!(
        reason,
        "unknown_protocol"
            | "peak_disabled"
            | "slot_disabled"
            | "client_not_allowed"
            | "client_not_allowed_mixed"
            | "no_chat_platform"
            | "no_decision_platform"
            | "no_embedding_platform"
            | "no_rerank_platform"
            | "no_audio_platform"
            | "no_image_platform"
            | "no_tools_platform"
            | "group has no platforms"
            | "group's only platform is manually disabled"
            | "group's only platform is censorship-blocked"
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rr(pid: u64, models: &[&str]) -> RouteResult {
        let platform = crate::gateway::router::test_mod::mk_platform_id(pid);
        RouteResult {
            platform,
            target_model: models[0].to_string(),
            fallback_models: models[1..].iter().map(|s| s.to_string()).collect(),
            mapping: None,
        }
    }

    #[test]
    fn platform_scope_drops_all_models_of_platform() {
        let mut e = Exclusions::default();
        e.add(ExcludeScope::Platform, 1, "a");
        let out = e.apply(vec![rr(1, &["a", "b"]), rr(2, &["c"])]);
        assert_eq!(out.len(), 1);
        assert_eq!(out[0].platform.id, 2);
    }

    #[test]
    fn pair_scope_promotes_next_model_and_drops_empty_chain() {
        let mut e = Exclusions::default();
        e.add(ExcludeScope::Pair, 1, "a");
        e.add(ExcludeScope::Pair, 2, "c");
        let out = e.apply(vec![rr(1, &["a", "b"]), rr(2, &["c"])]);
        assert_eq!(out.len(), 1);
        assert_eq!((out[0].platform.id, out[0].target_model.as_str()), (1, "b"));
        assert!(out[0].fallback_models.is_empty());
    }

    #[test]
    fn config_caused_emptiness_is_terminal_others_are_not() {
        for r in [
            "unknown_protocol", "peak_disabled", "slot_disabled", "client_not_allowed", "client_not_allowed_mixed",
            "no_chat_platform", "no_decision_platform", "no_embedding_platform", "no_rerank_platform", "no_audio_platform", "no_image_platform", "no_tools_platform",
            "group has no platforms", "group's only platform is manually disabled", "group's only platform is censorship-blocked",
        ] {
            assert!(is_config_empty(r), "{r} 应为配置原因（立即终态）");
        }
        for r in [
            "rate_limit",
            "quota_exhausted;cp=0",
            "no available platform (all disabled, backing off, or circuit-broken)",
        ] {
            assert!(!is_config_empty(r), "{r} 非配置原因（开新一轮）");
        }
    }

    fn lp(max: u32) -> AttemptLoop<'static> {
        AttemptLoop::new(max, RequestKind::Chat, "m", ClientGate::Off, vec![])
    }

    #[tokio::test]
    async fn rounds_are_bounded_by_max_attempts_and_record_starts() {
        let mut l = lp(3);
        let mut log = ProxyLog { routing: Some(Default::default()), ..Default::default() };
        assert!(l.new_round(&mut log, 2).await);
        assert!(l.new_round(&mut log, 2).await, "空轮（attempts 没增长）同样计轮");
        assert!(!l.new_round(&mut log, 2).await, "总轮数 ≤ 最大尝试次数 3");
        assert_eq!(log.routing.unwrap().round_starts, Some(Box::new(vec![2, 2])));
    }

    #[tokio::test]
    async fn new_round_clears_failure_exclusions_and_dead_base_urls() {
        let mut l = lp(5);
        let mut log = ProxyLog { routing: Some(Default::default()), ..Default::default() };
        l.excl.add(ExcludeScope::Platform, 1, "a");
        l.dead_base_urls.insert("http://x".into());
        assert!(l.new_round(&mut log, 1).await);
        assert_eq!(l.excl.apply(vec![rr(1, &["a"])]).len(), 1);
        assert!(l.dead_base_urls.is_empty());
    }

    /// 行为锁定（票 02）：历史日志的三种旧 JSON 形态反序列化在 exclusion 类型化前后一致。
    #[test]
    fn legacy_exclusion_json_shapes_deserialize_unchanged() {
        let base = r#"{"platform_id":1,"platform_name":"p","status_code":500,"duration_ms":10,"ts":1"#;
        let pair: ProxyAttempt =
            serde_json::from_str(&format!("{base},\"exclusion\":\"pair\"}}")).unwrap();
        assert_eq!(pair.exclusion, Some(ExcludeScope::Pair));
        let platform: ProxyAttempt =
            serde_json::from_str(&format!("{base},\"exclusion\":\"platform\"}}")).unwrap();
        assert_eq!(platform.exclusion, Some(ExcludeScope::Platform));
        let missing: ProxyAttempt = serde_json::from_str(&format!("{base}}}")).unwrap();
        assert_eq!(missing.exclusion, None);
    }

    #[test]
    fn round_wait_is_injectable_and_defaults_to_one_second() {
        assert_eq!(ROUND_WAIT, std::time::Duration::from_secs(1));
        let mut l = lp(2);
        assert_eq!(l.wait, Duration::ZERO, "测试默认不真等");
        l.wait = Duration::from_millis(7);
        assert_eq!(l.wait, Duration::from_millis(7));
    }
}


#[cfg(test)]
mod exhausted_terminal_tests {
    use super::*;
    use crate::gateway::proxy::ProxyState;
    use crate::gateway::scheduling::SchedulerState;
    use crate::gateway::scheduling::StickyTable;
    use aidog_middleware::MiddlewareEngine;

    fn rr(pid: u64, models: &[&str]) -> RouteResult {
        RouteResult {
            platform: crate::gateway::router::test_mod::mk_platform_id(pid),
            target_model: models[0].to_string(),
            fallback_models: models[1..].iter().map(|s| s.to_string()).collect(),
            mapping: None,
        }
    }

    fn lp(max: u32) -> AttemptLoop<'static> {
        AttemptLoop::new(max, RequestKind::Chat, "m", ClientGate::Off, vec![])
    }

    async fn unit_state() -> Arc<ProxyState> {
        let (log_tx, log_rx) = tokio::sync::mpsc::channel(64);
        let state = Arc::new(ProxyState {
            db: Arc::new(aidog_db::test_support::test_db().await),
            middleware: Arc::new(MiddlewareEngine::new()),
            scheduler: Arc::new(SchedulerState::new()),
            sticky: Arc::new(StickyTable::new()),
            log_snapshots: dashmap::DashMap::new(),
            agg_done: std::sync::Mutex::new((
                std::collections::VecDeque::new(),
                std::collections::HashSet::new(),
            )),
            listen_addr: std::sync::OnceLock::new(),
            settings_cache: Arc::new(tokio::sync::RwLock::new(Default::default())),
            log_tx,
            log_queue_bytes: std::sync::atomic::AtomicU64::new(0),
        });
        spawn_log_writer(state.clone(), log_rx);
        state
    }

    /// 票 05 收口后的统一 503 终态单元锁定（decision / tools 的 503 出口 E2E 实测不可达，
    /// 覆盖缺口由本测试与 call 点核查补）：响应体 / attempts 移交 / retry_count / 落库行。
    #[tokio::test]
    async fn exhausted_terminal_shape() {
        let state = unit_state().await;
        let start = std::time::Instant::now();
        let mut log = ProxyLog {
            id: "t05-exhausted-unit".into(),
            group_key: "gk-t05".into(),
            ..Default::default()
        };
        let mut attempts = vec![ProxyAttempt {
            status_code: 500,
            error: "boom".into(),
            ..Default::default()
        }];
        let expected_retry = aidog_db::models::retry_count_of(&attempts);
        let log_settings = ProxyLogSettings {
            log_user_request: true,
            log_upstream_request: true,
            ..Default::default()
        };
        let resp = AttemptLoop::exhausted(
            &state, &mut log, &mut attempts, start, &log_settings, Lang::EnUs,
        )
        .await;
        assert_eq!(resp.status(), StatusCode::SERVICE_UNAVAILABLE);
        assert_eq!(log.status_code, 503);
        assert!(log.done);
        assert_eq!(log.response_body, "all candidates exhausted");
        assert_eq!(log.user_response_headers, r#"{"content-type":"text/plain"}"#);
        assert!(log.user_response_body.ends_with(": all candidates exhausted"));
        assert!(attempts.is_empty(), "调用方 Vec 已被 mem::take 清空");
        assert_eq!(log.attempts.len(), 1, "attempts 移交进落库行");
        assert_eq!(log.attempts[0].status_code, 500);
        assert_eq!(log.retry_count, expected_retry);
        flush_log_queue(&state).await;
        let row = aidog_logs::get_proxy_log(&state.db, "t05-exhausted-unit")
            .await
            .unwrap()
            .expect("终态行必落库");
        assert_eq!(row.status_code, 503);
        assert_eq!(row.response_body, "all candidates exhausted");
        assert_eq!(row.attempts.len(), 1);
        assert_eq!(row.retry_count, expected_retry);
    }

    /// 票 299：豁免表锁定——占位 / 额度窗口只对聊天 + aux 族，决策 / 搜索豁免。
    #[test]
    fn gates_table_matches_registered_exemptions() {
        let occupy = |k| gates(&k);
        assert_eq!(occupy(RequestKind::Chat), (true, true));
        assert_eq!(occupy(RequestKind::Embedding), (true, true));
        assert_eq!(occupy(RequestKind::Rerank), (true, true));
        assert_eq!(occupy(RequestKind::Image), (true, true));
        assert_eq!(occupy(RequestKind::Audio), (true, true));
        assert_eq!(occupy(RequestKind::Decision), (false, false), "决策不占名额（有意豁免）");
        assert_eq!(occupy(RequestKind::Tools("/x")), (false, false), "搜索不占名额（有意豁免）");
    }

    /// 记次语义：第 max 次调用即配额内最后一次（编排给候选定 is_last_candidate 的依据）。
    #[test]
    fn begin_call_flags_last_attempt() {
        let mut l = lp(2);
        let mut log = ProxyLog { routing: Some(Default::default()), ..Default::default() };
        assert!(!l.begin_call(&mut log, &[], 1));
        assert!(l.begin_call(&mut log, &[], 1), "第 2 次 = 配额内最后一次");
        assert!(l.budget.exhausted());
    }

    /// 假「发一次」：恒失败（Next），记录调用次数与编排给的 is_last_candidate。
    struct FakeNext {
        calls: std::sync::Arc<std::sync::atomic::AtomicUsize>,
        is_last_seen: std::sync::Arc<std::sync::Mutex<Vec<bool>>>,
    }
    impl AttemptSender for FakeNext {
        async fn send_once(
            &mut self,
            scope: &super::call_scope::CallScope<'_>,
            _log: &mut ProxyLog,
            _attempts: &mut Vec<ProxyAttempt>,
            rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
        ) -> AttemptOutcome {
            use std::sync::atomic::Ordering;
            self.calls.fetch_add(1, Ordering::SeqCst);
            self.is_last_seen.lock().unwrap().push(scope.is_last_candidate);
            assert!(rate.is_none(), "测试平台无 rate_limits 配置，占位为空");
            AttemptOutcome::Next { connect_failed: false }
        }
    }

    /// 假「发一次」：选中即代答短路（聊天 web_takeover 形态），从不真正发送。
    struct FakeTakeover;
    impl AttemptSender for FakeTakeover {
        async fn send_once(
            &mut self,
            _scope: &super::call_scope::CallScope<'_>,
            _log: &mut ProxyLog,
            _attempts: &mut Vec<ProxyAttempt>,
            _rate: &Option<std::sync::Arc<crate::gateway::rate_limit::Access>>,
        ) -> AttemptOutcome {
            panic!("on_selected 短路后不应发送");
        }
        async fn on_selected(
            &mut self,
            _state: &Arc<ProxyState>,
            _group: &Group,
            _route: &RouteResult,
        ) -> Option<Response> {
            Some((StatusCode::OK, "takeover").into_response())
        }
    }

    fn fake_group() -> Group {
        Group {
            id: 0,
            name: "g".into(),
            group_key: "gk".into(),
            routing_mode: aidog_db::models::RoutingMode::LoadBalance,
            auto_from_platform: String::new(),
            created_at: 0,
            updated_at: 0,
            deleted_at: 0,
            request_timeout_secs: 0,
            connect_timeout_secs: 0,
            source_protocol: "anthropic".into(),
            sort_order: 0,
            max_retries: 1,
            model_mappings: vec![],
            is_default: false,
            extra: String::new(),
        }
    }

    /// run() 编排：失败一次（Next）后重排无候选 → 统一 503 终态；记次与 is_last 正确传递。
    #[tokio::test]
    async fn run_lands_exhausted_after_failure_and_counts_calls() {
        let state = unit_state().await;
        let start = std::time::Instant::now();
        let mut log = ProxyLog { id: "t299-run".into(), group_key: "gk-t299".into(), ..Default::default() };
        let mut attempts: Vec<ProxyAttempt> = Vec::new();
        let log_settings = ProxyLogSettings::default();
        let sched_settings = aidog_db::get_scheduling_settings(&state.db).await;
        let sched_ctx = ScheduleCtx {
            scheduler: &state.scheduler,
            sticky: &state.sticky,
            settings: &sched_settings,
            sticky_key: None,
            rate_body: None,
        };
        let pc = crate::gateway::models::ProxyClientSettings::default();
        let env = ScopeEnv {
            sched_settings: &sched_settings,
            proxy_client: &pc,
            req_timeout: 60,
            conn_timeout: 10,
            start,
            log_settings: &log_settings,
            lang: Lang::EnUs,
        };
        let calls = std::sync::Arc::new(std::sync::atomic::AtomicUsize::new(0));
        let is_last_seen = std::sync::Arc::new(std::sync::Mutex::new(Vec::new()));
        let sender = FakeNext { calls: calls.clone(), is_last_seen: is_last_seen.clone() };
        let loop_ = AttemptLoop::new(1, RequestKind::Chat, "m", ClientGate::Off, vec![rr(1, &["a"])]);
        let resp = loop_
            .run(&state, &fake_group(), &sched_ctx, env, &mut log, &mut attempts, sender)
            .await;
        assert_eq!(resp.status(), StatusCode::SERVICE_UNAVAILABLE);
        assert_eq!(calls.load(std::sync::atomic::Ordering::SeqCst), 1, "max=1：只发一次");
        assert_eq!(*is_last_seen.lock().unwrap(), vec![true], "首次调用即配额内最后一次");
        assert_eq!(log.status_code, 503);
        assert!(log.done);
        assert!(attempts.is_empty(), "attempts 已移交进落库行");
    }

    /// run() 编排：选中即代答短路（聊天 web_takeover 形态）——不计次、不发上游、不落终态。
    #[tokio::test]
    async fn run_short_circuits_on_selected_without_counting() {
        let state = unit_state().await;
        let start = std::time::Instant::now();
        let mut log = ProxyLog { id: "t299-takeover".into(), group_key: "gk-t299b".into(), ..Default::default() };
        let mut attempts: Vec<ProxyAttempt> = Vec::new();
        let log_settings = ProxyLogSettings::default();
        let sched_settings = aidog_db::get_scheduling_settings(&state.db).await;
        let sched_ctx = ScheduleCtx {
            scheduler: &state.scheduler,
            sticky: &state.sticky,
            settings: &sched_settings,
            sticky_key: None,
            rate_body: None,
        };
        let pc = crate::gateway::models::ProxyClientSettings::default();
        let env = ScopeEnv {
            sched_settings: &sched_settings,
            proxy_client: &pc,
            req_timeout: 60,
            conn_timeout: 10,
            start,
            log_settings: &log_settings,
            lang: Lang::EnUs,
        };
        let loop_ = AttemptLoop::new(3, RequestKind::Chat, "m", ClientGate::Off, vec![rr(1, &["a"])]);
        let resp = loop_
            .run(&state, &fake_group(), &sched_ctx, env, &mut log, &mut attempts, FakeTakeover)
            .await;
        assert_eq!(resp.status(), StatusCode::OK);
        assert!(!log.done, "代答短路不落 exhausted 终态");
        assert_eq!(log.status_code, 0);
    }
}
